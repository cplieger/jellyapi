# Errors and retries

This page lists the errors jellyapi returns and when a request is tried again, for developers writing code that handles a failed call.

The requests go through [outbound](https://pkg.go.dev/github.com/cplieger/go/outbound), so most errors are its own. `rest` and `httpclient` below are its packages. Each error of a call begins with the method and the route, such as `GET /Items`, and `httpclient.IsTransient(err)` says whether trying again can help.

## Errors

| What happened | Error |
| --- | --- |
| A status that is not 2xx | `*rest.RefusedError` with a `*httpclient.StatusError` in it. `Code` is the status: 401 for a wrong key, 403 for a key without administrator rights, 404 for an unknown item, 400 for an unknown library or series |
| A redirect that leads out of the address you gave, for a read | `*httpclient.RedirectRefusedError` |
| No connection, or one that broke off | what `httpclient` says of it; `httpclient.CauseOf(err)` names the cause, and `errors.Is(err, rest.ErrNotSent)` says that nothing was sent |
| An answer that no Jellyfin server writes, such as a sign-in page, a list without its count or an item without an id | `*rest.AnswerError`, with the place in `Field` |
| An answer over 10 MiB | `*httpclient.ResponseTooLargeError` |
| Fewer items than the server counts, or a search by name that reached 100 candidates | `*ShortAnswerError`, returned beside the items read. An item missing from them is not known to be absent |
| An address `New` does not take | `rest.ErrAddress` |
| A key `New` does not take | `ErrKey` |
| An id, name, kind or update a call does not take, so nothing was sent | `ErrArgument` |

Match a type with `errors.AsType` and a value with `errors.Is`. `RefreshItem` and `ReportMediaUpdated` succeed only on an empty answer, so a proxy's sign-in page with status 200 is a `*rest.AnswerError`.

## What is tried again

A read is tried three times in all, after:

- a 408 and every 5xx other than 501, 505, 506, 508, 510 and 511
- a network error that can pass, an answer that broke off included
- the end of your `http.Client`'s own `Timeout`, which bounds one try

The first wait is up to a second and each later one doubles, unless `Retry-After` sets it. The options of `New` change this, such as `httpclient.WithMaxAttempts(1)`. A 429 is tried again only with `httpclient.WithRateLimitRetry`. The end of the call's context ends everything: put the budget of the whole call there.

`ReportMediaUpdated` and `RefreshItem` are sent once.

## Watching requests

`httpclient.WithObserver` reports each try of a call and its end, with the status of a refusal, the cause, the duration and the wait before the next try. It ends when the answer has been read: that the answer is of no use, such as a sign-in page, stands only in the error of the call. A record never holds a header, a body or an address.
