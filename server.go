package jellyapi

import (
	"context"
	"net/http"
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

// Identity reads GET /System/Info. An answer lacking the id, name or version,
// or naming an empty id or version, is an *UnusableAnswerError, so a caller
// pinning the server on first contact never stores an empty id. Any valid key
// may read it, an administrator's or not.
func (c *Client) Identity(ctx context.Context) (*Identity, error) {
	const route = "/System/Info"
	var w *wireIdentity
	if err := c.do(ctx, http.MethodGet, fixed(route), nil, isOK, &w); err != nil {
		return nil, err
	}
	if w == nil || w.ID == nil || *w.ID == "" || w.Name == nil || w.Version == nil || *w.Version == "" {
		return nil, &UnusableAnswerError{Method: http.MethodGet, Path: route, Reason: ReasonIncompleteIdentity}
	}
	return &Identity{ID: *w.ID, Name: *w.Name, Version: *w.Version}, nil
}
