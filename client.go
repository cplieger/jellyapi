package jellyapi

import (
	"context"
	"fmt"
	"net/http"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
)

// Client is a Jellyfin API client for one address and API key. It is safe for
// concurrent use. Make it with [New].
type Client struct {
	server *rest.Service
}

// New is the Jellyfin server at address: http or https, with the path of its
// base URL setting, such as /jellyfin, if it has one. A refused address is
// [rest.ErrAddress] and a refused key [ErrKey]; neither error repeats what it
// refuses.
//
// client carries the requests, such as httpclient.New(30*time.Second), and
// bounds one try; put the budget of a whole call on its context. It must not
// try again by itself. opts change how a read is tried again, three times
// unless they say so. A write is sent once.
func New(address string, key masked.Secret, client *http.Client, opts ...httpclient.Option) (*Client, error) {
	if err := checkKey(key.Reveal()); err != nil {
		return nil, err
	}
	header := masked.NewSecret(`MediaBrowser Token="` + key.Reveal() + `"`)
	server, err := rest.New(address, client, func(r *http.Request) { r.Header.Set("Authorization", header.Reveal()) })
	if err != nil {
		return nil, err
	}
	server.Retry = opts
	return &Client{server: server}, nil
}

// Unencrypted reports whether the key crosses a network in the clear: http to
// anything but this machine or a container beside it. Say so once in the log.
func (c *Client) Unencrypted() bool { return c.server.Unencrypted() }

// checkKey refuses a key that would break out of the quoted header value or
// that no Jellyfin key can be.
func checkKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w is empty", ErrKey)
	}
	for i := range len(key) {
		if b := key[i]; b < 0x21 || b > 0x7e || b == '"' || b == '\\' {
			return fmt.Errorf("%w holds a space, a quote, a backslash or a character that cannot be printed", ErrKey)
		}
	}
	return nil
}

var notJellyfin = flaw{text: "it holds something where Jellyfin sends nothing; is the address right?"}

// write sends a request Jellyfin answers with nothing, a 204. Anything that
// comes back is another program's, such as a proxy's sign-in page.
func (c *Client) write(ctx context.Context, r rest.Request) error {
	r.Method = http.MethodPost
	var said []byte
	if err := c.server.Do(ctx, r, &said); err != nil {
		return err
	}
	if len(said) > 0 {
		return unusable(r, notJellyfin)
	}
	return nil
}
