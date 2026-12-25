# Contributing to jellyapi

The [shared rules](https://github.com/cplieger/.github/blob/main/CONTRIBUTING.md) for commits, releases, synced files and checks apply here.

## Rules

- Read Jellyfin's contract from the [`v12.4` tag](https://github.com/jellyfin/jellyfin/tree/v12.4), never `master`. `master` is unreleased, and a field it renames is absent from the servers this library targets.
- Read every wire field the library requires through a pointer type, and refuse a nil one. A plain field turns a key the server omitted into an empty name. A field whose public type documents `""` as absent may stay a plain string.
- Send every read through `Client.server` and every write through `Client.write`, which refuses an answer that holds something.
- An error says fixed words, a route as it is written, a status code or a count, and nothing else. The server's text and address, an argument and the key stay out.
- Name what makes an answer unusable as a `flaw`, with the place and fixed words, and return it through `unusable`.
- Record a behaviour before documenting it. A recording is a scrubbed file under `testdata/answers/`, as `testdata/README.md` describes. A claim with no recording goes in that file's `## Owed` section.

## Checks

- Run `go test -run TestRecordedAnswers ./...` before committing a recording. It refuses a header outside the allowlist, a credential name, an unscrubbed id, a server name or address, and a missing `request` or `jellyfin` field.
