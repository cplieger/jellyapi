# Upgrading

This page lists, newest first, what each release of jellyapi asks you to change. A release not listed here needs no change on your side.

## Upgrading to v1.0.0-dev.16

- `WithObserver(httpclient.Observer)` replaces `WithOnRetry`, and `RetryEvent` is gone. The observer receives one `httpclient.Attempt` per try of every request the built-in transport sends and one `httpclient.Outcome` per request. A retry counter becomes `jellyapi.WithObserver(httpclient.Observer{Attempt: func(a httpclient.Attempt) { if a.Wait > 0 { n.Add(1) } }})`. An attempt carries the status, the cause and the wait, but no method or route.
- jellyapi now requires `github.com/cplieger/go/httpclient/v2 v2.0.0-dev.12`. The built-in transport no longer reads `http.DefaultTransport`, so `New` no longer refuses with a `*ConfigError` when another package replaced it. A test that changed `http.DefaultTransport` to reach jellyapi's transport should pass its own client with `WithHTTPClient` or a proxy with `WithProxy`. If your own code calls httpclient's `CloneDefaultTransport`, rename it to `Transport`, which returns only the transport, and delete its error branch.
- To read a CA file for `WithCACertPEM`, call `httpclient.ReadCAFile(setting, path)`, whose errors name your setting and never the path, and drop your own read and error wording.

## Upgrading to v1.0.0-dev.9

- The built-in transport connects to the server directly and reads no environment variable. It has done so since `v1.0.0-dev.6`, which took the httpclient release that stopped reading `HTTP_PROXY` and `HTTPS_PROXY`. If your client relied on `HTTPS_PROXY` or `HTTP_PROXY`, read them once in your app and pass the proxy with the new `WithProxy` option, for example with `proxy, err := envx.Proxy(httpclient.ProxyFunc)` and `jellyapi.New(serverURL, key, jellyapi.WithProxy(proxy))`. `httpclient.ProxyFunc` refuses a bare `host:port`, so write `http://host:port`.
- `New` refuses `WithProxy` alongside `WithHTTPClient` with a `*ConfigError`. Set a proxy on your own client's transport instead.
