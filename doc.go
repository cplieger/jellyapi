// Package jellyapi is a small client for the Jellyfin media server's HTTP
// API, targeting Jellyfin 12.4.
//
// [New] takes the server's address, an API key as a masked.Secret and the
// http.Client that carries the requests. [Client.Identity]
// reads which server answered, [Client.Libraries] lists each library's folders,
// [Client.ItemsByName] searches a library by item name, [Client.ItemsUnder]
// lists the items under a library or series, [Client.ItemsByID] reads items
// with their media streams, and [Client.ReportMediaUpdated] and
// [Client.RefreshItem] ask the server to re-read changed paths or one item.
//
// The requests go through github.com/cplieger/go/outbound/rest, so its errors
// are this package's too. None shows the API key, the address or an argument.
package jellyapi
