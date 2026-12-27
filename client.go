package jellyapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
)

// DefaultMaxBodyBytes caps every decoded answer (4 MB); any other body is
// discarded after at most 64 KB.
const DefaultMaxBodyBytes = 4 << 20

// The per-attempt response-header timeout lives on the transport, not as an
// http.Client.Timeout, which would cap the whole retry sequence instead of
// one attempt.
const (
	defaultMaxAttempts      = 3
	defaultBaseDelay        = 200 * time.Millisecond
	defaultRequestTimeout   = 30 * time.Second
	perAttemptHeaderTimeout = 15 * time.Second
)

// Client is a Jellyfin API client for one base URL and API key. A single
// Client is safe for concurrent use. Construct it with [New].
type Client struct {
	httpClient *http.Client
	logger     *slog.Logger
	baseURL    *url.URL
	authHeader masked.Secret
	timeout    time.Duration
	maxBody    int64
}

// Option configures [New].
type Option func(*options)

type options struct {
	httpClient *http.Client
	logger     *slog.Logger
	proxy      func(*http.Request) (*url.URL, error)
	observer   httpclient.Observer
	caPEM      []byte
	timeout    time.Duration
	attempts   int
	baseDelay  time.Duration
	maxBody    int64
	caSet      bool
}

// WithHTTPClient supplies a caller-owned *http.Client, replacing the built-in
// transport: no retry, CA pinning or TLS policy is installed, and its
// round-tripper may itself send a request again. The client is copied and the
// copy refuses every redirect. Passing it with [WithCACertPEM] or a non-nil
// [WithProxy] is an error at construction.
func WithHTTPClient(hc *http.Client) Option {
	return func(o *options) { o.httpClient = hc }
}

// WithCACertPEM pins the CA certificates in pem as the sole TLS trust anchors,
// for a server behind a private CA. An empty or certificate-less pem is an
// error at construction, and so is passing it with [WithHTTPClient], whose
// client owns TLS. httpclient.ReadCAFile(setting, path) reads pem from a file
// with errors that name the setting and never the path.
func WithCACertPEM(pem []byte) Option {
	return func(o *options) { o.caPEM, o.caSet = pem, true }
}

// WithProxy sends the built-in transport's requests through the proxy fn
// names, asked before each request; a nil URL dials direct. Without it, or
// with a nil fn, the transport dials the server direct and reads no
// environment. httpclient.ProxyFunc builds fn from proxy settings. A non-nil
// fn with [WithHTTPClient], whose client owns its transport, is an error at
// construction.
func WithProxy(fn func(*http.Request) (*url.URL, error)) Option {
	return func(o *options) { o.proxy = fn }
}

// WithMaxAttempts sets the total number of attempts per read, the first
// included (default 3; 1 or less disables retries). Writes are never retried.
func WithMaxAttempts(n int) Option {
	return func(o *options) { o.attempts = n }
}

// WithBaseDelay sets the initial retry backoff (default 200ms). Non-positive
// values are ignored.
func WithBaseDelay(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.baseDelay = d
		}
	}
}

// WithTimeout sets the per-call ceiling, applied only when the caller's
// context has no deadline (default 30s). A call it ends is worth trying again,
// as [TransportError.IsTransient] says. Non-positive values are ignored.
func WithTimeout(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.timeout = d
		}
	}
}

// WithObserver reports each try of a request the built-in transport sends to
// obs, then the request's outcome. It has no effect with [WithHTTPClient],
// whose client owns its transport.
func WithObserver(obs httpclient.Observer) Option {
	return func(o *options) { o.observer = obs }
}

// WithLogger sets the logger for the client's own warnings (a plaintext
// server URL, an over-cap answer). A nil logger is ignored; the default is
// slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) {
		if l != nil {
			o.logger = l
		}
	}
}

// WithMaxBodyBytes sets the cap for a decoded answer (default
// [DefaultMaxBodyBytes]). Non-positive values are ignored.
func WithMaxBodyBytes(n int64) Option {
	return func(o *options) {
		if n > 0 {
			o.maxBody = n
		}
	}
}

// New validates baseURL (http or https, a host, no query or fragment; a path
// such as /jellyfin is the server's base URL setting) and the key, sent as
// Authorization: MediaBrowser Token="...". Unless [WithHTTPClient] replaces
// it, the transport trusts the OS store or the [WithCACertPEM] CA, dials
// direct unless [WithProxy] names a proxy, bounds each attempt's headers, and
// retries reads on [httpclient.IsRetryableStatus] statuses and transient
// transport errors. Every client, a [WithHTTPClient] one included, refuses
// every redirect. A refused input is a *[ConfigError] naming no URL or key, which
// matches [ErrConfig].
func New(baseURL string, key masked.Secret, opts ...Option) (*Client, error) {
	parsed, err := parseBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if tokenErr := checkToken(key.Reveal()); tokenErr != nil {
		return nil, tokenErr
	}

	o := options{
		timeout:   defaultRequestTimeout,
		attempts:  defaultMaxAttempts,
		baseDelay: defaultBaseDelay,
		maxBody:   DefaultMaxBodyBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.httpClient != nil && o.caSet {
		return nil, &ConfigError{Input: "CA certificate PEM", Rule: "it has no effect with WithHTTPClient, whose client owns TLS", setup: true}
	}
	if o.httpClient != nil && o.proxy != nil {
		return nil, &ConfigError{Input: "proxy", Rule: "it has no effect with WithHTTPClient, whose client owns its transport", setup: true}
	}

	var hc *http.Client
	if o.httpClient != nil {
		cp := *o.httpClient
		cp.CheckRedirect = httpclient.RefuseAllRedirects
		hc = &cp
	} else if hc, err = newHTTPClient(&o); err != nil {
		return nil, err
	}
	warnIfPlaintextURL(cmp.Or(o.logger, slog.Default()), parsed)
	return &Client{
		httpClient: hc,
		logger:     o.logger,
		baseURL:    parsed,
		authHeader: masked.NewSecret(`MediaBrowser Token="` + key.Reveal() + `"`),
		timeout:    o.timeout,
		maxBody:    o.maxBody,
	}, nil
}

func parseBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, urlError("it does not parse as a URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, urlError("it must use the http or https scheme")
	}
	if u.Hostname() == "" {
		return nil, urlError("it must include a host")
	}
	if u.User != nil {
		return nil, urlError("it must not carry user information")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, urlError("it must not carry a query or fragment")
	}
	// Cleaned once, escapes kept: do appends each route verbatim, so no
	// route is path-cleaned out of the base path.
	u = u.JoinPath()
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.RawPath = strings.TrimSuffix(u.RawPath, "/")
	return u, nil
}

func urlError(rule string) error {
	return &ConfigError{Input: "Jellyfin server URL", Rule: rule, setup: true}
}

// checkToken refuses a key that would break out of the quoted header value
// or that no Jellyfin key can be: empty, or holding a byte outside printable
// ASCII, a double quote or a backslash.
func checkToken(token string) error {
	if token == "" {
		return &ConfigError{Input: "Jellyfin API key", Rule: "it is empty", setup: true}
	}
	for i := range len(token) {
		b := token[i]
		if b < 0x21 || b > 0x7e || b == '"' || b == '\\' {
			return &ConfigError{Input: "Jellyfin API key", Rule: "it holds a space, quote, backslash or non-printable byte", setup: true}
		}
	}
	return nil
}

func newHTTPClient(o *options) (*http.Client, error) {
	base, err := newBaseTransport(o)
	if err != nil {
		return nil, err
	}
	return withRetries(o, base), nil
}

// bodyStallTimeout gives up an answer whose body stops coming in the middle: the longest
// one read of it may wait. net/http unpacks gzip 32 KB at a time, so it accepts about
// 1 KB a second. A variable so a test can shorten it.
var bodyStallTimeout = 30 * time.Second

func withRetries(o *options, base http.RoundTripper) *http.Client {
	// TransportConfig reads MaxAttempts 0 as "take the default 3", so a caller
	// asking for no retries (n < 1) maps to -1, which tries once.
	attempts := o.attempts
	if attempts < 1 {
		attempts = -1
	}
	return httpclient.NewRetry(httpclient.StallTimeout(base, bodyStallTimeout), httpclient.RefuseAllRedirects, httpclient.TransportConfig{
		MaxAttempts: attempts,
		BaseDelay:   o.baseDelay,
		Observer:    o.observer,
	})
}

func newBaseTransport(o *options) (*http.Transport, error) {
	proxy := httpclient.WithProxy(o.proxy)
	var base *http.Transport
	if o.caSet {
		var err error
		if base, err = httpclient.CATransport(o.caPEM, proxy); err != nil {
			return nil, &ConfigError{Input: "CA certificate PEM", Rule: "it holds no usable certificate", setup: true}
		}
	} else {
		base = httpclient.Transport(proxy)
	}
	base.ResponseHeaderTimeout = perAttemptHeaderTimeout
	return base, nil
}

// dots turns the full stops of East Asian keyboards into the dot net/http dials for them.
var dots = strings.NewReplacer("\u3002", ".", "\uFF0E", ".", "\uFF61", ".")

// warnIfPlaintextURL warns once when the server URL is http:// to a host that
// is neither loopback nor a dotless container name, since the key then
// crosses the network unencrypted.
func warnIfPlaintextURL(logger *slog.Logger, u *url.URL) {
	if u.Scheme != "http" {
		return
	}
	host := dots.Replace(u.Hostname())
	if host == "localhost" {
		return
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.IsLoopback() {
			return
		}
	} else if !strings.Contains(host, ".") {
		return
	}
	logger.Warn("jellyfin server URL is http:// to a non-local host; the API key will transit unencrypted. " +
		"Use https:// for a server reached off the local network.")
}

// endpoint is one request target. route names it in every error and holds no
// caller value; path (route when empty) and query are what is sent.
type endpoint struct {
	route, path, query string
}

func fixed(route string) endpoint { return endpoint{route: route} }

// do sends one request with the optional JSON body, checks the status against
// want, and decodes a JSON answer into result when result is non-nil.
func (c *Client) do(ctx context.Context, method string, ep endpoint, body []byte, want func(int) bool, result any) error {
	caller := ctx
	ctx, cancel := httpclient.ContextWithDefaultTimeout(ctx, c.timeout)
	defer cancel()

	route := ep.route
	failed := func(err error) error {
		// A caller can end ctx with a cause, such as the refused connection of another
		// call, and net/http hands that over as this call's error.
		if ended := caller.Err(); ended != nil && context.Cause(caller) != ended { //nolint:errorlint // Cause is Err itself without a cause of the caller's
			err = ended
		}
		alive := live(caller)
		if alive && !live(ctx) && errors.Is(err, context.DeadlineExceeded) { // WithTimeout's budget ran out
			err = httpclient.AttemptTimeout(err)
		}
		return newTransportError(method, route, err, alive)
	}
	sent := ep.path
	if sent == "" {
		sent = route
	}
	target := *c.baseURL
	target.Path += sent
	target.RawPath = c.baseURL.EscapedPath() + sent
	target.RawQuery = ep.query

	var reader io.Reader = http.NoBody
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return failed(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", c.authHeader.Reveal())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return failed(err)
	}
	defer resp.Body.Close()

	if !want(resp.StatusCode) {
		httpclient.DrainClose(resp.Body)
		return &StatusError{Method: method, Path: route, Code: resp.StatusCode}
	}
	if result == nil {
		httpclient.DrainClose(resp.Body)
		return nil
	}
	return c.decodeBody(method, route, resp.Body, result, failed)
}

// live is false once ctx has ended, and for a deadline already past before
// its timer fires, so it wins a tie with an attempt's timer.
func live(ctx context.Context) bool {
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return false
	}
	return ctx.Err() == nil
}

func isOK(code int) bool { return code == http.StatusOK }

func isNoContent(code int) bool { return code == http.StatusNoContent }

// decodeBody stream-decodes a capped JSON body into result. The over-cap check
// outranks every other failure, so an oversized body is always the typed
// *ResponseTooLargeError; a failed read of the body is a *TransportError; a
// body read to its end that is not one JSON value is an *UnusableAnswerError.
func (c *Client) decodeBody(method, route string, body io.Reader, result any, failed func(error) error) error {
	// One byte past the cap detects an over-cap body; at the int64 maximum
	// maxBody+1 would wrap negative, which io.LimitReader reads as zero bytes.
	limit := c.maxBody
	if limit < math.MaxInt64 {
		limit++
	}
	cr := &countingReader{r: io.LimitReader(body, limit)}
	dec := json.NewDecoder(cr)
	decErr := dec.Decode(result)
	extra := decErr == nil && hasNonSpace(io.MultiReader(dec.Buffered(), cr))
	_, _ = io.Copy(io.Discard, cr)

	if cr.n > c.maxBody {
		cmp.Or(c.logger, slog.Default()).Warn("jellyapi: response exceeded read cap",
			"method", method, "route", route, "cap_bytes", c.maxBody)
		return &ResponseTooLargeError{Method: method, Path: route, Limit: c.maxBody}
	}
	if cr.err != nil {
		return failed(cr.err)
	}
	unusable := func(r UnusableReason) error { return &UnusableAnswerError{Method: method, Path: route, Reason: r} }
	switch {
	case decErr == nil && extra:
		return unusable(ReasonTrailingData)
	case decErr == nil:
		return nil
	case errors.Is(decErr, io.EOF):
		return unusable(ReasonEmpty)
	}
	other, ok := errors.AsType[*json.UnmarshalTypeError](decErr)
	if (cr.first == '{' || cr.first == '[') && (!ok || other.Field != "") {
		return unusable(ReasonDamaged)
	}
	return unusable(ReasonNotJSON)
}

// isJSONSpace is RFC 8259 section 2's whitespace.
func isJSONSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// hasNonSpace reports whether r holds a byte that is not JSON whitespace.
func hasNonSpace(r io.Reader) bool {
	var b [1]byte
	for {
		n, err := r.Read(b[:])
		if n > 0 && !isJSONSpace(b[0]) {
			return true
		}
		if err != nil {
			return false
		}
	}
}

// countingReader counts the bytes read, keeps the first one that is no JSON whitespace
// and the first read error other than io.EOF, which tells a transfer cut short from a body that ended. It
// reads nothing after it, so a body that blocks after a failed read never
// spends the rest of the call's budget.
type countingReader struct {
	r     io.Reader
	err   error
	n     int64
	first byte
}

func (cr *countingReader) Read(p []byte) (int, error) {
	if cr.err != nil {
		return 0, cr.err
	}
	n, err := cr.r.Read(p)
	cr.n += int64(n)
	if cr.first == 0 {
		if i := slices.IndexFunc(p[:n], func(b byte) bool { return !isJSONSpace(b) }); i >= 0 {
			cr.first = p[i]
		}
	}
	if err != nil && err != io.EOF { //nolint:errorlint // io.Reader returns io.EOF itself; anything else is a failed read
		cr.err = err
	}
	return n, err
}
