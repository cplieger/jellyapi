# Errors and retries

This page lists the errors jellyapi returns and when it retries a request, for developers writing code that handles a failed call.

## Error types

- A refused answer is a `*StatusError`. `errors.Is(err, target)` matches it to httpclient's class sentinels as it matches httpclient's own `*StatusError`: `httpclient.ErrUnauthorized` for a 401, `httpclient.ErrForbidden` for a 403, `httpclient.ErrRateLimited` for a 429 and `httpclient.ErrServerError` for any status of 500 or above. `RetryAfter` is how long the server asks to wait, at most 60 seconds, and 0 when it does not say.
- `errors.Is` also matches a `*StatusError` to jellyapi's own `ErrNotFound` for a 404, and to `ErrRejected` for any other 4xx except 401 and 403. A 429 matches both `ErrRejected` and `httpclient.ErrRateLimited`.
- `RefreshItem` and `ReportMediaUpdated` succeed only on Jellyfin's `204`. Any other answer is a `*StatusError`, a `200` sign-in page from a proxy included.
- A request that got no complete answer is a `*TransportError` that says why in one plain sentence (`Describe`) and names its `Cause`. A refused connection, a cut transfer and an ended context are examples. `errors.Is` still matches each of `context.Canceled`, `context.DeadlineExceeded` and `io.ErrUnexpectedEOF` that the failure matched, as httpclient's log-safe view of it keeps them: a match wrapped very deeply can be dropped. Read the cause from `Cause`.
- Once your context has ended, by its deadline or because you canceled it, a `*TransportError` is not transient and carries no `AttemptTimeout` mark. When your context has no deadline and the budget of `WithTimeout` ends the call instead, the error is transient and carries the mark, because the server may answer the next call. Wait before you repeat it.
- While your context is still live, any other `*TransportError` answers as httpclient reads the failure. `IsTransient` reports `httpclient.IsTransient` of the failure, `httpclient.IsAttemptTimeout` reports the `AttemptTimeout` mark only when the failure carried one, and `httpclient.IsPermanent` reports the `Permanent` mark only when the failure carried one. `httpclient.IsTransient` agrees with `IsTransient` in every case.
- The `Timeout` of a client you pass with `WithHTTPClient` ends a call as the budget of `WithTimeout` does: the error is transient and carries the `AttemptTimeout` mark. The built-in transport's 15-second wait for response headers does the same.
- An answer that stops coming in the middle ends after 30 seconds without a byte on the built-in transport, with a transient error. A long answer that keeps coming is not cut.
- httpclient reads two kinds of deadline as your context's own, so they are final until marked: the `context.DeadlineExceeded` value itself, and a network error reporting it. The built-in transport marks its own bound on a dial, so such a failure can be transient. Mark a bound that your own transport or `WithProxy` function sets with `httpclient.AttemptTimeout`. An error that reports a timeout and matches `context.DeadlineExceeded` only through its `Is` method, as net/http's own do, can be transient. httpclient's [timeouts page](https://github.com/cplieger/go/blob/dev/httpclient/docs/timeouts.md#how-httpclient-tells-them-apart) explains how it tells them apart.
- A 200 that jellyapi cannot use is an `*UnusableAnswerError` naming its `Reason`, an `UnusableReason`. Log `Reason.String()`, a word such as `not_json`, because a JSON log handler writes the bare value as a number. A wrong base URL or a proxy answers most of them. An HTML page, an empty body, a server-info answer with no id and a library with no folder list are examples.
- An answer over the body cap is a `*ResponseTooLargeError`.
- An item listing holding fewer items than its record count, or a name search that reached the 100-candidate limit, is a `*ShortAnswerError`. It is returned beside the items read, and an item missing from them is not known to be absent.
- A base URL, key, id, name, kind or update refused before anything is sent is a `*ConfigError`. When `New` refused it, `errors.Is(err, jellyapi.ErrConfig)` is true too. For a wrong address it holds an `*httpclient.BaseURLError`, whose `Reason` is one word, such as `user_info` or `port`.
- Every error type has `IsTransient`, which reports whether trying again can help. A `*StatusError` reports the statuses httpclient's `Do` retries by default, which are those under [Retries](#retries) less 429: `Do` does not repeat a 429 of jellyapi, not even with `WithRateLimitRetry`.

## Kinds of errors

`jellyapi.KindOf(err)` sorts every error jellyapi returns into one kind, for a caller that wants to know what to do next. Its `String()` is a word for a log field. When you need more than the kind, `errors.As` reaches the error's own type.

| Kind | Word | The call failed because |
| --- | --- | --- |
| `KindOutcomeUnknown` | `outcome_unknown` | `RefreshItem` or `ReportMediaUpdated` got no clear answer, so the server may have taken it. Repeating either only does the work again |
| `KindNotSent` | `not_sent` | `RefreshItem` or `ReportMediaUpdated` never left: your context ended before jellyapi sent it, no connection came about, the server's certificate was refused, or the connection closed before the request began. It is said only when it is proven. If the `Transport` of a client of your own is not an `*http.Transport`, a write counts as not sent only when yours sends through `httpclient.WitnessSend`, or when your context ended before yours was asked. |
| `KindCanceled` | `canceled` | you canceled it |
| `KindNotAPI` | `not_api` | something else than Jellyfin answers at this address, such as a web page |
| `KindRedirect` | `redirect` | the server redirects, as it does outside its base URL path |
| `KindRefused` | `refused` | the server answered a status that no row below names |
| `KindUnauthorized` | `unauthorized` | the server answered 401 |
| `KindForbidden` | `forbidden` | the server answered 403 |
| `KindRateLimited` | `rate_limited` | the server answered 429 |
| `KindTransient` | `transient` | the server answered another status that a later call can get past, such as 503 |
| `KindBadAnswer` | `bad_answer` | the answer is incomplete, damaged or over its size limit |
| `KindNoAnswer` | `no_answer` | the server gave no whole answer: the connection failed or broke off, your proxy refused, or a deadline passed |
| `KindUnknown` | `unknown` | of anything else, such as an argument jellyapi refused |

A 404 is `refused`. Jellyfin puts no mark on it, so a proxy or a wrong address answers the same, and it is no reason to delete anything. `errors.Is(err, jellyapi.ErrNotFound)` still finds it.

## Retries

The built-in transport retries a read in these cases, with backoff that honors `Retry-After`:

- 408 and 429
- every 5xx other than 501, 505, 506, 508, 510 and 511
- transient network errors

Retries stop once the built-in transport hands a response to jellyapi. A failure while jellyapi reads that response's body is returned to you, and its `IsTransient` says whether a new call can help.

A read makes 3 attempts by default, the first included, which `WithMaxAttempts` changes. The base delay is 1 second, which `WithBaseDelay` changes. The first wait falls between half the base delay and all of it, and the delay doubles for each later wait, unless `Retry-After` sets it. When the wait would outlast your context's deadline or the limit of `WithTimeout`, the call ends at once with the failure of its last attempt, such as a refused connection or a 503. A call whose context has no deadline stops after 30 seconds, which `WithTimeout` changes.

`ReportMediaUpdated` and `RefreshItem` are sent once by jellyapi and never retried. When one of them ends in a transient error, the server may have taken the request all the same, so a second call can queue the work twice. A client you pass with `WithHTTPClient` replaces the built-in transport, so it gets no retries from jellyapi.

## Watching requests

`WithObserver` takes an `httpclient.Observer`. The built-in transport reports each try of a request to its `Attempt` func and the whole request to its `Outcome` func, up to the response headers. jellyapi's read of the body is not part of either. An attempt holds the try's number, status, transport cause, duration and the wait before the next try. A record never holds a header, a body, a URL or the address a connection failed on.

To count retries, count the attempts after the first:

```go
var retries atomic.Int64
client, err := jellyapi.New(serverURL, key, jellyapi.WithObserver(httpclient.Observer{
	Attempt: func(a httpclient.Attempt) {
		if a.Number > 1 {
			retries.Add(1)
		}
	},
}))
```

A client you pass with `WithHTTPClient` replaces the built-in transport, so `WithObserver` reports nothing for it.
