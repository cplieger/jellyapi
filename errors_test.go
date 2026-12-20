package jellyapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/go/masked/maskedtest"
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
	info := loadAnswer(t, "system-info").Body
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
	stallBody := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{"))
		w.(http.Flusher).Flush()
		<-release
	}))
	t.Cleanup(stallBody.Close)
	t.Cleanup(func() { close(release) })
	wrapping := func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("proxy hop: %w", os.ErrDeadlineExceeded)
	}
	marking := func(*http.Request) (*http.Response, error) {
		return nil, httpclient.AttemptTimeout(os.ErrDeadlineExceeded)
	}
	bare := func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }
	late := func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, fmt.Errorf("proxy hop: %w", os.ErrDeadlineExceeded)
	}
	cases := []struct {
		name                         string
		client                       *Client
		callerDeadline               time.Duration
		attempt, transient, deadline bool
	}{
		{"the client's own timeout", newTestClient(t, srv.URL, WithHTTPClient(&http.Client{Timeout: 20 * time.Millisecond})), 0, true, true, true},
		{"the caller's deadline", newTestClient(t, srv.URL, WithMaxAttempts(1)), 20 * time.Millisecond, false, false, true},
		{"a timeout a transport wraps", newTestClient(t, srv.URL, WithHTTPClient(&http.Client{Transport: roundTripFunc(wrapping)})), 0, false, true, false},
		{"a transport's bare deadline", newTestClient(t, srv.URL, WithHTTPClient(&http.Client{Transport: roundTripFunc(bare)})), 0, true, true, true},
		{"a transport's own mark", newTestClient(t, srv.URL, WithHTTPClient(&http.Client{Transport: roundTripFunc(marking)})), 0, true, true, false},
		{"a timeout after the caller's deadline", newTestClient(t, srv.URL, WithHTTPClient(&http.Client{Transport: roundTripFunc(late)})), 20 * time.Millisecond, false, false, false},
		{"the caller's deadline on the body", newTestClient(t, stallBody.URL, WithMaxAttempts(1)), 20 * time.Millisecond, false, false, true},
		{"the client's timeout on the body", newTestClient(t, stallBody.URL, WithHTTPClient(&http.Client{Timeout: 20 * time.Millisecond})), 0, true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.callerDeadline > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.callerDeadline)
				defer cancel()
			}
			_, err := tc.client.Identity(ctx)
			te, ok := errors.AsType[*TransportError](err)
			if !ok || te.Cause != httpclient.CauseTimeout {
				t.Fatalf("err = %v, want a *TransportError with cause timeout", err)
			}
			if te.IsTransient() != tc.transient || httpclient.IsTransient(err) != tc.transient {
				t.Errorf("IsTransient() %v, httpclient.IsTransient %v, want %v", te.IsTransient(), httpclient.IsTransient(err), tc.transient)
			}
			if got := httpclient.IsAttemptTimeout(err); got != tc.attempt {
				t.Errorf("IsAttemptTimeout = %v, want %v", got, tc.attempt)
			}
			if tc.attempt && httpclient.CauseOf(err) != httpclient.CauseTimeout {
				t.Errorf("CauseOf = %v, want timeout", httpclient.CauseOf(err))
			}
			if strings.Contains(err.Error(), "attempt") {
				t.Errorf("Error() = %q, names the mark", err)
			}
			if got := errors.Is(err, context.DeadlineExceeded); got != tc.deadline {
				t.Errorf("errors.Is(err, context.DeadlineExceeded) = %v, want %v", got, tc.deadline)
			}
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
	if want := "jellyfin GET /System/Info: 503 Service Unavailable"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err, want)
	}
}

// TestReasonText pins each Reason's text, which every UnusableAnswerError
// message carries, so a swapped or missing arm fails.
func TestReasonText(t *testing.T) {
	want := map[Reason]string{
		ReasonEmpty:              "the body carries no JSON value",
		ReasonTrailingData:       "the body carries data after its JSON value",
		ReasonNotJSON:            "the body is not the JSON this route answers",
		ReasonIncompleteIdentity: "the answer lacks the server's id, name or version",
		ReasonNotList:            "the answer's list is null or missing",
		ReasonIncompleteLibrary:  "a library lacks its name, id or folder list, or holds an empty folder path",
		ReasonNoCount:            "the item listing carries no record count",
		ReasonCountMismatch:      "the item listing's count disagrees with its items",
		ReasonIncompleteItem:     "an item lacks a field it is read by",
		ReasonUnaskedItem:        "the answer holds an item that was not asked for",
		0:                        "the answer is unusable",
		ReasonUnaskedItem + 1:    "the answer is unusable",
	}
	for r := Reason(0); r <= ReasonUnaskedItem+1; r++ {
		if got := r.String(); got != want[r] {
			t.Errorf("Reason(%d).String() = %q, want %q", int(r), got, want[r])
		}
	}
}

func TestShortAnswerErrorText(t *testing.T) {
	cases := []struct {
		err  *ShortAnswerError
		want string
	}{
		{&ShortAnswerError{Method: "GET", Path: "/Items", Read: 1, Total: 2}, "jellyfin GET /Items: short answer: 1 of 2 items"},
		{&ShortAnswerError{Method: "GET", Path: "/Items", Read: 100, Total: 100, Capped: true}, "jellyfin GET /Items: short answer: the search stopped at 100 candidates"},
	}
	for _, tc := range cases {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q", got, tc.want)
		}
	}
}
