# Contributing to jellyapi

The [shared rules](https://github.com/cplieger/.github/blob/main/CONTRIBUTING.md) for commits, releases, synced files and checks apply here.

## Rules

- Read Jellyfin's contract from the [`v12.4` tag](https://github.com/jellyfin/jellyfin/tree/v12.4), never `master`. `master` is unreleased, and a field it renames is absent from the servers this library targets.
- Read every wire field the library requires through a pointer type, and refuse a nil one. A plain field turns a key the server omitted into an empty name. A field whose public type documents `""` as absent may stay a plain string.
- Send every request through `Client.do`. It alone sets the headers, refuses redirects, caps the body and names the route in the error.
- An error renders a route constant, a status code, a cap, a count, a `Reason` or an `httpclient.Cause`, and nothing else. The server's text and address, a body byte and the key stay out.
- Implement `IsTransient` on a new error type and add its `_ httpclient.Transient` assertion in `errors.go`. Without it, `httpclient.IsTransient` reads false for a transient failure.
- Append a new `Reason` at the end of its block and give it an arm in `Reason.String`. Inserting one renumbers the exported constants. A missing arm hides which check refused.
- Record a behaviour before documenting it. A recording is a scrubbed file under `testdata/answers/`, as `testdata/README.md` describes. A claim with no recording goes in that file's `## Owed` section.

## Checks

- Run `go test -run TestRecordedAnswers ./...` before committing a recording. It refuses a header outside the allowlist, a credential name, an unscrubbed id, a server name or address, and a missing `request` or `jellyfin` field.
