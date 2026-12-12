package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// UI Milestone 69: external playlist provenance.
//
// playlist_imports maps an external playlist identity (source + external_id)
// to the local playlist it was imported into. The mapping is the only reason a
// re-import appends to the same playlist instead of creating a new one.

// PlaylistImportProvenance describes one applied playlist.
type PlaylistImportProvenance struct {
	Source       string
	ExternalID   string
	SourceName   string
	Fingerprint  string
	Detected     int
	Duplicates   int
	Unmatched    int
	IdentityOnly int
}

// PlaylistImportLink is the local playlist an external identity maps to.
type PlaylistImportLink struct {
	PlaylistID   string
	PlaylistName string
}

// LookupPlaylistImport returns the local playlist previously mapped to
// (source, externalID), if any.
func (s *LibraryStore) LookupPlaylistImport(ctx context.Context, source, externalID string) (PlaylistImportLink, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return PlaylistImportLink{}, false, errors.New("library store is not initialized")
	}
	source = strings.TrimSpace(source)
	externalID = strings.TrimSpace(externalID)
	if source == "" || externalID == "" {
		return PlaylistImportLink{}, false, nil
	}
	var link PlaylistImportLink
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT pi.playlist_id, COALESCE(p.name, '')
		 FROM playlist_imports pi
		 LEFT JOIN playlists p ON p.id = pi.playlist_id
		 WHERE pi.source = ? AND pi.external_id = ? LIMIT 1`,
		source, externalID).Scan(&link.PlaylistID, &link.PlaylistName)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaylistImportLink{}, false, nil
	}
	if err != nil {
		return PlaylistImportLink{}, false, fmt.Errorf("lookup playlist import: %w", err)
	}
	if strings.TrimSpace(link.PlaylistID) == "" {
		return PlaylistImportLink{}, false, nil
	}
	return link, true, nil
}

// ImportPlaylistTracksRecorded is ImportPlaylistTracks plus the provenance
// upsert in the same transaction.
func (s *LibraryStore) ImportPlaylistTracksRecorded(ctx context.Context, target PlaylistImportTarget, tracks []LibraryTrack, prov PlaylistImportProvenance) (PlaylistImportWriteResult, error) {
	if strings.TrimSpace(prov.Source) == "" || strings.TrimSpace(prov.ExternalID) == "" {
		return PlaylistImportWriteResult{}, errors.New("import provenance requires source and external_id")
	}
	return s.importPlaylistTracksTx(ctx, target, tracks, &prov)
}

func (s *LibraryStore) upsertPlaylistImportTx(ctx context.Context, tx *sql.Tx, playlistID string, result PlaylistImportWriteResult, prov PlaylistImportProvenance) error {
	playlistID = strings.TrimSpace(playlistID)
	if playlistID == "" {
		return nil
	}
	now := s.now().UTC().Unix()
	_, err := tx.ExecContext(ctx,
		`INSERT INTO playlist_imports (
			id, source, external_id, playlist_id, source_name, fingerprint,
			imported_entries, added_entries, duplicate_entries, unmatched_entries,
			identity_only_entries, first_imported_at_unix, last_imported_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source, external_id) DO UPDATE SET
			playlist_id = excluded.playlist_id,
			source_name = excluded.source_name,
			fingerprint = excluded.fingerprint,
			imported_entries = excluded.imported_entries,
			added_entries = excluded.added_entries,
			duplicate_entries = excluded.duplicate_entries,
			unmatched_entries = excluded.unmatched_entries,
			identity_only_entries = excluded.identity_only_entries,
			last_imported_at_unix = excluded.last_imported_at_unix`,
		newUUID(), strings.TrimSpace(prov.Source), strings.TrimSpace(prov.ExternalID),
		playlistID, truncateImportField(prov.SourceName, newWarningSet(nil)),
		strings.TrimSpace(prov.Fingerprint),
		prov.Detected, result.Added, prov.Duplicates+result.DuplicatesInPlaylist,
		prov.Unmatched, prov.IdentityOnly, now, now,
	)
	if err != nil {
		return fmt.Errorf("record playlist import: %w", err)
	}
	return nil
}
