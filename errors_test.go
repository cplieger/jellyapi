package jellyapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/masked/maskedtest"
	"github.com/cplieger/go/httpclient/v2"
)

// The caller-supplied values no error may render.
const (
	secretKeyText = "jfkey-4242"
	secretBase    = "/jfbase-4242"
	secretPath    = "/media/jfpath-4242"
)

var secretKey = masked.NewSecret(secretKeyText)

// errorChain is err and every error reached through Unwrap, breadth first.
func errorChain(err error) []error {
	var out []error
	queue := []error{err}
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		if e == nil {
			continue
		}
		out = append(out, e)
		switch u := e.(type) { //nolint:errorlint // walking the chain by hand is the point
		case interface{ Unwrap() error }:
			queue = append(queue, u.Unwrap())
		case interface{ Unwrap() []error }:
			queue = append(queue, u.Unwrap()...)
		}
	}
	return out
}

// closedAddr is a loopback address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func statusServer(t *testing.T, code int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
	t.Cleanup(srv.Close)
	return srv.URL
}

func bodyServer(t *testing.T, body string, declared int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if declared > 0 {
			w.Header().Set("Content-Length", strconv.Itoa(declared))
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestNoErrorRendersTheKey(t *testing.T) {
	info := string(loadAnswer(t, "system-info").Body)
	closed := closedAddr(t)
	identity := func(base string, opts ...Option) func(*testing.T) ([]string, error) {
		return func(t *testing.T) ([]string, error) {
			c, err := New(base+secretBase, secretKey, append(opts, WithMaxAttempts(1), WithBaseDelay(time.Millisecond))...)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Identity(t.Context())
			return []string{strings.TrimPrefix(base, "http://")}, err
		}
	}
	cases := map[string]func(*testing.T) ([]string, error){
		"key in the base URL query": func(*testing.T) ([]string, error) {
			_, err := New("http://jellyfin.example"+secretBase+"?api_key="+secretKeyText, secretKey)
			return []string{"jellyfin.example"}, err
		},
		"key with a quote": func(*testing.T) ([]string, error) {
			_, err := New("http://jellyfin.example", masked.NewSecret(secretKeyText+`"`))
			return nil, err
		},
		"401":           identity(statusServer(t, 401)),
		"403":           identity(statusServer(t, 403)),
		"404":           identity(statusServer(t, 404)),
		"503":           identity(statusServer(t, 503)),
		"refused dial":  identity("http://" + closed),
		"dns failure":   identity("http://jfhost-4242.invalid", WithTimeout(10*time.Second)),
		"cut body":      identity(bodyServer(t, info[:10], len(info))),
		"over-cap body": identity(bodyServer(t, info, 0), WithMaxBodyBytes(10)),
		"unusable":      identity(bodyServer(t, "<html>"+secretPath+"</html>", 0)),
		"marked timeout": func(t *testing.T) ([]string, error) {
			leak := roundTripFunc(func(*http.Request) (*http.Response, error) {
				inner := fmt.Errorf("dial jfaddr-4242 key %s: %w", secretKeyText, context.DeadlineExceeded)
				return nil, httpclient.Permanent(httpclient.AttemptTimeout(inner))
			})
			_, err := newTestClient(t, "http://jellyfin"+secretBase, WithHTTPClient(&http.Client{Transport: leak})).Identity(t.Context())
			return []string{"jfaddr-4242"}, err
		},
		"search refused": func(t *testing.T) ([]string, error) {
			c, err := New("http://jellyfin.example", secretKey)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.ItemsByName(t.Context(), "jflib-4242", "jfname-4242")
			return []string{"jflib-4242", "jfname-4242"}, err
		},
		"search name refused": func(t *testing.T) ([]string, error) {
			c, err := New("http://jellyfin.example", secretKey)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.ItemsByName(t.Context(), movieLib, "", "Audio-4242")
			return []string{movieLib, "Audio-4242"}, err
		},
		"search kind refused": func(t *testing.T) ([]string, error) {
			c, err := New("http://jellyfin.example", secretKey)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.ItemsByName(t.Context(), movieLib, "jfname-4242", "Audio-4242")
			return []string{movieLib, "jfname-4242", "Audio-4242"}, err
		},
		"search 400": func(t *testing.T) ([]string, error) {
			c := newTestClient(t, replayAnswer(t, "items-by-name-unknown-library").srv.URL+secretBase, WithMaxAttempts(1))
			_, err := c.ItemsByName(t.Context(), unknownID, "jfname-4242")
			return []string{unknownID, "jfname-4242"}, err
		},
		"search short": func(t *testing.T) ([]string, error) {
			c := newTestClient(t, replayAnswer(t, "items-by-name-short").srv.URL+secretBase)
			_, err := c.ItemsByName(t.Context(), movieLib, "jfname-4242", KindMovie)
			return []string{movieLib, "jfname-4242"}, err
		},
		"listing refused": func(t *testing.T) ([]string, error) {
			c, err := New("http://jellyfin.example", secretKey)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.ItemsUnder(t.Context(), "jfparent-4242", "Audio-4242")
			return []string{"jfparent-4242", "Audio-4242"}, err
		},
		"listing 400": func(t *testing.T) ([]string, error) {
			c := newTestClient(t, replayAnswer(t, "items-under-unknown-parent").srv.URL+secretBase, WithMaxAttempts(1))
			_, err := c.ItemsUnder(t.Context(), unknownID, KindEpisode)
			return []string{unknownID}, err
		},
		"listing short": func(t *testing.T) ([]string, error) {
			c := newTestClient(t, replayAnswer(t, "items-under-short").srv.URL+secretBase)
			_, err := c.ItemsUnder(t.Context(), flatShowID, KindEpisode)
			return []string{flatShowID}, err
		},
		"by-id refused": func(t *testing.T) ([]string, error) {
			c, err := New("http://jellyfin.example", secretKey)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.ItemsByID(t.Context(), movieID, "jfid-4242")
			return []string{movieID, "jfid-4242"}, err
		},
		"by-id unusable": func(t *testing.T) ([]string, error) {
			c := newTestClient(t, bodyServer(t, `{"Items":[]}`, 0)+secretBase)
			_, err := c.ItemsByID(t.Context(), movieID)
			return []string{movieID}, err
		},
		"refresh 404": func(t *testing.T) ([]string, error) {
			c := newTestClient(t, replayAnswer(t, "refresh-item-unknown").srv.URL+secretBase)
			return []string{unknownID}, c.RefreshItem(t.Context(), unknownID)
		},
		"refresh refused": func(t *testing.T) ([]string, error) {
			c, err := New("http://jellyfin.example", secretKey)
			if err != nil {
				t.Fatal(err)
			}
			return []string{"jfid-4242"}, c.RefreshItem(t.Context(), "jfid-4242")
		},
		"update refused": func(t *testing.T) ([]string, error) {
			c, err := New("http://jellyfin.example", secretKey)
			if err != nil {
				t.Fatal(err)
			}
			return []string{"Renamed-4242"}, c.ReportMediaUpdated(t.Context(), []MediaUpdate{{Path: secretPath, Type: "Renamed-4242"}})
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			extra, err := run(t)
			if err == nil {
				t.Fatal("no error")
			}
			forbidden := append([]string{secretKeyText, testKeyText, secretBase, secretPath}, extra...)
			for _, e := range errorChain(err) {
				for _, text := range []string{fmt.Sprint(e), fmt.Sprintf("%+v", e), fmt.Sprintf("%#v", e)} {
					for _, f := range forbidden {
						if strings.Contains(text, f) {
							t.Errorf("%T renders %q: %s", e, f, text)
						}
					}
				}
			}
		})
	}
}

func TestNoPrintingRendersTheKey(t *testing.T) {
	c, err := New("http://jellyfin.example", secretKey)
	if err != nil {
		t.Fatal(err)
	}
	type holder struct{ Client *Client }
	type hidden struct{ client *Client }
	values := map[string]any{
		"client": c, "client value": *c, "holder": holder{c},
		"unexported fields": hidden{c}, "unexported fields pointer": &hidden{c},
	}
	for name, v := range values {
		t.Run(name, func(t *testing.T) {
			var logs strings.Builder
			slog.New(slog.NewTextHandler(&logs, nil)).Info("m", "v", v)
			slog.New(slog.NewJSONHandler(&logs, nil)).Info("m", "v", v)
			for _, text := range []string{
				fmt.Sprint(v), fmt.Sprintf("%+v", v), fmt.Sprintf("%#v", v), fmt.Sprintf("%s", v),
				fmt.Sprintf("%q", v), fmt.Sprintf("%x", v), fmt.Sprintf("%p", v), fmt.Sprintf("%d", v), logs.String(),
			} {
				if maskedtest.Leak(text, secretKeyText) {
					t.Errorf("renders the key: %s", text)
				}
			}
		})
	}
}

func TestEveryErrorAnswersIsTransient(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	refused := func(ctx context.Context) error {
		_, err := newTestClient(t, "http://"+closedAddr(t), WithMaxAttempts(1)).Identity(ctx)
		return err
	}
	cases := []struct {
		err       error
		name      string
		transient bool
	}{
		{name: "503", err: &StatusError{Code: 503}, transient: true},
		{name: "400", err: &StatusError{Code: 400}},
		{name: "refused dial", err: refused(t.Context()), transient: true},
		{name: "canceled context", err: refused(canceled)},
		{name: "too large", err: &ResponseTooLargeError{}},
		{name: "unusable", err: &UnusableAnswerError{}},
		{name: "config", err: &ConfigError{}},
		{name: "short answer", err: &ShortAnswerError{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, ok := errors.AsType[httpclient.Transient](tc.err)
			if !ok {
				t.Fatalf("%T has no IsTransient", tc.err)
			}
			if got := tr.IsTransient(); got != tc.transient {
				t.Errorf("IsTransient() = %v, want %v (%v)", got, tc.transient, tc.err)
			}
			if got := httpclient.IsTransient(tc.err); got != tc.transient {
				t.Errorf("httpclient.IsTransient = %v, want %v", got, tc.transient)
			}
		})
	}
}

func TestTransportErrorKeepsTheCause(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := newTestClient(t, "http://"+closedAddr(t), WithMaxAttempts(1)).Identity(t.Context())
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Cause != httpclient.CauseRefused {
		t.Errorf("err = %v, want a *TransportError with cause refused", err)
	}
	_, err = newTestClient(t, statusServer(t, 200)).Identity(canceled)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want one matching context.Canceled", err)
	}
	for want, err := range map[string]error{
		"refused":       newTransportError("GET", "/Items", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, true),
		"timeout":       &TransportError{Cause: httpclient.CauseTimeout},
		"not_permitted": newTransportError("GET", "/Items", &net.OpError{Op: "dial", Err: syscall.EPERM}, true),
		"":              &TransportError{},
	} {
		if got := httpclient.CauseWord(fmt.Errorf("at the start: %w", err)); got != want {
			t.Errorf("httpclient.CauseWord(%v) = %q, want %q", err, got, want)
		}
	}
	for name, err := range map[string]error{"a call that was stopped": context.Canceled, "a transport's own text": errors.New("made_up_marker")} {
		if got := httpclient.CauseWord(newTransportError("GET", "/Items", err, true)); got != "" {
			t.Errorf("httpclient.CauseWord of %s = %q, want none", name, got)
		}
	}
}

func TestTransportErrorIsOnePlainSentence(t *testing.T) {
	fails := func(err error) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, err })}
	}
	lookup := &net.OpError{Op: "dial", Err: &net.DNSError{Name: "jelly.example", IsNotFound: true}}
	for want, failure := range map[string]error{
		"No answer came in time.":                              context.DeadlineExceeded,
		"The connection ended before the answer was complete.": io.ErrUnexpectedEOF,
		"The call was stopped before it ended.":                context.Canceled,
		"The server's name leads to no address.":               lookup,
	} {
		_, err := newTestClient(t, "http://jelly.example", WithHTTPClient(fails(failure))).Identity(t.Context())
		if err == nil || err.Error() != "jellyapi: GET /System/Info: "+want || httpclient.Describe(err) != want {
			t.Errorf("err = %v, httpclient.Describe %q, want %q", err, httpclient.Describe(err), want)
		}
	}
	made := &TransportError{Method: "GET", Path: "/Items", Cause: httpclient.CauseRefused}
	if want := "jellyapi: GET /Items: Nothing answers at the server's address and port."; made.Error() != want {
		t.Errorf("an error of an app's own making reads %q, want %q", made, want)
	}
}

func TestStatusErrorIsTransientMatchesHTTPClient(t *testing.T) {
	for code := 100; code <= 999; code++ {
		want := httpclient.NewStatusError(code, 0).IsTransient()
		if got := (&StatusError{Code: code}).IsTransient(); got != want {
			t.Errorf("HTTP %d: IsTransient() = %v, want %v", code, got, want)
		}
	}
}

func TestTransportErrorTellsTheAttemptsDeadlineFromTheCallers(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	via := func(rt roundTripFunc) []Option { return []Option{WithHTTPClient(&http.Client{Transport: rt})} }
	fails := func(err error) roundTripFunc {
		return func(*http.Request) (*http.Response, error) { return nil, err }
	}
	late := func(err error) roundTripFunc {
		return func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, err
		}
	}
	callerDeadline := func(t *testing.T) context.Context {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	passed := func(t *testing.T) context.Context {
		return pastDeadline{t.Context(), time.Now().Add(-time.Millisecond)}
	}
	var cancelCall context.CancelFunc
	cancelable := func(t *testing.T) context.Context {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		cancelCall = cancel
		return ctx
	}
	cancelsThenCut := roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancelCall()
		return nil, io.ErrUnexpectedEOF
	})
	wrapped := fmt.Errorf("proxy hop: %w", os.ErrDeadlineExceeded)
	veto := &ConfigError{Input: "proxy", Rule: "declines a retry"}
	other := errors.New("no proxy available")
	inner := &http.Client{Timeout: 20 * time.Millisecond}
	timedOut := func(join func(timeout error) error) roundTripFunc {
		return func(req *http.Request) (*http.Response, error) {
			r, err := http.NewRequestWithContext(req.Context(), http.MethodGet, srv.URL, http.NoBody)
			if err != nil {
				return nil, err
			}
			resp, err := inner.Do(r)
			if err == nil {
				resp.Body.Close()
				return nil, errors.New("the inner call answered")
			}
			return nil, join(err)
		}
	}
	deadline, cut := context.DeadlineExceeded, io.ErrUnexpectedEOF
	type row struct {
		ctx                           func(*testing.T) context.Context
		ended                         error
		name                          string
		opts                          []Option
		cause                         httpclient.Cause
		attempt, transient, permanent bool
	}
	cases := []row{
		{nil, deadline, "the client's own timeout", []Option{WithHTTPClient(&http.Client{Timeout: 20 * time.Millisecond})}, httpclient.CauseTimeout, true, true, false},
		{nil, deadline, "an inner client's timeout beside another failure", via(timedOut(func(e error) error { return errors.Join(e, other) })), httpclient.CauseTimeout, false, true, false},
		{nil, deadline, "another failure beside an inner client's timeout", via(timedOut(func(e error) error { return errors.Join(other, e) })), httpclient.CauseTimeout, false, true, false},
		{callerDeadline, deadline, "the caller's deadline", []Option{WithMaxAttempts(1)}, httpclient.CauseTimeout, false, false, false},
		{nil, nil, "a timeout a transport wraps", via(fails(wrapped)), httpclient.CauseTimeout, false, true, false},
		{nil, deadline, "a transport's bare deadline", via(fails(context.DeadlineExceeded)), httpclient.CauseTimeout, false, false, false},
		{nil, nil, "a transport's own mark", via(fails(httpclient.AttemptTimeout(os.ErrDeadlineExceeded))), httpclient.CauseTimeout, true, true, false},
		{nil, nil, "a transport's permanent mark", via(fails(httpclient.Permanent(httpclient.AttemptTimeout(os.ErrDeadlineExceeded)))), httpclient.CauseTimeout, true, false, true},
		{nil, nil, "a transport's permanent timeout", via(fails(httpclient.Permanent(os.ErrDeadlineExceeded))), httpclient.CauseTimeout, false, false, true},
		{nil, nil, "a transport's marked refusal", via(fails(httpclient.AttemptTimeout(httpclient.NewStatusError(http.StatusUnauthorized, 0)))), httpclient.CauseTimeout, true, false, false},
		{nil, nil, "a transport's mark beside a veto", via(fails(errors.Join(httpclient.AttemptTimeout(os.ErrDeadlineExceeded), veto))), httpclient.CauseTimeout, true, false, false},
		{nil, nil, "a veto beside a transport's mark", via(fails(errors.Join(veto, httpclient.AttemptTimeout(os.ErrDeadlineExceeded)))), httpclient.CauseTimeout, true, false, false},
		{nil, deadline, "a transport's bare deadline beside a veto", via(fails(errors.Join(context.DeadlineExceeded, veto))), httpclient.CauseTimeout, false, false, false},
		{nil, deadline, "a transport's bare deadline beside another failure", via(fails(errors.Join(context.DeadlineExceeded, errors.New("no proxy available")))), httpclient.CauseTimeout, false, false, false},
		{nil, deadline, "a transport's veto over a bare deadline", via(fails(declining{context.DeadlineExceeded})), httpclient.CauseTimeout, false, false, false},
		{passed, deadline, "a deadline passed before its timer fired", via(fails(context.DeadlineExceeded)), httpclient.CauseTimeout, false, false, false},
		{nil, cut, "a cut transfer", via(fails(io.ErrUnexpectedEOF)), httpclient.CauseReset, false, true, false},
		{cancelable, cut, "a cut transfer after the caller canceled", via(cancelsThenCut), httpclient.CauseReset, false, false, false},
		{nil, context.Canceled, "a transport's cancellation", via(fails(context.Canceled)), httpclient.CauseUnknown, false, false, false},
	}
	// The transport has the call when the caller's deadline ends it.
	bubbled := []row{
		{callerDeadline, nil, "a timeout after the caller's deadline", via(late(wrapped)), httpclient.CauseTimeout, false, false, false},
		{callerDeadline, cut, "a cut transfer after the caller's deadline", via(late(io.ErrUnexpectedEOF)), httpclient.CauseReset, false, false, false},
	}
	check := func(t *testing.T, tc *row) {
		t.Helper()
		ctx := t.Context()
		if tc.ctx != nil {
			ctx = tc.ctx(t)
		}
		_, err := newTestClient(t, srv.URL, tc.opts...).Identity(ctx)
		te, ok := errors.AsType[*TransportError](err)
		if !ok {
			t.Fatalf("err = %v, want a *TransportError", err)
		}
		if te.Cause != tc.cause {
			t.Errorf("Cause = %v, want %v", te.Cause, tc.cause)
		}
		if te.IsTransient() != tc.transient || httpclient.IsTransient(err) != tc.transient {
			t.Errorf("IsTransient() %v, httpclient.IsTransient %v, want %v", te.IsTransient(), httpclient.IsTransient(err), tc.transient)
		}
		if got := httpclient.IsAttemptTimeout(err); got != tc.attempt {
			t.Errorf("IsAttemptTimeout = %v, want %v", got, tc.attempt)
		}
		if got := httpclient.IsPermanent(err); got != tc.permanent {
			t.Errorf("IsPermanent = %v, want %v", got, tc.permanent)
		}
		if got := httpclient.CauseOf(err); tc.attempt && got != httpclient.CauseTimeout {
			t.Errorf("CauseOf = %v, want timeout", got)
		}
		for _, s := range []error{context.Canceled, context.DeadlineExceeded, io.ErrUnexpectedEOF} {
			if got := errors.Is(err, s); got != (s == tc.ended) {
				t.Errorf("errors.Is(err, %v) = %v, want %v", s, got, s == tc.ended)
			}
		}
	}
	for i := range cases {
		t.Run(cases[i].name, func(t *testing.T) { check(t, &cases[i]) })
	}
	for i := range bubbled {
		t.Run(bubbled[i].name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { check(t, &bubbled[i]) })
		})
	}
}

func TestTransportErrorAnswersAsTheFailure(t *testing.T) {
	mark := httpclient.AttemptTimeout(context.DeadlineExceeded)
	veto := &ConfigError{Input: "proxy", Rule: "declines a retry"}
	cases := []struct {
		err  error
		name string
	}{
		{context.DeadlineExceeded, "a bare deadline"},
		{matchesDeadline{}, "a deadline matched by Is"},
		{errors.Join(matchesDeadline{}, io.ErrUnexpectedEOF), "a deadline matched by Is beside a cut transfer"},
		{errors.Join(io.ErrUnexpectedEOF, matchesDeadline{}), "a cut transfer beside a deadline matched by Is"},
		{httpclient.MarkTransient(context.DeadlineExceeded), "a deadline marked transient"},
		{errors.Join(mark, io.ErrUnexpectedEOF), "a marked deadline beside a cut transfer"},
		{errors.Join(mark, context.Canceled), "a marked deadline beside a cancellation"},
		{httpclient.AttemptTimeout(context.Canceled), "a marked cancellation"},
		{errors.Join(mark, veto), "a mark beside a veto"},
		{errors.Join(veto, mark), "a veto beside a mark"},
		{errors.Join(mark, httpclient.NewStatusError(http.StatusTooManyRequests, time.Second)), "a mark beside a 429"},
		{httpclient.AttemptTimeout(httpclient.NewStatusError(http.StatusUnauthorized, 0)), "a marked refusal"},
		{httpclient.Permanent(mark), "a permanent mark"},
		{declining{mark}, "a veto over a mark"},
		{fmt.Errorf("hop: %w", os.ErrDeadlineExceeded), "a wrapped timeout"},
		{wrapDeep(io.ErrUnexpectedEOF, 40), "a cut transfer under more wrappers than httpclient's view keeps"},
		{wrapDeep(io.ErrUnexpectedEOF, 4096), "a cut transfer under more wrappers than a walk reads"},
	}
	for _, tc := range cases {
		for _, live := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, live %v", tc.name, live), func(t *testing.T) {
				te := newTransportError(http.MethodGet, "/System/Info", tc.err, live)
				want := live && httpclient.IsTransient(tc.err)
				if te.IsTransient() != want || httpclient.IsTransient(te) != want {
					t.Errorf("IsTransient() %v, httpclient.IsTransient %v, want %v", te.IsTransient(), httpclient.IsTransient(te), want)
				}
				if got, want := httpclient.IsAttemptTimeout(te), live && httpclient.IsAttemptTimeout(tc.err); got != want {
					t.Errorf("IsAttemptTimeout = %v, want %v", got, want)
				}
				if got, want := httpclient.IsPermanent(te), httpclient.IsPermanent(tc.err); got != want {
					t.Errorf("IsPermanent = %v, want %v", got, want)
				}
				if te.Cause != httpclient.CauseOf(tc.err) {
					t.Errorf("Cause = %v, want %v", te.Cause, httpclient.CauseOf(tc.err))
				}
				view := httpclient.LogSafeError(tc.err)
				chain := errors.Unwrap(te)
				if marked := live && httpclient.IsAttemptTimeout(tc.err) || httpclient.IsPermanent(tc.err); (chain != nil) != marked || chain != nil && !errors.Is(chain, errTransportFailure) {
					t.Errorf("Unwrap() = %v, want the kept marks over errTransportFailure, nil for none", chain)
				}
				for _, s := range transportEnds {
					if got, want := errors.Is(te, s), errors.Is(view, s); got != want {
						t.Errorf("errors.Is(te, %v) = %v, want %v", s, got, want)
					}
					if errors.Is(chain, s) {
						t.Errorf("Unwrap() = %v carries %v", chain, s)
					}
				}
			})
		}
	}
}

func TestTransportErrorReadsTheFailureOnce(t *testing.T) {
	failure := &changingFailure{}
	te := newTransportError(http.MethodGet, "/System/Info", failure, true)
	if failure.reads != 1 {
		t.Errorf("the failure was unwrapped %d times, want 1", failure.reads)
	}
	if te.IsTransient() || httpclient.IsTransient(te) || errors.Is(te, io.ErrUnexpectedEOF) {
		t.Errorf("IsTransient() %v, httpclient.IsTransient %v, errors.Is(te, io.ErrUnexpectedEOF) %v, want false: its one read found a cycle",
			te.IsTransient(), httpclient.IsTransient(te), errors.Is(te, io.ErrUnexpectedEOF))
	}
}

// matchesDeadline matches context.DeadlineExceeded by its Is method without
// being that value.
type matchesDeadline struct{}

func (matchesDeadline) Error() string        { return "timed out" }
func (matchesDeadline) Is(target error) bool { return target == context.DeadlineExceeded }

// changingFailure leads back to itself the first time it is unwrapped and to
// a cut transfer after that, as an app's error with state can.
type changingFailure struct{ reads int }

func (*changingFailure) Error() string { return "changing failure" }

func (f *changingFailure) Unwrap() error {
	f.reads++
	if f.reads == 1 {
		return f
	}
	return io.ErrUnexpectedEOF
}

func wrapDeep(err error, n int) error {
	for range n {
		err = fmt.Errorf("hop: %w", err)
	}
	return err
}

// declining is a transport's own error that declines a retry of the failure
// it wraps.
type declining struct{ error }

func (declining) IsTransient() bool { return false }

func (d declining) Unwrap() error { return d.error }

// pastDeadline is a context whose deadline has passed while its timer has not
// fired yet.
type pastDeadline struct {
	context.Context
	at time.Time
}

func (p pastDeadline) Deadline() (time.Time, bool) { return p.at, true }

type bodyStep struct {
	err  error
	data string
}

// stallBody fails a read past its steps after a fake hour, so a test whose
// deadline never ends the read fails instead of deadlocking its bubble.
type stallBody struct {
	ctx   context.Context
	steps []bodyStep
	reads int
}

func (b *stallBody) Read(p []byte) (int, error) {
	b.reads++
	if b.reads <= len(b.steps) {
		s := b.steps[b.reads-1]
		return copy(p, s.data), s.err
	}
	select {
	case <-b.ctx.Done():
		// net/http names its own Client.Timeout on a body read only when the
		// read returns after the deadline (time.Now().After), as a real read
		// does; synctest would wake this one at the deadline's instant.
		time.Sleep(time.Nanosecond)
		return 0, b.ctx.Err()
	case <-time.After(time.Hour):
		return 0, errNoDeadline
	}
}

var errNoDeadline = errors.New("no deadline ended the read")

func (*stallBody) Close() error { return nil }

func TestTransportErrorOnTheBody(t *testing.T) {
	open := []bodyStep{{data: "{"}}
	cut := []bodyStep{{data: "{"}, {err: io.ErrUnexpectedEOF}}
	const stalled = 50*time.Millisecond + time.Nanosecond // the deadline, then stallBody's nanosecond
	cases := []struct {
		name                                  string
		steps                                 []bodyStep
		clientTimeout, budget, callerDeadline time.Duration
		took                                  time.Duration
		passed                                bool
		cause                                 httpclient.Cause
		attempt, transient, deadline          bool
	}{
		{name: "the client's timeout", steps: open, clientTimeout: 50 * time.Millisecond, took: stalled, cause: httpclient.CauseTimeout, attempt: true, transient: true, deadline: true},
		{name: "a read ending with io.EOF joined to a failure", steps: []bodyStep{{data: "{"}, {data: "}", err: errors.Join(io.EOF, errors.New("read failed"))}}, cause: httpclient.CauseUnknown},
		{name: "the caller's deadline", steps: open, callerDeadline: 50 * time.Millisecond, took: stalled, cause: httpclient.CauseTimeout, deadline: true},
		{name: "the WithTimeout budget", steps: open, budget: 50 * time.Millisecond, took: stalled, cause: httpclient.CauseTimeout, attempt: true, transient: true, deadline: true},
		{name: "a read that fails once", steps: []bodyStep{{data: "{"}, {err: os.ErrDeadlineExceeded}}, cause: httpclient.CauseTimeout, transient: true},
		{name: "a cut body", steps: cut, cause: httpclient.CauseReset, transient: true},
		{name: "a cut body past a deadline whose timer has not fired", steps: cut, passed: true, cause: httpclient.CauseReset},
		{name: "a read failing with a mark beside a veto", steps: []bodyStep{{data: "{"}, {err: errors.Join(httpclient.AttemptTimeout(os.ErrDeadlineExceeded), &ConfigError{Input: "body", Rule: "declines a retry"})}}, cause: httpclient.CauseTimeout, attempt: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var body *stallBody
				rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					body = &stallBody{ctx: req.Context(), steps: tc.steps}
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body, Request: req}, nil
				})
				c := newTestClient(t, "http://jellyfin", WithHTTPClient(&http.Client{Timeout: tc.clientTimeout, Transport: rt}), WithTimeout(tc.budget))
				ctx := t.Context()
				if tc.callerDeadline > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.callerDeadline)
					defer cancel()
				}
				if tc.passed {
					ctx = pastDeadline{ctx, time.Now().Add(-time.Millisecond)}
				}
				start := time.Now()
				_, err := c.Identity(ctx)
				te, ok := errors.AsType[*TransportError](err)
				if !ok {
					t.Fatalf("err = %v, want a *TransportError", err)
				}
				if te.Cause != tc.cause {
					t.Errorf("Cause = %v, want %v", te.Cause, tc.cause)
				}
				if body == nil {
					t.Fatal("the transport was never called")
				}
				if body.reads != 2 {
					t.Errorf("the body was read %d times, want 2: the first answers, the second fails", body.reads)
				}
				if took := time.Since(start); took != tc.took {
					t.Errorf("the call took %v, want %v", took, tc.took)
				}
				if te.IsTransient() != tc.transient || httpclient.IsTransient(err) != tc.transient {
					t.Errorf("IsTransient() %v, httpclient.IsTransient %v, want %v", te.IsTransient(), httpclient.IsTransient(err), tc.transient)
				}
				if got := httpclient.IsAttemptTimeout(err); got != tc.attempt {
					t.Errorf("IsAttemptTimeout = %v, want %v", got, tc.attempt)
				}
				if httpclient.IsPermanent(err) {
					t.Error("IsPermanent = true, want false: no read marked its failure permanent")
				}
				if got := errors.Is(err, context.DeadlineExceeded); got != tc.deadline {
					t.Errorf("errors.Is(err, context.DeadlineExceeded) = %v, want %v", got, tc.deadline)
				}
			})
		})
	}
}

func TestStatusErrorIsMatchesHTTPClient(t *testing.T) {
	sentinels := []error{
		httpclient.ErrUnauthorized, httpclient.ErrForbidden, httpclient.ErrRateLimited, httpclient.ErrServerError,
		fs.ErrNotExist, context.DeadlineExceeded,
	}
	for code := 100; code <= 999; code++ {
		se := &StatusError{Method: http.MethodGet, Path: "/System/Info", Code: code}
		for _, target := range sentinels {
			want := errors.Is(httpclient.NewStatusError(code, 0), target)
			if got := errors.Is(se, target); got != want {
				t.Errorf("HTTP %d: errors.Is(%v) = %v, want %v", code, target, got, want)
			}
			if got := errors.Is(fmt.Errorf("wrapped: %w", se), target); got != want {
				t.Errorf("HTTP %d wrapped: errors.Is(%v) = %v, want %v", code, target, got, want)
			}
		}
	}
	if errors.Is(&StatusError{Code: http.StatusUnauthorized}, errors.New("unauthorized")) {
		t.Error("errors.Is matched a sentinel that is not httpclient's")
	}
}

func TestStatusErrorOwnClasses(t *testing.T) {
	for code := 100; code <= 999; code++ {
		se := &StatusError{Method: http.MethodGet, Path: "/System/Info", Code: code}
		wantNotFound := code == http.StatusNotFound
		wantRejected := code >= 400 && code < 500 && code != http.StatusUnauthorized && code != http.StatusForbidden && code != http.StatusNotFound
		var wantUnwrap error
		switch {
		case wantNotFound:
			wantUnwrap = ErrNotFound
		case wantRejected:
			wantUnwrap = ErrRejected
		}
		if got := se.Unwrap(); got != wantUnwrap {
			t.Errorf("HTTP %d: Unwrap() = %v, want %v", code, got, wantUnwrap)
		}
		for _, err := range []error{se, fmt.Errorf("wrapped: %w", se)} {
			if got := errors.Is(err, ErrNotFound); got != wantNotFound {
				t.Errorf("HTTP %d (%v): errors.Is(ErrNotFound) = %v, want %v", code, err, got, wantNotFound)
			}
			if got := errors.Is(err, ErrRejected); got != wantRejected {
				t.Errorf("HTTP %d (%v): errors.Is(ErrRejected) = %v, want %v", code, err, got, wantRejected)
			}
		}
	}
}

// TestStatusErrorRendersNoServerText serves a reason phrase no Go server
// writes, so only a raw listener can.
func TestStatusErrorRendersNoServerText(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = conn.Write([]byte("HTTP/1.1 503 \x1b[2Jforged-4242\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
	}()
	_, err = newTestClient(t, "http://"+l.Addr().String(), WithMaxAttempts(1)).Identity(t.Context())
	if !errors.Is(err, httpclient.ErrServerError) {
		t.Fatalf("err = %v, want httpclient.ErrServerError", err)
	}
	if want := "jellyapi: GET /System/Info: 503 Service Unavailable"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err, want)
	}
}

// TestUnusableReasonWords pins each reason's word for a log and its sentence in
// the error's text.
func TestUnusableReasonWords(t *testing.T) {
	for r, want := range map[UnusableReason][2]string{
		ReasonEmpty:              {"empty", ": the body carries no JSON value"},
		ReasonTrailingData:       {"trailing_data", ": the body carries data after its JSON value"},
		ReasonNotJSON:            {"not_json", ": the body is not the JSON this route answers"},
		ReasonDamaged:            {"damaged", ": the JSON breaks off or holds a field of another type"},
		ReasonIncompleteIdentity: {"incomplete_identity", ": the answer lacks the server's id, name or version"},
		ReasonNotList:            {"not_list", ": the answer's list is null or missing"},
		ReasonIncompleteLibrary:  {"incomplete_library", ": a library lacks its name, id or folder list, or holds an empty folder path"},
		ReasonNoCount:            {"no_count", ": the item listing carries no record count"},
		ReasonCountMismatch:      {"count_mismatch", ": the item listing's count disagrees with its items"},
		ReasonIncompleteItem:     {"incomplete_item", ": an item lacks a field it is read by"},
		ReasonUnaskedItem:        {"unasked_item", ": the answer holds an item that was not asked for"},
		0:                        {"UnusableReason(0)", ""},
		ReasonDamaged + 1:        {"UnusableReason(12)", ""},
	} {
		if got := r.String(); got != want[0] {
			t.Errorf("UnusableReason(%d).String() = %q, want %q", int(r), got, want[0])
		}
		err := &UnusableAnswerError{Method: http.MethodGet, Path: "/Items", Reason: r}
		if got := err.Error(); got != "jellyapi: GET /Items: unusable answer"+want[1] {
			t.Errorf("Error() = %q, want it to end %q", got, want[1])
		}
	}
}

func TestShortAnswerErrorText(t *testing.T) {
	cases := []struct {
		err  *ShortAnswerError
		want string
	}{
		{&ShortAnswerError{Method: "GET", Path: "/Items", Read: 1, Total: 2}, "jellyapi: GET /Items: short answer: 1 of 2 items"},
		{&ShortAnswerError{Method: "GET", Path: "/Items", Read: 100, Total: 100, Capped: true}, "jellyapi: GET /Items: short answer: the search stopped at 100 candidates"},
	}
	for _, tc := range cases {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q", got, tc.want)
		}
	}
}

func TestBodyOverTheCapOnAFailedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var body *stallBody
		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body = &stallBody{ctx: req.Context(), steps: []bodyStep{{data: `{"Id":"x"}`, err: io.ErrUnexpectedEOF}}}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body, Request: req}, nil
		})
		c := newTestClient(t, "http://jellyfin", WithHTTPClient(&http.Client{Transport: rt}), WithMaxBodyBytes(4))
		_, err := c.Identity(t.Context())
		if tl, ok := errors.AsType[*ResponseTooLargeError](err); !ok || tl.Limit != 4 {
			t.Errorf("err = %v, want a *ResponseTooLargeError at the 4-byte cap", err)
		}
		if body == nil {
			t.Fatal("the transport was never called")
		}
		if body.reads != 1 {
			t.Errorf("the body was read %d times, want once", body.reads)
		}
	})
}

// A proxy that restarts takes the connection and closes it before the TLS handshake ends.
func TestAHangUpInTheHandshakeIsTransient(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Read(make([]byte, 4096)) // closing over unread bytes would send a reset
			_ = c.Close()
		}
	}()
	for name, opt := range map[string]Option{"the built-in client": WithMaxAttempts(1), "an own client": WithHTTPClient(&http.Client{})} {
		t.Run(name, func(t *testing.T) {
			c, err := New("https://"+l.Addr().String(), masked.NewSecret("test-key"), opt)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Identity(t.Context()); !httpclient.IsTransient(err) {
				t.Errorf("Identity = %v, want an error worth another try", err)
			}
			if err := c.RefreshItem(t.Context(), "00000000000000000000000000000401"); KindOf(err) != KindNotSent {
				t.Errorf("RefreshItem = %v (%v), want not_sent", err, KindOf(err))
			}
		})
	}
}

func TestARedirectNamesTheCallAndTheCode(t *testing.T) {
	err := &StatusError{Method: http.MethodGet, Path: "/System/Info", Code: http.StatusFound}
	if want := "jellyapi: GET /System/Info: 302 Found: the server sends you on"; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Error() = %q, want it to begin with %q", err, want)
	}
}

func TestStatusErrorSpeaksPlainly(t *testing.T) {
	err := fmt.Errorf("at the start: %w", &StatusError{Code: http.StatusUnauthorized})
	if got, want := httpclient.Describe(err), "The server does not accept the key or the sign-in."; got != want {
		t.Errorf("httpclient.Describe of a 401 = %q, want %q", got, want)
	}
}

// What the server asks for reaches the caller: 60 seconds is the cap of httpclient.
func TestStatusErrorRetryAfter(t *testing.T) {
	for asked, want := range map[string]time.Duration{"": 0, "soon": 0, "7": 7 * time.Second, "3600": time.Minute} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if asked != "" {
				w.Header().Set("Retry-After", asked)
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		_, err := newTestClient(t, srv.URL, WithMaxAttempts(1)).Identity(t.Context())
		srv.Close()
		if se, ok := errors.AsType[*StatusError](err); !ok || se.RetryAfter != want {
			t.Errorf("Retry-After %q = %v, want a *StatusError with %v", asked, err, want)
		}
		if hint, ok := errors.AsType[httpclient.RetryAfterHint](err); !ok || hint.RetryAfterHint() != want {
			t.Errorf("Retry-After %q: httpclient does not read %v from %v", asked, want, err)
		}
	}
}
