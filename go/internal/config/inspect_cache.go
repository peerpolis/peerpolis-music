package config

import "time"

// UI Milestone 60.1: bounded, file-backed album inspection cache.
//
// These are restart-only policy defaults, not user-facing settings. The cache
// stores inspection metadata (infohash, torrent name, file index/path/size and
// counts) for album source matching; it never stores media bytes, magnets,
// tracker URLs or tokens. Changing any value takes effect on the next client
// start because the cache is opened once by the resolver.
const (
	// DefaultAlbumInspectCacheMaxEntries bounds the number of inspected
	// releases kept on disk. Eight inspections per album pass and two
	// concurrent workers make 256 entries roughly 32 albums of headroom.
	DefaultAlbumInspectCacheMaxEntries = 256
	// DefaultAlbumInspectCacheMaxBytes bounds the serialized cache file.
	DefaultAlbumInspectCacheMaxBytes int64 = 16 << 20
	// DefaultAlbumInspectCacheMaxEntryBytes bounds one release. Larger file
	// lists stay in memory for the current pass and are not persisted.
	DefaultAlbumInspectCacheMaxEntryBytes int64 = 2 << 20
	// DefaultAlbumInspectCacheMaxFiles bounds one release's file list.
	DefaultAlbumInspectCacheMaxFiles = 15000
	// DefaultAlbumInspectCacheTTL expires an entry. A torrent's file list is
	// immutable for a given infohash, but abandoned torrents should not live
	// forever.
	DefaultAlbumInspectCacheTTL = 7 * 24 * time.Hour
)
