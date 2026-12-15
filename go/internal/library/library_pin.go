package library

import (
	"context"
	"errors"
	"strings"
)

// ErrOfflineLibraryUnavailable means the connected daemon cannot serve the
// unified library (older daemon, remote daemon, or no key for the source). The
// pin manager then falls back to its legacy local-copy path.
var ErrOfflineLibraryUnavailable = errors.New("daemon unified library unavailable for this pin")

// OfflineLibraryItem is the daemon's canonical item returned by a library pin.
type OfflineLibraryItem struct {
	PinID        string
	ItemID       string
	ContentID    string
	AbsPath      string
	RelPath      string
	State        string
	Action       string
	SizeBytes    int64
	Artist       string
	Album        string
	Title        string
	TrackNo      int
	DiscNo       int
	Year         int
	MIMEType     string
	Shared       bool
	RemoteDaemon bool
	// UI Milestone 89: daemon-reported provenance, quality and seeding state.
	ProviderKind       string
	ProviderName       string
	Delivery           string
	DebridProviderName string
	ReleaseTitle       string
	GroupName          string
	Codec              string
	BitrateKbps        int
	SampleRateHz       int
	BitDepth           int
	Channels           int
	SeedingActive      bool
	UploadedBytes      uint64
	SeedLinksCount     uint32
}

// OfflineLibraryPinner abstracts the Core M19 library RPC surface used by the
// offline pin manager. Implementations must never copy bytes client-side: a
// successful pin returns the daemon-owned canonical absolute path.
type OfflineLibraryPinner interface {
	// PinOfflineTrack pins (or downloads into) the daemon library and returns
	// the canonical item. It returns ErrOfflineLibraryUnavailable when the
	// source carries no library key or the daemon cannot serve the request.
	PinOfflineTrack(ctx context.Context, spec OfflineTrackSpec, src OfflineResolvedSource, kind, scopeType, scopeID string) (*OfflineLibraryItem, error)
	// UnpinOfflineTracks removes daemon pins by id (and/or content id).
	UnpinOfflineTracks(ctx context.Context, pinIDs, contentIDs []string) error
	// ResolveOfflineLibraryItem reports the current daemon state for one item.
	ResolveOfflineLibraryItem(ctx context.Context, contentID string) (*OfflineLibraryItem, error)
}

// WithLibraryPinner enables pin-through-daemon for canonical library items.
func (m *OfflinePinManager) WithLibraryPinner(pinner OfflineLibraryPinner) *OfflinePinManager {
	if m != nil {
		m.library = pinner
	}
	return m
}

// WithMirror attaches the local library mirror manager used when connected to a remote daemon.
func (m *OfflinePinManager) WithMirror(mirror *MirrorManager) *OfflinePinManager {
	if m != nil {
		m.mirror = mirror
		if mirror != nil && mirror.offlineStore == nil && m.store != nil {
			mirror.WithOfflineStore(m.store)
		}
	}
	return m
}

// WithTrustedOrigins installs a callback returning trusted remote daemon HTTP stream origins.
func (m *OfflinePinManager) WithTrustedOrigins(fn func() []string) *OfflinePinManager {
	if m != nil {
		m.trustedOrigins = fn
	}
	return m
}

// SetPinLibrary records that a pin now references a canonical daemon item.
func (s *OfflinePinStore) SetPinLibrary(ctx context.Context, pinID, daemonPinID, contentID, relPath, localPath string, sizeBytes int64) error {
	return s.SetPinLibraryState(ctx, pinID, daemonPinID, contentID, relPath, localPath, sizeBytes, "present")
}

// SetPinLibraryState also records the observed daemon state (present|missing).
func (s *OfflinePinStore) SetPinLibraryState(ctx context.Context, pinID, daemonPinID, contentID, relPath, localPath string, sizeBytes int64, state string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("offline pin store is not initialized")
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE offline_pins
		 SET daemon_pin_id = CASE WHEN ? != '' THEN ? ELSE daemon_pin_id END,
		     content_id = CASE WHEN ? != '' THEN ? ELSE content_id END,
		     rel_path = CASE WHEN ? != '' THEN ? ELSE rel_path END,
		     local_path = CASE WHEN ? != '' THEN ? ELSE local_path END,
		     size_bytes = CASE WHEN ? > 0 THEN ? ELSE size_bytes END,
		     library_state = CASE WHEN ? != '' THEN ? ELSE library_state END,
		     library_verified_at = CASE WHEN ? != '' THEN strftime('%s','now') ELSE library_verified_at END
		 WHERE pin_id = ?`,
		daemonPinID, daemonPinID, contentID, contentID, relPath, relPath,
		localPath, localPath, sizeBytes, sizeBytes, state, state, state, pinID,
	)
	if err != nil {
		return err
	}
	return nil
}

// SetPinLibraryHealth records the last observed daemon item state (present|missing)
// without changing the pin's canonical path.
func (s *OfflinePinStore) SetPinLibraryHealth(ctx context.Context, pinID, state string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("offline pin store is not initialized")
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE offline_pins
		 SET library_state = ?, library_verified_at = strftime('%s','now')
		 WHERE pin_id = ?`,
		strings.TrimSpace(state), strings.TrimSpace(pinID))
	return err
}

// MarkMirrorContentMissing marks all offline_pins referencing contentID as missing
// (and optionally clears local_path when the mirror file was evicted).
func (s *OfflinePinStore) MarkMirrorContentMissing(ctx context.Context, contentID string, clearLocalPath bool) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("offline pin store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return nil
	}
	if clearLocalPath {
		_, err := s.db.SQL().ExecContext(ctx,
			`UPDATE offline_pins
			 SET library_state = 'missing', local_path = '',
			     library_verified_at = strftime('%s','now')
			 WHERE content_id = ?`,
			cid,
		)
		return err
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE offline_pins
		 SET library_state = 'missing', library_verified_at = strftime('%s','now')
		 WHERE content_id = ?`,
		cid,
	)
	return err
}

// SyncMirrorContentLocation updates local_path, rel_path, root_path, and library_state
// on all offline_pins matching contentID.
func (s *OfflinePinStore) SyncMirrorContentLocation(ctx context.Context, contentID, relPath, rootPath, localPath, libraryState string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("offline pin store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return nil
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE offline_pins
		 SET local_path    = CASE WHEN ? != '' THEN ? ELSE local_path END,
		     rel_path      = CASE WHEN ? != '' THEN ? ELSE rel_path END,
		     root_path     = CASE WHEN ? != '' THEN ? ELSE root_path END,
		     library_state = CASE WHEN ? != '' THEN ? ELSE library_state END,
		     library_verified_at = CASE WHEN ? != '' THEN strftime('%s','now') ELSE library_verified_at END
		 WHERE content_id = ?`,
		strings.TrimSpace(localPath), strings.TrimSpace(localPath),
		strings.TrimSpace(relPath), strings.TrimSpace(relPath),
		strings.TrimSpace(rootPath), strings.TrimSpace(rootPath),
		strings.TrimSpace(libraryState), strings.TrimSpace(libraryState),
		strings.TrimSpace(libraryState),
		cid,
	)
	return err
}

// PinsForLegacyMigration returns pinned rows whose recorded local path is inside
// legacyDir, newest first. These are the client-owned copies eligible for a
// one-time daemon import.
func (s *OfflinePinStore) PinsForLegacyMigration(ctx context.Context, legacyDir string) ([]OfflinePin, error) {
	pins, err := s.ListPins(ctx, "", "", OfflineStatusPinned)
	if err != nil {
		return nil, err
	}
	out := make([]OfflinePin, 0, len(pins))
	for _, p := range pins {
		if p.LocalPath != "" && isPathWithinDir(legacyDir, p.LocalPath) {
			out = append(out, p)
		}
	}
	return out, nil
}
