# Third-party notices

The daemon talks to three external services. It vendors neither their code nor
their data; this file records what each service supplies, how the daemon uses
it, and the terms it is used under.

## MusicBrainz

Used as the keyless residue catalog: when no provider page and no publishable
player image cover a track, the daemon sends the artist and title to the
MusicBrainz web service and reads the recording, artist, and release-group
identifiers it returns.

- Service: <https://musicbrainz.org/>
- API documentation: <https://musicbrainz.org/doc/MusicBrainz_API>
- Data licence: the core database is CC0 1.0; supplementary data is
  CC BY-NC-SA 3.0. See <https://musicbrainz.org/doc/About/Data_License>.
- The daemon stores responses only in its own process cache and publishes links
  to MusicBrainz pages. It does not redistribute the data.
- Requests carry a descriptive `User-Agent` naming the binary, the release, and
  this repository, and are paced to the service's one-request-per-second limit.

## Cover Art Archive

Used to find an album-level front image for a release group MusicBrainz
returned.

- Service: <https://coverartarchive.org/>
- API documentation: <https://musicbrainz.org/doc/Cover_Art_Archive/API>
- Images are copyrighted by their respective owners. The daemon does not
  download, store, or redistribute them: it links Discord to the archive's
  `front-500` URL, and Discord's image proxy fetches the bytes. MusicBrainz
  pages may be used without a key; the archive's images are hotlinked only.
- The archive is a joint project of the Internet Archive and MusicBrainz.

## Last.fm

Optional. Used only when `plugins.discord-rpc.lastfm_api_key` is configured.

- Service: <https://www.last.fm/>
- API documentation: <https://www.last.fm/api>
- API terms: <https://www.last.fm/api/tos>
- The daemon reads the track's image and public page URLs from
  `track.getInfo`; it keeps them only in its process cache and publishes links,
  not copies of the data. The daemon does not scrobble.
- Since 1 December 2026 Last.fm requires the key's owner to have an active Pro
  subscription for non-scrobbling methods. The daemon falls through to the
  keyless sources when the key is refused.

## SoundCloud

Used to supply a SoundCloud track's own cover. When the playback path is a
SoundCloud track page, the daemon reads that page's public oEmbed document and
publishes the `thumbnail_url` it returns; it does not download or store the
image.

- Service: <https://soundcloud.com/>
- Endpoint: <https://soundcloud.com/oembed> (public oEmbed, no key)
- The document is requested once per track, with a descriptive `User-Agent`,
  and cached for an hour; an answer without a thumbnail is retried after 30
  seconds. Only a SoundCloud track page is requested.
- The image URL is accepted only on `i1`-`i4.sndcdn.com`, and Discord's image
  proxy fetches the bytes.
- Terms: <https://soundcloud.com/terms-of-use> and
  <https://developers.soundcloud.com/docs/api/terms-of-use>.
