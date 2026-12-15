package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// EnsurePin inserts a pending row only when the (scope_type, scope_id, track_key)
// row does not exist. Existing pinned rows are never reset or downgraded.
func (s *OfflinePinStore) EnsurePin(ctx context.Context, pin OfflinePin) (OfflinePin, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return OfflinePin{}, errors.New("offline pin store is not initialized")
	}
	scopeType, err := normalizeOfflineScopeType(pin.ScopeType)
	if err != nil {
		return OfflinePin{}, err
	}
	pin.ScopeType = scopeType
	pin.ScopeID = strings.TrimSpace(pin.ScopeID)
	pin.RecordingMBID = strings.TrimSpace(pin.RecordingMBID)
	pin.Title = strings.TrimSpace(pin.Title)
	pin.Artist = strings.TrimSpace(pin.Artist)
	pin.Album = strings.TrimSpace(pin.Album)
	pin.TrackKey = strings.TrimSpace(pin.TrackKey)
	if pin.TrackKey == "" {
		pin.TrackKey = CanonicalTrackKey(pin.RecordingMBID, pin.Artist, pin.Title)
	}
	if pin.TrackKey == "track:|" {
		return OfflinePin{}, errors.New("offline pin requires track_key, recording_mbid, or title")
	}
	if pin.ScopeID == "" {
		if scopeType == OfflineScopeLiked {
			pin.ScopeID = OfflineScopeLiked
		} else if scopeType == OfflineScopeTrack {
			pin.ScopeID = pin.TrackKey
		}
	}
	existing, found, err := s.GetPin(ctx, pin.ScopeType, pin.ScopeID, pin.TrackKey)
	if err != nil {
		return OfflinePin{}, err
	}
	if found {
		return existing, nil
	}
	pin.Status = OfflineStatusPending
	pin.PinID = strings.TrimSpace(pin.PinID)
	if pin.PinID == "" {
		pin.PinID = newUUID()
	}
	_, err = s.db.SQL().ExecContext(ctx,
		`INSERT INTO offline_pins (
			pin_id, scope_type, scope_id, track_key, recording_mbid,
			title, artist, album, group_id, pieces_root,
			local_path, root_path, size_bytes, status, last_error, pinned_at,
			pin_kind, daemon_pin_id, content_id, rel_path, library_state,
			library_verified_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', '', '', ?, 0, ?, '', 0, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(scope_type, scope_id, track_key) DO NOTHING`,
		pin.PinID, pin.ScopeType, pin.ScopeID, pin.TrackKey, pin.RecordingMBID,
		pin.Title, pin.Artist, pin.Album, pin.RootPath, OfflineStatusPending,
		NormalizePinKind(pin.PinKind), strings.TrimSpace(pin.DaemonPinID),
		strings.TrimSpace(pin.ContentID), strings.TrimSpace(pin.RelPath),
		strings.TrimSpace(pin.LibraryState),
	)
	if err != nil {
		return OfflinePin{}, fmt.Errorf("ensure offline pin: %w", err)
	}
	got, found, err := s.GetPin(ctx, pin.ScopeType, pin.ScopeID, pin.TrackKey)
	if err != nil {
		return OfflinePin{}, err
	}
	if !found {
		return OfflinePin{}, errors.New("offline pin row disappeared after insert")
	}
	return got, nil
}

// GetPin returns one row by scope and track key.
func (s *OfflinePinStore) GetPin(ctx context.Context, scopeType, scopeID, trackKey string) (OfflinePin, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return OfflinePin{}, false, errors.New("offline pin store is not initialized")
	}
	var p OfflinePin
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT pin_id, scope_type, scope_id, track_key, recording_mbid,
		        title, artist, album, group_id, pieces_root,
		        local_path, root_path, size_bytes, status, last_error, pinned_at,
		        pin_kind, daemon_pin_id, content_id, rel_path, library_state,
		        library_verified_at,
		        origin_provider_kind, origin_provider_name, origin_delivery,
		        origin_debrid_provider, origin_source_label, origin_release_title,
		        origin_group_name, origin_info_hash, codec, bitrate_kbps,
		        sample_rate_hz, bit_depth, channels
		 FROM offline_pins
		 WHERE scope_type = ? AND scope_id = ? AND track_key = ? LIMIT 1`,
		scopeType, scopeID, trackKey,
	).Scan(
		&p.PinID, &p.ScopeType, &p.ScopeID, &p.TrackKey, &p.RecordingMBID,
		&p.Title, &p.Artist, &p.Album, &p.GroupID, &p.PiecesRoot,
		&p.LocalPath, &p.RootPath, &p.SizeBytes, &p.Status, &p.LastError, &p.PinnedAt,
		&p.PinKind, &p.DaemonPinID, &p.ContentID, &p.RelPath, &p.LibraryState,
		&p.LibraryVerifiedAt,
		&p.OriginProviderKind, &p.OriginProviderName, &p.OriginDelivery,
		&p.OriginDebridProvider, &p.OriginSourceLabel, &p.OriginReleaseTitle,
		&p.OriginGroupName, &p.OriginInfoHash, &p.Codec, &p.BitrateKbps,
		&p.SampleRateHz, &p.BitDepth, &p.Channels,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return OfflinePin{}, false, nil
	}
	if err != nil {
		return OfflinePin{}, false, fmt.Errorf("get offline pin: %w", err)
	}
	return p, true, nil
}

// MarkScopeCanceled marks unfinished rows of one scope as canceled.
func (s *OfflinePinStore) MarkScopeCanceled(ctx context.Context, scopeType, scopeID string) (int, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, errors.New("offline pin store is not initialized")
	}
	res, err := s.db.SQL().ExecContext(ctx,
		`UPDATE offline_pins
		 SET status = 'error', last_error = 'canceled'
		 WHERE scope_type = ? AND scope_id = ? AND status IN ('pending', 'downloading')`,
		scopeType, scopeID,
	)
	if err != nil {
		return 0, fmt.Errorf("mark offline scope canceled: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// PinnedScopeTracks returns pinned track keys and recording MBIDs per scope.
func (s *OfflinePinStore) PinnedScopeTracks(ctx context.Context) (map[string][]string, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("offline pin store is not initialized")
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT scope_type, scope_id, track_key, recording_mbid
		 FROM offline_pins
		 WHERE status = 'pinned' AND local_path != ''`)
	if err != nil {
		return nil, fmt.Errorf("query pinned scope tracks: %w", err)
	}
	defer rows.Close()
	out := make(map[string][]string)
	seen := make(map[string]map[string]bool)
	for rows.Next() {
		var st, sid, tk, mbid string
		if err := rows.Scan(&st, &sid, &tk, &mbid); err != nil {
			return nil, err
		}
		key := st + ":" + sid
		if seen[key] == nil {
			seen[key] = make(map[string]bool)
		}
		for _, v := range []string{strings.TrimSpace(tk), strings.TrimSpace(mbid)} {
			if v == "" || seen[key][v] {
				continue
			}
			seen[key][v] = true
			out[key] = append(out[key], v)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
