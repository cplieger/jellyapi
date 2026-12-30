# How jellyapi protects the API key

This page lists every rule jellyapi follows to keep the API key and the server's details private. It is for developers reviewing jellyapi before use.

## Rules

- The key goes in the `Authorization: MediaBrowser Token="..."` header only, never in a query string.
- `New` refuses an empty key and a key holding a space, quote, backslash or any byte outside printable ASCII.
- `New` reads the base URL with httpclient's `ParseBaseURL` and accepts `http://` too. It refuses one carrying user information, a query, a fragment or a path with `..` or an encoded slash. The address a browser shows on Jellyfin's own page, such as `http://jellyfin:8096/web/#/home`, is the exception: `New` drops the page and everything behind it, and checks the rest.
- Redirects are refused, also on a client passed with `WithHTTPClient`. Go forwards the `Authorization` header to a redirect on the same host or one of its subdomains, and a `307` or `308` would send a write again. Jellyfin redirects a request outside its configured base path, so a base URL with the wrong path ends in a refused redirect.
- While Go's own HTTP/2 log is on (`GODEBUG=http2debug=1`), the built-in transport speaks HTTP/1.1 only, because that log would print the key.
- The built-in transport requires TLS 1.2 or later and verifies the certificate against the OS store or the CA from `WithCACertPEM`. It does so whatever TLS settings another package gave Go's default transport. Your code reads the PEM file, with `httpclient.ReadCAFile(setting, path)` for errors that name your setting and never the path, and verification stays on. A PEM holding no usable certificate is a `*ConfigError`.
- The built-in transport reads no environment variable and connects to the server directly, `HTTP_PROXY` and `HTTPS_PROXY` included. It sends through a proxy only when you pass one with `WithProxy`. Over a plain `http://` base URL the key then reaches that proxy unencrypted, so keep a local server out of the proxy, for example by listing it in `NO_PROXY`.
- The function you pass to `WithProxy` gets the method, the context, the scheme and the host of a request, never the key or the path.
- `New` logs a warning when the base URL is plain `http://` to a host that is not local. It treats `localhost`, a loopback address, `0.0.0.0`, a hostname without a dot, such as the container name `jellyfin`, and the names Docker and Podman give their own host as local.
- The key is a [masked](https://github.com/cplieger/go/tree/main/core/masked) `Secret`. Printing, logging or JSON-encoding the key renders `[redacted]`. Printing or logging a `Client`, or a struct holding a `Client` or the key, never shows the key. Your code calls `Reveal` where it stores the key.
- No error renders the key, the base URL or a path you passed. An error names the method, the route and the rule or cause that failed.
- A transport error carries only its cause class, such as `refused` or `dns`, never the server's address.
- An answer the call decodes is read to at most 4 MB, which `WithMaxBodyBytes` changes. A larger one is a `*ResponseTooLargeError`.
- Any other body, such as an error page or a write's answer, is discarded after at most 64 KB.
- A status error renders Go's text for the code, never the reason phrase the server wrote.

## Your own HTTP client

A client you pass with `WithHTTPClient` replaces the built-in transport. jellyapi copies it and sets its redirect policy, but that client must verify TLS itself. `New` refuses `WithCACertPEM` and `WithProxy` alongside it, so set your client's proxy on its own transport.

jellyapi sends a write once. Your client's transport may still send a request again. Go's HTTP/2 transport may too, when the server refuses a stream before processing it.
