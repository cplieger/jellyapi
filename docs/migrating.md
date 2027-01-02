# Upgrading

This page lists, newest first, what each release of jellyapi asks you to change. To list the steps between the version you pin and the one you are moving to, run `git diff <old tag>..<new tag> -- docs/migrating.md`.

## A deadline that comes before the next attempt gives the last failure

When the wait before the next attempt would outlast your context's deadline or the limit of `WithTimeout`, a read ends at once with the failure of its last attempt, such as a refused connection or a 503. It used to wait, and ended with the deadline. Only the built-in retries do this, so nothing changes for a call that changes something on the server, or with `WithHTTPClient`, unless your own client retries with httpclient.

- **If a test or a branch of yours counts on the deadline that ended this wait**, let it expect the failure. A deadline that passes while an attempt runs is told as before.
- **If a loop of yours calls again after such a failure**, give the loop a wait: the `RetryAfter` of a `*StatusError` where it is above 0, else a backoff such as `httpclient.Backoff`. End the loop when that wait is longer than the time you have left. Until now the rest of the deadline slowed it down. A 429 is not transient, so ask `errors.Is(err, httpclient.ErrRateLimited)` for it.

New beside it: `RetryAfter` of a `*StatusError` holds how long the server asks to wait, at most 60 seconds. If you run a read inside `httpclient.Do`, its next attempt after a 408 or a 5xx that can pass waits that long. `Do` does not repeat a 429 of jellyapi, not even with `WithRateLimitRetry`, so wait for it in a loop of your own.

## The module has a new name

jellyapi has moved to the organisation escarcelle, and its module is `go.escarcelle.dev/jellyapi` now.

- **Replace `github.com/cplieger/jellyapi` with `go.escarcelle.dev/jellyapi`** in every import, run `go get go.escarcelle.dev/jellyapi@latest` and then `go mod tidy`. From the newest version under the old name, nothing else in your code changes. From an older one, follow the sections below as well.
- **Change all imports of one program at once.** To Go the two names are two modules, so `errors.As` with a type of one finds no error of the other.

## Each log line has a fixed name, and a read waits longer before it is tried again

- **If an alert, a dashboard or a search of your log looks for one of these texts**, look for the name instead. The level stays.

| Before | Now |
| --- | --- |
| `jellyapi: response exceeded read cap` | `jellyapi.response.too_large` |
| a text that begins with `jellyfin server URL is http:// to a non-local host` | `jellyapi.address.unencrypted`, with the sentence in `detail` |

- **If a failed read has to end sooner**, set `WithBaseDelay`. The first wait before another try is now about 1 second, where it was 0.2 seconds. That gives a server that restarts more time. If your own deadline for a call is under 3 seconds, set `WithBaseDelay` lower, or fewer attempts fit into it.

## A failed call is told in one plain sentence

- **If a test, an alert or a search of your log reads the words of a failed call**, change it to the new ones, or better to the kind of the error. The text begins as before, such as `jellyapi: GET /System/Info:`, and ends in the sentence of `httpclient.Describe`, such as `Nothing answers at the server's address and port.` or `The server's certificate has expired, or is not valid yet.`
- **If you put the error behind words of your own**, end them with a full stop: "Jellyfin did not answer. " and then `httpclient.Describe(err)`. It knows a call without an answer and a status such as 401. For any other error show the text of the error itself. `TransportError.Describe` is the same sentence.
- **For a search of your log, write the short word beside the sentence** as a field of its own: `cause` with `httpclient.CauseWord(err)`, such as `cause=refused`. With slogx, `slogx.Options{Cause: httpclient.CauseWord}` does it for every line whose `error` field is the error itself.

With httpclient v2.0.0-dev.49, a connection that does not come about within 30 seconds, as to a machine that is off, is a failed try, and a read is tried again. Give a call its own deadline where that is too long. An address with a double slash in its path, a zero in front of its port or a name with letters outside ASCII is taken again.

## The small libraries of cplieger/go are one module, core

`New` takes the `masked.Secret` of `github.com/cplieger/go/core/masked` now. A `Secret` of the old module does not fit.

1. Take the newest version of every other library of `cplieger/go` you use in the same step, httpclient for example, so that all of them stand on core.
2. Change the import `github.com/cplieger/go/masked` to `github.com/cplieger/go/core/masked`. [Its page on upgrading](https://github.com/cplieger/go/blob/dev/core/docs/migrating.md) has a command that does it for all of them.

## A proxy function sees where a request goes and nothing else

- **If the function you pass to `WithProxy` reads the path, the query or a header**, put what it needs, but no key, into the context of the call. It gets the method, the context, the scheme and the host. `httpclient.ProxyFunc`, `http.ProxyURL` and `http.ProxyFromEnvironment` need no change.

A write whose context ends before jellyapi sends it is `not_sent` now. It was `outcome_unknown`.

## A write counts as not sent only when that is proven

- **If you pass a client whose `Transport` is a type of your own**, one for logs or traces for example, put `httpclient.WitnessSend` around the `*http.Transport` inside it. Without it, a write that found no connection now says `outcome_unknown`, because nothing shows what your type did with the request.

## The address is read as in the other libraries

`New` reads the server's address with httpclient's `ParseBaseURL`. The `*ConfigError` holds an `*httpclient.BaseURLError`, whose `Reason` is one word for your settings page.

- **If the path of the address holds `..` or `%2F`**, write it plainly, and an `@` in it as `%40`. The library cleaned such a path itself before.
- **If a test compares the `Rule` of a `*ConfigError` for a wrong address**, compare the `Reason` instead. The sentence is httpclient's now.

## Error texts begin with jellyapi

- **If a log search or a test reads the text of an error**, change its first word. `jellyfin GET /System/Info: 401 Unauthorized` is now `jellyapi: GET /System/Info: 401 Unauthorized`.

New beside it: `jellyapi.KindOf(err)` sorts every error into one kind ([Kinds of errors](errors.md#kinds-of-errors)), and `jellyapi.ErrConfig` matches everything `New` refuses.

- **If your code compares an `*UnusableAnswerError` with `ReasonNotJSON`**, decide what it does with `ReasonDamaged` (`damaged`): Jellyfin's JSON that breaks off or has a field of another type. Both were `ReasonNotJSON`, which stays for a web page and for JSON of another shape.

## A server that hangs is worth another try, and reasons have words

- **If you repeat a call as long as `IsTransient()` is true**, make sure that you wait in between. When your context has no deadline and a server hangs until the budget of `WithTimeout` ends the call (30 seconds by default), the error is now transient and carries httpclient's `AttemptTimeout` mark. It was final. A deadline or a cancel of your own is final as before.
- **If you name the type `Reason`**, name it `UnusableReason`. Its constants keep their names.
- **If you log or compare a reason's text**, note that `String()` now gives a word, such as `not_json` or `no_count`, where it gave a sentence. The text of the `*UnusableAnswerError` keeps the sentence.

## A library's listing holds the films and series of a collection

- **If you keep the result of `ItemsUnder` for films or series**, list the library again after the upgrade. Until now Jellyfin could put a collection in place of the films or series in it, so they were missing without an error. It always does so for an API key, and for a user's session token when the server groups films or shows into collections. Searches with `ItemsByName` and listings of episodes were not affected.
- An answer that holds an item of a type you did not ask for is now an `*UnusableAnswerError` with `ReasonUnaskedItem`.

## A TransportError answers as httpclient reads its failure

- jellyapi now requires at least `github.com/cplieger/go/httpclient/v2 v2.0.0-dev.26`.
- A bare `context.DeadlineExceeded`, or an error that only wraps it, returned by your `WithHTTPClient` transport or your `WithProxy` function while the call's context is live is now final, as httpclient reads it. It used to be transient with an `AttemptTimeout` mark. Mark a bound you set yourself with `httpclient.AttemptTimeout`.
- `httpclient.IsAttemptTimeout(err)` is true only when the failure carried the mark. An `http.Client.Timeout` of your own client is transient and matches `context.DeadlineExceeded`, with no mark.
- `httpclient.IsPermanent(err)` is true only when the failure carried the `Permanent` mark. A mark beside an error that declines a retry is final, not `Permanent`.
- `errors.Is` matches each of `context.Canceled`, `context.DeadlineExceeded` and `io.ErrUnexpectedEOF` that the failure matched, as httpclient's log-safe view of it keeps them, where it matched only the first. The message still names the first.
- Read the cause from `TransportError.Cause`. `httpclient.CauseOf` on the returned error reads only its marks and those matches, so it can differ: a failure joining `context.Canceled` and `io.ErrUnexpectedEOF` now reports `CauseReset` there, where it reported `CauseUnknown`.
- `Unwrap` returns httpclient's marks over a fixed error, or nil, and never one of those three values. Match them with `errors.Is` on the error itself.
- A failure that httpclient cannot read to its end, such as an `Unwrap` that leads back to itself, is read once and is final.
- A body read that returns any error but `io.EOF` itself is a failed read, a `*TransportError`, where an error wrapping, joining or matching `io.EOF` through `Is` used to end the body. A reader ends its body by returning `io.EOF` itself.

## jellyapi requires httpclient v2.0.0-dev.24

- jellyapi now requires at least `github.com/cplieger/go/httpclient/v2 v2.0.0-dev.24`, so your module builds with it too. Code that only calls jellyapi changes nothing.
- An observer you pass to `WithObserver` receives httpclient's own records, and an error your `WithProxy` function returns is read by httpclient's rules. Treat both as code that calls httpclient itself, and follow the section "Each failed attempt is read once, and every answer comes from that read" of httpclient's [migrating notes](https://github.com/cplieger/go/blob/dev/httpclient/docs/migrating.md#each-failed-attempt-is-read-once-and-every-answer-comes-from-that-read). It asks for `errors.As` in place of a type assertion on a `LogSafeError` result or a `GetBytes` status error, and for `errors.Is` in place of `==` on a reduced error. Under `WithAttemptTimeout`, return the deadline itself.

## httpclient's sentinels replace ErrUnauthorized, ErrForbidden and ErrServerFailed

A `*StatusError` now matches the class sentinels of `github.com/cplieger/go/httpclient/v2` through `errors.Is`, as httpclient's own error does, and the three jellyapi sentinels that named the same classes are gone. `ErrNotFound` and `ErrRejected` stay.

- `errors.Is(err, jellyapi.ErrUnauthorized)` becomes `errors.Is(err, httpclient.ErrUnauthorized)`.
- `errors.Is(err, jellyapi.ErrForbidden)` becomes `errors.Is(err, httpclient.ErrForbidden)`.
- `errors.Is(err, jellyapi.ErrServerFailed)` becomes `errors.Is(err, httpclient.ErrServerError)`, which also matches a status of 600 or above.
- A 429 now also matches `httpclient.ErrRateLimited`, and still matches `ErrRejected`.
- Code that compared the result of `Unwrap()` with a removed sentinel still compiles after the rename, but never matches: `Unwrap` now returns nil for a 401, a 403 and a status of 500 or above. Call `errors.Is` on the error itself. To keep a branch to statuses 500 to 599, read `Code` from the `*StatusError` that `errors.As` finds.

## `WithObserver` takes the place of `WithOnRetry`, and no client reads `http.DefaultTransport`

- `WithObserver(httpclient.Observer)` replaces `WithOnRetry`, and `RetryEvent` is gone. The observer receives one `httpclient.Attempt` per try of every request the built-in transport sends and one `httpclient.Outcome` per request. A retry counter becomes `jellyapi.WithObserver(httpclient.Observer{Attempt: func(a httpclient.Attempt) { if a.Number > 1 { n.Add(1) } }})`. An attempt carries the status, the cause and the wait, but no method or route.
- jellyapi now requires `github.com/cplieger/go/httpclient/v2 v2.0.0-dev.12`. The built-in transport no longer reads `http.DefaultTransport`, so `New` no longer refuses with a `*ConfigError` when another package replaced it. A test that changed `http.DefaultTransport` to reach jellyapi's transport should pass its own client with `WithHTTPClient` or a proxy with `WithProxy`. If your own code calls httpclient's `CloneDefaultTransport`, rename it to `Transport`, which returns only the transport, and delete its error branch.
- To read a CA file for `WithCACertPEM`, call `httpclient.ReadCAFile(setting, path)`, whose errors name your setting and never the path, and drop your own read and error wording.

## A proxy comes from `WithProxy`, never from the environment

- The built-in transport connects to the server directly and reads no environment variable. It has done so since `v1.0.0-dev.6`, which took the httpclient release that stopped reading `HTTP_PROXY` and `HTTPS_PROXY`. If your client relied on `HTTPS_PROXY` or `HTTP_PROXY`, read them once in your app and pass the proxy with the new `WithProxy` option, for example with `proxy, err := envx.Proxy(httpclient.ProxyFunc)` and `jellyapi.New(serverURL, key, jellyapi.WithProxy(proxy))`. `httpclient.ProxyFunc` refuses a bare `host:port`, so write `http://host:port`.
- `New` refuses `WithProxy` alongside `WithHTTPClient` with a `*ConfigError`. Set a proxy on your own client's transport instead.
