# Jellyfin and Emby versions

This page says which server versions jellyapi works with, for developers whose server is not Jellyfin 12.4.

## Jellyfin

jellyapi targets Jellyfin 12.4, and its tests replay answers recorded from a Jellyfin 12.4.0 server. It has no version detection and no support for older releases. It never checks the server's version, so it sends the same requests to any release.

jellyapi sends the key in the `Authorization` header only. With its default settings, Jellyfin 12.4 refuses the older `X-Emby-Token` header and `api_key` query parameter. It reads them only when its `EnableLegacyAuthorization` setting is on.

## Routes it calls

`Identity` reads `GET /System/Info`, and `Libraries` reads `GET /Library/VirtualFolders`. `ItemsByName`, `ItemsUnder` and `ItemsByID` read `GET /Items`. `ReportMediaUpdated` sends `POST /Library/Media/Updated`, and `RefreshItem` sends `POST /Items/{id}/Refresh`.

## Emby

jellyapi is not built or tested for Emby.

Emby serves `GET /System/Info` and `POST /Library/Media/Updated` too. So `Identity` and `ReportMediaUpdated` may work against an Emby server whose base URL ends in `/emby`. They work only if Emby accepts the key in the `Authorization` header, which is untested.

`Libraries` is not expected to work. Emby documents its libraries at `GET /Library/VirtualFolders/Query`, answering an object rather than a list.

The item calls are not expected to work either. Emby's item ids are numbers, and jellyapi accepts only Jellyfin's ids of 32 lower-case hex digits.
