package jellyapi

import (
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/cplieger/go/apptest/fixtures"
)

// recorded holds the answers of a real Jellyfin; testdata/README.md says how each was
// recorded and scrubbed.
var recorded fs.FS = os.DirFS("testdata/answers")

func loadAnswer(t *testing.T, name string) fixtures.Answer {
	t.Helper()
	return fixtures.Load(t, recorded, name+".json")
}

func writeAnswer(w http.ResponseWriter, a fixtures.Answer) {
	maps.Copy(w.Header(), a.Header)
	w.WriteHeader(a.Status)
	_, _ = w.Write(a.Body)
}

func answerOf(body string) fixtures.Answer {
	return fixtures.Answer{Status: 200, Body: []byte(body)}
}

// sentRequest is what the replay server received.
type sentRequest struct {
	Method string
	Path   string
	Auth   string
	Type   string
	Body   string
}

// replay serves one recorded answer for every request.
type replay struct {
	*fixtures.Replay
	srv *httptest.Server
}

func (r *replay) requests() []sentRequest {
	var out []sentRequest
	for _, q := range r.Requests() {
		out = append(out, sentRequest{
			Method: q.Method, Path: q.URI, Auth: q.Header.Get("Authorization"), Type: q.Header.Get("Content-Type"), Body: string(q.Body),
		})
	}
	return out
}

func newReplay(t *testing.T, a fixtures.Answer) *replay {
	t.Helper()
	p := fixtures.ReplayAll(t, a)
	return &replay{Replay: p, srv: p.Server(t)}
}

func replayAnswer(t *testing.T, name string) *replay {
	t.Helper()
	return newReplay(t, loadAnswer(t, name))
}

func TestRecordedAnswers(t *testing.T) {
	fixtures.Check(t, recorded, fixtures.Policy{
		Source: regexp.MustCompile(`^Jellyfin 12\.4\.0$`),
		// The names a Jellyfin credential travels under, the legacy headers included.
		Markers: []string{"token=", "accesstoken", "apikey", "api_key", "authorization", "x-emby-token", "x-mediabrowser-token"},
		Shapes: []fixtures.Shape{{
			Name:        "an id that is no placeholder",
			Pattern:     regexp.MustCompile(`(?i)[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}`),
			Placeholder: regexp.MustCompile(`(?i)^0{8}-?0{4}-?0{4}-?0{4}-?0{9}[0-9a-f]{3}$`),
			Cut:         regexp.MustCompile(`(?i)"traceId":"[0-9a-f-]+"`),
		}, {
			Name:        "an address of a server",
			Pattern:     regexp.MustCompile(`(?i)https?://[^\s"]+`),
			Placeholder: regexp.MustCompile(`^(http://jellyfin\.invalid:8096|https://tools\.ietf\.org/.*)$`),
		}, {
			Name:    "an address of a server without its scheme",
			Pattern: regexp.MustCompile(`^//\S+`),
		}},
		Fields: map[string]*regexp.Regexp{
			"ServerName": regexp.MustCompile(`^jellyfin-test$`), "LocalAddress": regexp.MustCompile(`^http://jellyfin\.invalid:8096$`),
		},
		Headers: []string{"Content-Type", "Location", "Server"},
	})
}
