# Finding items and refreshing them

This page shows how to find the Jellyfin item for a file and wait for the server to re-read it, for developers writing that code with jellyapi.

## The full example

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
	return err // a *ShortAnswerError: some hits are missing, so list the library with ItemsUnder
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

## Servers and libraries

`Identity` returns the server's id, so your tool can tell whether the same server answered as last time. If your program keeps data about items, ask at each start and compare the id with the one you saved. Another id is another server, so read that data anew. Any valid key may read it.

`Libraries` returns each library's `ItemID` and its folders as the server sees them. For a server in a container, those folders are its mount paths. `Libraries` needs an administrator's key.

## Searching by name

`ItemsByName` searches one library by item name and returns every hit with its path. It does not filter by path, because Jellyfin ignores a path filter, so match the `Path` of each hit yourself.

The search matches part of the item's own name. An episode is found by its episode title, never by its show's name. A name with no letter or digit, such as a blank name or one of only punctuation or symbols, is refused before sending. Jellyfin would list the whole library for it.

Jellyfin counts at most 100 search candidates. A search with 100 hits or more returns them with a `*ShortAnswerError` whose `Capped` is set. To see every item, list the library or series with `ItemsUnder`.

## Listing a library or a series

`ItemsUnder` lists every item of the kinds you name under a library or a series, so a series' episodes are reached without their titles. To reach a show's episodes, find the show with `ItemsByName`, then list them with `ItemsUnder(ctx, show.ID, jellyapi.KindEpisode)` and match each episode by `Path`.

A show can lie in two folders of one library, such as a second folder for 4K. An API key gets the show and its seasons once for each folder. A user's session token gets the show once and its season once, each with the path of either folder, but every episode of both. That is so while Jellyfin's library option to merge series that are spread across several folders is on, as it is by default.

Jellyfin can hold a virtual item with no file, such as a missing episode a metadata plugin adds. `ItemsByName`, `ItemsUnder` and `ItemsByID` leave such items out, because there is no file to match.

`ItemsByName` and `ItemsUnder` take only the five video kinds: `KindMovie`, `KindSeries`, `KindSeason`, `KindEpisode` and `KindVideo`. With no kind named, they search all five. They cannot list music or book items.

## Reading items by id

`ItemsByID` reads items with their media sources and streams, sidecar subtitle files included. It reads an item of any type by its Jellyfin id, so a library folder's id answers an item whose `Kind` is `CollectionFolder`. An id must be 32 lower-case hex digits, or the call is a `*ConfigError` before sending.

A movie whose folder holds alternate versions, such as `Film - 1080p.mkv` and `Film - 720p.mkv`, is one item with one media source per file. An alternate version's id, a `MediaSource.ID` other than its item's, is missing from a complete answer, because Jellyfin lists it only under its primary item. Read the item by `Item.ID` instead.

A missing `Item.ID` in a complete `ItemsByID` answer, from the server whose id you saved, means that it holds no such item, such as one deleted since its id was stored, holds it only as a virtual item, or does not show it to the user whose session token you send. That user may lack the right to a library. Asked for both ids of a show that lies in two folders at once, that user gets one item, though each id alone is found. Read with an API key before treating an item as gone.

A stream's `Index` changes when a sidecar is added, so match streams by `Path` or language, never by index.

## Partial answers

Each of `ItemsByName`, `ItemsUnder` and `ItemsByID` compares the items it got with the total the server says it holds. When it got fewer, it returns them with a `*ShortAnswerError`, so an item missing from them may still exist. An empty list with no error means the server counted no item. From `ItemsByID`, a missing item may still exist, as [Reading items by id](#reading-items-by-id) explains.

## Size limits

An answer is decoded from at most 4 MB, which `WithMaxBodyBytes` changes. A larger answer is a `*ResponseTooLargeError`. 4 MB holds about 5,000 items from `ItemsUnder`, so list a series rather than a large library. It holds about 250 video items with their streams from `ItemsByID`.

`ItemsByID` sends its ids in the request line and does not split a long list. The line may hold 8 KB: Jellyfin 12.4.0 answered 245 ids, and refused 250 with a 414, which is an `ErrRejected`. A longer base path or a proxy with a lower limit leaves room for fewer, so send at most about 200 ids per call.

## Asking the server to re-read files

`RefreshItem` asks the server to re-read one item now, without the library monitor delay. It needs an administrator's key and only queues the refresh, so read the item again until the change shows, under a deadline.

`ReportMediaUpdated` tells the server which paths changed. The server re-reads them after its library monitor delay, which is 60 seconds by default. Pass each path as the server sees it.

`ReportMediaUpdated` succeeds for any path, a path outside every library included, because Jellyfin accepts every report and rescans only the libraries holding a path. Both calls are sent once and never retried.
