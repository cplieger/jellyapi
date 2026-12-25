package jellyapi

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"

	"github.com/cplieger/go/outbound/rest"
)

var (
	// ErrKey is a key [New] does not take. The text around it says why and
	// never repeats it.
	ErrKey = errors.New("the API key")
	// ErrArgument is an argument a call does not take, so nothing was sent.
	// The text around it names the argument and the rule, never the value.
	ErrArgument = errors.New("not a valid argument")
)

func refuse(argument, rule string) error {
	return fmt.Errorf("%w: %s %s", ErrArgument, argument, rule)
}

// flaw is what makes an answer unusable although it is JSON of the right shape:
// nothing a Jellyfin server writes, such as an item without an id.
type flaw struct{ field, text string }

func unusable(r rest.Request, f flaw) error {
	return fmt.Errorf("%s %s: %w", cmp.Or(r.Method, http.MethodGet), r.Route, rest.NewAnswerError(f.field, f.text))
}

// ShortAnswerError is a list of items that may lack some: fewer than the server
// counts, or a search by name that reached Jellyfin's 100 candidates (Capped),
// where the count stops too. The call returns the items it read beside it, and
// an item missing from them is not known to be absent.
type ShortAnswerError struct {
	Read   int
	Total  int
	Capped bool
}

func (e *ShortAnswerError) Error() string {
	if e.Capped {
		return fmt.Sprintf("the search stopped at %d candidates", e.Total)
	}
	return fmt.Sprintf("the answer holds %d of %d items", e.Read, e.Total)
}
