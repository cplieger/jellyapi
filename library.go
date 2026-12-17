package jellyapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"unicode/utf8"
)

// Library is one library ("virtual folder") from GET /Library/VirtualFolders.
type Library struct {
	Name string
	// CollectionType is the library's content type: movies, tvshows, music,
	// musicvideos, homevideos, boxsets, books or mixed; "" when unset.
	CollectionType string
	// ItemID is the answer's ItemId (12.4 sends a null Id), the libraryID
	// [Client.ItemsByName] and the parentID [Client.ItemsUnder] take.
	ItemID string
	// Locations are the library's folders as the server sees them, which
	// in a container is the container's mount path, not the host's.
	Locations []string
}

type wireLibrary struct {
	Name           *string   `json:"Name"`
	ItemID         *string   `json:"ItemId"`
	Locations      *[]string `json:"Locations"`
	CollectionType string    `json:"CollectionType"`
}

func (w *wireLibrary) library() (Library, bool) {
	if w == nil || w.Name == nil || w.ItemID == nil || !validID(*w.ItemID) || w.Locations == nil {
		return Library{}, false
	}
	if slices.Contains(*w.Locations, "") {
		return Library{}, false
	}
	return Library{Name: *w.Name, CollectionType: w.CollectionType, ItemID: *w.ItemID, Locations: *w.Locations}, true
}

// Libraries reads GET /Library/VirtualFolders, which needs an administrator's
// key: a valid key without administrator rights is refused with
// [httpclient.ErrForbidden]. A server with no library
// answers an empty, non-nil slice, and a library with no folder an empty,
// non-nil Locations; a null answer, a null library, or one lacking its name,
// id or folder list or holding an empty folder path is an
// *[UnusableAnswerError].
func (c *Client) Libraries(ctx context.Context) ([]Library, error) {
	const route = "/Library/VirtualFolders"
	var wire *[]*wireLibrary
	if err := c.do(ctx, http.MethodGet, fixed(route), nil, isOK, &wire); err != nil {
		return nil, err
	}
	if wire == nil {
		return nil, &UnusableAnswerError{Method: http.MethodGet, Path: route, Reason: ReasonNotList}
	}
	libs := make([]Library, 0, len(*wire))
	for _, w := range *wire {
		lib, ok := w.library()
		if !ok {
			return nil, &UnusableAnswerError{Method: http.MethodGet, Path: route, Reason: ReasonIncompleteLibrary}
		}
		libs = append(libs, lib)
	}
	return libs, nil
}

// UpdateType says how a path changed.
type UpdateType string

// The update types Jellyfin's API documents. The zero UpdateType is none of
// them and is refused.
const (
	UpdateCreated  UpdateType = "Created"
	UpdateModified UpdateType = "Modified"
	UpdateDeleted  UpdateType = "Deleted"
)

// MediaUpdate is one changed path to report.
type MediaUpdate struct {
	// Path is the changed file or folder as the server sees it (its
	// container path when it runs in one).
	Path string     `json:"Path"`
	Type UpdateType `json:"UpdateType"`
}

// ReportMediaUpdated sends POST /Library/Media/Updated, asking the server to
// rescan the libraries holding each path. Any valid key may send it. Success
// is a 204, which Jellyfin sends for any path, one outside every library
// included: the report was accepted, never that a library changed; any other
// status is a *[StatusError]. Jellyfin 12.4 ignores Type. An empty or
// non-UTF-8 Path or a Type outside the three constants is a *[ConfigError]
// before sending, and an empty list sends nothing. It is never retried.
func (c *Client) ReportMediaUpdated(ctx context.Context, updates []MediaUpdate) error {
	const route = "/Library/Media/Updated"
	if len(updates) == 0 {
		return nil
	}
	for i, u := range updates {
		if rule := u.brokenRule(); rule != "" {
			return &ConfigError{Input: fmt.Sprintf("media update %d", i), Rule: rule}
		}
	}
	// Marshal cannot fail on a struct of strings.
	body, _ := json.Marshal(struct {
		Updates []MediaUpdate `json:"Updates"`
	}{updates})
	return c.do(ctx, http.MethodPost, fixed(route), body, isNoContent, nil)
}

// brokenRule names the rule u breaks, or "" when it breaks none.
func (u MediaUpdate) brokenRule() string {
	switch {
	case u.Path == "":
		return "the path is empty"
	case !utf8.ValidString(u.Path):
		return "the path is not valid UTF-8, which JSON cannot carry unchanged"
	}
	switch u.Type {
	case UpdateCreated, UpdateModified, UpdateDeleted:
		return ""
	}
	return "the update type is not Created, Modified or Deleted"
}
