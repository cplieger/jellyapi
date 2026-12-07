# Third-party code

This scaffold copies no third-party code. Its routes, fields and auth header follow Jellyfin's published API ([api.jellyfin.org](https://api.jellyfin.org/), Jellyfin 12.4.0).

Some code is reused from the same author's libraries, Copyright 2026 cplieger, under the same Apache-2.0 license: the replay server and recorded-answer loader in `fixtures_test.go` follow github.com/cplieger/plexapi's `fixtures_test.go`, and the constructor, options, transport and error shapes follow github.com/cplieger/plexapi and github.com/cplieger/arrapi.

The Go Jellyfin clients surveyed were read for ideas only: sj14/jellyfin-go (MIT), plurano/goenvoy (MIT), hrfee/mediabrowser (MIT) and dweymouth/go-jellyfin (GPL-3.0). No line of theirs is included, so no notice is owed.
