package jellyapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/cplieger/go/httpclient/v2"
)

// ErrorKind is the class of a failed call: what the caller can do about it.
type ErrorKind int

// The kinds KindOf reports.
const (
	KindUnknown        ErrorKind = iota // nil, or an error no other kind names, such as a [ConfigError]
	KindOutcomeUnknown                  // RefreshItem or ReportMediaUpdated got no clear answer, so the server may have taken it; repeating either only does the work again
	KindNotSent                         // RefreshItem or ReportMediaUpdated found no connection, so the server got nothing
	KindCanceled                        // the caller canceled the call
	KindNotAPI                          // something else than Jellyfin answers at this address
	KindRedirect                        // the server redirects, as it does outside its base URL path
	KindRefused                         // a status no kind below names, a 404 among them, which nothing marks as Jellyfin's own
	KindUnauthorized                    // 401, which a sign-in proxy can answer too, as each status below
	KindForbidden                       // 403
	KindRateLimited                     // 429
	KindTransient                       // another status that a later call can get past, such as 503
	KindBadAnswer                       // the answer is incomplete, damaged or over its cap
	KindNoAnswer                        // the server gave no whole answer: a connection that failed or broke off, a proxy that refused, a deadline
)

var kindWords = [...]string{
	"unknown", "outcome_unknown", "not_sent", "canceled", "not_api", "redirect", "refused", "unauthorized",
	"forbidden", "rate_limited", "transient", "bad_answer", "no_answer",
}

// String is the kind's word for a log field, such as "no_answer".
func (k ErrorKind) String() string {
	if k < 0 || int(k) >= len(kindWords) {
		return "ErrorKind(" + strconv.Itoa(int(k)) + ")"
	}
	return kindWords[k]
}

// KindOf is err's kind. The error's own type holds the details.
func KindOf(err error) ErrorKind {
	if e, ok := errors.AsType[*TransportError](err); ok {
		return e.kind()
	}
	if e, ok := errors.AsType[*StatusError](err); ok {
		return e.kind()
	}
	if e, ok := errors.AsType[*UnusableAnswerError](err); ok {
		switch e.Reason {
		case ReasonEmpty, ReasonTrailingData, ReasonNotJSON, ReasonIncompleteIdentity:
			return KindNotAPI
		}
		return KindBadAnswer
	}
	_, short := errors.AsType[*ShortAnswerError](err)
	_, large := errors.AsType[*ResponseTooLargeError](err)
	switch {
	case short, large:
		return KindBadAnswer
	case errors.Is(err, context.Canceled):
		return KindCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return KindNoAnswer
	}
	return KindUnknown
}

func (e *TransportError) kind() ErrorKind {
	write := e.Method != http.MethodGet
	switch {
	case write && (e.Cause == httpclient.CauseDNS || e.Cause == httpclient.CauseRefused): // a TLS failure can come after the request
		return KindNotSent
	case write:
		return KindOutcomeUnknown
	case errors.Is(e, context.Canceled):
		return KindCanceled
	}
	return KindNoAnswer
}

func (e *StatusError) kind() ErrorKind {
	if e.Method != http.MethodGet {
		switch e.Code { // from a proxy that may have passed the call on, 520 and 524 from Cloudflare's
		case http.StatusBadGateway, http.StatusGatewayTimeout, 520, 524:
			return KindOutcomeUnknown
		}
		if e.Code < 300 {
			return KindOutcomeUnknown // a page in place of Jellyfin's 204
		}
	}
	switch {
	case e.Code == http.StatusUnauthorized:
		return KindUnauthorized
	case e.Code == http.StatusForbidden:
		return KindForbidden
	case e.Code == http.StatusTooManyRequests:
		return KindRateLimited
	case httpclient.IsRetryableStatus(e.Code):
		return KindTransient
	case e.Code >= 300 && e.Code < 400 && e.Code != http.StatusNotModified:
		return KindRedirect
	}
	return KindRefused
}
