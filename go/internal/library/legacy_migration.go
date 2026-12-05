package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Legacy migration statuses. `verified` means the daemon confirmed a canonical
// item with the expected size; only then may the local duplicate be deleted.
const (
	MigrationStatusPending   = "pending"
	MigrationStatusImported  = "imported"
	MigrationStatusDuplicate = "duplicate"
	MigrationStatusVerified  = "verified"
	MigrationStatusDeleted   = "deleted"
	MigrationStatusFailed    = "failed"
)

// LegacyMigration is one local legacy file's migration journal row.
type LegacyMigration struct {
	LocalPath     string
	PinID         string
	TrackKey      string
	Status        string
	ContentID     string
	CanonicalPath string
	SizeBytes     int64
	Error         string
	UpdatedAt     int64
}

// LibraryMigrationStore persists the resumable legacy import journal.
type LibraryMigrationStore struct {
	db  *DB
	now func() time.Time
}

// NewLibraryMigrationStore wraps the client metadata database.
func NewLibraryMigrationStore(db *DB) *LibraryMigrationStore {
	return &LibraryMigrationStore{db: db, now: time.Now}
}

// WithClock overrides the store clock (tests).
func (s *LibraryMigrationStore) WithClock(fn func() time.Time) *LibraryMigrationStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

func (s *LibraryMigrationStore) upsert(ctx context.Context, m LegacyMigration) error {
	if s == nil || s.db == nil {
		return errors.New("library migration store is not initialized")
	}
	at := m.UpdatedAt
	if at == 0 {
		at = s.now().UTC().Unix()
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO library_migrations (
			local_path, pin_id, track_key, status, content_id, canonical_path, size_bytes, error, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(local_path) DO UPDATE SET
			pin_id = CASE WHEN excluded.pin_id != '' THEN excluded.pin_id ELSE library_migrations.pin_id END,
			track_key = CASE WHEN excluded.track_key != '' THEN excluded.track_key ELSE library_migrations.track_key END,
			status = excluded.status,
			content_id = CASE WHEN excluded.content_id != '' THEN excluded.content_id ELSE library_migrations.content_id END,
			canonical_path = CASE WHEN excluded.canonical_path != '' THEN excluded.canonical_path ELSE library_migrations.canonical_path END,
			size_bytes = CASE WHEN excluded.size_bytes > 0 THEN excluded.size_bytes ELSE library_migrations.size_bytes END,
			error = excluded.error,
			updated_at = excluded.updated_at`,
		m.LocalPath, m.PinID, m.TrackKey, m.Status, m.ContentID, m.CanonicalPath,
		m.SizeBytes, m.Error, at,
	)
	if err != nil {
		return fmt.Errorf("upsert library migration: %w", err)
	}
	return nil
}

// Get returns one journal row.
func (s *LibraryMigrationStore) Get(ctx context.Context, localPath string) (*LegacyMigration, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("library migration store is not initialized")
	}
	var m LegacyMigration
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT local_path, pin_id, track_key, status, content_id, canonical_path, size_bytes, error, updated_at
		 FROM library_migrations WHERE local_path = ?`, localPath).
		Scan(&m.LocalPath, &m.PinID, &m.TrackKey, &m.Status, &m.ContentID, &m.CanonicalPath,
			&m.SizeBytes, &m.Error, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get library migration: %w", err)
	}
	return &m, nil
}

// List returns journal rows filtered by status (empty = all), oldest first.
func (s *LibraryMigrationStore) List(ctx context.Context, status string) ([]LegacyMigration, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("library migration store is not initialized")
	}
	query := `SELECT local_path, pin_id, track_key, status, content_id, canonical_path, size_bytes, error, updated_at
	          FROM library_migrations`
	args := []any{}
	if st := strings.TrimSpace(status); st != "" {
		query += " WHERE status = ?"
		args = append(args, st)
	}
	query += " ORDER BY updated_at ASC, local_path ASC"
	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list library migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []LegacyMigration
	for rows.Next() {
		var m LegacyMigration
		if err := rows.Scan(&m.LocalPath, &m.PinID, &m.TrackKey, &m.Status, &m.ContentID,
			&m.CanonicalPath, &m.SizeBytes, &m.Error, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MigrationStats summarizes the journal for Settings.
type MigrationStats struct {
	Total     int  `json:"total"`
	Pending   int  `json:"pending"`
	Imported  int  `json:"imported"`
	Duplicate int  `json:"duplicate"`
	Verified  int  `json:"verified"`
	Deleted   int  `json:"deleted"`
	Failed    int  `json:"failed"`
	Complete  bool `json:"complete"`
}

// Stats aggregates journal rows by status.
func (s *LibraryMigrationStore) Stats(ctx context.Context) (MigrationStats, error) {
	if s == nil || s.db == nil {
		return MigrationStats{}, errors.New("library migration store is not initialized")
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT status, COUNT(1) FROM library_migrations GROUP BY status`)
	if err != nil {
		return MigrationStats{}, fmt.Errorf("library migration stats: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var st MigrationStats
	for rows.Next() {
		var (
			status string
			count  int
		)
		if err := rows.Scan(&status, &count); err != nil {
			return MigrationStats{}, err
		}
		st.Total += count
		switch status {
		case MigrationStatusPending:
			st.Pending = count
		case MigrationStatusImported:
			st.Imported = count
		case MigrationStatusDuplicate:
			st.Duplicate = count
		case MigrationStatusVerified:
			st.Verified = count
		case MigrationStatusDeleted:
			st.Deleted = count
		case MigrationStatusFailed:
			st.Failed = count
		}
	}
	st.Complete = st.Total > 0 && st.Pending == 0 && st.Failed == 0 && st.Deleted == st.Total
	return st, rows.Err()
}

// LegacyImportEntry is one daemon import request (paths are local absolute files).
type LegacyImportEntry struct {
	Path          string
	Artist        string
	AlbumArtist   string
	Album         string
	Title         string
	TrackNo       int
	DiscNo        int
	Year          int
	RecordingMBID string
	ScopeType     string
	ScopeID       string
	PinID         string
}

// LegacyImportResult is the daemon's per-entry outcome.
type LegacyImportResult struct {
	PinID     string
	Status    string
	ContentID string
	AbsPath   string
	RelPath   string
	SizeBytes int64
	Error     string
}

// LegacyLibraryImporter abstracts the daemon's ImportLibraryLegacy and resolve RPCs.
type LegacyLibraryImporter interface {
	ImportLegacyFiles(ctx context.Context, entries []LegacyImportEntry) ([]LegacyImportResult, error)
	ResolveLibraryItem(ctx context.Context, contentID string) (*OfflineLibraryItem, error)
}

// LegacyMigrator imports the client's flat offline directory into the daemon
// library and deletes local duplicates only after a verified canonical copy.
type LegacyMigrator struct {
	store    *LibraryMigrationStore
	pins     *OfflinePinStore
	legacy   string
	importer LegacyLibraryImporter
	now      func() time.Time
}

// NewLegacyMigrator constructs the migrator for legacyDir.
func NewLegacyMigrator(store *LibraryMigrationStore, pins *OfflinePinStore, legacyDir string, importer LegacyLibraryImporter) *LegacyMigrator {
	return &LegacyMigrator{
		store: store, pins: pins, legacy: filepath.Clean(strings.TrimSpace(legacyDir)),
		importer: importer, now: time.Now,
	}
}

// Scan populates the journal from pinned files and orphan media under legacyDir.
// It is idempotent and never deletes anything.
func (m *LegacyMigrator) Scan(ctx context.Context) (MigrationStats, error) {
	if m == nil || m.store == nil {
		return MigrationStats{}, errors.New("legacy migrator is not initialized")
	}
	known := map[string]struct{}{}
	if m.pins != nil && m.legacy != "" {
		pins, err := m.pins.PinsForLegacyMigration(ctx, m.legacy)
		if err == nil {
			for _, p := range pins {
				known[filepath.Clean(p.LocalPath)] = struct{}{}
				existing, _ := m.store.Get(ctx, p.LocalPath)
				if existing != nil {
					if existing.PinID == "" {
						existing.PinID = p.PinID
						_ = m.store.upsert(ctx, *existing)
					}
					continue
				}
				_ = m.store.upsert(ctx, LegacyMigration{
					LocalPath: filepath.Clean(p.LocalPath), PinID: p.PinID, TrackKey: p.TrackKey,
					Status: MigrationStatusPending, SizeBytes: p.SizeBytes,
				})
			}
		}
	}
	if m.legacy != "" {
		_ = filepath.WalkDir(m.legacy, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != m.legacy && strings.HasPrefix(filepath.Base(path), ".") {
					return fs.SkipDir
				}
				return nil
			}
			clean := filepath.Clean(path)
			if _, ok := known[clean]; ok {
				return nil
			}
			base := filepath.Base(clean)
			if strings.HasPrefix(base, ".") || !isLegacyAudioFile(base) {
				return nil
			}
			if existing, _ := m.store.Get(ctx, clean); existing != nil {
				return nil
			}
			_ = m.store.upsert(ctx, LegacyMigration{LocalPath: clean, Status: MigrationStatusPending})
			return nil
		})
	}
	return m.store.Stats(ctx)
}

// MigrationImportResult summarizes one import batch.
type MigrationImportResult struct {
	Processed int
	Imported  int
	Duplicate int
	Rejected  int
	Failed    int
	Remaining int
}

// ImportBatch imports up to batchSize pending rows. A row is marked verified
// only when the daemon returns a canonical path that exists locally with the
// expected size; the local file is never deleted here.
func (m *LegacyMigrator) ImportBatch(ctx context.Context, batchSize int) (MigrationImportResult, error) {
	var out MigrationImportResult
	if m == nil || m.store == nil || m.importer == nil {
		return out, errors.New("legacy migration importer is not initialized")
	}
	if batchSize <= 0 || batchSize > 100 {
		batchSize = 20
	}
	pending, err := m.store.List(ctx, MigrationStatusPending)
	if err != nil {
		return out, err
	}
	retry, _ := m.store.List(ctx, MigrationStatusFailed)
	pending = append(pending, retry...)
	sort.SliceStable(pending, func(i, j int) bool { return pending[i].UpdatedAt < pending[j].UpdatedAt })
	if len(pending) > batchSize {
		pending = pending[:batchSize]
	}
	out.Processed = len(pending)
	entries := make([]LegacyImportEntry, 0, len(pending))
	for _, row := range pending {
		entry := LegacyImportEntry{Path: row.LocalPath, Title: legacyTitleFromPath(row.LocalPath)}
		if row.PinID != "" && m.pins != nil {
			if p, ok, _ := m.pinByID(ctx, row.PinID); ok {
				entry.Artist = p.Artist
				entry.Album = p.Album
				entry.Title = p.Title
				entry.ScopeType = p.ScopeType
				entry.ScopeID = p.ScopeID
				entry.PinID = p.PinID
				entry.RecordingMBID = p.RecordingMBID
			}
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		stats, _ := m.store.Stats(ctx)
		out.Remaining = stats.Pending
		return out, nil
	}
	results, err := m.importer.ImportLegacyFiles(ctx, entries)
	if err != nil {
		return out, err
	}
	for i, res := range results {
		if i >= len(pending) {
			break
		}
		row := pending[i]
		row.PinID = res.PinID
		row.ContentID = res.ContentID
		row.CanonicalPath = res.AbsPath
		if res.SizeBytes > 0 {
			row.SizeBytes = res.SizeBytes
		}
		switch res.Status {
		case "imported":
			out.Imported++
		case "duplicate":
			out.Duplicate++
		default:
			out.Rejected++
			row.Status = MigrationStatusFailed
			row.Error = res.Error
			_ = m.store.upsert(ctx, row)
			continue
		}
		if err := verifyCanonicalCopy(res.AbsPath, row.LocalPath, row.SizeBytes); err != nil {
			row.Status = MigrationStatusFailed
			row.Error = err.Error()
			_ = m.store.upsert(ctx, row)
			out.Failed++
			continue
		}
		if res.Status == "imported" {
			row.Status = MigrationStatusImported
		} else {
			row.Status = MigrationStatusDuplicate
		}
		if res.RelPath != "" && m.pins != nil && row.PinID != "" {
			if p, ok, _ := m.pinByID(ctx, row.PinID); ok {
				_ = m.pins.SetPinLibrary(ctx, p.PinID, res.PinID, res.ContentID, res.RelPath, res.AbsPath, row.SizeBytes)
			}
		}
		row.Status = MigrationStatusVerified
		_ = m.store.upsert(ctx, row)
	}
	stats, _ := m.store.Stats(ctx)
	out.Remaining = stats.Pending
	return out, nil
}

// CleanupResult summarizes local-duplicate deletion.
type CleanupResult struct {
	Deleted   int
	Skipped   int
	Failed    int
	Remaining int
}

// Cleanup deletes local duplicates for verified rows only, re-checking that the
// canonical copy still exists with the expected size. confirm must be true.
func (m *LegacyMigrator) Cleanup(ctx context.Context, confirm bool) (CleanupResult, error) {
	var out CleanupResult
	if m == nil || m.store == nil {
		return out, errors.New("legacy migrator is not initialized")
	}
	if !confirm {
		return out, errors.New("legacy cleanup requires explicit confirmation")
	}
	rows, err := m.store.List(ctx, MigrationStatusVerified)
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		if row.LocalPath == "" || row.CanonicalPath == "" || filepath.Clean(row.LocalPath) == filepath.Clean(row.CanonicalPath) {
			out.Skipped++
			continue
		}
		if !isPathWithinDir(m.legacy, row.LocalPath) {
			out.Skipped++
			continue
		}
		if err := verifyCanonicalCopy(row.CanonicalPath, row.LocalPath, row.SizeBytes); err != nil {
			out.Failed++
			row.Error = err.Error()
			row.Status = MigrationStatusFailed
			_ = m.store.upsert(ctx, row)
			continue
		}
		if m.pins != nil {
			if refs, rerr := m.pins.CountReferencesToLocalPath(ctx, row.LocalPath); rerr == nil && refs > 0 {
				// The pin was re-pointed at import time; lingering references mean
				// another scope still uses the local file, so keep it.
				out.Skipped++
				continue
			}
		}
		if err := os.Remove(row.LocalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			out.Failed++
			continue
		}
		row.Status = MigrationStatusDeleted
		_ = m.store.upsert(ctx, row)
		out.Deleted++
	}
	stats, _ := m.store.Stats(ctx)
	out.Remaining = stats.Pending
	return out, nil
}

func (m *LegacyMigrator) pinByID(ctx context.Context, pinID string) (OfflinePin, bool, error) {
	if m.pins == nil {
		return OfflinePin{}, false, nil
	}
	pins, err := m.pins.ListPins(ctx, "", "", "")
	if err != nil {
		return OfflinePin{}, false, err
	}
	for _, p := range pins {
		if p.PinID == pinID {
			return p, true, nil
		}
	}
	return OfflinePin{}, false, nil
}

// verifyCanonicalCopy confirms the daemon canonical file exists locally and is
// not the same file as the legacy source. The expected size is advisory and is
// only enforced when the source size is known.
func verifyCanonicalCopy(canonicalPath, legacyPath string, expectedSize int64) error {
	canonicalPath = strings.TrimSpace(canonicalPath)
	if canonicalPath == "" {
		return errors.New("daemon returned no canonical path")
	}
	if !filepath.IsAbs(canonicalPath) {
		return errors.New("daemon canonical path is not absolute")
	}
	if legacyPath != "" && filepath.Clean(canonicalPath) == filepath.Clean(legacyPath) {
		return errors.New("canonical path still points at the legacy file")
	}
	info, err := os.Stat(canonicalPath)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("canonical library file is not available on this device")
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return fmt.Errorf("canonical library file size %d does not match expected %d", info.Size(), expectedSize)
	}
	return nil
}

func legacyTitleFromPath(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	return strings.TrimSpace(strings.TrimSuffix(base, ext))
}

func isLegacyAudioFile(base string) bool {
	switch strings.ToLower(filepath.Ext(base)) {
	case ".flac", ".mp3", ".opus", ".ogg", ".m4a", ".aac", ".wav", ".alac":
		return true
	default:
		return false
	}
}
