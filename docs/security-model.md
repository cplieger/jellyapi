# How jellyapi protects the API key

This page lists every rule jellyapi follows to keep the API key and the server's details private. It is for developers reviewing jellyapi before use.

- The key goes in the `Authorization: MediaBrowser Token="..."` header only, never in a query string.
- `New` refuses an empty key and a key holding a space, quote, backslash or any byte outside printable ASCII.
- `New` accepts only an `http://` or `https://` address with a host. It refuses one with a user, a password, a query or a fragment.
- A read follows a redirect only below the address you gave, its path included, and a write follows none. So the key reaches no other server and no other app behind the same proxy, and no write is sent twice.
- `Unencrypted` reports an `http://` address of another machine, where the key crosses the network in the clear. `localhost`, a loopback address and a name without a dot, such as the container name `jellyfin`, count as this machine.
- The key is a [masked](https://pkg.go.dev/github.com/cplieger/go/core/masked) `Secret`. Printing, logging or JSON-encoding the key, a `Client` or a struct holding one never shows it.
- The text of an error shows no key, address, argument or anything of an answer. It names the method, the route as it is written, and the rule or cause that failed. An error taken out of it with `errors.As` or `errors.Unwrap`, such as a `*net.DNSError` or what the JSON reader said, can: log the error of the call itself.
- An answer is read to at most 10 MiB.

The `http.Client` you pass decides about certificates and the proxy. `httpclient.New` from outbound checks certificates against the system's store, and `httpclient.CATransport` against a private CA. Over an `http://` address the key reaches a proxy in the clear, so keep a local server out of it, for example in `NO_PROXY`.

Go's own HTTP/2 transport may send a write again when the server refuses a stream before processing it.
