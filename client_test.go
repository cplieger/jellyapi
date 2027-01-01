package jellyapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/apptest/fixtures"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/httpclient/v2/certtest"
)

const testKeyText = "test-key"

var testKey = masked.NewSecret(testKeyText)

func newTestClient(t *testing.T, url string, opts ...Option) *Client {
	t.Helper()
	c, err := New(url, testKey, append([]Option{WithBaseDelay(time.Millisecond)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewRefusesBadInput(t *testing.T) {
	cases := []struct {
		name  string
		url   string
		token string
		opts  []Option
	}{
		{"no scheme", "jellyfin.example:8096", testKeyText, nil},
		{"ftp scheme", "ftp://jellyfin.example", testKeyText, nil},
		{"no host", "http://", testKeyText, nil},
		{"port without host", "http://:8096", testKeyText, nil},
		{"user info", "http://user:pass@jellyfin.example", testKeyText, nil},
		{"query", "http://jellyfin.example/?api_key=x", testKeyText, nil},
		{"fragment", "http://jellyfin.example/#x", testKeyText, nil},
		{"login before Jellyfin's own page", "http://user:made-up@jellyfin.example/web/#/home", testKeyText, nil},
		{"fragment on another page", "http://jellyfin.example/web/other.html#x", testKeyText, nil},
		{"query behind a host called web", "http://web/?x=1", testKeyText, nil},
		{"empty key", "http://jellyfin.example", "", nil},
		{"key with quote", "http://jellyfin.example", `a"b`, nil},
		{"key with space", "http://jellyfin.example", "a b", nil},
		{"key with backslash", "http://jellyfin.example", `a\b`, nil},
		{"key with newline", "http://jellyfin.example", "a\nb", nil},
		{"CA with a caller's client", "https://jellyfin.example", testKeyText, []Option{WithHTTPClient(&http.Client{}), WithCACertPEM([]byte("not a pem"))}},
		{"proxy with a caller's client", "https://jellyfin.example", testKeyText, []Option{WithHTTPClient(&http.Client{}), WithProxy(http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy.example:3128"}))}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.url, masked.NewSecret(tc.token), tc.opts...)
			if _, ok := errors.AsType[*ConfigError](err); !ok {
				t.Fatalf("New(%q, %q) = %v, %v; want a *ConfigError", tc.url, tc.token, c, err)
			}
		})
	}
}

func TestARefusedAddressNamesItsReason(t *testing.T) {
	_, err := New("http://user:secret@jellyfin:8096", testKey)
	e, ok := errors.AsType[*httpclient.BaseURLError](err)
	if !ok || e.Reason != httpclient.BaseURLUserInfo || !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %v, want the reason %q and no part of the address", err, httpclient.BaseURLUserInfo)
	}
}

func TestNewAcceptsBasePath(t *testing.T) {
	cases := []struct{ base, want string }{
		{"", "/System/Info"},
		{"/", "/System/Info"},
		{"/jellyfin", "/jellyfin/System/Info"},
		{"/jellyfin/", "/jellyfin/System/Info"},
		{"/my%20lib", "/my%20lib/System/Info"},
		{"/website", "/website/System/Info"},
		{"/web", "/web/System/Info"},
		{"/web/", "/web/System/Info"},
		{"/web/index.html", "/System/Info"},
		{"/web/#/home", "/System/Info"},
		{"/web/index.html#!/details?id=1&api_key=made-up", "/System/Info"},
		{"/jellyfin/web/#/home", "/jellyfin/System/Info"},
		{"/web/web/#/home", "/web/System/Info"},
	}
	for _, tc := range cases {
		t.Run(tc.base, func(t *testing.T) {
			r := replayAnswer(t, "system-info")
			c := newTestClient(t, r.srv.URL+tc.base)
			if _, err := c.Identity(t.Context()); err != nil {
				t.Fatal(err)
			}
			if sent := r.requests(); len(sent) != 1 || sent[0].Path != tc.want {
				t.Errorf("sent %+v, want one GET %s", sent, tc.want)
			}
		})
	}
}

// TestBasePath replays a server whose base URL setting is /jellyfin: under the path it
// answers, and outside it every route redirects to the web page.
func TestBasePath(t *testing.T) {
	id, err := newTestClient(t, replayAnswer(t, "system-info-base-path").srv.URL+"/jellyfin").Identity(t.Context())
	if err != nil || id.Version != "12.4.0" {
		t.Errorf("Identity under the path = %+v, %v; want version 12.4.0", id, err)
	}
	_, err = newTestClient(t, replayAnswer(t, "system-info-outside-base-path").srv.URL).Identity(t.Context())
	se, ok := errors.AsType[*StatusError](err)
	if !ok || se.Code != http.StatusFound || errors.Is(err, ErrNotFound) || errors.Is(err, ErrRejected) {
		t.Errorf("Identity outside the path = %v, want a 302 *StatusError that is neither ErrNotFound nor ErrRejected", err)
	}
}

func TestNewRefusesCertificatelessCA(t *testing.T) {
	_, err := New("https://jellyfin.example", testKey, WithCACertPEM([]byte("not a pem")))
	if _, ok := errors.AsType[*ConfigError](err); !ok {
		t.Errorf("err = %v, want a *ConfigError", err)
	}
}

func TestStatusClasses(t *testing.T) {
	cases := []struct {
		answer string
		want   error
		code   int
	}{
		{"system-info-no-token", httpclient.ErrUnauthorized, 401},
		{"system-info-bad-token", httpclient.ErrUnauthorized, 401},
		{"virtual-folders-non-admin", httpclient.ErrForbidden, 403},
		{"route-missing", ErrNotFound, 404},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			_, err := newTestClient(t, r.srv.URL).Identity(t.Context())
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			se, ok := errors.AsType[*StatusError](err)
			if !ok {
				t.Fatalf("err = %T, want *StatusError", err)
			}
			if se.Code != tc.code || se.Path != "/System/Info" || se.Method != http.MethodGet {
				t.Errorf("StatusError = %+v", se)
			}
			if se.IsTransient() {
				t.Error("a 4xx refusal reports transient")
			}
		})
	}
}

// The first and the last printable byte are part of a key.
func TestNewAcceptsAnyPrintableKey(t *testing.T) {
	if _, err := New("http://jellyfin", masked.NewSecret("!key~")); err != nil {
		t.Errorf("New = %v, want no error", err)
	}
}

func TestMaxBodyBytesAtItsEnds(t *testing.T) {
	r := replayAnswer(t, "system-info")
	for name, n := range map[string]int64{"0 keeps the default": 0, "the largest number": math.MaxInt64} {
		if _, err := newTestClient(t, r.srv.URL, WithMaxBodyBytes(n)).Identity(t.Context()); err != nil {
			t.Errorf("%s: %v, want the answer", name, err)
		}
	}
}

func TestACallWithoutADeadlineEndsAfter30Seconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		silent := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		start := time.Now()
		_, err := newTestClient(t, "http://jellyfin", WithHTTPClient(&http.Client{Transport: silent})).Identity(t.Context())
		if took := time.Since(start); err == nil || took != 30*time.Second {
			t.Errorf("Identity = %v after %v, want an error after 30 s", err, took)
		}
	})
}

func TestReadsAreRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(loadAnswer(t, "system-info").Body)
	}))
	t.Cleanup(srv.Close)
	if _, err := newTestClient(t, srv.URL).Identity(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("calls = %d, want 2", got)
	}
}

func TestMaxAttemptsOneOrLessDisablesRetries(t *testing.T) {
	for _, n := range []int{1, 0, -5} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			t.Cleanup(srv.Close)
			_, err := newTestClient(t, srv.URL, WithMaxAttempts(n)).Identity(t.Context())
			if !errors.Is(err, httpclient.ErrServerError) || !httpclient.IsTransient(err) {
				t.Errorf("err = %v, want a transient httpclient.ErrServerError", err)
			}
			if got := calls.Load(); got != 1 {
				t.Errorf("calls = %d, want 1", got)
			}
		})
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	t.Cleanup(target.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/System/Info", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, err := newTestClient(t, srv.URL).Identity(t.Context())
	se, ok := errors.AsType[*StatusError](err)
	if !ok || se.Code != http.StatusFound {
		t.Errorf("err = %v, want a 302 *StatusError", err)
	}
	if followed.Load() {
		t.Error("the redirect was followed, carrying the key to another origin")
	}
}

func TestIdentityAcceptsSpaceBehindTheJSON(t *testing.T) {
	r := newReplay(t, answerOf(string(loadAnswer(t, "system-info").Body)+" \t\r\n"))
	if _, err := newTestClient(t, r.srv.URL).Identity(t.Context()); err != nil {
		t.Errorf("err = %v, want none", err)
	}
}

func TestBodyShapes(t *testing.T) {
	info := string(loadAnswer(t, "system-info").Body)
	cases := []struct {
		name   string
		body   string
		reason UnusableReason
		maxLen int64
		large  bool
	}{
		{name: "empty", body: "", reason: ReasonEmpty},
		{name: "whitespace", body: " \n\t", reason: ReasonEmpty},
		{name: "trailing value", body: info + `{"Id":"x"}`, reason: ReasonTrailingData},
		{name: "trailing page", body: info + "<html></html>", reason: ReasonTrailingData},
		{name: "html page", body: "<html>login</html>", reason: ReasonNotJSON},
		{name: "array", body: "[1,2]", reason: ReasonNotJSON},
		{name: "field of another type", body: `{"Id":7}`, reason: ReasonDamaged},
		{name: "ends mid value", body: info[:len(info)/2], reason: ReasonDamaged},
		{name: "over cap", body: info, maxLen: int64(len(info)) - 1, large: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newReplay(t, answerOf(tc.body))
			var opts []Option
			if tc.maxLen > 0 {
				opts = append(opts, WithMaxBodyBytes(tc.maxLen))
			}
			_, err := newTestClient(t, r.srv.URL, opts...).Identity(t.Context())
			if tc.large {
				tl, ok := errors.AsType[*ResponseTooLargeError](err)
				if !ok || tl.Limit != tc.maxLen {
					t.Errorf("err = %v, want *ResponseTooLargeError with limit %d", err, tc.maxLen)
				}
				return
			}
			ua, ok := errors.AsType[*UnusableAnswerError](err)
			if !ok || ua.Reason != tc.reason {
				t.Errorf("err = %v, want *UnusableAnswerError %v", err, tc.reason)
			}
		})
	}
}

func TestBodyAtCapDecodes(t *testing.T) {
	info := string(loadAnswer(t, "system-info").Body)
	r := newReplay(t, answerOf(info))
	if _, err := newTestClient(t, r.srv.URL, WithMaxBodyBytes(int64(len(info)))).Identity(t.Context()); err != nil {
		t.Errorf("a body exactly at the cap: %v", err)
	}
}

func TestKeyIsSentAsMediaBrowserToken(t *testing.T) {
	r := replayAnswer(t, "system-info")
	if _, err := newTestClient(t, r.srv.URL).Identity(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent := r.requests()
	if len(sent) != 1 {
		t.Fatalf("sent %d requests, want 1", len(sent))
	}
	if want := `MediaBrowser Token="test-key"`; sent[0].Auth != want {
		t.Errorf("Authorization = %q, want %q", sent[0].Auth, want)
	}
	if strings.Contains(sent[0].Path, testKeyText) {
		t.Errorf("request target %q carries the key", sent[0].Path)
	}
}

func TestIdentity(t *testing.T) {
	r := replayAnswer(t, "system-info")
	got, err := newTestClient(t, r.srv.URL).Identity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := Identity{ID: "00000000000000000000000000000003", Name: "jellyfin-test", Version: "12.4.0"}
	if *got != want {
		t.Errorf("Identity = %+v, want %+v", *got, want)
	}
	if sent := r.requests(); len(sent) != 1 || sent[0].Method != http.MethodGet || sent[0].Path != "/System/Info" {
		t.Errorf("sent %+v, want one GET /System/Info", sent)
	}
}

func TestIdentityRefusesIncompleteAnswer(t *testing.T) {
	cases := map[string]string{
		"empty object":  "{}",
		"null":          "null",
		"no id":         `{"ServerName":"x","Version":"12.4.0"}`,
		"empty id":      `{"Id":"","ServerName":"x","Version":"12.4.0"}`,
		"null id":       `{"Id":null,"ServerName":"x","Version":"12.4.0"}`,
		"no name":       `{"Id":"a","Version":"12.4.0"}`,
		"no version":    `{"Id":"a","ServerName":"x"}`,
		"empty version": `{"Id":"a","ServerName":"x","Version":""}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			r := newReplay(t, answerOf(body))
			got, err := newTestClient(t, r.srv.URL).Identity(t.Context())
			ua, ok := errors.AsType[*UnusableAnswerError](err)
			if !ok || ua.Reason != ReasonIncompleteIdentity {
				t.Errorf("Identity = %+v, %v; want ReasonIncompleteIdentity", got, err)
			}
		})
	}
}

func TestLibraries(t *testing.T) {
	r := replayAnswer(t, "virtual-folders")
	got, err := newTestClient(t, r.srv.URL).Libraries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Library{
		{Name: "Shows", CollectionType: "tvshows", Locations: []string{"/media/tv"}, ItemID: "00000000000000000000000000000004"},
		{Name: "Movies", CollectionType: "movies", Locations: []string{"/media/movies"}, ItemID: "00000000000000000000000000000005"},
	}
	if !slices.EqualFunc(got, want, func(a, b Library) bool {
		return a.Name == b.Name && a.CollectionType == b.CollectionType && a.ItemID == b.ItemID &&
			slices.Equal(a.Locations, b.Locations)
	}) {
		t.Errorf("Libraries = %+v, want %+v", got, want)
	}
	if sent := r.requests(); len(sent) != 1 || sent[0].Method != http.MethodGet || sent[0].Path != "/Library/VirtualFolders" {
		t.Errorf("sent %+v, want one GET /Library/VirtualFolders", sent)
	}
}

func TestLibrariesNonAdminIsForbidden(t *testing.T) {
	r := replayAnswer(t, "virtual-folders-non-admin")
	_, err := newTestClient(t, r.srv.URL).Libraries(t.Context())
	if !errors.Is(err, httpclient.ErrForbidden) {
		t.Errorf("err = %v, want httpclient.ErrForbidden", err)
	}
}

func TestLibrariesShapes(t *testing.T) {
	t.Run("virtual-folders-none", func(t *testing.T) {
		r := replayAnswer(t, "virtual-folders-none")
		got, err := newTestClient(t, r.srv.URL).Libraries(t.Context())
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("Libraries = %#v, %v; want an empty non-nil slice", got, err)
		}
	})
	t.Run("virtual-folders-with-empty", func(t *testing.T) {
		r := replayAnswer(t, "virtual-folders-with-empty")
		got, err := newTestClient(t, r.srv.URL).Libraries(t.Context())
		if err != nil || len(got) != 2 || got[1].Name != "Empty" || got[1].Locations == nil || len(got[1].Locations) != 0 {
			t.Errorf("Libraries = %#v, %v; want Empty with empty, non-nil Locations", got, err)
		}
	})
	const id = `"ItemId":"00000000000000000000000000000004"`
	cases := []struct {
		name, body string
		reason     UnusableReason
	}{
		{"null", "null", ReasonNotList},
		{"object", "{}", ReasonNotJSON},
		{"null library", `[{"Name":"Movies",` + id + `,"Locations":["/m"]},null]`, ReasonIncompleteLibrary},
		{"no locations", `[{"Name":"Movies",` + id + `}]`, ReasonIncompleteLibrary},
		{"null locations", `[{"Name":"Movies",` + id + `,"Locations":null}]`, ReasonIncompleteLibrary},
		{"empty location", `[{"Name":"Movies",` + id + `,"Locations":["/m",""]}]`, ReasonIncompleteLibrary},
		{"no name", `[{` + id + `,"Locations":["/m"]}]`, ReasonIncompleteLibrary},
		{"no item id", `[{"Name":"Movies","Locations":["/m"]}]`, ReasonIncompleteLibrary},
		{"empty item id", `[{"Name":"Movies","ItemId":"","Locations":["/m"]}]`, ReasonIncompleteLibrary},
		{"short item id", `[{"Name":"Movies","ItemId":"a","Locations":["/m"]}]`, ReasonIncompleteLibrary},
		{"upper-case item id", `[{"Name":"Movies","ItemId":"0000000000000000000000000000000A","Locations":["/m"]}]`, ReasonIncompleteLibrary},
		{"non-hex item id", `[{"Name":"Movies","ItemId":"gggggggggggggggggggggggggggggggg","Locations":["/m"]}]`, ReasonIncompleteLibrary},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newReplay(t, answerOf(tc.body))
			got, err := newTestClient(t, r.srv.URL).Libraries(t.Context())
			ua, ok := errors.AsType[*UnusableAnswerError](err)
			if !ok || ua.Reason != tc.reason {
				t.Errorf("Libraries = %#v, %v; want %v", got, err, tc.reason)
			}
		})
	}
}

func TestReportMediaUpdated(t *testing.T) {
	for _, answer := range []string{"media-updated", "media-updated-unknown-path", "media-updated-non-admin"} {
		t.Run(answer, func(t *testing.T) {
			r := replayAnswer(t, answer)
			err := newTestClient(t, r.srv.URL).ReportMediaUpdated(t.Context(), []MediaUpdate{
				{Path: "/media/movies/Sample Movie (2020)/Sample Movie (2020).en.srt", Type: UpdateModified},
				{Path: "/media/tv/Sample Show", Type: UpdateDeleted},
			})
			if err != nil {
				t.Fatal(err)
			}
			sent := r.requests()
			if len(sent) != 1 {
				t.Fatalf("sent %d requests, want 1", len(sent))
			}
			want := sentRequest{
				Method: http.MethodPost,
				Path:   "/Library/Media/Updated",
				Auth:   `MediaBrowser Token="test-key"`,
				Type:   "application/json",
				Body: `{"Updates":[{"Path":"/media/movies/Sample Movie (2020)/Sample Movie (2020).en.srt","UpdateType":"Modified"},` +
					`{"Path":"/media/tv/Sample Show","UpdateType":"Deleted"}]}`,
			}
			if sent[0] != want {
				t.Errorf("sent %+v, want %+v", sent[0], want)
			}
		})
	}
}

// TestReportMediaUpdatedSendsContentType replays what 12.4 answers the same
// body without a Content-Type, so dropping the header fails the call.
func TestReportMediaUpdatedSendsContentType(t *testing.T) {
	accepted, refused := loadAnswer(t, "media-updated"), loadAnswer(t, "media-updated-body-no-content-type")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := accepted
		if r.Header.Get("Content-Type") != "application/json" {
			a = refused
		}
		writeAnswer(w, a)
	}))
	t.Cleanup(srv.Close)
	err := newTestClient(t, srv.URL).ReportMediaUpdated(t.Context(), []MediaUpdate{{Path: "/media/movies", Type: UpdateCreated}})
	if err != nil {
		t.Errorf("err = %v, want the recorded 204", err)
	}
}

func TestReportMediaUpdatedNoToken(t *testing.T) {
	r := replayAnswer(t, "media-updated-no-token")
	err := newTestClient(t, r.srv.URL).ReportMediaUpdated(t.Context(), []MediaUpdate{{Path: "/media/movies", Type: UpdateCreated}})
	if !errors.Is(err, httpclient.ErrUnauthorized) {
		t.Errorf("err = %v, want httpclient.ErrUnauthorized", err)
	}
}

func TestReportMediaUpdatedRefusesBeforeSending(t *testing.T) {
	cases := map[string][]MediaUpdate{
		"empty path":     {{Path: "", Type: UpdateCreated}},
		"non-UTF-8 path": {{Path: "/media/caf\xe9.srt", Type: UpdateCreated}},
		"zero type":      {{Path: "/media/movies"}},
		"unknown type":   {{Path: "/media/movies", Type: "Renamed"}},
		"second bad":     {{Path: "/media/movies", Type: UpdateCreated}, {Path: "/media/tv", Type: "created"}},
	}
	for name, updates := range cases {
		t.Run(name, func(t *testing.T) {
			r := replayAnswer(t, "media-updated")
			err := newTestClient(t, r.srv.URL).ReportMediaUpdated(t.Context(), updates)
			if _, ok := errors.AsType[*ConfigError](err); !ok {
				t.Errorf("err = %v, want a *ConfigError", err)
			}
			if n := len(r.requests()); n != 0 {
				t.Errorf("sent %d requests, want 0", n)
			}
		})
	}
}

func TestReportMediaUpdatedEmptySendsNothing(t *testing.T) {
	r := replayAnswer(t, "media-updated")
	if err := newTestClient(t, r.srv.URL).ReportMediaUpdated(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if n := len(r.requests()); n != 0 {
		t.Errorf("sent %d requests, want 0", n)
	}
}

func TestReportMediaUpdatedIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	err := newTestClient(t, srv.URL).ReportMediaUpdated(t.Context(), []MediaUpdate{{Path: "/media/movies", Type: UpdateCreated}})
	if !errors.Is(err, httpclient.ErrServerError) {
		t.Errorf("err = %v, want httpclient.ErrServerError", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("calls = %d, want 1", got)
	}
}

func TestBodyCutAfterValueIsATransportError(t *testing.T) {
	info := string(loadAnswer(t, "system-info").Body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(info)+10))
		_, _ = io.WriteString(w, info+" ")
	}))
	t.Cleanup(srv.Close)
	_, err := newTestClient(t, srv.URL, WithMaxAttempts(1)).Identity(t.Context())
	te, ok := errors.AsType[*TransportError](err)
	if !ok || !errors.Is(err, io.ErrUnexpectedEOF) || !te.IsTransient() {
		t.Errorf("err = %v, want a transient *TransportError matching io.ErrUnexpectedEOF", err)
	}
}

func TestWithObserver(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write(loadAnswer(t, "system-info").Body)
	}))
	t.Cleanup(srv.Close)
	type try struct {
		number, status int
		cause          httpclient.Cause
		waited         bool
	}
	cases := []struct {
		name   string
		url    string
		want   []try
		failed bool
	}{
		{"status", srv.URL + "/jfbase-4242", []try{
			{1, 502, httpclient.CauseUnknown, true},
			{2, 502, httpclient.CauseUnknown, true},
			{3, 200, httpclient.CauseUnknown, false},
		}, false},
		{"refused", "http://" + closedAddr(t), []try{
			{1, 0, httpclient.CauseRefused, true},
			{2, 0, httpclient.CauseRefused, false},
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tries []try
			var outcomes []httpclient.Outcome
			var records []any
			obs := WithObserver(httpclient.Observer{
				Attempt: func(a httpclient.Attempt) {
					tries = append(tries, try{a.Number, a.Status, a.Cause, a.Wait > 0})
					records = append(records, a)
				},
				Outcome: func(o httpclient.Outcome) {
					outcomes = append(outcomes, o)
					records = append(records, o)
				},
			})
			_, _ = newTestClient(t, tc.url, obs, WithMaxAttempts(len(tc.want))).Identity(t.Context())
			if !slices.Equal(tries, tc.want) {
				t.Errorf("attempts = %+v, want %+v", tries, tc.want)
			}
			if len(outcomes) != 1 || outcomes[0].Attempts != len(tc.want) || (outcomes[0].Err != nil) != tc.failed {
				t.Errorf("outcomes = %+v, want one of %d attempts, failed %v", outcomes, len(tc.want), tc.failed)
			}
			addr := strings.TrimSuffix(strings.TrimPrefix(tc.url, "http://"), "/jfbase-4242")
			for _, text := range []string{fmt.Sprintf("%+v", records), fmt.Sprintf("%#v", records)} {
				for _, f := range []string{testKeyText, "jfbase-4242", addr} {
					if strings.Contains(text, f) {
						t.Errorf("a record renders %q: %s", f, text)
					}
				}
			}
		})
	}
}

// A failure of another cause that comes back after WithTimeout's budget is no timeout.
func TestALateFailureIsNoTimeout(t *testing.T) {
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, x509.UnknownAuthorityError{}
	})
	c := newTestClient(t, "https://jellyfin.example", WithHTTPClient(&http.Client{Transport: rt}), WithTimeout(time.Millisecond))
	if _, err := c.Identity(t.Context()); err == nil || httpclient.IsTransient(err) {
		t.Errorf("err = %v, want the certificate failure, not transient", err)
	}
}

func TestWithTimeout(t *testing.T) {
	cases := map[string][]Option{
		"50ms":             {WithTimeout(50 * time.Millisecond)},
		"zero is ignored":  {WithTimeout(50 * time.Millisecond), WithTimeout(0)},
		"negative ignored": {WithTimeout(50 * time.Millisecond), WithTimeout(-time.Second)},
	}
	stall := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(time.Hour):
			return nil, errNoDeadline
		}
	})
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				_, err := newTestClient(t, "http://jellyfin", append(opts, WithHTTPClient(&http.Client{Transport: stall}))...).Identity(t.Context())
				te, ok := errors.AsType[*TransportError](err)
				if !ok || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("err = %v, want a *TransportError matching context.DeadlineExceeded", err)
				}
				if !te.IsTransient() || !httpclient.IsTransient(err) || !httpclient.IsAttemptTimeout(err) {
					t.Errorf("IsTransient() %v, httpclient.IsTransient %v, IsAttemptTimeout %v, want the library's budget worth another try", te.IsTransient(), httpclient.IsTransient(err), httpclient.IsAttemptTimeout(err))
				}
				if took := time.Since(start); took != 50*time.Millisecond {
					t.Errorf("the call took %v, want the 50ms budget", took)
				}
			})
		})
	}
}

func TestBuiltInTransportBoundsTheHeaderWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := options{attempts: 1, baseDelay: time.Millisecond}
		base, err := newBaseTransport(&o)
		if err != nil {
			t.Fatal(err)
		}
		srvConn, cliConn := net.Pipe()
		defer srvConn.Close()
		base.DialContext = func(context.Context, string, string) (net.Conn, error) { return cliConn, nil }
		defer base.CloseIdleConnections()
		arrived := make(chan string, 1)
		go func() {
			if req, readErr := http.ReadRequest(bufio.NewReader(srvConn)); readErr == nil {
				arrived <- req.URL.Path
			}
			_, _ = io.Copy(io.Discard, srvConn)
		}()
		start := time.Now()
		_, err = newTestClient(t, "http://jellyfin", WithHTTPClient(withRetries(&o, base))).Identity(t.Context())
		if took := time.Since(start); took != 15*time.Second {
			t.Errorf("the call took %v, want the 15s header bound", took)
		}
		select {
		case path := <-arrived:
			if path != "/System/Info" {
				t.Errorf("the request reached the server for %q, want /System/Info", path)
			}
		default:
			t.Error("the request never reached the server")
		}
		te, ok := errors.AsType[*TransportError](err)
		if !ok || te.Cause != httpclient.CauseTimeout {
			t.Fatalf("err = %v, want a *TransportError with cause timeout", err)
		}
		if !te.IsTransient() || !httpclient.IsTransient(err) || !httpclient.IsAttemptTimeout(err) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("IsTransient() %v, httpclient.IsTransient %v, IsAttemptTimeout %v, errors.Is deadline %v, want an attempt's bound: transient, marked, a deadline",
				te.IsTransient(), httpclient.IsTransient(err), httpclient.IsAttemptTimeout(err), errors.Is(err, context.DeadlineExceeded))
		}
	})
}

func TestWithBaseDelayIgnoresNonPositive(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(loadAnswer(t, "system-info").Body)
	}))
	t.Cleanup(srv.Close)
	start := time.Now()
	if _, err := newTestClient(t, srv.URL, WithBaseDelay(0), WithBaseDelay(-time.Second)).Identity(t.Context()); err != nil {
		t.Fatal(err)
	}
	// httpclient reads a non-positive delay as its 1s default, waiting at least 500ms.
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Errorf("the retry took %v, so a non-positive delay replaced the 1ms one", elapsed)
	}
}

func TestWithHTTPClient(t *testing.T) {
	r := replayAnswer(t, "system-info")
	var used atomic.Bool
	hc := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		used.Store(true)
		return http.DefaultTransport.RoundTrip(req)
	})}
	if _, err := newTestClient(t, r.srv.URL, WithHTTPClient(hc)).Identity(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !used.Load() {
		t.Error("the caller's http.Client was not used")
	}
}

func TestWithHTTPClientRefusesRedirects(t *testing.T) {
	for _, code := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				http.Redirect(w, r, "/again"+r.URL.Path, code)
			}))
			t.Cleanup(srv.Close)
			hc := &http.Client{}
			err := newTestClient(t, srv.URL, WithHTTPClient(hc)).RefreshItem(t.Context(), movieID)
			if se, ok := errors.AsType[*StatusError](err); !ok || se.Code != code {
				t.Errorf("err = %v, want a %d *StatusError", err, code)
			}
			if got := posts.Load(); got != 1 {
				t.Errorf("POSTs = %d, want 1", got)
			}
			if hc.CheckRedirect != nil {
				t.Error("the caller's http.Client was changed")
			}
		})
	}
}

func TestWritesRefuseAnOtherSuccess(t *testing.T) {
	page := fixtures.Answer{Status: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte("<html>sign in</html>")}
	writes := map[string]func(*Client) error{
		"RefreshItem": func(c *Client) error { return c.RefreshItem(t.Context(), movieID) },
		"ReportMediaUpdated": func(c *Client) error {
			return c.ReportMediaUpdated(t.Context(), []MediaUpdate{{Path: "/media/movies", Type: UpdateCreated}})
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write(newTestClient(t, newReplay(t, page).srv.URL))
			if se, ok := errors.AsType[*StatusError](err); !ok || se.Code != 200 {
				t.Errorf("err = %v, want a 200 *StatusError", err)
			}
		})
	}
}

// Not parallel: it replaces the process-wide http.DefaultTransport with one
// that skips verification, as another package in the process might.
func TestBuiltInTransportVerifiesTLS(t *testing.T) {
	var served atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served.Store(true) }))
	t.Cleanup(srv.Close)
	saved := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = saved })
	insecure, ok := saved.(*http.Transport)
	if !ok {
		t.Fatal("http.DefaultTransport is not an *http.Transport")
	}
	insecure = insecure.Clone()
	insecure.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	http.DefaultTransport = insecure
	_, err := newTestClient(t, srv.URL, WithMaxAttempts(1)).Identity(t.Context())
	if te, ok := errors.AsType[*TransportError](err); !ok || te.Cause != httpclient.CauseTLS {
		t.Errorf("err = %v, want a *TransportError with cause tls", err)
	}
	if served.Load() {
		t.Error("the request reached a server whose certificate nothing vouches for")
	}
}

// unresolvableServer is a base URL no resolver answers (RFC 6761), so a
// request reaches it only through a proxy.
const unresolvableServer = "http://jellyfin.invalid:8096"

// newTestProxy is a forward proxy that answers every request with the
// recorded system-info answer and reports the host each request named.
func newTestProxy(t *testing.T) (*url.URL, func() []string) {
	t.Helper()
	a := loadAnswer(t, "system-info")
	var mu sync.Mutex
	var hosts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
		writeAnswer(w, a)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(hosts)
	}
}

func TestWithProxySendsThroughTheProxy(t *testing.T) {
	caPEM := certtest.SelfSignedCA(t)
	cases := []struct {
		name string
		opts []Option
	}{
		{"OS store", nil},
		{"pinned CA", []Option{WithCACertPEM(caPEM)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proxyURL, seen := newTestProxy(t)
			opts := append([]Option{WithProxy(http.ProxyURL(proxyURL)), WithMaxAttempts(1), WithLogger(slog.New(slog.DiscardHandler))}, tc.opts...)
			if _, err := newTestClient(t, unresolvableServer, opts...).Identity(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := seen(); !slices.Equal(got, []string{"jellyfin.invalid:8096"}) {
				t.Errorf("proxy saw hosts %q, want one request for jellyfin.invalid:8096", got)
			}
		})
	}
}

// net/http reads the proxy environment once per process, so an earlier
// test's request hides it from the live half; the Proxy field check does not.
func TestNoProxyIgnoresTheEnvironment(t *testing.T) {
	proxyURL, seen := newTestProxy(t)
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(k, proxyURL.String())
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	c := newTestClient(t, unresolvableServer, WithMaxAttempts(1), WithTimeout(5*time.Second), WithLogger(slog.New(slog.DiscardHandler)))
	if _, err := c.Identity(t.Context()); err == nil {
		t.Error("Identity succeeded, want a failure dialing the unresolvable server direct")
	}
	if got := seen(); len(got) != 0 {
		t.Errorf("the environment's proxy saw %q, want no request", got)
	}
	for name, o := range map[string]*options{"OS store": {}, "pinned CA": {caPEM: certtest.SelfSignedCA(t)}} {
		tr, err := newBaseTransport(o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tr.Proxy != nil {
			t.Errorf("%s: the built-in transport has a Proxy, want none without WithProxy", name)
		}
	}
}

func TestAProxyFunctionsFinalFailureEndsTheRetries(t *testing.T) {
	mark := httpclient.AttemptTimeout(os.ErrDeadlineExceeded)
	veto := &ConfigError{Input: "proxy", Rule: "declines a retry"}
	for _, tc := range []struct {
		refusal          error
		name             string
		marked, deadline bool
	}{
		{errors.Join(mark, veto), "a mark beside a veto", true, false},
		{errors.Join(veto, mark), "a veto beside a mark", true, false},
		{context.DeadlineExceeded, "a bare deadline", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := 0
			proxy := func(*http.Request) (*url.URL, error) {
				asked++
				return nil, tc.refusal
			}
			_, err := newTestClient(t, statusServer(t, http.StatusOK), WithProxy(proxy), WithMaxAttempts(2)).Identity(t.Context())
			if asked != 1 {
				t.Errorf("the proxy function ran %d times, want 1", asked)
			}
			te, ok := errors.AsType[*TransportError](err)
			if !ok {
				t.Fatalf("err = %v, want a *TransportError", err)
			}
			if te.IsTransient() || httpclient.IsTransient(err) {
				t.Errorf("IsTransient() %v, httpclient.IsTransient %v, want false", te.IsTransient(), httpclient.IsTransient(err))
			}
			if got := httpclient.IsAttemptTimeout(err); got != tc.marked {
				t.Errorf("IsAttemptTimeout = %v, want %v: only the function's own mark is kept", got, tc.marked)
			}
			if httpclient.IsPermanent(err) {
				t.Error("IsPermanent = true, want false: the function marked nothing permanent")
			}
			if got := errors.Is(err, context.DeadlineExceeded); got != tc.deadline {
				t.Errorf("errors.Is(err, context.DeadlineExceeded) = %v, want %v", got, tc.deadline)
			}
		})
	}
}

// A dial that runs out of time under the built-in retry stack is transient
// exactly when the loop dialed again, whichever way httpclient reads it.
func TestADialTimeoutReadsAsTheRetryLoopReadsIt(t *testing.T) {
	o := options{attempts: 2, baseDelay: time.Millisecond}
	base, err := newBaseTransport(&o)
	if err != nil {
		t.Fatal(err)
	}
	dials := 0
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials++
		expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancel()
		return (&net.Dialer{}).DialContext(expired, network, addr)
	}
	_, err = newTestClient(t, statusServer(t, http.StatusOK), WithHTTPClient(withRetries(&o, base))).Identity(t.Context())
	te, ok := errors.AsType[*TransportError](err)
	if !ok {
		t.Fatalf("err = %v, want a *TransportError", err)
	}
	retried := dials > 1
	if te.IsTransient() != retried || httpclient.IsTransient(err) != retried {
		t.Errorf("IsTransient() %v, httpclient.IsTransient %v, want %v: the loop dialed %d times", te.IsTransient(), httpclient.IsTransient(err), retried, dials)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("errors.Is(err, context.DeadlineExceeded) = false for %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPlaintextURLWarning(t *testing.T) {
	cases := []struct {
		url  string
		warn bool
	}{
		{"http://jellyfin.example:8096", true},
		{"http://192.0.2.10:8096", true},
		{"https://jellyfin.example", false},
		{"http://localhost:8096", false},
		{"http://127.0.0.1:8096", false},
		{"http://[::1]:8096", false},
		{"http://[::ffff:127.0.0.1]:8096", false},
		{"http://[::1%25eth0.5]:8096", false},
		{"http://[2001:db8::1]:8096", true},
		{"http://[fe80::1%25eth0]:8096", true},
		{"http://jellyfin:8096", false},
	}
	for _, tc := range cases {
		t.Run(strings.ReplaceAll(tc.url, "/", ""), func(t *testing.T) {
			var buf bytes.Buffer
			if _, err := New(tc.url, testKey, WithLogger(slog.New(slog.NewTextHandler(&buf, nil)))); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(buf.String(), "unencrypted"); got != tc.warn {
				t.Errorf("warned = %v, want %v (log %q)", got, tc.warn, buf.String())
			}
		})
	}
}

// A slice of options built by conditional appends can hold a nil.
func TestANilOptionIsSkipped(t *testing.T) {
	if _, err := New("https://jellyfin.example", testKey, nil, WithTimeout(time.Second), nil); err != nil {
		t.Errorf("New = %v", err)
	}
}

// An app that sets its default logger after it built the client still gets the warning
// there. No t.Parallel: it swaps the process's default.
func TestTheDefaultLoggerIsAskedForWhenLogging(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, 64)) }))
	defer srv.Close()
	c := newTestClient(t, srv.URL, WithMaxBodyBytes(8))
	saved := slog.Default()
	t.Cleanup(func() { slog.SetDefault(saved) })
	var log strings.Builder
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	if _, err := c.Identity(t.Context()); err == nil {
		t.Fatal("an answer over the cap was taken")
	}
	if !strings.Contains(log.String(), "jellyapi.response.too_large") {
		t.Errorf("the default logger set after New got %q", log.String())
	}
}

// An answer that stops halfway ends long before WithTimeout, and is worth another try.
func TestAnAnswerThatStopsHalfway(t *testing.T) {
	saved := bodyStallTimeout
	if want := 30 * time.Second; saved != want { // docs/errors.md
		t.Errorf("an answer may stop for %v, want %v", saved, want)
	}
	bodyStallTimeout = 50 * time.Millisecond
	t.Cleanup(func() { bodyStallTimeout = saved })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Id":`))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := newTestClient(t, srv.URL).Identity(ctx)
	te, ok := errors.AsType[*TransportError](err)
	if !ok || !te.IsTransient() || te.Cause != httpclient.CauseTimeout {
		t.Errorf("err = %v, want a timeout worth another try", err)
	}
}
