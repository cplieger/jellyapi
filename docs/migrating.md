# Upgrading

This page lists, newest first, what each release of jellyapi asks you to change. A release not listed here needs no change on your side.

## Upgrading to v1.0.0-dev.9

- The built-in transport connects to the server directly and reads no environment variable. It has done so since `v1.0.0-dev.6`, which took the httpclient release that stopped reading `HTTP_PROXY` and `HTTPS_PROXY`. If your client relied on `HTTPS_PROXY` or `HTTP_PROXY`, read them once in your app and pass the proxy with the new `WithProxy` option, for example with `proxy, err := envx.Proxy(httpclient.ProxyFunc)` and `jellyapi.New(serverURL, key, jellyapi.WithProxy(proxy))`. `httpclient.ProxyFunc` refuses a bare `host:port`, so write `http://host:port`.
- `New` refuses `WithProxy` alongside `WithHTTPClient` with a `*ConfigError`. Set a proxy on your own client's transport instead.
