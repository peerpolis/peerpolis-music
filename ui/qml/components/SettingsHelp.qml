pragma Singleton

import QtQuick

// Per-option settings help (UI Milestone 13, D7).
//
// Keys are `feature.control` — the settings JSON path where one exists,
// otherwise a stable key ("action.clear_cache", "storage.pool_dir").
// Copy lives here (translatable, no core payload bloat); validation and
// persistence stay in Go.
QtObject {
    id: settingsHelp

    readonly property var missing: ({
        text: qsTr("Help text is missing for this setting."),
        note: ""
    })

    readonly property var catalog: ({
        "network.ip_preference_save": {
            text: qsTr("Save the address-family preference."),
            note: qsTr("The daemon persists it and applies it after a restart.")
        },
        "network.ip_preference": {
            text: qsTr("Choose which address family the daemon listens on and prefers when dialing."),
            note: qsTr("Auto prefers a usable IPv6 address and falls back to IPv4. Changing this requires a peerpolisd restart.")
        },
        "settings.index_search_clear": {
            text: qsTr("Clear the settings search and show all sections."),
            note: qsTr("You can also press Esc while the search field is focused.")
        },
        "settings.index_search": {
            text: qsTr("Filter the settings index by section name or keyword."),
            note: qsTr("Matching sections stay in the jump list; clear the field to show all.")
        },
        "settings.back_to_top": {
            text: qsTr("Scroll back to the settings index."),
            note: qsTr("The floating button appears after you scroll down.")
        },
        "settings.index_picker": {
            text: qsTr("Jump directly to a settings section."),
            note: qsTr("The selected section is scrolled into view and remembered while Settings is open.")
        },
        "daemon.grpc_addr": {
            text: qsTr("Unix socket or TCP address used to reach peerpolisd."),
            note: qsTr("Reconnect applies the new address.")
        },
        "daemon.stream_base_url_override": {
            text: qsTr("HTTP base URL used for stream playback."),
            note: qsTr("Leave empty to use the address peerpolisd reports.")
        },
        "action.reconnect": {
            text: qsTr("Reconnect to peerpolisd with the values above.")
        },
        "action.save_connect": {
            text: qsTr("Save these settings and reconnect now.")
        },
        "action.pairing": {
            text: qsTr("Link another device by scanning a QR code.")
        },
        "action.recovery": {
            text: qsTr("Export or restore your 24-word recovery phrase."),
            note: qsTr("Anyone with this phrase can take over your identity."),
            noteLevel: "warning"
        },
        "action.diagnostics": {
            text: qsTr("Inspect NAT, relay, DHT and storage health.")
        },
        "network.bandwidth.upload": {
            text: qsTr("Maximum upload speed for seeding and transfers (KiB/s)."),
            note: qsTr("Public reciprocity enforces a 16 KiB/s floor on any non-zero cap."),
            noteLevel: "warning"
        },
        "network.bandwidth.download": {
            text: qsTr("Maximum download speed (KiB/s). 0 means unlimited.")
        },
        "network.bandwidth.schedule": {
            text: qsTr("Optional time windows with their own caps and weekdays.")
        },
        "action.apply_bandwidth": {
            text: qsTr("Apply these caps to peerpolisd now.")
        },
        "playback.prefer_peerpolis_groups": {
            text: qsTr("Try local and group sources before external addons.")
        },
        "cast.chromecast_enabled": {
            text: qsTr("Chromecast and Google TV devices appear in the cast picker. Casting uses the LAN media server, which peerpolisd enables by default; set [mediaserver] enabled = false in its config.toml to turn that server off.")
        },
        "playback.source_order": {
            text: qsTr("Set the priority order for Internet Archive, Debrid-cached, PeerPolis group, public swarm, and YouTube Music sources."),
            note: qsTr("Local on-disk files always play first.")
        },
        "playback.weak_torrent_min_seeders": {
            text: qsTr("Minimum number of seeders required before an uncached torrent counts as usable instead of falling back to lower-priority sources like YouTube Music."),
            note: qsTr("Default is 2 seeders (torrents with 0 or 1 seeder are treated as weak).")
        },
        "playback.album_source_budget_sec": {
            text: qsTr("How long the album source search keeps listening before it shows a partial result. Sources appear as providers answer, so a longer budget only adds late results; it never delays playback."),
            note: qsTr("Default 45 seconds (10–120). Torznab requests are capped below this budget.")
        },
        "playback.track_source_budget_sec": {
            text: qsTr("How long a track source search may take before playback starts with the best source found so far. Every enabled addon, YouTube Music included, is searched at the same time; the source order only decides which result wins."),
            note: qsTr("Keep this short: every extra second is silence. Default 10 seconds (3–30). The maximum wait for audio is this budget plus up to half of it for YouTube Music extraction — 15 seconds at the default, never less than 12 or more than 40 — and the app then says why it could not play. The album budget never delays playback.")
        },
        "playback.youtube_preferred_format": {
            text: qsTr("Preferred container and codec when streaming or downloading from YouTube Music (Opus by default, or M4A). peerpolisd always selects the highest available bitrate and sample rate."),
            note: qsTr("Synced with peerpolisd and applied to streams, downloads, cache, and offline pins.")
        },
        "playback.quality_profile": {
            text: qsTr("Preferred audio quality when several sources exist."),
            note: qsTr("Higher quality uses more bandwidth.")
        },
        "playback.external_fallback_mode": {
            text: qsTr("Automatic queries external addons when the local copy cannot start now (including after a playback failure); Ask opens Sources first.")
        },
        "playback.audio_output_device_id": {
            text: qsTr("Audio device used for playback.")
        },
        "playback.prefetch_enabled": {
            text: qsTr("Warm the next track so playback starts faster.")
        },
        "playback.prefetch_tier4": {
            text: qsTr("Let prefetch use external public sources.")
        },
        "playback.warm_on_album_view": {
            text: qsTr("Resolve album tracks early so Play starts faster."),
            note: qsTr("Resolve-only: nothing is saved for offline use."),
            noteLevel: "warning"
        },
        "debrid.cloud_mode": {
            text: qsTr("Manual only asks before caching a torrent on your Debrid account."),
            note: qsTr("Auto queues a cache job when you explicitly play an uncached Debrid source."),
            noteLevel: "info"
        },
        "debrid.max_concurrent_jobs": {
            text: qsTr("Maximum number of server-side cache jobs that may hold a provider slot."),
            note: qsTr("Higher values use more of your provider's concurrent download slots."),
            noteLevel: "warning"
        },
        "debrid.per_provider_cap": {
            text: qsTr("Maximum cache jobs per Debrid provider."),
            note: qsTr("Most plans allow one active server-side download per account."),
            noteLevel: "warning"
        },
        "debrid.auto_download_after_cache": {
            text: qsTr("Download a cached album to your offline folder once the provider reports ready."),
            note: qsTr("This uses your bandwidth and disk; it keeps seeding through peerpolisd."),
            noteLevel: "warning"
        },
        "debrid.cache_downloaded_torrents": {
            text: qsTr("Ask your Debrid provider to keep a server-side copy of public torrents this device finished downloading."),
            note: qsTr("This uses your provider quota and shares the torrent's info hash with that provider. It never re-downloads the album to this device and never runs while this switch is off."),
            noteLevel: "warning"
        },
        "playback.prefer_debrid_over_swarm": {
            text: qsTr("Use a Debrid link when the provider already has the release cached.")
        },
        "playback.album_auto_cache": {
            text: qsTr("Cache the rest of the album for faster playback."),
            note: qsTr("Stream cache only — not an offline download; it can be evicted."),
            noteLevel: "warning"
        },
        "playback.remember_session": {
            text: qsTr("Store the active queue, shuffle order, repeat mode, current track and playback position on this device so the player reopens exactly as you left it."),
            note: qsTr("Turning this off deletes the stored session. Nothing is ever sent to the daemon or to peers."),
            noteLevel: "warning"
        },
        "playback.session_status": {
            text: qsTr("Shows what this device has stored for the playback session and whether the last save succeeded.")
        },
        "continuity.enabled": {
            text: qsTr("Share what is playing on this device with your other devices, and let this device continue from them."),
            note: qsTr("The state travels inside your account's private group (Tier 0). Nothing is shared outside your own devices, and continuing never starts playback until you press Play."),
            noteLevel: "warning"
        },
        "continuity.prompt": {
            text: qsTr("Offer the freshest other-device playback as a banner when the app opens."),
            note: qsTr("The prompt is skipped for this device, for muted devices, and for anything older than a day. The devices sheet still lists everything from the last 30 days.")
        },
        "continuity.status": {
            text: qsTr("Shows whether cross-device continuity is available and how many devices will not offer a launch prompt.")
        },
        "remote_control.enabled": {
            text: qsTr("Let another device that knows this daemon's console token control this player after you allow it."),
            note: qsTr("Turning this off detaches this player from the daemon within a few seconds. Allowed controllers stay listed until you revoke them.")
        },
        "remote_control.status": {
            text: qsTr("Shows whether this daemon exposes remote playback control and whether the console is reachable on the LAN."),
            note: qsTr("A LAN console without TLS is reachable by anyone on the network who obtains a token.")
        },
        "remote_control.toasts": {
            text: qsTr("Show a short notification when another allowed device changes playback here.")
        },
        "action.remote_control_revoke": {
            text: qsTr("Revoke one controller's access to this player."),
            note: qsTr("The controller must ask again before it can control this player.")
        },
        "action.remote_control_revoke_all": {
            text: qsTr("Revoke every controller's access to this player."),
            note: qsTr("Every controller must ask again before it can control this player.")
        },
        "action.continuity_devices": {
            text: qsTr("Open the list of devices that last reported playback so you can continue from one of them, paused.")
        },
        "continuity.never_ask": {
            text: qsTr("Restore the launch offer for a device you previously muted."),
            note: qsTr("Muting only affects the launch prompt; the device stays listed and can still be continued on demand.")
        },
        "network.wifi_only_album_cache": {
            text: qsTr("Only auto-cache albums while on Wi-Fi.")
        },
        "network.prefetch_on_metered": {
            text: qsTr("Allow prefetch on metered connections."),
            note: qsTr("Prefetch can use significant mobile data."),
            noteLevel: "warning"
        },
        "playback.audio_backend": {
            text: qsTr("Audio engine: MPV adds gapless and crossfade; Qt is the fallback.")
        },
        "playback.gapless_enabled": {
            text: qsTr("Remove silence between tracks that belong together.")
        },
        "playback.crossfade_sec": {
            text: qsTr("Blend the end of one track into the next (0 disables it).")
        },
        "playback.speed": {
            text: qsTr("Playback rate between 0.5× and 2×. The preference is stored on this device and applied again on the next launch."),
            note: qsTr("Speeds other than 1× can change pitch on some platforms; libmpv preserves pitch.")
        },
        "playback.pause_on_mute": {
            text: qsTr("Pause playback when the player is muted."),
            note: qsTr("Useful when muting replaces pausing; unmuting leaves playback paused until you press play.")
        },
        "playback.silence_skip": {
            text: qsTr("Trim leading and interior near-silent passages while playing. Files are never modified."),
            note: qsTr("Requires the libmpv backend; the Qt Multimedia fallback cannot filter audio.")
        },
        "playback.replaygain_mode": {
            text: qsTr("Normalize loudness using track or album gain.")
        },
        "playback.replaygain_preamp_db": {
            text: qsTr("Adjust normalized loudness up or down.")
        },
        "playback.replaygain_prevent_clipping": {
            text: qsTr("Lower the peak when gain would clip.")
        },
        "action.equalizer": {
            text: qsTr("Open the 10-band equalizer and device presets.")
        },
        "action.manage_addons": {
            text: qsTr("Install and order search addons and Debrid providers.")
        },
        "trackers.use_managed_trackers": {
            text: qsTr("Add enabled open trackers to external public stream requests."),
            note: qsTr("Only public trackers are applied; injection is gated until peerpolisd can guarantee group isolation."),
            noteLevel: "warning"
        },
        "trackers.auto_enable_discovered": {
            text: qsTr("Enable newly learned open trackers automatically."),
            note: qsTr("Off by default. Learned trackers are saved disabled so you can review them; private trackers are never enabled."),
            noteLevel: "warning"
        },
        "trackers.add_url": {
            text: qsTr("Trackers must use http, https, or udp. Credential-bearing URLs are kept private automatically.")
        },
        "action.find_trackers": {
            text: qsTr("Summarize trackers learned on this device. Makes no network requests.")
        },
        "action.enable_all_trackers": {
            text: qsTr("Enable learned open trackers up to the 32-tracker limit.")
        },
        "action.import_trackers": {
            text: qsTr("Paste tracker URLs or a magnet link. Nothing is downloaded; private trackers are skipped.")
        },
        "trackers.private": {
            text: qsTr("Private trackers are stored only as a hash and a redacted host. They are never enabled, injected, or copied.")
        },
        "trackers.local": {
            text: qsTr("Local-network tracker addresses are stored disabled and cannot be enabled in the managed list.")
        },
        "action.injection_gated": {
            text: qsTr("Managed tracker injection is paused until peerpolisd can guarantee group isolation.")
        },
        "network.offline_mode_forced": {
            text: qsTr("Stop all network access and play pinned downloads only."),
            note: qsTr("Downloads, prefetch and scrobbling pause until you turn this off."),
            noteLevel: "warning"
        },
        "network.wifi_quality_profile": {
            text: qsTr("Quality preference while on Wi-Fi.")
        },
        "network.metered_quality_profile": {
            text: qsTr("Quality preference on mobile or metered links.")
        },
        "network.wifi_only_tier0_sync": {
            text: qsTr("Sync your personal (Tier 0) library only on Wi-Fi.")
        },
        "network.wifi_only_proactive_seeding": {
            text: qsTr("Seed proactively only on Wi-Fi.")
        },
        "network.charging_only_sync": {
            text: qsTr("Only sync while the device is charging.")
        },
        "network.state.simulated": {
            text: qsTr("Simulate a connection type to test the rules above."),
            note: qsTr("Simulation affects this client only.")
        },
        "storage.pool_dir": {
            text: qsTr("Folder peerpolisd uses for the shared group pool."),
            note: qsTr("Changing this needs a peerpolisd restart. Existing files are not moved."),
            noteLevel: "warning"
        },
        "storage.cache_dir": {
            text: qsTr("Folder peerpolisd uses for the stream cache."),
            note: qsTr("Changing this needs a peerpolisd restart. Cached files are not moved."),
            noteLevel: "warning"
        },
        "action.storage_refresh": {
            text: qsTr("Re-read the daemon's storage configuration."),
            note: qsTr("Re-reads the daemon's current paths.")
        },
        "acoustid.api_key": {
            text: qsTr("Key used to look up audio fingerprints on AcoustID.")
        },
        "acoustid.fpcalc_path": {
            text: qsTr("Path to the fpcalc binary."),
            note: qsTr("Empty uses the system PATH.")
        },
        "action.save_acoustid": {
            text: qsTr("Save these AcoustID settings.")
        },
        "scrobble.listenbrainz_enabled": {
            text: qsTr("Send your listening history to ListenBrainz.")
        },
        "scrobble.listenbrainz_token": {
            text: qsTr("User token from your ListenBrainz settings page."),
            note: qsTr("Kept in your system keyring (or a local 0600 file you approve), never in settings.json."),
            noteLevel: "info"
        },
        "scrobble.lastfm_enabled": {
            text: qsTr("Send your listening history to Last.fm."),
            note: qsTr("Turning this off stops sending but keeps the authorization on this device.")
        },
        "scrobble.lastfm_api_key": {
            text: qsTr("Your own Last.fm API key (32 hexadecimal characters)."),
            note: qsTr("Only needed when this build ships no application credential, or when you prefer your own API account."),
            noteLevel: "info"
        },
        "scrobble.lastfm_api_secret": {
            text: qsTr("The shared secret of your own Last.fm API account."),
            note: qsTr("Kept in your system keyring; it is never written to settings.json or logs."),
            noteLevel: "info"
        },
        "scrobble.lastfm_byo_key": {
            text: qsTr("Use your own Last.fm API key instead of this build's application credential."),
            note: qsTr("Useful for self-hosted builds and for anyone who already has an API account.")
        },
        "action.scrobble_lastfm_connect": {
            text: qsTr("Open Last.fm in your browser and authorize this app once."),
            note: qsTr("The page must show this app's name. If it does not, close it and do not allow access — anyone can register an app with the same name."),
            noteLevel: "warning"
        },
        "action.scrobble_lastfm_reconnect": {
            text: qsTr("Start a new authorization because Last.fm no longer accepts the stored session."),
            note: qsTr("Queued plays are kept and sent after you reconnect.")
        },
        "action.scrobble_auth_cancel": {
            text: qsTr("Stop waiting for the browser and forget the one-time link."),
            note: qsTr("Nothing is stored when you cancel.")
        },
        "action.scrobble_auth_copy_link": {
            text: qsTr("Copy the one-time authorization link."),
            note: qsTr("The link contains a single-use token. Paste it only into www.last.fm, never into another app or chat."),
            noteLevel: "warning"
        },
        "action.scrobble_lastfm_disconnect": {
            text: qsTr("Remove the Last.fm session from this device."),
            note: qsTr("This cannot revoke the authorization on Last.fm's side; queued plays are kept."),
            noteLevel: "warning"
        },
        "action.scrobble_lastfm_revoke": {
            text: qsTr("Open Last.fm's application settings, where the authorization can really be revoked."),
            note: qsTr("Only Last.fm can revoke it. Revoking there signs this app out everywhere."),
            noteLevel: "warning"
        },
        "action.scrobble_file_fallback": {
            text: qsTr("Store scrobbling credentials in a local file instead of the system keyring."),
            note: qsTr("The file is readable only by your user account (0600). Prefer a keyring when one is available."),
            noteLevel: "warning"
        },
        "action.scrobble_save_user_key": {
            text: qsTr("Store your own Last.fm API key and secret in the system keyring.")
        },
        "action.scrobble_clear_user_key": {
            text: qsTr("Forget your own Last.fm API key on this device."),
            note: qsTr("Plays already queued are kept.")
        },
        "action.scrobble_save_listenbrainz_token": {
            text: qsTr("Store the ListenBrainz token in the system keyring.")
        },
        "action.scrobble_clear_listenbrainz_token": {
            text: qsTr("Forget the ListenBrainz token on this device.")
        },
        "action.flush_scrobbles": {
            text: qsTr("Send queued scrobbles now."),
            note: qsTr("Offline flushes are deferred; nothing is lost.")
        },
        "action.purge_scrobbles": {
            text: qsTr("Delete the local scrobble queue."),
            note: qsTr("This removes your listening history stored on this device. Plays already sent to a provider stay there."),
            noteLevel: "warning"
        },
        "action.save_scrobbles": {
            text: qsTr("Save the scrobbling toggles."),
            note: qsTr("Credentials are never part of this save; they are stored when you connect.")
        },
        "metadata.musicbrainz_enabled": {
            text: qsTr("Use MusicBrainz as the canonical artist and release catalog.")
        },
        "metadata.coverartarchive_enabled": {
            text: qsTr("Fetch high-resolution cover art from Cover Art Archive.")
        },
        "metadata.listenbrainz_enabled": {
            text: qsTr("Use ListenBrainz for popular tracks, similar artists, Artist Similarity and Auto-Radio.")
        },
        "metadata.lrclib_enabled": {
            text: qsTr("Fetch time-synced and plain lyrics from LRCLIB.")
        },
        "home_discover.popular_all_time_enabled": {
            text: qsTr("Show most-listened all-time albums from ListenBrainz on Home.")
        },
        "home_discover.popular_month_enabled": {
            text: qsTr("Show top albums from the last 30 days on Home.")
        },
        "home_discover.popular_by_genre_enabled": {
            text: qsTr("Show notable official albums matching your chosen genre on Home.")
        },
        "home_discover.selected_genre": {
            text: qsTr("Default musical genre for the Popular by Genre shelf.")
        },
        "home_discover.popular_by_decade_enabled": {
            text: qsTr("Show notable official albums from your chosen decade on Home.")
        },
        "home_discover.selected_decade": {
            text: qsTr("Default decade for the Popular by Decade shelf.")
        },
        "home_discover.fresh_releases_enabled": {
            text: qsTr("Show obscure recent community releases from ListenBrainz on Home.")
        },
        "metadata.theaudiodb_enabled": {
            text: qsTr("Artist banners and biographies from TheAudioDB.")
        },
        "metadata.theaudiodb_api_key": {
            text: qsTr("TheAudioDB API key.")
        },
        "metadata.fanarttv_enabled": {
            text: qsTr("Artist artwork from Fanart.tv.")
        },
        "metadata.fanarttv_api_key": {
            text: qsTr("Fanart.tv API key.")
        },
        "metadata.lastfm_enabled": {
            text: qsTr("Extra biographies and similar artists from Last.fm, also used to enrich Auto-Radio when an API key is configured.")
        },
        "metadata.lastfm_api_key": {
            text: qsTr("Last.fm API key for metadata and Auto-Radio similarity.")
        },
        "metadata.deezer_enabled": {
            text: qsTr("Fast search suggestions, artist portraits and Auto-Radio tracks from Deezer's public catalog (no API key). Enabled by default; disable it to stop sending public artist names to api.deezer.com.")
        },
        "action.save_metadata": {
            text: qsTr("Save the provider switches and keys.")
        },
        "action.refresh_cache_stats": {
            text: qsTr("Recompute local cache usage.")
        },
        "action.clear_cache": {
            text: qsTr("Delete cached metadata and artwork."),
            note: qsTr("Artwork downloads again on next view; no library data is removed."),
            noteLevel: "warning"
        },
        "action.clear_artwork": {
            text: qsTr("Delete cached artwork only.")
        },
        "action.clear_track_source_cache": {
            text: qsTr("Clear all or provider-filtered cached per-track source locators so tracks resolve fresh on next play."),
            note: qsTr("Offline downloads and files are never touched.")
        },
        "action.shortcuts": {
            text: qsTr("Open the keyboard shortcuts reference.")
        },
        "debug.enabled": {
            text: qsTr("Write a verbose debug log and enable the Debug view."),
            note: qsTr("Applies immediately and creates an owner-only log file."),
            noteLevel: "warning"
        },
        "action.debug_console": {
            text: qsTr("Open command and event traces.")
        },
        "offline.dir": {
            text: qsTr("Folder where downloaded tracks are stored."),
            note: qsTr("Changing this does not move or delete existing downloads; new downloads use the new folder."),
            noteLevel: "warning"
        },
        "offline.path_actions": {
            text: qsTr("Validate checks the folder before saving; Apply uses it for new downloads; Reset restores the default."),
            note: qsTr("Existing downloads are never moved or deleted."),
            noteLevel: "info"
        },
        "storage.path_actions": {
            text: qsTr("Validate checks the daemon path; Apply saves it and Reset restores the default."),
            note: qsTr("Path changes take effect after peerpolisd restarts."),
            noteLevel: "warning"
        },
        "library.auto_promote": {
            text: qsTr("Promote hash-verified Debrid and external fills into the canonical library automatically."),
            note: qsTr("Promoted tracks become auto-cache pins and may be evicted when the budget is full."),
            noteLevel: "info"
        },
        "library.auto_promote_origins": {
            text: qsTr("Choose which fill sources may be promoted automatically (Debrid and/or External).")
        },
        "library.auto_promote_max_file_bytes": {
            text: qsTr("Maximum single file size (MiB) eligible for automatic promotion.")
        },
        "library.auto_promote_max_album_bytes": {
            text: qsTr("Maximum total album size (MiB) eligible for automatic promotion.")
        },
        "library.auto_promote_max_total_bytes": {
            text: qsTr("Unified total auto-cache budget (MiB) enforced across the library.")
        },
        "library.auto_promote_min_free_bytes": {
            text: qsTr("Minimum free disk space (MiB) that must remain before auto-promotion runs.")
        },
        "library.auto_promote_min_free_percent": {
            text: qsTr("Minimum percentage of free disk space (1–50%) reserved on the library volume.")
        },
        "library.policy_actions": {
            text: qsTr("Apply persists policy edits to peerpolisd; Reset restores the active configuration.")
        },
        "migration.actions": {
            text: qsTr("Open the migration wizard to import a Spotify or YouTube Music export and save playlists back out as M3U8 or JSON."),
            note: qsTr("Everything is parsed locally; no streaming service is contacted and no file is uploaded."),
            noteLevel: "info"
        },
        "library.mirror_enabled": {
            text: qsTr("Keep a local mirror of your peerpolisd content library on this device when connected to a remote daemon."),
            note: qsTr("Dormant when peerpolisd runs on this same machine, so no second local copy is ever written."),
            noteLevel: "info"
        },
        "library.mirror_dir": {
            text: qsTr("Folder on this device used for the remote-daemon library mirror."),
            note: qsTr("Uses the same Artist/Album/Track relative layout as the daemon library."),
            noteLevel: "info"
        },
        "library.mirror_actions": {
            text: qsTr("Browse, apply a custom mirror folder, or reset to the default app data folder."),
            note: qsTr("Existing files are not moved automatically; run Reconcile mirror after changing the folder."),
            noteLevel: "warning"
        },
        "library.mirror_max_bytes": {
            text: qsTr("Maximum disk space (MiB, minimum 256 MiB) allowed for evictable mirror cache items."),
            note: qsTr("Deliberate offline downloads stay protected from automatic eviction."),
            noteLevel: "info"
        },
        "library.mirror_maintenance": {
            text: qsTr("Reconcile checks mirror files against content hashes and the daemon; Evict cache frees evictable cache space."),
            note: qsTr("Deliberate downloads and currently playing tracks are never evicted."),
            noteLevel: "info"
        },
        "desktop.tray": {
            text: qsTr("Keep a system-tray icon while the app is running."),
            note: qsTr("Some desktops require a status-notifier extension; without one the tray controls are unavailable and closing the window quits.")
        },
        "desktop.close_to_tray": {
            text: qsTr("Closing the window hides it to the tray and keeps playback running."),
            note: qsTr("Turn this off to make the close button quit PeerPolis Music.")
        },
        "desktop.notifications": {
            text: qsTr("Show one desktop notification for finished downloads, failed downloads, playback errors and available updates."),
            note: qsTr("Nothing is shown while the main window is active, and duplicate events are suppressed.")
        },
        "desktop.notification_titles": {
            text: qsTr("Include album and track names in desktop notifications."),
            note: qsTr("Off by default. File paths are never included."),
            noteLevel: "warning"
        },
        "desktop.update_check": {
            text: qsTr("Check for a newer release once at launch."),
            note: qsTr("Off by default. The manual Check now button always works; updates are never downloaded or installed automatically.")
        },
        "desktop.update_channel": {
            text: qsTr("Stable receives final releases; Beta also receives prereleases."),
            note: qsTr("A release is labelled signed only after its manifest signature is verified.")
        },
        "desktop.crash_reports": {
            text: qsTr("Save a local crash report on the next fatal error."),
            note: qsTr("Off by default. The report stays on this computer and is never uploaded; you can preview, save or delete it."),
            noteLevel: "warning"
        },
        "action.update_check": {
            text: qsTr("Check the signed update manifest now.")
        },
        "action.update_download_page": {
            text: qsTr("Open the release page in your browser. Nothing is installed.")
        }
    })

    function entry(key) {
        var k = String(key || "")
        if (k.length === 0) return null
        if (!catalog.hasOwnProperty(k)) return null
        return catalog[k]
    }

    function has(key) {
        return entry(key) !== null
    }

    function keys() {
        var out = []
        for (var k in catalog) {
            if (catalog.hasOwnProperty(k)) out.push(k)
        }
        out.sort()
        return out
    }

    function describe(key) {
        var e = entry(key)
        if (!e) return String(missing.text)
        var out = String(e.text || "")
        if (e.noteLevel === "warning" && e.note) {
            out += " " + String(e.note)
        }
        return out
    }
}
