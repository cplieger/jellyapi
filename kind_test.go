package jellyapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
)

func TestKindOf(t *testing.T) {
	get := func(code int) error { return &StatusError{Method: http.MethodGet, Path: "/Items", Code: code} }
	post := func(code int) error { return &StatusError{Method: http.MethodPost, Path: "/Items", Code: code} }
	transport := func(method string, err error) error { return newTransportError(method, "/Items", err, true) }
	unusable := func(r UnusableReason) error { return &UnusableAnswerError{Reason: r} }
	reset := errors.New("connection reset by peer")
	for name, tc := range map[string]struct {
		err  error
		want ErrorKind
	}{
		"nil":                             {nil, KindUnknown},
		"an error of another package":     {errors.New("other"), KindUnknown},
		"a refused argument":              {&ConfigError{Input: "item id", Rule: "x"}, KindUnknown},
		"401":                             {get(401), KindUnauthorized},
		"403":                             {get(403), KindForbidden},
		"404":                             {get(404), KindRefused},
		"400":                             {get(400), KindRefused},
		"429":                             {get(429), KindRateLimited},
		"503":                             {get(503), KindTransient},
		"504 to a read":                   {get(504), KindTransient},
		"302":                             {get(302), KindRedirect},
		"300 to a write":                  {post(300), KindRedirect},
		"304":                             {get(304), KindRefused},
		"503 to a write":                  {post(503), KindTransient},
		"504 to a write":                  {post(504), KindOutcomeUnknown},
		"502 to a write":                  {post(502), KindOutcomeUnknown},
		"a 200 page to a write":           {post(200), KindOutcomeUnknown},
		"401 to a write":                  {post(401), KindUnauthorized},
		"a read that broke off":           {transport("GET", reset), KindNoAnswer},
		"a read past its deadline":        {transport("GET", context.DeadlineExceeded), KindNoAnswer},
		"a canceled read":                 {transport("GET", context.Canceled), KindCanceled},
		"a write that broke off":          {transport("POST", reset), KindOutcomeUnknown},
		"a canceled write":                {transport("POST", context.Canceled), KindOutcomeUnknown},
		"a web page":                      {unusable(ReasonNotJSON), KindNotAPI},
		"a server info without its id":    {unusable(ReasonIncompleteIdentity), KindNotAPI},
		"JSON that breaks off":            {unusable(ReasonDamaged), KindBadAnswer},
		"524 to a write":                  {post(524), KindOutcomeUnknown},
		"an item without its name":        {unusable(ReasonIncompleteItem), KindBadAnswer},
		"a listing that lacks matches":    {&ShortAnswerError{}, KindBadAnswer},
		"an answer over its cap":          {fmt.Errorf("list: %w", &ResponseTooLargeError{}), KindBadAnswer},
		"a context that ended by itself":  {context.Canceled, KindCanceled},
		"a deadline before the first try": {context.DeadlineExceeded, KindNoAnswer},
	} {
		t.Run(name, func(t *testing.T) {
			if got := KindOf(tc.err); got != tc.want {
				t.Errorf("KindOf = %v, want %v", got, tc.want)
			}
		})
	}
}

// A caller can end its context with another call's error, which net/http hands over as
// this call's own.
func TestKindOfACallEndedWithAnotherError(t *testing.T) {
	for name, tc := range map[string]struct {
		call func(context.Context, *Client) error
		want ErrorKind
	}{
		"a read": {func(ctx context.Context, c *Client) error { _, err := c.Identity(ctx); return err }, KindCanceled},
		"a write": {func(ctx context.Context, c *Client) error {
			return c.RefreshItem(ctx, "00000000000000000000000000000001")
		}, KindOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, end := context.WithCancelCause(t.Context())
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				end(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED})
				<-r.Context().Done()
			}))
			defer srv.Close()
			if err := tc.call(ctx, newTestClient(t, srv.URL)); KindOf(err) != tc.want || !errors.Is(err, context.Canceled) {
				t.Errorf("KindOf(%v) = %v, want %v and context.Canceled", err, KindOf(err), tc.want)
			}
		})
	}
}

// A write that never left is not sent, over the library's own transport and an app's.
func TestKindOfAWriteThatNeverLeft(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	defer untrusted.Close()
	for name, address := range map[string]string{"nobody accepts": gone.URL, "a certificate nobody trusts": untrusted.URL} {
		for own, opts := range map[string][]Option{"": nil, ", the app's client": {WithHTTPClient(&http.Client{})}} {
			t.Run(name+own, func(t *testing.T) {
				err := newTestClient(t, address, opts...).RefreshItem(t.Context(), "00000000000000000000000000000001")
				if KindOf(err) != KindNotSent {
					t.Errorf("KindOf(%v) = %v, want %v", err, KindOf(err), KindNotSent)
				}
			})
		}
	}
}

func TestErrorKindString(t *testing.T) {
	seen := map[string]bool{}
	for k := KindUnknown; k <= KindNoAnswer; k++ {
		if w := k.String(); w == "" || seen[w] {
			t.Errorf("kind %d has the word %q, want one of its own", int(k), w)
		} else {
			seen[w] = true
		}
	}
	if got := KindUnknown.String(); got != "unknown" {
		t.Errorf("KindUnknown reads %q, want \"unknown\"", got)
	}
	for _, k := range []ErrorKind{-1, KindNoAnswer + 1} {
		if got, want := k.String(), fmt.Sprintf("ErrorKind(%d)", int(k)); got != want {
			t.Errorf("a kind that does not exist reads %q, want %q", got, want)
		}
	}
}

func TestErrConfigIsNewsAlone(t *testing.T) {
	for name, build := range map[string]func() error{
		"the address": func() error { _, err := New("jellyfin", testKey); return err },
		"the CA": func() error {
			_, err := New("https://jellyfin.example", testKey, WithCACertPEM([]byte("x")))
			return err
		},
	} {
		if err := build(); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v does not match ErrConfig", name, err)
		}
	}
	err := newTestClient(t, "https://jellyfin.example").RefreshItem(t.Context(), "no id")
	if _, ok := errors.AsType[*ConfigError](err); !ok || errors.Is(err, ErrConfig) {
		t.Errorf("a refused argument = %v, want a *ConfigError that is not New's", err)
	}
}
