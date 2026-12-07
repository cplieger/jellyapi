// Package jellyapi is a small client for the Jellyfin media server's HTTP
// API, targeting Jellyfin 12.4.
//
// [New] takes the server's base URL and an API key as a masked.Secret. [Client.Identity]
// reads which server answered, [Client.Libraries] lists each library's folders,
// [Client.ItemsByName] searches a library by item name, [Client.ItemsUnder]
// lists the items under a library or series, [Client.ItemsByID] reads items
// with their media streams, and [Client.ReportMediaUpdated] and
// [Client.RefreshItem] ask the server to re-read changed paths or one item.
// Every call takes a context, caps the answer it decodes and follows no
// redirect. Every error type has IsTransient, and none renders the API key.
package jellyapi
