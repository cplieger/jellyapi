package jellyapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
)

// Placeholder ids the recorded answers carry (testdata/README.md).
const (
	movieLib   = "00000000000000000000000000000103"
	showsLib   = "00000000000000000000000000000107"
	homeLib    = "0000000000000000000000000000010f"
	movieID    = "00000000000000000000000000000101"
	movieTwoID = "00000000000000000000000000000104"
	seriesID   = "00000000000000000000000000000106"
	seasonID   = "00000000000000000000000000000108"
	episodeID  = "00000000000000000000000000000109"
	videoID    = "0000000000000000000000000000010d"
	unknownID  = "00000000000000000000000000000099"
	// The third set: a flat series folder and a series whose .nfo titles its
	// episode.
	flatShowsLib = "00000000000000000000000000000205"
	flatSeasonID = "00000000000000000000000000000201"
	flatShowID   = "00000000000000000000000000000202"
	titledShowID = "00000000000000000000000000000204"
	pilotID      = "00000000000000000000000000000206"
	flatEp1ID    = "0000000000000000000000000000020a"
	flatEp2ID    = "0000000000000000000000000000020c"
	// The fifth set: 103 movies, 101 of them named Cap Film, and a movie
	// with two versions.
	capMoviesLib = "00000000000000000000000000000300"
	pairLib      = "00000000000000000000000000000400"
	alphaFilmID  = "00000000000000000000000000000402"
	betaFilmID   = "00000000000000000000000000000404"
	gammaFilmID  = "00000000000000000000000000000406"
	mixLib       = "00000000000000000000000000000500"
	mixID        = "00000000000000000000000000000508"
	twoVersionID = "000000000000000000000000000003b6"
)

type hit struct {
	ID, Name string
	Kind     ItemKind
	Path     string
}

func hits(items []Item) []hit {
	out := make([]hit, 0, len(items))
	for _, it := range items {
		out = append(out, hit{it.ID, it.Name, it.Kind, it.Path})
	}
	return out
}

func TestItemsByName(t *testing.T) {
	cases := []struct {
		answer, lib, name, query string
		kinds                    []ItemKind
		want                     []hit
	}{
		{
			"items-by-name-movie", movieLib, "Sample Movie", "SearchTerm=Sample%20Movie&IncludeItemTypes=Movie",
			[]ItemKind{KindMovie},
			[]hit{{movieID, "Sample Movie", KindMovie, "/media/movies/Sample Movie (2020)/Sample Movie (2020).mkv"}},
		},
		{
			"items-by-name-series", showsLib, "Sample Show", "SearchTerm=Sample%20Show&IncludeItemTypes=Series",
			[]ItemKind{KindSeries},
			[]hit{{seriesID, "Sample Show", KindSeries, "/media/tv/Sample Show"}},
		},
		{
			"items-by-name-season", showsLib, "Season 1", "SearchTerm=Season%201&IncludeItemTypes=Season",
			[]ItemKind{KindSeason},
			[]hit{{seasonID, "Season 1", KindSeason, "/media/tv/Sample Show/Season 01"}},
		},
		{
			"items-by-name-episode", showsLib, "Sample Show - S01E01", "SearchTerm=Sample%20Show%20-%20S01E01&IncludeItemTypes=Episode",
			[]ItemKind{KindEpisode},
			[]hit{{episodeID, "Sample Show - S01E01", KindEpisode, "/media/tv/Sample Show/Season 01/Sample Show - S01E01.mkv"}},
		},
		{
			"items-by-name-episodes-named-by-file", showsLib, "Sample Show", "SearchTerm=Sample%20Show&IncludeItemTypes=Episode",
			[]ItemKind{KindEpisode},
			[]hit{
				{episodeID, "Sample Show - S01E01", KindEpisode, "/media/tv/Sample Show/Season 01/Sample Show - S01E01.mkv"},
				{"0000000000000000000000000000010b", "Sample Show - S01E02", KindEpisode, "/media/tv/Sample Show/Season 01/Sample Show - S01E02.mkv"},
			},
		},
		{
			"items-by-name-episode-by-title", flatShowsLib, "Pilot", "SearchTerm=Pilot&IncludeItemTypes=Episode",
			[]ItemKind{KindEpisode},
			[]hit{{pilotID, "Pilot", KindEpisode, "/media/tv/Titled Show/Season 01/Titled Show - S01E01.mkv"}},
		},
		{
			"items-by-name-episode-by-series-name-no-hit", flatShowsLib, "Titled Show", "SearchTerm=Titled%20Show&IncludeItemTypes=Episode",
			[]ItemKind{KindEpisode},
			[]hit{},
		},
		{
			"items-by-name-seasons-flat-layout", flatShowsLib, "Season 1", "SearchTerm=Season%201&IncludeItemTypes=Season",
			[]ItemKind{KindSeason},
			[]hit{
				{flatSeasonID, "Season 1", KindSeason, ""},
				{"00000000000000000000000000000203", "Season 1", KindSeason, "/media/tv/Titled Show/Season 01"},
			},
		},
		{
			"items-by-name-video", homeLib, "Sample Clip", "SearchTerm=Sample%20Clip&IncludeItemTypes=Video",
			[]ItemKind{KindVideo},
			[]hit{{videoID, "Sample Clip", KindVideo, "/media/home/Holiday/Sample Clip.mkv"}},
		},
		{
			"items-by-name-all-kinds", showsLib, "Sample", "SearchTerm=Sample&IncludeItemTypes=Movie,Episode,Series,Season,Video",
			nil,
			[]hit{
				{episodeID, "Sample Show - S01E01", KindEpisode, "/media/tv/Sample Show/Season 01/Sample Show - S01E01.mkv"},
				{"0000000000000000000000000000010b", "Sample Show - S01E02", KindEpisode, "/media/tv/Sample Show/Season 01/Sample Show - S01E02.mkv"},
				{seriesID, "Sample Show", KindSeries, "/media/tv/Sample Show"},
			},
		},
		{
			"items-by-name-non-admin", movieLib, "Sample Movie", "SearchTerm=Sample%20Movie&IncludeItemTypes=Movie",
			[]ItemKind{KindMovie, KindMovie},
			[]hit{{movieID, "Sample Movie", KindMovie, "/media/movies/Sample Movie (2020)/Sample Movie (2020).mkv"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			got, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), tc.lib, tc.name, tc.kinds...)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(hits(got), tc.want) {
				t.Errorf("ItemsByName = %+v, want %+v", hits(got), tc.want)
			}
			for _, it := range got {
				if it.Sources != nil {
					t.Errorf("%s carries sources the search did not ask for", it.Name)
				}
			}
			want := "/Items?Recursive=true&ParentId=" + tc.lib + "&" + tc.query + "&Fields=Path&IsMissing=false&CollapseBoxSetItems=false"
			if sent := r.requests(); len(sent) != 1 || sent[0].Method != http.MethodGet || sent[0].Path != want {
				t.Errorf("sent %+v, want one GET %s", sent, want)
			}
		})
	}
}

// TestItemsByNameReturnsEveryHit replays the answer to a search carrying
// Path=: the server ignored it, and the library passes both hits on.
func TestItemsByNameReturnsEveryHit(t *testing.T) {
	r := replayAnswer(t, "items-by-name-path-ignored")
	got, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), movieLib, "Sample", KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	want := []hit{
		{movieTwoID, "Sample Film Two", KindMovie, "/media/movies/Sample Film Two (2021)/Sample Film Two (2021).mkv"},
		{movieID, "Sample Movie", KindMovie, "/media/movies/Sample Movie (2020)/Sample Movie (2020).mkv"},
	}
	if !slices.Equal(hits(got), want) {
		t.Errorf("ItemsByName = %+v, want both hits %+v", hits(got), want)
	}
}

func TestItemsByNameNoHit(t *testing.T) {
	cases := []struct{ answer, lib, name, term string }{
		{"items-by-name-no-hit", movieLib, "Nothing Here", "Nothing%20Here"},
		{"items-by-name-other-library", homeLib, "Sample Movie", "Sample%20Movie"},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			got, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), tc.lib, tc.name, KindMovie)
			if err != nil || got == nil || len(got) != 0 {
				t.Errorf("ItemsByName = %#v, %v; want an empty non-nil slice and no error", got, err)
			}
			want := "/Items?Recursive=true&ParentId=" + tc.lib + "&SearchTerm=" + tc.term + "&IncludeItemTypes=Movie&Fields=Path&IsMissing=false&CollapseBoxSetItems=false"
			if sent := r.requests(); len(sent) != 1 || sent[0].Path != want {
				t.Errorf("sent %+v, want one GET %s", sent, want)
			}
		})
	}
}

// TestItemsByNameSendsALetterOrDigit checks the refusal of names Jellyfin would
// blank stops short of names it searches.
func TestItemsByNameSendsALetterOrDigit(t *testing.T) {
	for _, name := range []string{"1917", "M*A*S*H", "\u00c9", "e\u0301", "\u00b2"} {
		t.Run(name, func(t *testing.T) {
			r := replayAnswer(t, "items-by-name-no-hit")
			_, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), movieLib, name, KindMovie)
			if _, ok := errors.AsType[*ConfigError](err); ok {
				t.Errorf("err = %v, want the name sent", err)
			}
			if n := len(r.requests()); n != 1 {
				t.Errorf("sent %d requests, want 1", n)
			}
		})
	}
}

// TestItemsByNameCapped replays a search matching 101 movies: Jellyfin 12.4
// counted and sent 100.
func TestItemsByNameCapped(t *testing.T) {
	r := replayAnswer(t, "items-by-name-capped")
	got, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), capMoviesLib, "Cap Film", KindMovie)
	se, ok := errors.AsType[*ShortAnswerError](err)
	if !ok || !se.Capped || se.Read != 100 || se.Total != 100 {
		t.Fatalf("err = %v, want a Capped *ShortAnswerError reading 100", err)
	}
	if len(got) != 100 {
		t.Errorf("read %d items, want the 100 sent", len(got))
	}
}

func TestItemsUnderIsNotCapped(t *testing.T) {
	r := replayAnswer(t, "items-under-library-over-search-cap")
	got, err := newTestClient(t, r.srv.URL).ItemsUnder(t.Context(), capMoviesLib, KindMovie)
	if err != nil || len(got) != 103 {
		t.Errorf("ItemsUnder = %d items, %v; want all 103 and no error", len(got), err)
	}
}

func TestItemsShortAnswer(t *testing.T) {
	cases := map[string]struct {
		call func(*Client) ([]Item, error)
		read string
	}{
		"items-by-name-short": {func(c *Client) ([]Item, error) {
			return c.ItemsByName(t.Context(), movieLib, "Sample", KindMovie)
		}, movieTwoID},
		"items-by-id-short": {func(c *Client) ([]Item, error) { return c.ItemsByID(t.Context(), movieID, movieTwoID) }, movieTwoID},
		"items-under-short": {func(c *Client) ([]Item, error) { return c.ItemsUnder(t.Context(), flatShowID, KindEpisode) }, flatEp1ID},
	}
	for answer, tc := range cases {
		t.Run(answer, func(t *testing.T) {
			r := replayAnswer(t, answer)
			got, err := tc.call(newTestClient(t, r.srv.URL))
			se, ok := errors.AsType[*ShortAnswerError](err)
			if !ok || se.Read != 1 || se.Total != 2 || se.Path != "/Items" {
				t.Fatalf("err = %v, want a *ShortAnswerError reading 1 of 2", err)
			}
			if len(got) != 1 || got[0].ID != tc.read {
				t.Errorf("items = %+v, want the one item read", hits(got))
			}
		})
	}
}

func TestItemsStatuses(t *testing.T) {
	cases := []struct {
		answer string
		want   error
	}{
		{"items-by-name-unknown-library", ErrRejected},
		{"items-by-name-no-token", httpclient.ErrUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			got, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), unknownID, "Sample", KindMovie)
			if !errors.Is(err, tc.want) || got != nil {
				t.Errorf("ItemsByName = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestItemsByNameRefusesBeforeSending(t *testing.T) {
	cases := map[string]struct {
		lib, name string
		kinds     []ItemKind
	}{
		"empty library id":     {"", "x", nil},
		"library id with path": {movieLib + "/x", "x", nil},
		"upper-case id":        {strings.ToUpper("0000000000000000000000000000010f"), "x", nil},
		"short id":             {"0103", "x", nil},
		"empty name":           {movieLib, "", nil},
		"blank name":           {movieLib, "  ", nil},
		"tab and newline name": {movieLib, "\t\n", nil},
		"question mark name":   {movieLib, "?", nil},
		"ellipsis name":        {movieLib, "...", nil},
		"symbol name":          {movieLib, "\u2605", nil},
		"combining mark name":  {movieLib, "\u0301", nil},
		"non-UTF-8 name":       {movieLib, "caf\xe9", nil},
		"audio kind":           {movieLib, "x", []ItemKind{KindMovie, "Audio"}},
		"zero kind":            {movieLib, "x", []ItemKind{""}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// The recorded answer to a blank term: the library listed.
			r := replayAnswer(t, "items-by-name-blank-term")
			_, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), tc.lib, tc.name, tc.kinds...)
			if _, ok := errors.AsType[*ConfigError](err); !ok {
				t.Errorf("err = %v, want a *ConfigError", err)
			}
			if n := len(r.requests()); n != 0 {
				t.Errorf("sent %d requests, want 0", n)
			}
		})
	}
}

func TestItemsByIDPastTheRequestLine(t *testing.T) {
	ids := make([]string, 250)
	for i := range ids {
		ids[i] = fmt.Sprintf("%032x", i+1)
	}
	r := replayAnswer(t, "items-by-id-line-too-long")
	_, err := newTestClient(t, r.srv.URL).ItemsByID(t.Context(), ids...)
	if sent := r.requests(); len(sent) != 1 || strings.Count(sent[0].Path, "00000000") < len(ids) {
		t.Errorf("sent %d requests, want one that holds all %d ids", len(sent), len(ids))
	}
	if se, ok := errors.AsType[*StatusError](err); !ok || se.Code != http.StatusRequestURITooLong || !errors.Is(err, ErrRejected) {
		t.Errorf("ItemsByID of 250 ids = %v, want a 414 *StatusError matching ErrRejected", err)
	}
}

func TestItemsUnder(t *testing.T) {
	flatEp1 := hit{flatEp1ID, "Flat Show - S01E01", KindEpisode, "/media/tv/Flat Show/Flat Show - S01E01.mkv"}
	flatEp2 := hit{flatEp2ID, "Flat Show - S01E02", KindEpisode, "/media/tv/Flat Show/Flat Show - S01E02.mkv"}
	pilot := hit{pilotID, "Pilot", KindEpisode, "/media/tv/Titled Show/Season 01/Titled Show - S01E01.mkv"}
	cases := []struct {
		answer, parent, types string
		kinds                 []ItemKind
		want                  []hit
	}{
		{"items-under-series-titled", titledShowID, "Episode", []ItemKind{KindEpisode}, []hit{pilot}},
		{"items-under-series-flat", flatShowID, "Episode", []ItemKind{KindEpisode}, []hit{flatEp1, flatEp2}},
		{"items-under-series-all-kinds", flatShowID, "Movie,Episode,Series,Season,Video", nil, []hit{
			{flatSeasonID, "Season 1", KindSeason, ""}, flatEp1, flatEp2,
		}},
		{"items-under-library-episodes", flatShowsLib, "Episode", []ItemKind{KindEpisode}, []hit{flatEp1, pilot, flatEp2}},
		{"items-under-library-series", flatShowsLib, "Series", []ItemKind{KindSeries}, []hit{
			{flatShowID, "Flat Show", KindSeries, "/media/tv/Flat Show"},
			{titledShowID, "Titled Show", KindSeries, "/media/tv/Titled Show"},
		}},
		{"items-under-library-no-hit", flatShowsLib, "Movie", []ItemKind{KindMovie}, []hit{}},
		{"items-under-library-in-a-collection", pairLib, "Movie", []ItemKind{KindMovie}, []hit{
			{alphaFilmID, "Alpha Film (2001)", KindMovie, "/media/movies/Alpha Film (2001)/Alpha Film (2001).mkv"},
			{betaFilmID, "Beta Film (2002)", KindMovie, "/media/movies/Beta Film (2002)/Beta Film (2002).mkv"},
			{gammaFilmID, "Gamma Film (2003)", KindMovie, "/media/movies/Gamma Film (2003)/Gamma Film (2003).mkv"},
		}},
		{"items-under-library-all-kinds-in-a-collection", mixLib, "Movie,Episode,Series,Season,Video", nil, []hit{
			{"00000000000000000000000000000502", "Alpha Film (2001)", KindMovie, "/media/movies/Alpha Film (2001)/Alpha Film (2001).mkv"},
			{"00000000000000000000000000000504", "Beta Film (2002)", KindMovie, "/media/movies/Beta Film (2002)/Beta Film (2002).mkv"},
			{"00000000000000000000000000000506", "Gamma Film (2003)", KindMovie, "/media/movies/Gamma Film (2003)/Gamma Film (2003).mkv"},
		}},
		{"items-under-collection", mixID, "Movie", []ItemKind{KindMovie}, []hit{
			{"00000000000000000000000000000502", "Alpha Film (2001)", KindMovie, "/media/movies/Alpha Film (2001)/Alpha Film (2001).mkv"},
			{"00000000000000000000000000000506", "Gamma Film (2003)", KindMovie, "/media/movies/Gamma Film (2003)/Gamma Film (2003).mkv"},
		}},
		{"items-under-non-admin", flatShowID, "Episode", []ItemKind{KindEpisode, KindEpisode}, []hit{flatEp1, flatEp2}},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			got, err := newTestClient(t, r.srv.URL).ItemsUnder(t.Context(), tc.parent, tc.kinds...)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || !slices.Equal(hits(got), tc.want) {
				t.Errorf("ItemsUnder = %+v, want %+v", hits(got), tc.want)
			}
			for _, it := range got {
				if it.Sources != nil {
					t.Errorf("%s carries sources the listing did not ask for", it.Name)
				}
			}
			want := "/Items?Recursive=true&ParentId=" + tc.parent + "&IncludeItemTypes=" + tc.types + "&Fields=Path&IsMissing=false&CollapseBoxSetItems=false"
			if sent := r.requests(); len(sent) != 1 || sent[0].Method != http.MethodGet || sent[0].Path != want {
				t.Errorf("sent %+v, want one GET %s", sent, want)
			}
		})
	}
}

// TestItemsUnderRefusesATypeNobodyAskedFor replays what Jellyfin 12.4 answers without
// CollapseBoxSetItems: a collection in place of its two films, and a count that fits.
func TestItemsUnderRefusesATypeNobodyAskedFor(t *testing.T) {
	r := replayAnswer(t, "items-under-library-collapsed")
	got, err := newTestClient(t, r.srv.URL).ItemsUnder(t.Context(), pairLib, KindMovie)
	ue, ok := errors.AsType[*UnusableAnswerError](err)
	if !ok || ue.Reason != ReasonUnaskedItem || got != nil {
		t.Errorf("ItemsUnder = %+v, %v; want no items and an *UnusableAnswerError with ReasonUnaskedItem", hits(got), err)
	}
}

func TestItemsUnderStatuses(t *testing.T) {
	cases := []struct {
		answer string
		want   error
	}{
		{"items-under-unknown-parent", ErrRejected},
		{"items-under-no-token", httpclient.ErrUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			got, err := newTestClient(t, r.srv.URL).ItemsUnder(t.Context(), unknownID, KindEpisode)
			if !errors.Is(err, tc.want) || got != nil {
				t.Errorf("ItemsUnder = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestItemsUnderRefusesBeforeSending(t *testing.T) {
	cases := map[string]struct {
		parent string
		kinds  []ItemKind
	}{
		"empty parent id":      {"", nil},
		"parent id with query": {flatShowID + "&SearchTerm=x", nil},
		"upper-case id":        {strings.ToUpper("0000000000000000000000000000020a"), nil},
		"audio kind":           {flatShowID, []ItemKind{KindEpisode, "Audio"}},
		"zero kind":            {flatShowID, []ItemKind{""}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := replayAnswer(t, "items-under-series-flat")
			_, err := newTestClient(t, r.srv.URL).ItemsUnder(t.Context(), tc.parent, tc.kinds...)
			if !isConfigError(err) {
				t.Errorf("err = %v, want a *ConfigError", err)
			}
			if n := len(r.requests()); n != 0 {
				t.Errorf("sent %d requests, want 0", n)
			}
		})
	}
}

func TestItemsByIDStreams(t *testing.T) {
	r := replayAnswer(t, "items-by-id-movie")
	got, err := newTestClient(t, r.srv.URL).ItemsByID(t.Context(), movieID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Sources) != 1 {
		t.Fatalf("ItemsByID = %+v, want one item with one source", got)
	}
	const dir = "/media/movies/Sample Movie (2020)/"
	src := got[0].Sources[0]
	if src.ID != movieID || src.Path != dir+"Sample Movie (2020).mkv" {
		t.Errorf("source = %s %s", src.ID, src.Path)
	}
	want := []MediaStream{
		{Type: "Subtitle", Language: "eng", DisplayTitle: "English - Forced - SUBRIP - External", Codec: "subrip", Path: dir + "Sample Movie (2020).en.forced.srt", Index: 0, IsExternal: true, IsForced: true},
		{Type: "Subtitle", Language: "eng", DisplayTitle: "English - Hearing Impaired - SUBRIP - External", Codec: "subrip", Path: dir + "Sample Movie (2020).en.sdh.srt", Index: 1, IsExternal: true, IsHearingImpaired: true},
		{Type: "Subtitle", Language: "eng", DisplayTitle: "English - SUBRIP - External", Codec: "subrip", Path: dir + "Sample Movie (2020).en.srt", Index: 2, IsExternal: true},
		{Type: "Subtitle", Language: "fra", DisplayTitle: "French - SUBRIP - External", Codec: "subrip", Path: dir + "Sample Movie (2020).fr.srt", Index: 3, IsExternal: true},
		{Type: "Subtitle", Language: "pt-br", DisplayTitle: "Portuguese (Brazil) - SUBRIP - External", Codec: "subrip", Path: dir + "Sample Movie (2020).pt-BR.srt", Index: 4, IsExternal: true},
		{Type: "Subtitle", Title: "sr-Latn", DisplayTitle: "sr-Latn - Undefined - SUBRIP - External", Codec: "subrip", Path: dir + "Sample Movie (2020).sr-Latn.srt", Index: 5, IsExternal: true},
		{Type: "Subtitle", Title: "xx", DisplayTitle: "xx - Undefined - SUBRIP - External", Codec: "subrip", Path: dir + "Sample Movie (2020).xx.srt", Index: 6, IsExternal: true},
		{Type: "Video", DisplayTitle: "240p H264 SDR", Codec: "h264", Index: 7},
		{Type: "Audio", DisplayTitle: "AAC - Stereo", Codec: "aac", Index: 8},
		{Type: "Subtitle", Language: "eng", DisplayTitle: "English - SUBRIP", Codec: "subrip", Index: 9},
		{Type: "Subtitle", Language: "fra", DisplayTitle: "French - Forced - SUBRIP", Codec: "subrip", Index: 10, IsForced: true},
	}
	if !slices.Equal(src.Streams, want) {
		t.Errorf("streams =\n%+v\nwant\n%+v", src.Streams, want)
	}
	wantSent := "/Items?Ids=" + movieID + "&Fields=MediaStreams,MediaSources,Path&IsMissing=false&CollapseBoxSetItems=false"
	if sent := r.requests(); len(sent) != 1 || sent[0].Method != http.MethodGet || sent[0].Path != wantSent {
		t.Errorf("sent %+v, want one GET %s", sent, wantSent)
	}
}

func TestItemsByID(t *testing.T) {
	cases := []struct {
		answer  string
		ids     []string
		sentIDs string
		want    []hit
		sources []int
	}{
		{"items-by-id-two", []string{movieID, movieTwoID}, movieID + "," + movieTwoID, []hit{
			{movieID, "Sample Movie", KindMovie, "/media/movies/Sample Movie (2020)/Sample Movie (2020).mkv"},
			{movieTwoID, "Sample Film Two", KindMovie, "/media/movies/Sample Film Two (2021)/Sample Film Two (2021).mkv"},
		}, []int{1, 1}},
		{"items-by-id-one-unknown", []string{movieID, unknownID}, movieID + "," + unknownID, []hit{
			{movieID, "Sample Movie", KindMovie, "/media/movies/Sample Movie (2020)/Sample Movie (2020).mkv"},
		}, []int{1}},
		{"items-by-id-unknown", []string{unknownID}, unknownID, []hit{}, []int{}},
		{"items-by-id-duplicate", []string{movieID, movieID}, movieID, []hit{
			{movieID, "Sample Movie", KindMovie, "/media/movies/Sample Movie (2020)/Sample Movie (2020).mkv"},
		}, []int{1}},
		{"items-by-id-series-season", []string{seriesID, seasonID}, seriesID + "," + seasonID, []hit{
			{seriesID, "Sample Show", KindSeries, "/media/tv/Sample Show"},
			{seasonID, "Season 1", KindSeason, "/media/tv/Sample Show/Season 01"},
		}, []int{0, 0}},
		{"items-by-id-flat-season", []string{flatSeasonID}, flatSeasonID, []hit{
			{flatSeasonID, "Season 1", KindSeason, ""},
		}, []int{0}},
		{"items-by-id-episode-video", []string{episodeID, videoID}, episodeID + "," + videoID, []hit{
			{episodeID, "Sample Show - S01E01", KindEpisode, "/media/tv/Sample Show/Season 01/Sample Show - S01E01.mkv"},
			{videoID, "Sample Clip", KindVideo, "/media/home/Holiday/Sample Clip.mkv"},
		}, []int{1, 1}},
		{"items-by-id-library", []string{movieLib}, movieLib, []hit{
			{movieLib, "Movies", "CollectionFolder", "/config/root/default/Movies"},
		}, []int{0}},
		{"items-by-id-non-admin", []string{movieID}, movieID, []hit{
			{movieID, "Sample Movie", KindMovie, "/media/movies/Sample Movie (2020)/Sample Movie (2020).mkv"},
		}, []int{1}},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			got, err := newTestClient(t, r.srv.URL).ItemsByID(t.Context(), tc.ids...)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || !slices.Equal(hits(got), tc.want) {
				t.Errorf("ItemsByID = %+v, want %+v", hits(got), tc.want)
			}
			sources := make([]int, 0, len(got))
			for _, it := range got {
				if it.Sources == nil {
					t.Errorf("%s: nil Sources, want non-nil", it.Name)
				}
				sources = append(sources, len(it.Sources))
			}
			if !slices.Equal(sources, tc.sources) {
				t.Errorf("source counts = %v, want %v", sources, tc.sources)
			}
			want := "/Items?Ids=" + tc.sentIDs + "&Fields=MediaStreams,MediaSources,Path&IsMissing=false&CollapseBoxSetItems=false"
			if sent := r.requests(); len(sent) != 1 || sent[0].Path != want {
				t.Errorf("sent %+v, want one GET %s", sent, want)
			}
		})
	}
}

// TestItemsByIDTwoVersions replays a movie whose folder holds two versions:
// one item, a source per file.
func TestItemsByIDTwoVersions(t *testing.T) {
	r := replayAnswer(t, "items-by-id-two-versions")
	got, err := newTestClient(t, r.srv.URL).ItemsByID(t.Context(), twoVersionID)
	if err != nil || len(got) != 1 {
		t.Fatalf("ItemsByID = %+v, %v; want one item", got, err)
	}
	const dir = "/media/movies/Two Version (2020)/"
	var paths []string
	for _, s := range got[0].Sources {
		paths = append(paths, s.Path)
		if len(s.Streams) != 4 {
			t.Errorf("%s: %d streams, want 4", s.Path, len(s.Streams))
		}
	}
	if want := []string{dir + "Two Version (2020) - 1080p.mkv", dir + "Two Version (2020) - 720p.mkv"}; !slices.Equal(paths, want) {
		t.Errorf("source paths = %v, want %v", paths, want)
	}
}

func TestItemsByIDRefusesBeforeSending(t *testing.T) {
	r := replayAnswer(t, "items-by-id-movie")
	c := newTestClient(t, r.srv.URL)
	got, err := c.ItemsByID(t.Context())
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("ItemsByID() = %#v, %v; want an empty non-nil slice", got, err)
	}
	for _, id := range []string{"", movieID + ",x", movieID + "&Limit=1", "../System/Info"} {
		if _, err := c.ItemsByID(t.Context(), movieID, id); !isConfigError(err) {
			t.Errorf("ItemsByID(%q) err = %v, want a *ConfigError", id, err)
		}
	}
	if n := len(r.requests()); n != 0 {
		t.Errorf("sent %d requests, want 0", n)
	}
}

func isConfigError(err error) bool {
	_, ok := errors.AsType[*ConfigError](err)
	return ok
}

const (
	okStream  = `"Type":"Video","Index":0,"IsExternal":false,"IsForced":false,"IsHearingImpaired":false`
	okSource  = `"MediaSources":[{"Id":"` + movieID + `","Path":"/m.mkv","MediaStreams":[{` + okStream + `}]}]`
	okMovie   = `{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m.mkv",` + okSource + `}`
	okMovieB  = `{"Id":"` + movieTwoID + `","Name":"N","Type":"Movie","Path":"/n.mkv",` + okSource + `}`
	bareMovie = `{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m.mkv"}`
)

func TestItemsAnswerShapes(t *testing.T) {
	cases := []struct {
		name, body string
		byName     bool
		reason     UnusableReason
	}{
		{"null", `null`, false, ReasonNotList},
		{"no items", `{"TotalRecordCount":0}`, false, ReasonNotList},
		{"null items", `{"Items":null,"TotalRecordCount":0}`, true, ReasonNotList},
		{"no count", `{"Items":[` + okMovie + `]}`, false, ReasonNoCount},
		{"zero rows no count", `{"Items":[]}`, true, ReasonNoCount},
		{"null count", `{"Items":[],"TotalRecordCount":null}`, true, ReasonNoCount},
		{"more rows than count", `{"Items":[` + okMovie + `],"TotalRecordCount":0}`, true, ReasonCountMismatch},
		{"count above ids asked", `{"Items":[` + okMovie + `],"TotalRecordCount":2}`, false, ReasonCountMismatch},
		{"null item", `{"Items":[null],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"no path", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"empty path", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":""}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"no path, not a folder", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","IsFolder":false}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"empty id", `{"Items":[{"Id":"","Name":"M","Type":"Movie","Path":"/m"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"no name", `{"Items":[{"Id":"` + movieID + `","Type":"Movie","Path":"/m"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"no type", `{"Items":[{"Id":"` + movieID + `","Name":"M","Path":"/m"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"empty type", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"","Path":"/m"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"video with no sources", `{"Items":[` + bareMovie + `],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"source with no streams", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","Path":"/m"}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"null stream", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","Path":"/m","MediaStreams":[null]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"stream with no index", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","Path":"/m","MediaStreams":[{"Type":"Subtitle","IsExternal":false,"IsForced":false,"IsHearingImpaired":false}]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"external stream with no path", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","Path":"/m","MediaStreams":[{"Type":"Subtitle","Index":0,"IsExternal":true,"IsForced":false,"IsHearingImpaired":false}]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"short id", `{"Items":[{"Id":"a","Name":"M","Type":"Movie","Path":"/m"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"upper-case id", `{"Items":[{"Id":"0000000000000000000000000000010A","Name":"M","Type":"Movie","Path":"/m"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"non-hex id", `{"Items":[{"Id":"gggggggggggggggggggggggggggggggg","Name":"M","Type":"Movie","Path":"/m"}],"TotalRecordCount":1}`, true, ReasonIncompleteItem},
		{"null source", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[null]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"source with no id", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Path":"/m","MediaStreams":[]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"source with an empty id", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"","Path":"/m","MediaStreams":[]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"source with no path", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","MediaStreams":[]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"source with an empty path", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","Path":"","MediaStreams":[{` + okStream + `}]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"stream with no forced flag", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","Path":"/m","MediaStreams":[{"Type":"Subtitle","Index":0,"IsExternal":false,"IsHearingImpaired":false}]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"stream with a null hearing-impaired flag", `{"Items":[{"Id":"` + movieID + `","Name":"M","Type":"Movie","Path":"/m","MediaSources":[{"Id":"a","Path":"/m","MediaStreams":[{"Type":"Subtitle","Index":0,"IsExternal":false,"IsForced":false,"IsHearingImpaired":null}]}]}],"TotalRecordCount":1}`, false, ReasonIncompleteItem},
		{"search hit twice", `{"Items":[` + bareMovie + `,` + bareMovie + `],"TotalRecordCount":2}`, true, ReasonUnaskedItem},
		{"a search hit of another type", `{"Items":[{"Id":"` + movieID + `","Name":"The Pair","Type":"BoxSet","Path":"/x","IsFolder":true}],"TotalRecordCount":1}`, true, ReasonUnaskedItem},
		{"unasked item", `{"Items":[` + okMovieB + `],"TotalRecordCount":1}`, false, ReasonUnaskedItem},
		{"item twice", `{"Items":[` + okMovie + `,` + okMovie + `],"TotalRecordCount":2}`, false, ReasonCountMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newReplay(t, answerOf(tc.body))
			c := newTestClient(t, r.srv.URL)
			var got []Item
			var err error
			if tc.byName {
				got, err = c.ItemsByName(t.Context(), movieLib, "M")
			} else {
				got, err = c.ItemsByID(t.Context(), movieID)
			}
			ua, ok := errors.AsType[*UnusableAnswerError](err)
			if !ok || ua.Reason != tc.reason || got != nil {
				t.Errorf("= %+v, %v; want %v", got, err, tc.reason)
			}
		})
	}
	t.Run("item twice among two asked", func(t *testing.T) {
		r := newReplay(t, answerOf(`{"Items":[`+okMovie+`,`+okMovie+`],"TotalRecordCount":2}`))
		got, err := newTestClient(t, r.srv.URL).ItemsByID(t.Context(), movieID, movieTwoID)
		ua, ok := errors.AsType[*UnusableAnswerError](err)
		if !ok || ua.Reason != ReasonUnaskedItem || got != nil {
			t.Errorf("= %+v, %v; want %v", got, err, ReasonUnaskedItem)
		}
	})
	t.Run("pathless folder", func(t *testing.T) {
		r := newReplay(t, answerOf(`{"Items":[{"Id":"`+movieID+`","Name":"Season 1","Type":"Season","IsFolder":true}],"TotalRecordCount":1}`))
		got, err := newTestClient(t, r.srv.URL).ItemsByID(t.Context(), movieID)
		if err != nil || len(got) != 1 || got[0].Path != "" || got[0].Sources == nil {
			t.Errorf("= %+v, %v; want the season with an empty Path", got, err)
		}
	})
	t.Run("listing hit twice", func(t *testing.T) {
		r := newReplay(t, answerOf(`{"Items":[`+bareMovie+`,`+bareMovie+`],"TotalRecordCount":2}`))
		got, err := newTestClient(t, r.srv.URL).ItemsUnder(t.Context(), flatShowID)
		ua, ok := errors.AsType[*UnusableAnswerError](err)
		if !ok || ua.Reason != ReasonUnaskedItem || got != nil {
			t.Errorf("= %+v, %v; want %v", got, err, ReasonUnaskedItem)
		}
	})
	t.Run("listing with no count", func(t *testing.T) {
		r := newReplay(t, answerOf(`{"Items":[]}`))
		got, err := newTestClient(t, r.srv.URL).ItemsUnder(t.Context(), flatShowID)
		ua, ok := errors.AsType[*UnusableAnswerError](err)
		if !ok || ua.Reason != ReasonNoCount || got != nil {
			t.Errorf("= %+v, %v; want %v", got, err, ReasonNoCount)
		}
	})
	t.Run("search hit without sources", func(t *testing.T) {
		r := newReplay(t, answerOf(`{"Items":[`+bareMovie+`],"TotalRecordCount":1}`))
		got, err := newTestClient(t, r.srv.URL).ItemsByName(t.Context(), movieLib, "M")
		if err != nil || len(got) != 1 {
			t.Errorf("= %+v, %v; want the one hit", got, err)
		}
	})
}

// TestRefreshItemPicksUpSidecar replays what 12.4 did after a .de.srt
// sidecar was added: a refresh without metadataRefreshMode left it unlisted,
// one with metadataRefreshMode=Default listed it.
func TestRefreshItemPicksUpSidecar(t *testing.T) {
	refreshed, stale := loadAnswer(t, "items-by-id-after-refresh"), loadAnswer(t, "items-by-id-after-bare-refresh")
	refresh := loadAnswer(t, "refresh-item")
	var sentMode atomic.Bool
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := stale
		switch {
		case r.Method == http.MethodPost:
			a = refresh
			posts.Add(1)
			if r.URL.Query().Get("metadataRefreshMode") == "Default" {
				sentMode.Store(true)
			}
		case sentMode.Load():
			a = refreshed
		}
		writeAnswer(w, a)
	}))
	t.Cleanup(srv.Close)
	c := newTestClient(t, srv.URL)
	listsSidecar := func() bool {
		t.Helper()
		got, err := c.ItemsByID(t.Context(), movieID)
		if err != nil || len(got) != 1 || len(got[0].Sources) != 1 {
			t.Fatalf("ItemsByID = %+v, %v", got, err)
		}
		return slices.ContainsFunc(got[0].Sources[0].Streams, func(s MediaStream) bool {
			return strings.HasSuffix(s.Path, ".de.srt") && s.Language == "deu" && s.IsExternal
		})
	}
	if listsSidecar() {
		t.Fatal("the stale answer already lists the sidecar")
	}
	if err := c.RefreshItem(t.Context(), movieID); err != nil {
		t.Fatal(err)
	}
	if !listsSidecar() {
		t.Error("the sidecar added before the refresh is not listed")
	}
	if got := posts.Load(); got != 1 {
		t.Errorf("POSTs = %d, want 1", got)
	}
}

func TestRefreshItem(t *testing.T) {
	for _, tc := range []struct{ answer, id string }{{"refresh-item", movieID}, {"refresh-item-series", seriesID}} {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			if err := newTestClient(t, r.srv.URL).RefreshItem(t.Context(), tc.id); err != nil {
				t.Fatal(err)
			}
			want := sentRequest{
				Method: http.MethodPost,
				Path:   "/Items/" + tc.id + "/Refresh?metadataRefreshMode=Default&imageRefreshMode=None&replaceAllMetadata=false&replaceAllImages=false",
				Auth:   `MediaBrowser Token="test-key"`,
			}
			if sent := r.requests(); len(sent) != 1 || sent[0] != want {
				t.Errorf("sent %+v, want %+v", sent, want)
			}
		})
	}
}

func TestRefreshItemStatuses(t *testing.T) {
	cases := []struct {
		answer string
		want   error
	}{
		{"refresh-item-unknown", ErrNotFound},
		{"refresh-item-no-token", httpclient.ErrUnauthorized},
		{"refresh-item-non-admin", httpclient.ErrForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.answer, func(t *testing.T) {
			r := replayAnswer(t, tc.answer)
			err := newTestClient(t, r.srv.URL).RefreshItem(t.Context(), unknownID)
			se, ok := errors.AsType[*StatusError](err)
			if !errors.Is(err, tc.want) || !ok || se.Path != "/Items/{id}/Refresh" {
				t.Errorf("err = %v, want %v on route /Items/{id}/Refresh", err, tc.want)
			}
		})
	}
}

func TestRefreshItemRefusesBeforeSending(t *testing.T) {
	r := replayAnswer(t, "refresh-item")
	for _, id := range []string{"", "x", movieID + "/x", movieID + "?a=b"} {
		if err := newTestClient(t, r.srv.URL).RefreshItem(t.Context(), id); !isConfigError(err) {
			t.Errorf("RefreshItem(%q) err = %v, want a *ConfigError", id, err)
		}
	}
	if n := len(r.requests()); n != 0 {
		t.Errorf("sent %d requests, want 0", n)
	}
}

func TestRefreshItemIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	err := newTestClient(t, srv.URL).RefreshItem(t.Context(), movieID)
	if !errors.Is(err, httpclient.ErrServerError) {
		t.Errorf("err = %v, want httpclient.ErrServerError", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("calls = %d, want 1", got)
	}
}
