package jellyapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/cplieger/go/httpclient/v2"
)

var (
	// ErrNotFound is a 404: the server, or whatever answered at the base URL,
	// does not serve the route, or holds no item with the id a route names.
	// A wrong base URL path answers this way only from a server with no base
	// URL setting; one with the setting redirects a path outside it, which is
	// a *StatusError with a 3xx Code.
	ErrNotFound = errors.New("jellyfin does not serve this route or holds no such item")
	// ErrRejected is a 4xx other than 401, 403 and 404: the server refused the
	// request itself.
	ErrRejected = errors.New("jellyfin rejected the request")
)

var (
	_ httpclient.Transient = (*StatusError)(nil)
	_ httpclient.Transient = (*TransportError)(nil)
	_ httpclient.Transient = (*ResponseTooLargeError)(nil)
	_ httpclient.Transient = (*UnusableAnswerError)(nil)
	_ httpclient.Transient = (*ConfigError)(nil)
	_ httpclient.Transient = (*ShortAnswerError)(nil)
)

// StatusError is an answer whose status the call does not accept, after any
// retries are spent. errors.Is matches it against httpclient's class sentinels
// as [httpclient.StatusError.Is] does, against [ErrNotFound] for 404 and
// against [ErrRejected] for any other 4xx but 401 and 403.
type StatusError struct {
	Method string
	// Path is the route the call sent, which never holds the API key.
	Path string
	Code int
}

// Error renders the code and Go's text for it, never the reason phrase the
// answering server wrote.
func (e *StatusError) Error() string {
	msg := "jellyfin " + e.Method + " " + e.Path + ": " + strconv.Itoa(e.Code)
	if text := http.StatusText(e.Code); text != "" {
		msg += " " + text
	}
	return msg
}

// Is reports what [httpclient.StatusError.Is] reports for Code.
func (e *StatusError) Is(target error) bool {
	se := httpclient.StatusError{Code: e.Code}
	return se.Is(target)
}

// Unwrap returns [ErrNotFound] or [ErrRejected] for Code, or nil when neither
// covers it.
func (e *StatusError) Unwrap() error {
	switch {
	case e.Code == http.StatusNotFound:
		return ErrNotFound
	case e.Code >= 400 && e.Code < 500 && e.Code != http.StatusUnauthorized && e.Code != http.StatusForbidden:
		return ErrRejected
	}
	return nil
}

// IsTransient reports what [httpclient.StatusError.IsTransient] reports for
// Code.
func (e *StatusError) IsTransient() bool {
	se := httpclient.StatusError{Code: e.Code}
	return se.IsTransient()
}

// TransportError is a request that got no complete answer: the connection
// failed, the transfer was cut short or the context ended. It renders the
// method, the route, the [httpclient.Cause] and the context error or
// io.ErrUnexpectedEOF that ended the request, never the server's address.
type TransportError struct {
	ended  error
	chain  error
	Method string
	// Path is the route the call sent, which never holds the API key.
	Path      string
	Cause     httpclient.Cause
	transient bool
}

var errTransportFailure = errors.New("transport failure")

// newTransportError keeps only the cause class, the transience and a fixed
// sentinel of err: the rest of its chain names the dialed address. live is
// whether the call's own context, the caller's with WithTimeout's budget, had
// not ended when err came back.
func newTransportError(method, route string, err error, live bool) *TransportError {
	e := &TransportError{Method: method, Path: route}
	for _, s := range []error{context.Canceled, context.DeadlineExceeded, io.ErrUnexpectedEOF} {
		if errors.Is(err, s) {
			e.ended = s
			break
		}
	}
	// A lone deadline under a live call context bounded one attempt (an
	// http.Client.Timeout), which httpclient cannot tell from the caller's. Its
	// mark goes beside err, so a verdict err declares still wins.
	if live && e.ended == context.DeadlineExceeded && lone(err) {
		err = errors.Join(httpclient.AttemptTimeout(e.ended), err)
	}
	e.Cause = httpclient.CauseOf(err)
	e.transient = live && httpclient.IsTransient(err)
	e.chain = e.ended
	if live && httpclient.IsAttemptTimeout(err) {
		e.chain = httpclient.AttemptTimeout(cmp.Or(e.ended, errTransportFailure))
	}
	// Permanent goes over a mark that lost, as over err's own veto, so the
	// chain read without e's own verdict carries the veto too.
	if httpclient.IsPermanent(err) || (httpclient.IsAttemptTimeout(e.chain) && !e.transient) {
		e.chain = httpclient.Permanent(cmp.Or(e.chain, errTransportFailure))
	}
	return e
}

// lone reports a failure with no attempt mark and no join, whose other
// branches a deadline in one of them does not speak for.
func lone(err error) bool {
	return !httpclient.IsAttemptTimeout(err) && !errors.As(err, new(interface{ Unwrap() []error }))
}

func (e *TransportError) Error() string {
	msg := fmt.Sprintf("jellyfin %s %s: request failed: %s", e.Method, e.Path, e.Cause)
	if e.ended != nil {
		msg += ": " + e.ended.Error()
	}
	return msg
}

// Unwrap returns the first of context.Canceled, context.DeadlineExceeded and
// io.ErrUnexpectedEOF the failure matches, else a fixed stand-in when a mark
// follows, else nil. It carries httpclient's AttemptTimeout mark when the
// call's context was live and the failure held one or was a lone deadline,
// and httpclient's Permanent mark over that mark when the failure is not
// transient, or over the chain when the failure was marked permanent.
func (e *TransportError) Unwrap() error { return e.chain }

// IsTransient reports whether a new call is worth trying: false once the
// call's own context had ended, else [httpclient.IsTransient] of the failure,
// with a lone deadline read as one attempt's bound.
func (e *TransportError) IsTransient() bool { return e.transient }

// ResponseTooLargeError is an answer whose body exceeds the read cap
// ([WithMaxBodyBytes]). The body is discarded, never decoded cut.
type ResponseTooLargeError struct {
	Method string
	// Path is the route the call sent, which never holds the API key.
	Path  string
	Limit int64
}

func (e *ResponseTooLargeError) Error() string {
	return fmt.Sprintf("jellyfin %s %s: response exceeds %d-byte limit", e.Method, e.Path, e.Limit)
}

// IsTransient is false: the server writes the same answer again.
func (*ResponseTooLargeError) IsTransient() bool { return false }

// Reason says why an accepted answer is unusable.
type Reason int

// The reasons an [UnusableAnswerError] carries.
const (
	// ReasonEmpty is a body that is empty or whitespace alone.
	ReasonEmpty Reason = iota + 1
	// ReasonTrailingData is a body holding data after its JSON value.
	ReasonTrailingData
	// ReasonNotJSON is a body that is not the JSON the route answers: an HTML
	// page, a value cut short, or a value of another shape.
	ReasonNotJSON
	// ReasonIncompleteIdentity is a server-info answer lacking the server's
	// id, name or version.
	ReasonIncompleteIdentity
	// ReasonNotList is an answer whose list is null or missing.
	ReasonNotList
	// ReasonIncompleteLibrary is a library answer holding a null library, one
	// lacking its name, a well-formed id or its folder list, or one holding an
	// empty folder path.
	ReasonIncompleteLibrary
	// ReasonNoCount is an item listing with no TotalRecordCount, so whether
	// it holds every match is unknown.
	ReasonNoCount
	// ReasonCountMismatch is an item listing holding more items than its
	// count, or counting more items than the ids asked.
	ReasonCountMismatch
	// ReasonIncompleteItem is an item lacking a well-formed id, its name or
	// type, a non-folder item lacking its path, or one whose media sources or
	// streams lack the fields they are read by.
	ReasonIncompleteItem
	// ReasonUnaskedItem is an item whose id was not asked for, or one sent
	// twice.
	ReasonUnaskedItem
)

func (r Reason) String() string {
	switch r {
	case ReasonEmpty:
		return "the body carries no JSON value"
	case ReasonTrailingData:
		return "the body carries data after its JSON value"
	case ReasonNotJSON:
		return "the body is not the JSON this route answers"
	case ReasonIncompleteIdentity:
		return "the answer lacks the server's id, name or version"
	case ReasonNotList:
		return "the answer's list is null or missing"
	case ReasonIncompleteLibrary:
		return "a library lacks its name, id or folder list, or holds an empty folder path"
	case ReasonNoCount:
		return "the item listing carries no record count"
	case ReasonCountMismatch:
		return "the item listing's count disagrees with its items"
	case ReasonIncompleteItem:
		return "an item lacks a field it is read by"
	case ReasonUnaskedItem:
		return "the answer holds an item that was not asked for"
	}
	return "the answer is unusable"
}

// UnusableAnswerError is a 200 that no Jellyfin server writes for the route:
// what a wrong base URL, a non-Jellyfin origin or a proxy answers.
type UnusableAnswerError struct {
	Method string
	// Path is the route the call sent, which never holds the API key.
	Path   string
	Reason Reason
}

func (e *UnusableAnswerError) Error() string {
	return fmt.Sprintf("jellyfin %s %s: unusable answer: %s", e.Method, e.Path, e.Reason)
}

// IsTransient is false: the server writes the same answer again.
func (*UnusableAnswerError) IsTransient() bool { return false }

// ShortAnswerError is an item listing that may not hold every match: fewer
// items than its TotalRecordCount, or a name search that reached Jellyfin's
// 100-candidate limit (Capped), whose count then stops at that limit too. The
// call returns the items read beside it, and an item missing from them is not
// known to be absent.
type ShortAnswerError struct {
	Method string
	// Path is the route the call sent, which never holds a caller value.
	Path   string
	Read   int
	Total  int
	Capped bool
}

func (e *ShortAnswerError) Error() string {
	if e.Capped {
		return fmt.Sprintf("jellyfin %s %s: short answer: the search stopped at %d candidates", e.Method, e.Path, e.Total)
	}
	return fmt.Sprintf("jellyfin %s %s: short answer: %d of %d items", e.Method, e.Path, e.Read, e.Total)
}

// IsTransient is false: both recorded causes, a row limit and the search's
// candidate limit, answer the same again.
func (*ShortAnswerError) IsTransient() bool { return false }

// ConfigError is a refusal before anything is sent: [New] refusing its base
// URL, key, CA or transport, or a call refusing its arguments. It names the
// input and the rule it breaks, never the value.
type ConfigError struct {
	Input string
	Rule  string
}

func (e *ConfigError) Error() string {
	return "jellyapi: invalid " + e.Input + ": " + e.Rule
}

// IsTransient is false: the same input is refused again.
func (*ConfigError) IsTransient() bool { return false }
