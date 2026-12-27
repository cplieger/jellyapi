package jellyapi

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// recordedAnswer is one answer recorded from a Jellyfin server: its status,
// the allowlisted headers it carried and its body. testdata/README.md says how
// each was recorded and scrubbed.
type recordedAnswer struct {
	Headers  map[string]string `json:"headers"`
	Request  string            `json:"request"`
	Jellyfin string            `json:"jellyfin"`
	Body     string            `json:"body"`
	Status   int               `json:"status"`
}

var answerHeaderAllowlist = []string{"Content-Type", "Location", "Server"}

// credentialMarkers are the names a Jellyfin credential travels under, legacy
// headers included; a recorded answer holding one may leak it.
var credentialMarkers = []string{
	"token=", "accesstoken", "apikey", "api_key", "authorization", "x-emby-token", "x-mediabrowser-token",
}

// identityPlaceholders are the values testdata/README.md says replace the
// server's name and address.
var identityPlaceholders = map[string]string{"ServerName": "jellyfin-test", "LocalAddress": "http://jellyfin.invalid:8096"}

// rawID matches an id as Jellyfin writes it, bare or dashed, in either case.
// A scrubbed id is a placeholder below 0x1000; a request trace id is random
// and identifies nothing, so traceIDField is cut before the check.
var (
	rawID        = regexp.MustCompile(`(?i)[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}`)
	traceIDField = regexp.MustCompile(`(?i)\\"traceId\\":\\"[0-9a-f-]+`)
)

// identityFields reports each identityPlaceholders key in doc, at any depth,
// whose value is not its placeholder.
func identityFields(doc any) []string {
	var bad []string
	switch v := doc.(type) {
	case map[string]any:
		for k, e := range v {
			if want, ok := identityPlaceholders[k]; ok && e != want {
				bad = append(bad, k)
			}
			bad = append(bad, identityFields(e)...)
		}
	case []any:
		for _, e := range v {
			bad = append(bad, identityFields(e)...)
		}
	}
	return bad
}

func loadAnswer(t *testing.T, name string) recordedAnswer {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "answers", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var a recordedAnswer
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return a
}

// sentRequest is what the replay server received.
type sentRequest struct {
	Method string
	Path   string
	Auth   string
	Type   string
	Body   string
}

// replay serves one recorded answer for every request and records what each
// request carried.
type replay struct {
	srv  *httptest.Server
	mu   sync.Mutex
	sent []sentRequest
}

func (r *replay) requests() []sentRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sent)
}

func newReplay(t *testing.T, a recordedAnswer) *replay {
	t.Helper()
	r := &replay{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.sent = append(r.sent, sentRequest{
			Method: req.Method, Path: req.URL.RequestURI(),
			Auth: req.Header.Get("Authorization"), Type: req.Header.Get("Content-Type"), Body: string(body),
		})
		r.mu.Unlock()
		for k, v := range a.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(a.Status)
		_, _ = io.WriteString(w, a.Body)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func replayAnswer(t *testing.T, name string) *replay {
	t.Helper()
	return newReplay(t, loadAnswer(t, name))
}

func TestRecordedAnswers(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "answers", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no recorded answers under testdata/answers")
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			lower := strings.ToLower(string(b))
			for _, m := range credentialMarkers {
				if strings.Contains(lower, m) {
					t.Errorf("holds %q", m)
				}
			}
			untraced := traceIDField.ReplaceAllString(string(b), "")
			for _, loc := range rawID.FindAllStringIndex(untraced, -1) {
				if id := untraced[loc[0]:loc[1]]; !strings.HasPrefix(strings.ReplaceAll(id, "-", ""), "00000000000000000000000000000") {
					t.Errorf("holds an unscrubbed id at byte %d", loc[0])
				}
			}
			a := loadAnswer(t, name)
			if a.Jellyfin != "12.4.0" {
				t.Errorf("jellyfin = %q, want the targeted 12.4.0", a.Jellyfin)
			}
			if a.Request == "" {
				t.Error("no request field: every recorded answer names what was asked")
			}
			var mediaType string
			for h, v := range a.Headers {
				switch name := http.CanonicalHeaderKey(h); {
				case !slices.Contains(answerHeaderAllowlist, name):
					t.Errorf("a header outside the allowlist %v", answerHeaderAllowlist)
				case name == "Location" && !strings.HasPrefix(v, "../"):
					t.Error("a Location that is not relative may name the server recorded")
				case name == "Content-Type":
					mediaType, _, _ = mime.ParseMediaType(v)
				}
			}
			if mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json") {
				return
			}
			var doc any
			if err := json.Unmarshal([]byte(a.Body), &doc); err != nil {
				t.Fatal("body is not the JSON its Content-Type names")
			}
			for _, field := range identityFields(doc) {
				t.Errorf("%s is not its placeholder", field)
			}
		})
	}
}
