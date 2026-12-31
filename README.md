# jellyapi: Go client for Jellyfin

[![Go Reference](https://pkg.go.dev/badge/github.com/cplieger/jellyapi.svg)](https://pkg.go.dev/github.com/cplieger/jellyapi) [![Go version](https://img.shields.io/github/go-mod/go-version/cplieger/jellyapi)](https://github.com/cplieger/jellyapi/blob/main/go.mod) [![Mutation](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/jellyapi/badges/mutation.json)](https://github.com/cplieger/jellyapi/issues?q=label%3Agremlins-tracker)

jellyapi lets your Go tool find the Jellyfin item for a file it changed and get the server to re-read that file.

It replaces the Jellyfin client you would otherwise write, with its authorization header, retries, size limits and error types you can match. It needs a Jellyfin 12.4 server and an API key. It has no username and password sign-in. It depends on [httpclient](https://github.com/cplieger/go/tree/main/httpclient) and [masked](https://github.com/cplieger/go/tree/main/core/masked) by the same author and is licensed under Apache-2.0.

## Why use it

jellyapi is built for Go tools that run beside a Jellyfin server and write into its libraries, such as subtitle and media managers.

- `ItemsByName` searches a library by name, `ItemsUnder` lists a library or series, and `ItemsByID` returns each file's streams, sidecar subtitles included.
- An item read short of the server's count returns its items with a `*ShortAnswerError`.
- `RefreshItem` asks the server to re-read one item now, and `ReportMediaUpdated` asks for a rescan of changed paths. Neither is retried.
- Reads retry on 408, 429, a temporary 5xx or a network error, with backoff that honors `Retry-After`.
- The API key travels only in the `Authorization` header, follows no redirect and appears in no error.
- One `Client` is safe for concurrent use.

Consider [jellyfin-go](https://github.com/sj14/jellyfin-go) if you need a generated client for the whole Jellyfin API. Consider [mediabrowser](https://github.com/hrfee/mediabrowser) if you manage Jellyfin or Emby users or sign in with a username and password.

## Install

```sh
go get github.com/cplieger/jellyapi@latest
```

## Usage

Make an API key on the page **API Keys** of the Jellyfin dashboard. This program lists the libraries of your server:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/jellyapi"
)

func main() {
	client, err := jellyapi.New("http://jellyfin:8096", masked.NewSecret(os.Getenv("JELLYFIN_API_KEY")))
	if err != nil {
		log.Fatal(err)
	}
	libraries, err := client.Libraries(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	for _, library := range libraries {
		fmt.Println(library.ItemID, library.Name, library.Locations)
	}
}
```

Put the address of your server in place of `http://jellyfin:8096` and your key into `JELLYFIN_API_KEY`. Each line holds the id, the name and the folders of a library, as the server sees them.

The next example takes the id of the movie library from there. It finds the item for a movie file after your tool wrote a subtitle beside it, and asks the server to re-read that item.

```go
client, err := jellyapi.New("http://jellyfin:8096", masked.NewSecret(apiKey))
if err != nil {
	return err
}
const file = "/media/movies/Film (2020)/Film (2020) - 1080p.mkv"

hits, err := client.ItemsByName(ctx, moviesLibID, "Film", jellyapi.KindMovie)
if err != nil {
	return err // a *ShortAnswerError: some hits are missing, so list the library with ItemsUnder
}
ids := make([]string, 0, len(hits))
for _, hit := range hits {
	ids = append(ids, hit.ID)
}
// One item can hold several versions of a movie, one media source per file.
items, err := client.ItemsByID(ctx, ids...)
if err != nil {
	return err
}
for _, it := range items {
	for _, src := range it.Sources {
		if src.Path == file {
			return client.RefreshItem(ctx, it.ID)
		}
	}
}
return errors.New("the server holds no item for the file")
```

A key from the dashboard is an administrator's key, which `Libraries` and `RefreshItem` need. Any valid key can make the other calls. A server published under a base path, such as `/jellyfin`, takes that path in the base URL. The address your browser shows when you open Jellyfin, such as `http://jellyfin:8096/web/#/home`, works too. `ServerAddress` drops the page in the same way, for an app that shows or stores the address. It checks nothing, so let `New` judge the result.

jellyapi reads no environment variable, so the client connects to the server directly unless you pass a proxy. To send through the proxy your app reads from `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`, build the function once at start with [envx](https://pkg.go.dev/github.com/cplieger/go/core/envx) and httpclient, and pass it with `WithProxy`:

```go
proxy, err := envx.Proxy(httpclient.ProxyFunc) // github.com/cplieger/go/core/envx
if err != nil {
	return err // names the malformed variable, never its value
}
client, err := jellyapi.New(serverURL, masked.NewSecret(apiKey), jellyapi.WithProxy(proxy))
```

`RefreshItem` returns once the server has queued the refresh, before it re-reads the file. To see the change, read the item again until it shows, and stop at a deadline. [Finding items and refreshing them](docs/item-lookups.md) covers that wait, episodes, the search limits and movies with several versions.

## API

- `New(baseURL, key, ...Option)` builds a client from a `masked.Secret` key. Options are `WithCACertPEM`, `WithProxy`, `WithMaxAttempts`, `WithBaseDelay`, `WithTimeout`, `WithMaxBodyBytes`, `WithLogger`, `WithObserver` and `WithHTTPClient`.
- `Identity`, `Libraries`, `ItemsByName`, `ItemsUnder` and `ItemsByID` read from the server. `ReportMediaUpdated` and `RefreshItem` write to it.
- `ItemKind` names the video kinds the searches take: `KindMovie`, `KindSeries`, `KindSeason`, `KindEpisode` and `KindVideo`.
- A refused answer is a `*StatusError`. `errors.Is(err, target)` matches it to httpclient's `ErrUnauthorized`, `ErrForbidden`, `ErrRateLimited` and `ErrServerError` as it matches httpclient's own error, and to jellyapi's `ErrNotFound` (404) and `ErrRejected` (any other 4xx except 401 and 403).
- `jellyapi.KindOf(err)` sorts every error into one kind with a word for your log, such as `not_api` or `no_answer` ([Kinds of errors](docs/errors.md#kinds-of-errors)).
- The other errors are `*TransportError`, `*UnusableAnswerError`, `*ResponseTooLargeError`, `*ShortAnswerError` and `*ConfigError`. Each error type has `IsTransient`, which reports whether trying again can help.

[Errors and retries](docs/errors.md) says when each error is returned, which reads are retried and how often. The full reference is on [pkg.go.dev](https://pkg.go.dev/github.com/cplieger/jellyapi).

## How it protects the API key

- The key goes in the `Authorization` header only, never in a query string.
- Every redirect is refused, also on a client passed with `WithHTTPClient`.
- The built-in transport verifies TLS against the OS store, or against the CA you pin with `WithCACertPEM` for a self-signed certificate. Read the PEM file with `httpclient.ReadCAFile(setting, path)`, whose errors name your setting and never the path.
- jellyapi writes two warnings. `jellyapi.address.unencrypted` comes from `New` when the base URL is plain `http://` to a host that is not local. `jellyapi.response.too_large` comes when an answer is over `WithMaxBodyBytes`.
- The key is a `masked.Secret`, so printing or logging it renders `[redacted]`. No error renders the key, the base URL or a path you passed.

A client you pass with `WithHTTPClient` replaces the built-in transport and must verify TLS itself. [How jellyapi protects the API key](docs/security-model.md) lists every rule.

## Jellyfin and Emby versions

jellyapi targets Jellyfin 12.4, and its tests replay answers recorded from a Jellyfin 12.4.0 server. It has no version detection and no support for older releases. It never checks the server's version, so it sends the same requests to any release. It is not built or tested for Emby. [Jellyfin and Emby versions](docs/jellyfin-versions.md) says which calls may still answer on an Emby server.

## Documentation

- [Finding items and refreshing them](docs/item-lookups.md), for the full example and the limits of each item read.
- [Errors and retries](docs/errors.md), for code that handles a failed call.
- [How jellyapi protects the API key](docs/security-model.md), for a security review.
- [Jellyfin and Emby versions](docs/jellyfin-versions.md), for a server other than Jellyfin 12.4.
- [Upgrading](docs/migrating.md), for what each release asks you to change.

## Credits

- The constructor, options, transport and error shapes follow [plexapi](https://github.com/cplieger/plexapi) and [arrapi](https://github.com/cplieger/arrapi), and the replayed test answers follow plexapi's.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Disclaimer

This project is built with care and follows security best practices, but it is intended for personal / self-hosted use. No guarantees of fitness for production environments. Use at your own risk.

This project was built with AI assistance. The human maintainer defines architecture, supervises implementation, and makes all final decisions.

## License

Apache-2.0. See [LICENSE](LICENSE).
