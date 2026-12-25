package jellyapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
)

const (
	secretKeyText = "jfkey4242secret"
	secretBase    = "/jfbase-4242"
	secretPath    = "/media/jfpath-4242.srt"
)

// TestNoErrorRendersWhatItWasGiven: no error, nor one inside it, shows the
// key, the address, an id, a name or a path.
func TestNoErrorRendersWhatItWasGiven(t *testing.T) {
	client := func(address string) *Client {
		t.Helper()
		c, err := New(address+secretBase, masked.NewSecret(secretKeyText), http.DefaultClient, httpclient.WithMaxAttempts(1))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	answering := func(answer string) *Client { return client(replayAnswer(t, answer).srv.URL) }
	ctx := t.Context()
	second := func(_ []Item, err error) error { return err }
	_, badAddress := New("http://jellyfin.example"+secretBase+"?api_key="+secretKeyText, testKey, http.DefaultClient)
	_, badKey := New("http://jellyfin.example", masked.NewSecret(secretKeyText+`"`), http.DefaultClient)
	_, noServer := client("http://127.0.0.1:1").Identity(ctx)
	_, page := client(newReplay(t, recordedAnswer{Status: 200, Body: "<html>" + secretPath}).srv.URL).Identity(ctx)
	_, forbidden := answering("virtual-folders-non-admin").Libraries(ctx)
	nobody := client("http://jellyfin.example")
	cases := map[string]error{
		"address": badAddress, "key": badKey, "no server": noServer, "another page": page, "403": forbidden,
		"search id":      second(nobody.ItemsByName(ctx, "jfid-4242", "jfname-4242")),
		"search name":    second(nobody.ItemsByName(ctx, movieLib, "\u2605", "jfkind-4242")),
		"search kind":    second(nobody.ItemsByName(ctx, movieLib, "jfname-4242", "jfkind-4242")),
		"search 400":     second(answering("items-by-name-unknown-library").ItemsByName(ctx, unknownID, "jfname-4242")),
		"search short":   second(answering("items-by-name-short").ItemsByName(ctx, movieLib, "jfname-4242", KindMovie)),
		"list id":        second(nobody.ItemsUnder(ctx, "jfid-4242")),
		"list 400":       second(answering("items-under-unknown-parent").ItemsUnder(ctx, unknownID, KindEpisode)),
		"by id":          second(nobody.ItemsByID(ctx, movieID, "jfid-4242")),
		"by id unusable": second(client(newReplay(t, recordedAnswer{Status: 200, Body: `{"Items":[]}`}).srv.URL).ItemsByID(ctx, movieID)),
		"refresh 404":    answering("refresh-item-unknown").RefreshItem(ctx, unknownID),
		"refresh id":     nobody.RefreshItem(ctx, "jfid-4242"),
		"update":         nobody.ReportMediaUpdated(ctx, []MediaUpdate{{Path: secretPath, Type: "jftype-4242"}}),
	}
	for name, err := range cases {
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		for e := err; e != nil; e = errors.Unwrap(e) {
			text := fmt.Sprintf("%v %+v", e, e)
			for _, f := range []string{"4242", "127.0.0.1", "jellyfin.example", movieLib, unknownID, movieID} {
				if strings.Contains(text, f) {
					t.Errorf("%s: %T shows %q: %s", name, e, f, text)
				}
			}
		}
	}
}

func TestNoPrintingRendersTheKey(t *testing.T) {
	c, err := New("http://jellyfin.example", masked.NewSecret(secretKeyText), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]any{"client": c, "client value": *c, "holder": struct{ Client *Client }{c}} {
		var logs strings.Builder
		slog.New(slog.NewTextHandler(&logs, nil)).Info("m", "v", v)
		slog.New(slog.NewJSONHandler(&logs, nil)).Info("m", "v", v)
		for _, text := range []string{fmt.Sprintf("%v %+v %#v %s %q %x", v, v, v, v, v, v), logs.String()} {
			if strings.Contains(text, secretKeyText) {
				t.Errorf("%s shows the key: %s", name, text)
			}
		}
	}
}

func TestShortAnswerErrorText(t *testing.T) {
	for _, tc := range []struct {
		want string
		err  ShortAnswerError
	}{
		{"the answer holds 1 of 2 items", ShortAnswerError{Read: 1, Total: 2}},
		{"the search stopped at 100 candidates", ShortAnswerError{Read: 100, Total: 100, Capped: true}},
	} {
		if got := tc.err.Error(); got != tc.want || httpclient.IsTransient(&tc.err) {
			t.Errorf("%q, want %q and final", got, tc.want)
		}
	}
}
