package provider

// This file lists the sources that must not publish a link. They have no path
// matcher, cover host, or artist route; each states its category, status, and
// reason so the closed registry names all 26 Cliamp sources without letting an
// unverified source publish anything.

var inventoryDefinitions = []Definition{
	{
		ID:       IBroadcast,
		Name:     "iBroadcast",
		Category: CategoryStreaming,
		Status:   StatusPrivate,
		Reason: "private library; playback resolves to a signed stream URL and " +
			"ArtworkFor names artwork.ibroadcast.com or a configured server, " +
			"both refused",
	},
	{
		ID:       Telegram,
		Name:     "Telegram",
		Category: CategoryStreaming,
		Status:   StatusPrivate,
		Reason: "chat-internal; there is no public page and embedded art is a " +
			"local file or absent",
	},
	{
		ID:       Bandcamp,
		Name:     "Bandcamp",
		Category: CategoryStreaming,
		Status:   StatusPrivate,
		Reason: "the provider plays through a credentialed Subsonic server " +
			"stream URL; no public track page or cover host is reachable from " +
			"the path",
	},
	{
		ID:       Bilibili,
		Name:     "Bilibili",
		Category: CategoryStreaming,
		Status:   StatusCandidate,
		Reason: "candidate: yt-dlp preserves a public video URL, but no " +
			"allowlisted URL rule or verified public thumbnail host exists yet",
	},
	{
		ID:       Plex,
		Name:     "Plex",
		Category: CategorySelfHosted,
		Status:   StatusPrivate,
		Reason:   "self-hosted library; playback resolves to a token-bearing stream URL",
	},
	{
		ID:       Jellyfin,
		Name:     "Jellyfin",
		Category: CategorySelfHosted,
		Status:   StatusPrivate,
		Reason:   "self-hosted library; playback is an API-key-bearing stream URL",
	},
	{
		ID:       Emby,
		Name:     "Emby",
		Category: CategorySelfHosted,
		Status:   StatusPrivate,
		Reason:   "self-hosted library; playback is an API-key-bearing stream URL",
	},
	{
		ID:       Navidrome,
		Name:     "Navidrome",
		Category: CategorySelfHosted,
		Status:   StatusPrivate,
		Reason:   "self-hosted Subsonic server; playback URL carries u/t credentials",
	},
	{
		ID:       Lyrion,
		Name:     "Lyrion",
		Category: CategorySelfHosted,
		Status:   StatusPrivate,
		Reason: "self-hosted LMS; lyrion:// resolves to a credentialed server " +
			"download URL and embedded art is a local file",
	},
	{
		ID:       Audiobookshelf,
		Name:     "Audiobookshelf",
		Category: CategorySelfHosted,
		Status:   StatusPrivate,
		Reason: "self-hosted library; playback URL carries a token and " +
			"embedded art is a local file",
	},
	{
		ID:       LocalFiles,
		Name:     "Local files",
		Category: CategoryLocal,
		Status:   StatusLocal,
		Reason:   "local filesystem path; embedded art is a local file or data URL",
	},
	{
		ID:       M3UAndPLS,
		Name:     "M3U and PLS",
		Category: CategoryLocal,
		Status:   StatusContainer,
		Reason: "playlist container; each resolved entry is judged by its own " +
			"path and the container has no identity of its own",
	},
	{
		ID:       SSH,
		Name:     "SSH",
		Category: CategoryLocal,
		Status:   StatusLocal,
		Reason:   "remote file path with ssh:// scheme; no public page or provider artwork",
	},
	{
		ID:       InternetRadio,
		Name:     "Internet radio",
		Category: CategoryRadio,
		Status:   StatusStream,
		Reason:   "live stream URL with no stable track identity",
	},
	{
		ID:       CliampRadio,
		Name:     "cliamp radio",
		Category: CategoryRadio,
		Status:   StatusStream,
		Reason: "live channel stream or station file URL with no per-track " +
			"public page or verified provider artwork",
	},
	{
		ID:       Podcasts,
		Name:     "Podcasts",
		Category: CategoryPodcasts,
		Status:   StatusLostIdentity,
		Reason: "episode enclosure audio URL loses any show/episode page " +
			"identity; feed artwork is on arbitrary publisher hosts and refused",
	},
	{
		ID:       Xiaoyuzhou,
		Name:     "Xiaoyuzhou",
		Category: CategoryPodcasts,
		Status:   StatusLostIdentity,
		Reason: "Cliamp resolves the episode page to a CDN audio URL before " +
			"the plugin sees it, so the public episode identity is lost",
	},
}
