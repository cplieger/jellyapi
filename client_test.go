package jellyapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
)

const testKeyText = "test-key"

var testKey = masked.NewSecret(testKeyText)

func newTestClient(t *testing.T, address string, opts ...httpclient.Option) *Client {
	t.Helper()
	opts = append([]httpclient.Option{httpclient.WithBaseDelay(time.Millisecond)}, opts...)
	c, err := New(address, testKey, httpclient.New(30*time.Second), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// isUnusable reports a *rest.AnswerError that says f.
func isUnusable(err error, f flaw) bool {
	e, ok := errors.AsType[*rest.AnswerError](err)
	return ok && e.Field == f.field && strings.HasSuffix(e.Error(), f.text)
}

// statusOf returns the status err holds, 0 for none.
func statusOf(err error) int {
	if e, ok := errors.AsType[*httpclient.StatusError](err); ok {
		return e.Code
	}
	return 0
}

// target is path and query as rest writes them, whatever their order here.
func target(path, query string) string {
	q, err := url.ParseQuery(query)
	if err != nil {
		panic(err)
	}
	return path + "?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

func TestNewRefusesBadInput(t *testing.T) {
	for _, tc := range []struct {
		name, address, key string
		want               error
	}{
		{"no scheme", "jellyfin.example:8096", testKeyText, rest.ErrAddress},
		{"no host", "http://", testKeyText, rest.ErrAddress},
		{"query", "http://jellyfin.example/?api_key=x", testKeyText, rest.ErrAddress},
		{"empty key", "http://jellyfin.example", "", ErrKey},
		{"key with quote", "http://jellyfin.example", `a"b`, ErrKey},
		{"key with space", "http://jellyfin.example", "a b", ErrKey},
		{"key with backslash", "http://jellyfin.example", `a\b`, ErrKey},
		{"key with newline", "http://jellyfin.example", "a\nb", ErrKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if c, err := New(tc.address, masked.NewSecret(tc.key), http.DefaultClient); !errors.Is(err, tc.want) {
				t.Errorf("New = %v, %v; want %v", c, err, tc.want)
			}
		})
	}
}

func TestStatuses(t *testing.T) {
	for _, tc := range []struct {
		answer string
		code   int
	}{
		{"system-info-no-token", 401}, {"system-info-bad-token", 401}, {"virtual-folders-non-admin", 403}, {"route-missing", 404},
	} {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			_, err := newTestClient(t, r.srv.URL).Identity(t.Context())
			if statusOf(err) != tc.code || httpclient.IsTransient(err) || !strings.HasPrefix(err.Error(), "GET /System/Info: ") {
				t.Errorf("err = %v, want a final %d of GET /System/Info", err, tc.code)
			}
			if n := len(r.requests()); n != 1 {
				t.Errorf("sent %d requests, want 1", n)
			}
		})
	}
}

// TestAnotherPage: a page of another program is no answer, for a read and for
// a write, whose only sign of success is a status.
func TestAnotherPage(t *testing.T) {
	c := newTestClient(t, newReplay(t, recordedAnswer{Status: 200, Body: "<html>login</html>"}).srv.URL)
	if _, err := c.Identity(t.Context()); err == nil || httpclient.IsTransient(err) {
		t.Errorf("Identity: %v, want a final error", err)
	}
	if err := c.RefreshItem(t.Context(), movieID); !isUnusable(err, notJellyfin) || httpclient.IsTransient(err) {
		t.Errorf("RefreshItem: %v, want a final *rest.AnswerError", err)
	}
	if err := c.ReportMediaUpdated(t.Context(), []MediaUpdate{{Path: "/m", Type: UpdateCreated}}); !isUnusable(err, notJellyfin) {
		t.Errorf("ReportMediaUpdated: %v, want a *rest.AnswerError", err)
	}
}

func TestUnencrypted(t *testing.T) {
	for address, want := range map[string]bool{"http://192.0.2.10:8096": true, "https://192.0.2.10:8096": false, "http://jellyfin:8096": false} {
		if got := newTestClient(t, address).Unencrypted(); got != want {
			t.Errorf("%s: %t, want %t", address, got, want)
		}
	}
}

func TestNewAcceptsBasePath(t *testing.T) {
	cases := []struct{ base, want string }{
		{"", "/System/Info"},
		{"/", "/System/Info"},
		{"/jellyfin", "/jellyfin/System/Info"},
		{"/jellyfin/", "/jellyfin/System/Info"},
		{"/jellyfin//", "/jellyfin/System/Info"},
		{"/a/../jellyfin", "/jellyfin/System/Info"},
		{"/jellyfin/./x", "/jellyfin/x/System/Info"},
		{"/jelly%2Ffin", "/jelly%2Ffin/System/Info"},
		{"/my%20lib", "/my%20lib/System/Info"},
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

func TestReadsAreRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(loadAnswer(t, "system-info").Body))
	}))
	t.Cleanup(srv.Close)
	if _, err := newTestClient(t, srv.URL).Identity(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("calls = %d, want 2", got)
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
			r := newReplay(t, recordedAnswer{Status: 200, Body: body})
			got, err := newTestClient(t, r.srv.URL).Identity(t.Context())
			if !isUnusable(err, noIdentity) {
				t.Errorf("Identity = %+v, %v; want a *rest.AnswerError", got, err)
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
		reason     flaw
	}{
		{"null", "null", noLibraries},
		{"null library", `[{"Name":"Movies",` + id + `,"Locations":["/m"]},null]`, brokenLibrary},
		{"no locations", `[{"Name":"Movies",` + id + `}]`, brokenLibrary},
		{"null locations", `[{"Name":"Movies",` + id + `,"Locations":null}]`, brokenLibrary},
		{"empty location", `[{"Name":"Movies",` + id + `,"Locations":["/m",""]}]`, brokenLibrary},
		{"no name", `[{` + id + `,"Locations":["/m"]}]`, brokenLibrary},
		{"no item id", `[{"Name":"Movies","Locations":["/m"]}]`, brokenLibrary},
		{"empty item id", `[{"Name":"Movies","ItemId":"","Locations":["/m"]}]`, brokenLibrary},
		{"short item id", `[{"Name":"Movies","ItemId":"a","Locations":["/m"]}]`, brokenLibrary},
		{"upper-case item id", `[{"Name":"Movies","ItemId":"0000000000000000000000000000000A","Locations":["/m"]}]`, brokenLibrary},
		{"non-hex item id", `[{"Name":"Movies","ItemId":"gggggggggggggggggggggggggggggggg","Locations":["/m"]}]`, brokenLibrary},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newReplay(t, recordedAnswer{Status: 200, Body: tc.body})
			got, err := newTestClient(t, r.srv.URL).Libraries(t.Context())
			if !isUnusable(err, tc.reason) {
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
		for k, v := range a.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(a.Status)
		_, _ = io.WriteString(w, a.Body)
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
			if !errors.Is(err, ErrArgument) {
				t.Errorf("err = %v, want ErrArgument", err)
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
	if statusOf(err) != http.StatusServiceUnavailable {
		t.Errorf("err = %v, want a 503", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("calls = %d, want 1", got)
	}
}
