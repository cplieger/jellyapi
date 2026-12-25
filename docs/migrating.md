# Upgrading

This page lists, newest first, what each release of jellyapi asks you to change. To list the steps between the version you pin and the one you are moving to, run `git diff <old tag>..<new tag> -- docs/migrating.md`.

## The requests go through outbound

jellyapi now needs `github.com/cplieger/go/core` and `github.com/cplieger/go/outbound` in place of `go/masked` and `go/httpclient/v2`. Its own request code, options and transport errors are gone.

- `New` takes the `http.Client` that carries the requests: `jellyapi.New(address, key)` becomes `jellyapi.New(address, key, httpclient.New(30*time.Second))`, and `masked.NewSecret` comes from `core/masked`.
- `WithProxy(fn)` and `WithCACertPEM(pem)` become settings of that client: `httpclient.New(30*time.Second, httpclient.WithProxy(fn))`, and `&http.Client{Transport: transport}` with `transport, err := httpclient.CATransport(pem)`. `WithHTTPClient(c)` is that argument.
- `WithMaxAttempts`, `WithBaseDelay`, `WithLogger` and `WithObserver` come from `httpclient` and are passed to `New` as before. The first wait is up to a second in place of 200 ms.
- `WithTimeout` is gone. Put the budget of a call on its context. The client's own `Timeout` bounds one try, the wait for the first byte included, which had a limit of 15 seconds of its own.
- `WithMaxBodyBytes` is gone. The limit is 10 MiB in place of 4 MB.
- `New` logs nothing. Ask `client.Unencrypted()` once and say it in your own log.
- A 429 is tried again only with `httpclient.WithRateLimitRetry`.
- A read follows a redirect below the address you gave, where every redirect was refused.
- `*StatusError` becomes `*httpclient.StatusError`, whose `Code` you read. `ErrNotFound` is code 404, and `ErrRejected` any other 4xx but 401 and 403.
- `*TransportError` is gone. `httpclient.CauseOf(err)` names the cause and `httpclient.IsTransient(err)` says whether another try can help.
- `*UnusableAnswerError` and its `Reason` become `*rest.AnswerError`, whose `Field` names the place. A write answered with a 200 page is one too.
- Any status from 200 to 299 is accepted, where a read had to answer 200 and a write 204. A write still has to be answered with nothing.
- `*ResponseTooLargeError` becomes `*httpclient.ResponseTooLargeError`.
- `*ConfigError` becomes `rest.ErrAddress`, `ErrKey` or `ErrArgument`, matched with `errors.Is`.
- `ShortAnswerError` has no `Method` and `Path`; both stand in the text of the error around it.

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

## Upgrading to v1.0.0-dev.16

- `WithObserver(httpclient.Observer)` replaces `WithOnRetry`, and `RetryEvent` is gone. The observer receives one `httpclient.Attempt` per try of every request the built-in transport sends and one `httpclient.Outcome` per request. A retry counter becomes `jellyapi.WithObserver(httpclient.Observer{Attempt: func(a httpclient.Attempt) { if a.Wait > 0 { n.Add(1) } }})`. An attempt carries the status, the cause and the wait, but no method or route.
- jellyapi now requires `github.com/cplieger/go/httpclient/v2 v2.0.0-dev.12`. The built-in transport no longer reads `http.DefaultTransport`, so `New` no longer refuses with a `*ConfigError` when another package replaced it. A test that changed `http.DefaultTransport` to reach jellyapi's transport should pass its own client with `WithHTTPClient` or a proxy with `WithProxy`. If your own code calls httpclient's `CloneDefaultTransport`, rename it to `Transport`, which returns only the transport, and delete its error branch.
- To read a CA file for `WithCACertPEM`, call `httpclient.ReadCAFile(setting, path)`, whose errors name your setting and never the path, and drop your own read and error wording.

## Upgrading to v1.0.0-dev.9

- The built-in transport connects to the server directly and reads no environment variable. It has done so since `v1.0.0-dev.6`, which took the httpclient release that stopped reading `HTTP_PROXY` and `HTTPS_PROXY`. If your client relied on `HTTPS_PROXY` or `HTTP_PROXY`, read them once in your app and pass the proxy with the new `WithProxy` option, for example with `proxy, err := envx.Proxy(httpclient.ProxyFunc)` and `jellyapi.New(serverURL, key, jellyapi.WithProxy(proxy))`. `httpclient.ProxyFunc` refuses a bare `host:port`, so write `http://host:port`.
- `New` refuses `WithProxy` alongside `WithHTTPClient` with a `*ConfigError`. Set a proxy on your own client's transport instead.
