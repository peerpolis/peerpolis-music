package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Album warmup states persisted by the hash-only cache.
const (
	AlbumWarmupStateIdle     = "idle"
	AlbumWarmupStateWarming  = "warming"
	AlbumWarmupStateReady    = "ready"
	AlbumWarmupStatePartial  = "partial"
	AlbumWarmupStateFailed   = "failed"
	AlbumWarmupStateCanceled = "canceled"
)

// AlbumWarmupHash returns the privacy-preserving primary key for an album key.
// It is pseudonymous: popular MBIDs remain guessable by a local attacker, but the
// database never contains a plaintext MBID, title, artist, URL or torrent hash.
func AlbumWarmupHash(albumKey string) string {
	sum := sha256.Sum256([]byte("peerpolis-album-warmup-v1\x1f" + strings.TrimSpace(albumKey)))
	return hex.EncodeToString(sum[:])
}

// AlbumWarmupRecord is the aggregate warmup row. It intentionally has no album
// identifier field beyond the hash.
type AlbumWarmupRecord struct {
	AlbumKeyHash   string `json:"-"`
	State          string `json:"state"`
	Reason         string `json:"reason,omitempty"`
	LastAttemptAt  int64  `json:"last_attempt_at"`
	LastReadyAt    int64  `json:"last_ready_at"`
	ExpiresAt      int64  `json:"expires_at"`
	AlbumTracks    int    `json:"album_tracks"`
	TargetTracks   int    `json:"target_tracks"`
	ReadyTracks    int    `json:"ready_tracks"`
	ResolvedTracks int    `json:"resolved_tracks"`
	Tier1          int    `json:"tier1"`
	Tier2          int    `json:"tier2"`
	Tier3          int    `json:"tier3"`
	Tier4          int    `json:"tier4"`
	UpdatedAt      int64  `json:"updated_at"`
}

// AlbumWarmupStore persists aggregate warmup interval/outcome rows.
type AlbumWarmupStore struct {
	db *DB
}

// NewAlbumWarmupStore creates a store bound to db. A nil DB is allowed for tests
// that exercise the manager with a fake store.
func NewAlbumWarmupStore(db *DB) *AlbumWarmupStore {
	return &AlbumWarmupStore{db: db}
}

func (s *AlbumWarmupStore) sql() *sql.DB {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.SQL()
}

// Get returns one record by album key hash.
func (s *AlbumWarmupStore) Get(ctx context.Context, albumKeyHash string) (AlbumWarmupRecord, bool, error) {
	db := s.sql()
	if db == nil || strings.TrimSpace(albumKeyHash) == "" {
		return AlbumWarmupRecord{}, false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	row := db.QueryRowContext(ctx, `
		SELECT album_key_hash, state, reason, last_attempt_at, last_ready_at, expires_at,
		       album_tracks, target_tracks, ready_tracks, resolved_tracks,
		       tier1, tier2, tier3, tier4, updated_at
		FROM album_warmup WHERE album_key_hash = ?`, strings.TrimSpace(albumKeyHash))
	var rec AlbumWarmupRecord
	err := row.Scan(&rec.AlbumKeyHash, &rec.State, &rec.Reason, &rec.LastAttemptAt, &rec.LastReadyAt,
		&rec.ExpiresAt, &rec.AlbumTracks, &rec.TargetTracks, &rec.ReadyTracks, &rec.ResolvedTracks,
		&rec.Tier1, &rec.Tier2, &rec.Tier3, &rec.Tier4, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AlbumWarmupRecord{}, false, nil
	}
	if err != nil {
		return AlbumWarmupRecord{}, false, fmt.Errorf("get album warmup: %w", err)
	}
	return rec, true, nil
}

// Upsert writes the full aggregate row.
func (s *AlbumWarmupStore) Upsert(ctx context.Context, rec AlbumWarmupRecord) error {
	db := s.sql()
	if db == nil || strings.TrimSpace(rec.AlbumKeyHash) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if rec.State == "" {
		rec.State = AlbumWarmupStateIdle
	}
	if rec.UpdatedAt == 0 {
		rec.UpdatedAt = time.Now().UTC().Unix()
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO album_warmup (
			album_key_hash, state, reason, last_attempt_at, last_ready_at, expires_at,
			album_tracks, target_tracks, ready_tracks, resolved_tracks,
			tier1, tier2, tier3, tier4, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(album_key_hash) DO UPDATE SET
			state=excluded.state, reason=excluded.reason,
			last_attempt_at=excluded.last_attempt_at, last_ready_at=excluded.last_ready_at,
			expires_at=excluded.expires_at, album_tracks=excluded.album_tracks,
			target_tracks=excluded.target_tracks, ready_tracks=excluded.ready_tracks,
			resolved_tracks=excluded.resolved_tracks, tier1=excluded.tier1,
			tier2=excluded.tier2, tier3=excluded.tier3, tier4=excluded.tier4,
			updated_at=excluded.updated_at`,
		rec.AlbumKeyHash, rec.State, rec.Reason, rec.LastAttemptAt, rec.LastReadyAt, rec.ExpiresAt,
		rec.AlbumTracks, rec.TargetTracks, rec.ReadyTracks, rec.ResolvedTracks,
		rec.Tier1, rec.Tier2, rec.Tier3, rec.Tier4, rec.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert album warmup: %w", err)
	}
	return nil
}

// DeleteBefore removes rows whose last attempt predates cutoffUnix.
func (s *AlbumWarmupStore) DeleteBefore(ctx context.Context, cutoffUnix int64) (int64, error) {
	db := s.sql()
	if db == nil {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := db.ExecContext(ctx, `DELETE FROM album_warmup WHERE last_attempt_at < ?`, cutoffUnix)
	if err != nil {
		return 0, fmt.Errorf("prune album warmup: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
