package jellyapi

import (
	"context"

	"github.com/cplieger/go/outbound/rest"
)

// Identity is the server's identity from GET /System/Info.
type Identity struct {
	// ID is the server's stable id; it pins which server answered.
	ID string
	// Name is the server name set in its dashboard.
	Name    string
	Version string
}

type wireIdentity struct {
	ID      *string `json:"Id"`
	Name    *string `json:"ServerName"`
	Version *string `json:"Version"`
}

var noIdentity = flaw{text: "the server's id, name or version is missing"}

// Identity reads GET /System/Info. An answer lacking the id, name or version,
// or naming an empty id or version, is an *[rest.AnswerError], so a caller
// pinning the server on first contact never stores an empty id. Any valid key
// may read it, an administrator's or not.
func (c *Client) Identity(ctx context.Context) (*Identity, error) {
	r := rest.Request{Route: "/System/Info"}
	var w *wireIdentity
	if err := c.server.Do(ctx, r, &w); err != nil {
		return nil, err
	}
	if w == nil || w.ID == nil || *w.ID == "" || w.Name == nil || w.Version == nil || *w.Version == "" {
		return nil, unusable(r, noIdentity)
	}
	return &Identity{ID: *w.ID, Name: *w.Name, Version: *w.Version}, nil
}
