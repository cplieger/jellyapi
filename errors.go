package jellyapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/cplieger/go/httpclient/v2"
)

var (
	// ErrNotFound is a 404: the server, or whatever answered at the base URL,
	// does not serve the route, or holds no item with the id a route names.
	// A wrong base URL path answers this way only from a server with no base
	// URL setting; one with the setting redirects a path outside it, which is
	// a *StatusError with a 3xx Code.
	ErrNotFound = errors.New("jellyapi: the server does not serve this route or holds no such item")
	// ErrRejected is a 4xx other than 401, 403 and 404: the server refused the
	// request itself.
	ErrRejected = errors.New("jellyapi: the server rejected the request")
	// ErrConfig is what every refusal of [New] matches: the program or its
	// settings gave it something no client can be built from. The *ConfigError
	// names the input.
	ErrConfig = errors.New("jellyapi: invalid configuration")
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
	// RetryAfter is how long the server asks to wait, at most [httpclient.RetryAfterCap]; 0
	// when it does not say.
	RetryAfter time.Duration
}

// Describe is the status in one plain sentence, which [httpclient.Describe] finds.
func (e *StatusError) Describe() string { return httpclient.NewStatusError(e.Code, 0).Describe() }

// Error renders the code and Go's text for it, never the reason phrase the
// answering server wrote.
func (e *StatusError) Error() string {
	msg := "jellyapi: " + e.Method + " " + e.Path + ": " + strconv.Itoa(e.Code)
	if text := http.StatusText(e.Code); text != "" {
		msg += " " + text
	}
	if e.kind() == KindRedirect {
		msg += ": the server sends you on to another address, which jellyapi does not follow; check the address, its path and any sign-in page in front of it"
	}
	return msg
}

var _ httpclient.RetryAfterHint = (*StatusError)(nil)

// RetryAfterHint is RetryAfter, for httpclient's retry loops.
func (e *StatusError) RetryAfterHint() time.Duration { return e.RetryAfter }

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
// method, the route and Describe, never the server's address.
type TransportError struct {
	chain  error
	Method string
	// Path is the route the call sent, which never holds the API key.
	Path      string
	Cause     httpclient.Cause
	matched   [len(transportEnds)]bool
	transient bool
	unsent    bool   // as httpclient.Unsent proves
	said      string // httpclient.Describe of the failure
	word      string // httpclient.CauseWord of the failure
}

var (
	errTransportFailure = errors.New("transport failure")
	// transportEnds are the values a *TransportError matches when its
	// failure does.
	transportEnds = [...]error{context.Canceled, context.DeadlineExceeded, io.ErrUnexpectedEOF}
)

// newTransportError keeps only the cause class, the transience, the sentinels
// and the marks of err, as httpclient's log-safe view of err answers them: the
// rest of its chain names the dialed address. live is whether the caller's
// context had not ended when err came back.
func newTransportError(method, route string, err error, live bool) *TransportError {
	// One bounded read: an app's error tree can be endless, or answer a second
	// walk differently.
	err = httpclient.LogSafeError(err)
	e := &TransportError{Method: method, Path: route, Cause: httpclient.CauseOf(err), transient: live && httpclient.IsTransient(err), unsent: httpclient.Unsent(err), said: httpclient.Describe(err), word: httpclient.CauseWord(err)}
	for i, s := range transportEnds {
		e.matched[i] = errors.Is(err, s)
	}
	if live && httpclient.IsAttemptTimeout(err) {
		e.chain = httpclient.AttemptTimeout(errTransportFailure)
	}
	if httpclient.IsPermanent(err) {
		e.chain = httpclient.Permanent(cmp.Or(e.chain, errTransportFailure))
	}
	return e
}

func (e *TransportError) Error() string {
	return fmt.Sprintf("jellyapi: %s %s: %s", e.Method, e.Path, e.Describe())
}

// Describe is the failure in one plain sentence, as [httpclient.Describe] words it. An
// error of your own making has the sentence of its Cause.
func (e *TransportError) Describe() string { return cmp.Or(e.said, e.Cause.Describe()) }

// CauseWord is the short word for a log line, which [httpclient.CauseWord] finds, such as
// "refused"; "" when no cause is known.
func (e *TransportError) CauseWord() string {
	if e.word == "" && e.Cause != httpclient.CauseUnknown {
		return e.Cause.String() // an error of your own making
	}
	return e.word
}

// Is reports whether the failure matched target, one of context.Canceled,
// context.DeadlineExceeded and io.ErrUnexpectedEOF.
func (e *TransportError) Is(target error) bool {
	for i, s := range transportEnds {
		if e.matched[i] && target == s {
			return true
		}
	}
	return false
}

// Unwrap returns the marks the failure carried over a fixed error, or nil when
// it kept neither: httpclient's Permanent mark, and its AttemptTimeout mark
// only while the caller's context was live. So httpclient reads e as e reports
// itself.
func (e *TransportError) Unwrap() error { return e.chain }

// IsTransient reports whether a new call is worth trying: false once the
// caller's context had ended, true when [WithTimeout]'s ceiling ended the call,
// else [httpclient.IsTransient] of the failure. After RefreshItem or
// ReportMediaUpdated it does not say that the server did nothing.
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
	return fmt.Sprintf("jellyapi: %s %s: response exceeds %d-byte limit", e.Method, e.Path, e.Limit)
}

// IsTransient is false: the server writes the same answer again.
func (*ResponseTooLargeError) IsTransient() bool { return false }

// UnusableReason says why an accepted answer is unusable.
type UnusableReason int

// The reasons an [UnusableAnswerError] carries.
const (
	// ReasonEmpty is a body that is empty or whitespace alone.
	ReasonEmpty UnusableReason = iota + 1
	// ReasonTrailingData is a body holding data after its JSON value.
	ReasonTrailingData
	// ReasonNotJSON is a body that is not the JSON the route answers: an HTML page, or a
	// value of another shape, such as a list in place of an object.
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
	// ReasonUnaskedItem is an item whose id or type was not asked for, or one sent
	// twice.
	ReasonUnaskedItem
	// ReasonDamaged is the JSON the route answers, broken off or with a field of another
	// type.
	ReasonDamaged
)

var unusableWords = [...]struct{ word, text string }{
	ReasonEmpty:              {"empty", "the body carries no JSON value"},
	ReasonTrailingData:       {"trailing_data", "the body carries data after its JSON value"},
	ReasonNotJSON:            {"not_json", "the body is not the JSON this route answers"},
	ReasonIncompleteIdentity: {"incomplete_identity", "the answer lacks the server's id, name or version"},
	ReasonNotList:            {"not_list", "the answer's list is null or missing"},
	ReasonIncompleteLibrary:  {"incomplete_library", "a library lacks its name, id or folder list, or holds an empty folder path"},
	ReasonNoCount:            {"no_count", "the item listing carries no record count"},
	ReasonCountMismatch:      {"count_mismatch", "the item listing's count disagrees with its items"},
	ReasonIncompleteItem:     {"incomplete_item", "an item lacks a field it is read by"},
	ReasonUnaskedItem:        {"unasked_item", "the answer holds an item that was not asked for"},
	ReasonDamaged:            {"damaged", "the JSON breaks off or holds a field of another type"},
}

func (r UnusableReason) known() bool { return r > 0 && int(r) < len(unusableWords) }

// String is the reason's word for a log field, such as "not_json".
func (r UnusableReason) String() string {
	if !r.known() {
		return "UnusableReason(" + strconv.Itoa(int(r)) + ")"
	}
	return unusableWords[r].word
}

// UnusableAnswerError is a 200 this library cannot use: what a wrong base URL, a
// non-Jellyfin origin or a proxy answers, or a listing that does not hold what was
// asked for.
type UnusableAnswerError struct {
	Method string
	// Path is the route the call sent, which never holds the API key.
	Path   string
	Reason UnusableReason
}

func (e *UnusableAnswerError) Error() string {
	msg := "jellyapi: " + e.Method + " " + e.Path + ": unusable answer"
	if e.Reason.known() {
		msg += ": " + unusableWords[e.Reason].text
	}
	return msg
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
		return fmt.Sprintf("jellyapi: %s %s: short answer: the search stopped at %d candidates", e.Method, e.Path, e.Total)
	}
	return fmt.Sprintf("jellyapi: %s %s: short answer: %d of %d items", e.Method, e.Path, e.Read, e.Total)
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
	cause error
	setup bool // refused by New
}

// Unwrap is the *[httpclient.BaseURLError] of an address New refused, whose Reason is one
// word, and nil for any other input.
func (e *ConfigError) Unwrap() error { return e.cause }

// Is matches [ErrConfig] when New refused the input.
func (e *ConfigError) Is(target error) bool { return e.setup && target == ErrConfig }

func (e *ConfigError) Error() string {
	return "jellyapi: invalid " + e.Input + ": " + e.Rule
}

// IsTransient is false: the same input is refused again.
func (*ConfigError) IsTransient() bool { return false }
