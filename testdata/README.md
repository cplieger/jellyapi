# Recorded answers

Each file under `answers/` is one answer a Jellyfin 12.4.0 server (the `jellyfin/jellyfin:12.4` image) wrote, replayed by the tests through `httptest`. Its fields are:

- `request`: what was asked, and with which kind of credential;
- `jellyfin`: the server version that answered;
- `status`, `headers` and `body`: the answer. Only the `Content-Type` and `Server` headers are kept.

Seven fresh installs answered. The answers for `System/Info`, `Library/VirtualFolders`, `Library/Media/Updated` and the missing route came from one with two libraries, `Movies` at `/media/movies` and `Shows` at `/media/tv`, each holding one short sample file. The `items-by-name-*`, `items-by-id-*` and `refresh-item*` answers came from one with three libraries:

- `Movies` at `/media/movies`: `Sample Movie (2020)`, with two embedded subtitle streams and sidecars tagged `en`, `en.forced`, `en.sdh`, `fr`, `pt-BR`, `sr-Latn` and `xx`, and `Sample Film Two (2021)`;
- `Shows` at `/media/tv`: `Sample Show`, one season, two episodes;
- `Home Videos` at `/media/home`: one clip, which Jellyfin types `Video`.

A third fresh install held one `Shows` library at `/media/tv` with `Flat Show`, two episodes in the series folder itself (no season folder), and `Titled Show`, one episode in `Season 01` whose `.nfo` titles it `Pilot`. It gave `items-by-name-seasons-flat-layout`, `items-by-id-flat-season` (a season with no `Path`), `items-by-name-episode-by-title` and `items-by-name-episode-by-series-name-no-hit`. A fourth install of the same library gave the `items-under-*` answers, and its ids were mapped to the same placeholders as the third's. A fifth install held a `Movies` library at `/media/movies` with 103 movies, 101 of them named `Cap Film NNN (2020)`, one folder `Two Version (2020)` holding `- 1080p.mkv` and `- 720p.mkv`, and an `Empty` library made with no folder. It gave `items-by-name-capped` (101 matches answered with a count of 100), `items-under-library-over-search-cap` (all 103), `items-by-name-blank-term` (a two-space term listing the library), `items-by-id-two-versions` (one item with a media source per file), `virtual-folders-none`, `virtual-folders-with-empty` and `media-updated-body-no-content-type` (a JSON body sent without its `Content-Type`, answered 415). That install fetched online metadata for the two-version movie; its title and ratings were replaced with `Two Version`. In the second set no item had metadata, so each episode is named after its file stem, which is why `items-by-name-episodes-named-by-file` matches the series name.

A sixth install held a `Movies` library with three movies, `Alpha Film (2001)` and `Beta Film (2002)` in one collection and `Gamma Film (2003)` in none. It gave `items-under-library-in-a-collection`, the listing as `ItemsUnder` asks for it, and `items-under-library-collapsed`, the same without `CollapseBoxSetItems`: the collection stands in for its two movies, and the count fits. On this server, whose settings for grouping movies and shows into collections are off as Jellyfin ships them, only an API key gets that answer. A user's session token got all three movies either way, and so did every search by name. A seventh install with the same movies, a second collection, `The Mix`, of two of them and a series gave `items-under-library-all-kinds-in-a-collection` and `items-under-collection`. It was also asked for movies, series, seasons and episodes alone, and for all five kinds together, under three collections, a season and a series, with and without the parameter, with an API key and with a session token: no answer held an item of a kind that was not asked for.

`items-by-id-after-bare-refresh` and `items-by-id-after-refresh` were read after a sidecar was added and the movie refreshed without and with `metadataRefreshMode=Default`. The `*-short` answers were asked with `Limit=1`, the one way found to make the server send fewer items than its `TotalRecordCount`. The administrator answers used an API key made with `POST /Auth/Keys`; the non-administrator ones used a user's session token.

Before a recording is committed, its identifying values are replaced:

- in the first set, every `Id`, `ItemId` and `PrimaryImageItemId` becomes a sequential 32-digit hex placeholder from 1 up; in the second, third, fifth, sixth and seventh, every 32-digit hex value (ids, `ServerId`, `ETag`, image tags, in the request too) becomes one from `0x100`, `0x200`, `0x300`, `0x400` and `0x500` up, and an id written with dashes (a user-data `Key`) gets the same placeholder with dashes. A request `traceId` identifies nothing and is kept. The same value gets the same placeholder within a set, and `00000000000000000000000000000099`, the id no item has, is kept;
- `ServerName` becomes `jellyfin-test`;
- `LocalAddress` becomes `http://jellyfin.invalid:8096`.

`TestRecordedAnswers` checks that every recording names its request and the targeted version, keeps only allowed headers (names compared case-insensitively), holds valid JSON where its media type is JSON, carries no credential name (the legacy `X-Emby-Token` and `X-MediaBrowser-Token` included, in any case), holds no id in either case that is not a placeholder, and holds `ServerName` and `LocalAddress` only as their placeholders. A failure names the field or byte offset, never the value.

## Owed

These behaviours the library documents rest on no recording yet:

- a server whose base URL setting is `/jellyfin` serving the API under that path. `TestNewAcceptsBasePath` only shows the client sends the path; a recording from a server with the setting is owed.
- `ItemsByID` with more ids than Jellyfin's 8 KB request line holds answering a 4xx (`ErrRejected`): a 300-id request (9.9 KB) got no answer before the recording client was stopped, twice. The per-item answer sizes the `ItemsByID` and `ItemsUnder` godocs estimate are also owed.
- `ItemsByID` leaving out an item the key's user may not read. A user with no library access still read the item by id on 12.4.0, so the restriction that hides one (a parental rating or tag block) is not recorded; the godoc says a complete answer speaks for the key's user only.
- `IsMissing=false`, which every `GET /Items` read sends, leaving out virtual items such as a missing episode a metadata plugin adds. The recordings of the first five installs were asked without it, and none holds a missing episode; Jellyfin 12.4's source reads the parameter as its `IsVirtualItem` filter, and the season it makes for a flat series folder is not virtual, so `items-under-series-all-kinds` and `items-by-name-seasons-flat-layout` should answer the same with it.
- `ItemsByID` of an alternate version's id (the second `MediaSource.ID` of a two-version movie) answering count 0, which Jellyfin 12.4's alternate-version filter implies; the godoc and README say so from the source, not a recording.
