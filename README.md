# jellyapi: Go client for Jellyfin

[![Go Reference](https://pkg.go.dev/badge/github.com/cplieger/jellyapi.svg)](https://pkg.go.dev/github.com/cplieger/jellyapi) [![Go version](https://img.shields.io/github/go-mod/go-version/cplieger/jellyapi)](https://github.com/cplieger/jellyapi/blob/main/go.mod) [![Mutation](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/jellyapi/badges/mutation.json)](https://github.com/cplieger/jellyapi/issues?q=label%3Agremlins-tracker)

jellyapi is a Go client for the Jellyfin media server API. It lets your Go tool check which Jellyfin server it reached, list that server's libraries and their folders, find items by name and read their media streams, and ask the server to re-read files your tool changed.

It saves you writing your own Jellyfin client, which needs the `MediaBrowser` authorization header, retries, size limits and error types you can match. You supply an API key, because it has no sign-in flow. It targets Jellyfin 12.4 only. It depends on [httpclient](https://github.com/cplieger/go/tree/main/httpclient) and [masked](https://github.com/cplieger/go/tree/main/masked) by the same author and is licensed under Apache-2.0.

## Why use it

jellyapi is built for Go tools that run beside a Jellyfin server and write into its libraries, such as subtitle and media managers.

- `Identity` returns the server's id, so your tool can tell whether the same server answered as last time.
- `Libraries` returns each library's folders as the server sees them, which for a server in a container are its mount paths.
- `ItemsByName` searches one library by item name and returns every hit with its path, for your tool to match against the file it holds. `ItemsUnder` lists every item of the kinds you name under a library or a series, so a series' episodes are reached without their titles. `ItemsByID` reads items with their media sources and streams, sidecar subtitle files included.
- All three item reads check the server's record count, so a short answer is reported as short and an empty list means the server counted nothing. A name search that reaches Jellyfin's limit of 100 candidates is reported as short too.
- `ReportMediaUpdated` tells the server which paths changed, and the server re-reads them after its library monitor delay (60 s by default). `RefreshItem` re-reads one item at once. Both are sent once and never retried.
- The API key travels only in the `Authorization` header, and the client refuses every redirect.
- Reads are retried on 408, 429 and 5xx answers other than 501, 505, 506, 508, 510 and 511, and on transient network errors, with backoff that honors `Retry-After`.
- Answers are decoded from at most 4 MB.

Consider [jellyfin-go](https://github.com/sj14/jellyfin-go) if you need the whole Jellyfin API, generated from its OpenAPI specification.

## Install

```sh
go get github.com/cplieger/jellyapi@latest
```

## Usage

This example finds the movie file `Film (2020) - 1080p.mkv` in a library, asks the server to re-read it after a new subtitle file was written beside it, and waits until the server lists that subtitle.

```go
client, err := jellyapi.New("http://jellyfin:8096", masked.NewSecret(apiKey))
if err != nil {
	return err
}
const file = "/media/movies/Film (2020)/Film (2020) - 1080p.mkv"
const sidecar = "/media/movies/Film (2020)/Film (2020) - 1080p.en.srt"

hits, err := client.ItemsByName(ctx, moviesLibID, "Film", jellyapi.KindMovie)
if err != nil {
	return err // a *ShortAnswerError means a match may be missing: list with ItemsUnder
}
ids := make([]string, 0, len(hits))
for _, hit := range hits {
	ids = append(ids, hit.ID)
}
// A movie folder holding several versions is one item, its top-level Path
// naming one version: match the file against each media source.
items, err := client.ItemsByID(ctx, ids...)
if err != nil {
	return err
}
var itemID string
for _, it := range items {
	for _, src := range it.Sources {
		if src.Path == file {
			itemID = it.ID
		}
	}
}
if itemID == "" {
	return errors.New("the server holds no item for the file")
}

if err := client.RefreshItem(ctx, itemID); err != nil {
	return err
}
// The refresh is queued: read again until the sidecar is listed or ctx ends.
for {
	items, err := client.ItemsByID(ctx, itemID)
	if err != nil {
		return err
	}
	for _, it := range items {
		for _, src := range it.Sources {
			for _, s := range src.Streams {
				if s.Path == sidecar {
					return nil
				}
			}
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
	}
}
```

`Identity` returns the server's id, and `Libraries` each library's `ItemID` and folders. To reach a show's episodes, find the show with `ItemsByName` and list them with `ItemsUnder(ctx, show.ID, jellyapi.KindEpisode)`, matching each episode by `Path`.

Make the API key in the Jellyfin dashboard under Administration, then API Keys. A key made there is an administrator's key, which `Libraries` and `RefreshItem` need. A server published under a base path, such as `/jellyfin`, takes that path in the base URL. For a server behind a self-signed certificate, pin its CA with `WithCACertPEM`; verification stays on, and your code reads the PEM file.

`ReportMediaUpdated` succeeds for any path, a path outside every library included, because Jellyfin accepts every report and rescans only the libraries holding a path. Pass the path as the server sees it.

`ItemsByName` does not filter by path, because Jellyfin ignores a path filter: match the `Path` of each hit yourself. The search matches part of the item's own name, so an episode is found by its episode title, not its show's, and a name with no letter or digit (blank, or only punctuation or symbols) is refused before sending, because Jellyfin would list the whole library. Jellyfin counts at most 100 search candidates, so a search with 100 hits or more returns them with a `*ShortAnswerError` whose `Capped` is set; list the library or series with `ItemsUnder` to see every item. An answer is decoded from at most 4 MB (`WithMaxBodyBytes` changes it) and a larger one is a `*ResponseTooLargeError`: that holds about 5,000 items from `ItemsUnder`, so list a series rather than a large library, and about 250 video items with their streams from `ItemsByID`. `ItemsByID` sends its ids in the request line; past about 200 ids it passes the 8 KB limit of Jellyfin's web server, which is expected to refuse it with `ErrRejected` (not yet measured). A missing id in a complete `ItemsByID` answer means the key's user cannot read that item, which a user with library or parental restrictions may not, so read with an administrator's key before treating an item as gone. An alternate version's id (a `MediaSource.ID` other than its item's) is also missing from a complete answer, because Jellyfin lists it only under its primary item: read the item by `Item.ID`. A movie whose folder holds alternate versions (`Film - 1080p.mkv`, `Film - 720p.mkv`) is one item with one media source per file. A stream's `Index` changes when a sidecar is added, so match streams by `Path` or language, never by index. `RefreshItem` needs an administrator's key and only queues the refresh: on the server the tests were recorded from it finished within 2 seconds, but read the item again until the change shows, under a deadline.

## API

- `New(baseURL, key, ...Option)` builds a client from a `masked.Secret` key. Options are `WithCACertPEM`, `WithMaxAttempts`, `WithBaseDelay`, `WithTimeout`, `WithMaxBodyBytes`, `WithLogger`, `WithOnRetry` and `WithHTTPClient`.
- `Identity` reads `GET /System/Info`, `Libraries` reads `GET /Library/VirtualFolders`, `ItemsByName`, `ItemsUnder` and `ItemsByID` read `GET /Items`, `ReportMediaUpdated` sends `POST /Library/Media/Updated` and `RefreshItem` sends `POST /Items/{id}/Refresh`.
- `ItemKind` names the video kinds `ItemsByName` and `ItemsUnder` take: `KindMovie`, `KindSeries`, `KindSeason`, `KindEpisode` and `KindVideo`.
- `WithOnRetry` receives a `RetryEvent` for each retry of a read: the method, route, retry number, status and transport cause, never a header, body or URL, so it is safe to log.
- `RefreshItem` and `ReportMediaUpdated` succeed only on Jellyfin's `204`; any other answer, a `200` sign-in page from a proxy included, is a `*StatusError`.
- A refused answer is a `*StatusError`, which `errors.Is` matches against `ErrUnauthorized` (401), `ErrForbidden` (403), `ErrNotFound` (404), `ErrRejected` (another 4xx) or `ErrServerFailed` (5xx).
- A request that got no complete answer (a refused connection, a cut transfer, an ended context) is a `*TransportError` naming its `Cause`; `errors.Is` still matches `context.Canceled` and `context.DeadlineExceeded`.
- A 200 that no Jellyfin server writes, such as an HTML page, an empty body, a server-info answer with no id or a library with no folder list, is an `*UnusableAnswerError` naming its `Reason`. An over-cap body is a `*ResponseTooLargeError`.
- An item listing holding fewer items than its record count, or a name search that reached the 100-candidate limit, is a `*ShortAnswerError`, returned beside the items read; an item missing from them is not known to be absent.
- A base URL, key, id, name, kind or update refused before anything is sent is a `*ConfigError`.
- Every error type has `IsTransient`, which reports whether trying again can help.

The full reference is on [pkg.go.dev](https://pkg.go.dev/github.com/cplieger/jellyapi).

## How it protects the API key

- The key goes in the `Authorization: MediaBrowser Token="..."` header only, never in a query string. `New` refuses a key holding a space, quote, backslash or non-printable byte, and a base URL with no host name or carrying user information, a query or a fragment.
- Redirects are refused, also on a client passed with `WithHTTPClient`, because Go forwards the `Authorization` header to a redirect on the same host or one of its subdomains and a `307` or `308` would send a write again. The Jellyfin API issues no redirects.
- The built-in transport verifies TLS against the OS store or the CA from `WithCACertPEM`, whatever TLS settings another package gave Go's default transport.
- `New` logs a warning when the base URL is plain `http://` to a host that is not local. It treats `localhost`, a loopback address and a hostname without a dot, such as the container name `jellyfin`, as local.
- The key is a [masked](https://github.com/cplieger/go/tree/main/masked) `Secret`, so printing, logging or JSON-encoding the key, a `Client` or a struct holding either renders `[redacted]`. Your code calls `Reveal` where it stores the key.
- No error renders the key, the base URL or a path you passed: an error names the method, the route and the rule or cause that failed. A transport error carries only its cause class, such as `refused` or `dns`, never the server's address.
- An answer the call decodes is read to at most 4 MB (`WithMaxBodyBytes` changes it); a larger one is a `*ResponseTooLargeError`. Any other body, such as an error page or a write's answer, is discarded after at most 64 KB. A status error renders Go's text for the code, never the reason phrase the server wrote.

A client you pass with `WithHTTPClient` replaces the built-in transport: jellyapi copies it and sets its redirect policy, but that client must verify TLS itself, and `New` refuses `WithCACertPEM` alongside it. A write is sent once by jellyapi; your client's transport, and Go's HTTP/2 transport when the server refuses a stream before processing it, may still send a request again.

## Jellyfin and Emby versions

jellyapi targets Jellyfin 12.4, and its tests replay answers recorded from a Jellyfin 12.4.0 server. With its default settings, Jellyfin 12.4 refuses the legacy `X-Emby-Token` header and `api_key` query; it reads them only when `EnableLegacyAuthorization` is on. jellyapi sends the key in the `Authorization` header only. There is no version detection and no support for older releases.

jellyapi is not built or tested for Emby. Emby serves `GET /System/Info` and `POST /Library/Media/Updated` too, so `Identity` and `ReportMediaUpdated` may work against an Emby server whose base URL ends in `/emby`, if it accepts the key in the `Authorization` header, which is unverified. `Libraries` is not expected to work: Emby documents its libraries at `GET /Library/VirtualFolders/Query`, answering an object rather than a list. The item calls are not expected to work either: Emby's item ids are numbers, and jellyapi accepts only Jellyfin's 32-digit hex ids.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Disclaimer

This project is built with care and follows security best practices, but it is intended for personal / self-hosted use. No guarantees of fitness for production environments. Use at your own risk.

This project was built with AI assistance. The human maintainer defines architecture, supervises implementation, and makes all final decisions.

## License

Apache-2.0. See [LICENSE](LICENSE).
