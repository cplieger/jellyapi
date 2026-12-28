package jellyapi

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ItemKind is a Jellyfin item type, the Type field of an item.
type ItemKind string

// The video kinds [Client.ItemsByName] and [Client.ItemsUnder] take, each
// recorded from Jellyfin 12.4.
const (
	KindMovie   ItemKind = "Movie"
	KindSeries  ItemKind = "Series"
	KindSeason  ItemKind = "Season"
	KindEpisode ItemKind = "Episode"
	KindVideo   ItemKind = "Video"
)

// videoKinds is in the order the recorded all-kinds search sent.
var videoKinds = []ItemKind{KindMovie, KindEpisode, KindSeries, KindSeason, KindVideo}

// Item is one library item from GET /Items.
type Item struct {
	ID   string
	Name string
	// Kind is the item's type: one of the Kind constants for a video item, or
	// another Jellyfin type (a library folder answers CollectionFolder) when
	// [Client.ItemsByID] is given such an id.
	Kind ItemKind
	// Path is the item's file or folder as the server sees it, or "" for a
	// folder item with no folder on disk, such as the season Jellyfin makes
	// for a series whose episode files sit in the series folder itself.
	Path string
	// Sources is nil from [Client.ItemsByName] and [Client.ItemsUnder], which
	// do not ask for them, and non-nil from [Client.ItemsByID]: empty for a
	// folder item such as a series or season.
	Sources []MediaSource
}

// MediaSource is one playable version of an item: a movie whose folder holds
// alternate versions (Film - 1080p.mkv, Film - 720p.mkv) is one item with a
// source per file.
type MediaSource struct {
	// ID is the version's own item id. [Client.ItemsByID] does not return an
	// alternate version by it: read the item by [Item.ID].
	ID      string
	Path    string
	Streams []MediaStream
}

// MediaStream is one stream of a media source: embedded in the file, or an
// external sidecar file.
type MediaStream struct {
	// Type is Video, Audio or Subtitle, among others.
	Type string
	// Language is as the server read it: an ISO 639-2 code, a lower-cased
	// tag such as pt-br, or "" for a tag it did not recognise, which then
	// appears in Title.
	Language     string
	Title        string
	DisplayTitle string
	Codec        string
	// Path is the sidecar's path for an external stream, "" for an embedded
	// one.
	Path string
	// Index orders the streams within one answer only: Jellyfin renumbers
	// them when a sidecar is added, so it is never a handle across reads.
	Index             int
	IsExternal        bool
	IsForced          bool
	IsHearingImpaired bool
}

type wireItems struct {
	Items *[]*wireItem `json:"Items"`
	Total *int         `json:"TotalRecordCount"`
}

type wireItem struct {
	ID       *string        `json:"Id"`
	Name     *string        `json:"Name"`
	Type     *string        `json:"Type"`
	Path     *string        `json:"Path"`
	IsFolder *bool          `json:"IsFolder"`
	Sources  *[]*wireSource `json:"MediaSources"`
}

type wireSource struct {
	ID      *string        `json:"Id"`
	Path    *string        `json:"Path"`
	Streams *[]*wireStream `json:"MediaStreams"`
}

type wireStream struct {
	Type              *string `json:"Type"`
	Index             *int    `json:"Index"`
	IsExternal        *bool   `json:"IsExternal"`
	IsForced          *bool   `json:"IsForced"`
	IsHearingImpaired *bool   `json:"IsHearingImpaired"`
	Language          string  `json:"Language"`
	Title             string  `json:"Title"`
	DisplayTitle      string  `json:"DisplayTitle"`
	Codec             string  `json:"Codec"`
	Path              string  `json:"Path"`
}

func (w *wireItem) item(withSources bool) (Item, bool) {
	if w == nil || w.ID == nil || !validID(*w.ID) || w.Name == nil || w.Type == nil || *w.Type == "" {
		return Item{}, false
	}
	folder := w.IsFolder != nil && *w.IsFolder
	it := Item{ID: *w.ID, Name: *w.Name, Kind: ItemKind(*w.Type)}
	if w.Path != nil {
		it.Path = *w.Path
	}
	if it.Path == "" && !folder {
		return Item{}, false
	}
	if !withSources {
		return it, true
	}
	var ok bool
	if it.Sources, ok = w.sources(folder); !ok {
		return Item{}, false
	}
	return it, true
}

func (w *wireItem) sources(folder bool) ([]MediaSource, bool) {
	// 12.4 omits MediaSources on a folder item even when asked; on any other
	// item its absence leaves the streams unknown.
	if w.Sources == nil {
		return []MediaSource{}, folder
	}
	out := make([]MediaSource, 0, len(*w.Sources))
	for _, ws := range *w.Sources {
		src, ok := ws.source()
		if !ok {
			return nil, false
		}
		out = append(out, src)
	}
	return out, true
}

func (w *wireSource) source() (MediaSource, bool) {
	if w == nil || w.ID == nil || *w.ID == "" || w.Path == nil || *w.Path == "" || w.Streams == nil {
		return MediaSource{}, false
	}
	src := MediaSource{ID: *w.ID, Path: *w.Path, Streams: make([]MediaStream, 0, len(*w.Streams))}
	for _, s := range *w.Streams {
		st, ok := s.stream()
		if !ok {
			return MediaSource{}, false
		}
		src.Streams = append(src.Streams, st)
	}
	return src, true
}

func (s *wireStream) stream() (MediaStream, bool) {
	if s == nil || s.Type == nil || *s.Type == "" || s.Index == nil || s.IsExternal == nil ||
		s.IsForced == nil || s.IsHearingImpaired == nil || (*s.IsExternal && s.Path == "") {
		return MediaStream{}, false
	}
	return MediaStream{
		Type: *s.Type, Language: s.Language, Title: s.Title, DisplayTitle: s.DisplayTitle, Codec: s.Codec,
		Path: s.Path, Index: *s.Index, IsExternal: *s.IsExternal, IsForced: *s.IsForced, IsHearingImpaired: *s.IsHearingImpaired,
	}, true
}

// ItemsByName runs Jellyfin's partial-name search (SearchTerm) under one
// library for kinds, all five Kind constants when none. It matches each item's
// own name, so an episode is found by its title. Every hit comes back
// unfiltered: Jellyfin ignores Path=. A search counts at most 100 candidates,
// so a count of 100 comes with a Capped *[ShortAnswerError]: list with
// [Client.ItemsUnder] instead. A name with no letter or digit is a
// *[ConfigError]; the rest is as [Client.ItemsUnder].
func (c *Client) ItemsByName(ctx context.Context, libraryID, name string, kinds ...ItemKind) ([]Item, error) {
	if !validID(libraryID) {
		return nil, &ConfigError{Input: "library id", Rule: idRule}
	}
	// Jellyfin 12.4 lists the whole library for a term with no letter or digit,
	// because GetCleanValue blanks every other character:
	// https://github.com/jellyfin/jellyfin/blob/v12.4/src/Jellyfin.Extensions/StringExtensions.cs
	if !utf8.ValidString(name) || !strings.ContainsFunc(name, isLetterOrDigit) {
		return nil, &ConfigError{Input: "item name", Rule: "it holds no letter or digit, or is not valid UTF-8"}
	}
	types, err := includeTypes(kinds)
	if err != nil {
		return nil, err
	}
	query := "Recursive=true&ParentId=" + libraryID + "&SearchTerm=" + queryEscape(name) +
		"&IncludeItemTypes=" + strings.Join(types, ",") + "&Fields=Path"
	return c.items(ctx, itemsRead{query: query, kinds: types, search: true})
}

// ItemsUnder lists every item of kinds, all five Kind constants when none,
// anywhere under parentID: a library's id ([Library.ItemID]) or a series' id,
// which reaches its episodes without their titles. A film or series in a
// collection is listed like any other. A virtual item, such as a
// missing episode with no file, is left out. A short answer is a
// *[ShortAnswerError], no count an *[UnusableAnswerError], an empty non-nil
// slice a counted zero, an unknown parent [ErrRejected] and a bad argument a
// *[ConfigError]. Any valid key may read. An answer over the body cap
// ([WithMaxBodyBytes], 4 MB, about 5,000 items) is a *[ResponseTooLargeError].
func (c *Client) ItemsUnder(ctx context.Context, parentID string, kinds ...ItemKind) ([]Item, error) {
	if !validID(parentID) {
		return nil, &ConfigError{Input: "parent id", Rule: idRule}
	}
	types, err := includeTypes(kinds)
	if err != nil {
		return nil, err
	}
	query := "Recursive=true&ParentId=" + parentID + "&IncludeItemTypes=" + strings.Join(types, ",") + "&Fields=Path"
	return c.items(ctx, itemsRead{query: query, kinds: types})
}

// isLetterOrDigit matches GetCleanValue's \p{L} and \p{N}; a combining mark,
// which Jellyfin strips first, is neither.
func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// includeTypes is the IncludeItemTypes list for kinds, each kind once.
func includeTypes(kinds []ItemKind) ([]string, error) {
	if len(kinds) == 0 {
		kinds = videoKinds
	}
	names := make([]string, 0, len(kinds))
	for _, k := range kinds {
		if !slices.Contains(videoKinds, k) {
			return nil, &ConfigError{Input: "item kind", Rule: "it is not Movie, Series, Season, Episode or Video"}
		}
		if !slices.Contains(names, string(k)) {
			names = append(names, string(k))
		}
	}
	return names, nil
}

// ItemsByID reads the items with ids, each once, with their media sources and
// streams. If TotalRecordCount equals the items read, a missing id is one the
// server does not hold, a virtual item such as a missing episode, an alternate
// version's [MediaSource.ID] or, asked with a user's session token, one that user
// cannot read or a show or season whose other folder's id is asked beside it; fewer
// come with a *[ShortAnswerError]. No count, or an unasked or repeated item, is
// an *[UnusableAnswerError], a malformed id a *[ConfigError]; no ids sends
// nothing. Any valid key may read. An answer over the body cap (about 15 KB a
// video item) is a *[ResponseTooLargeError]; send at most about 200 ids a call.
func (c *Client) ItemsByID(ctx context.Context, ids ...string) ([]Item, error) {
	asked := make(map[string]bool, len(ids))
	order := make([]string, 0, len(ids))
	for _, id := range ids {
		if !validID(id) {
			return nil, &ConfigError{Input: "item id", Rule: idRule}
		}
		if !asked[id] {
			asked[id] = true
			order = append(order, id)
		}
	}
	if len(order) == 0 {
		return []Item{}, nil
	}
	query := "Ids=" + strings.Join(order, ",") + "&Fields=MediaStreams,MediaSources,Path"
	return c.items(ctx, itemsRead{query: query, asked: asked, sources: true})
}

const itemsRoute = "/Items"

// searchCandidateCap is how many candidates Jellyfin 12.4's search providers
// return when the request sets no Limit, and so the most a search counts:
// https://github.com/jellyfin/jellyfin/blob/v12.4/Emby.Server.Implementations/Library/Search/SearchManager.cs#L272
const searchCandidateCap = 100

// itemsRead is one GET /Items read.
type itemsRead struct {
	asked   map[string]bool // when non-nil, the only ids the answer may hold
	kinds   []string        // when non-nil, the only types the answer may hold
	query   string
	sources bool
	search  bool
}

// items reads GET /Items and judges the answer against its count.
func (c *Client) items(ctx context.Context, r itemsRead) ([]Item, error) {
	// IsMissing=false is 12.4's IsVirtualItem filter. It leaves out a missing
	// episode a metadata plugin adds, whose lack of a file would make item
	// refuse the whole answer:
	// https://github.com/jellyfin/jellyfin/blob/v12.4/Jellyfin.Server.Implementations/Item/BaseItemRepository.TranslateQuery.cs#L1005
	//
	// CollapseBoxSetItems=false keeps the films and series of a collection. Without it
	// 12.4 answers the BoxSet in their place, and counts that: to an API key always, to a
	// user when the server groups films or shows into collections:
	// https://github.com/jellyfin/jellyfin/blob/v12.4/MediaBrowser.Controller/Entities/Folder.cs#L1303
	ep := endpoint{route: itemsRoute, query: r.query + "&IsMissing=false&CollapseBoxSetItems=false"}
	var wire *wireItems
	if err := c.do(ctx, http.MethodGet, ep, nil, isOK, &wire); err != nil {
		return nil, err
	}
	unusable := func(r UnusableReason) error {
		return &UnusableAnswerError{Method: http.MethodGet, Path: itemsRoute, Reason: r}
	}
	switch {
	case wire == nil || wire.Items == nil:
		return nil, unusable(ReasonNotList)
	case wire.Total == nil:
		return nil, unusable(ReasonNoCount)
	}
	read, total := len(*wire.Items), *wire.Total
	if read > total || (r.asked != nil && total > len(r.asked)) {
		return nil, unusable(ReasonCountMismatch)
	}
	items, reason := r.decode(*wire.Items)
	if reason != 0 {
		return nil, unusable(reason)
	}
	capped := r.search && total >= searchCandidateCap
	if read < total || capped {
		return items, &ShortAnswerError{Method: http.MethodGet, Path: itemsRoute, Read: read, Total: total, Capped: capped}
	}
	return items, nil
}

// decode turns the answer's rows into items, or names the Reason one is
// unusable: incomplete, of an id or a type nobody asked for, or sent twice.
func (r itemsRead) decode(rows []*wireItem) ([]Item, UnusableReason) {
	items := make([]Item, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, w := range rows {
		it, ok := w.item(r.sources)
		if !ok {
			return nil, ReasonIncompleteItem
		}
		if seen[it.ID] || (r.asked != nil && !r.asked[it.ID]) || (r.kinds != nil && !slices.Contains(r.kinds, string(it.Kind))) {
			return nil, ReasonUnaskedItem
		}
		seen[it.ID] = true
		items = append(items, it)
	}
	return items, 0
}

// RefreshItem sends POST /Items/{id}/Refresh, asking the server to re-read
// the item's files and sidecars now. It sends metadataRefreshMode=Default,
// without which Jellyfin 12.4 answers 204 and adds no new sidecar. Success is a
// 204 and means queued, so poll [Client.ItemsByID] under a deadline for the
// result. A refused answer is a *[StatusError], which errors.Is matches to
// [ErrNotFound] for an unknown id and to [httpclient.ErrForbidden] for a key
// without administrator rights. A malformed id is a *[ConfigError]. It is
// never retried.
func (c *Client) RefreshItem(ctx context.Context, id string) error {
	if !validID(id) {
		return &ConfigError{Input: "item id", Rule: idRule}
	}
	ep := endpoint{
		route: "/Items/{id}/Refresh",
		path:  "/Items/" + id + "/Refresh",
		query: "metadataRefreshMode=Default&imageRefreshMode=None&replaceAllMetadata=false&replaceAllImages=false",
	}
	return c.do(ctx, http.MethodPost, ep, nil, isNoContent, nil)
}

const idRule = "it is not a Jellyfin id: 32 lower-case hex digits"

// validID accepts the form Jellyfin 12.4 writes ids in. An id is sent
// unescaped in a path and in a comma-separated query, so this check is what
// keeps it from adding a path segment, a parameter or another id.
func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := range len(id) {
		if b := id[i]; (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

// queryEscape escapes a space as %20, the form the recordings sent, rather
// than url.QueryEscape's +.
func queryEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
