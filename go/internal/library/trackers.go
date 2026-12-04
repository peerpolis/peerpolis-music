package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Tracker store limits from the UI M14 tracker contract.
const (
	// TrackerMaxRecords is the hard cap on persisted tracker records.
	TrackerMaxRecords = 256
	// TrackerMaxEnabled is the hard cap on simultaneously enabled trackers.
	TrackerMaxEnabled = 32
	// TrackerMaxURLBytes is the maximum accepted tracker URL length in bytes.
	TrackerMaxURLBytes = 2048
	// TrackerMaxImportURLs is the maximum number of unique import inputs.
	TrackerMaxImportURLs = 32
	// TrackerPerRequestLimit is the maximum number of trackers returned to a request.
	TrackerPerRequestLimit = 32
)

// trackerMaxImportTextBytes caps pasted import text before parsing.
const trackerMaxImportTextBytes = 64 << 10

// Tracker origins persisted in the trackers.origin column.
const (
	TrackerOriginManual   = "manual"
	TrackerOriginMagnet   = "magnet"
	TrackerOriginMetainfo = "metainfo"
	TrackerOriginInspect  = "inspect"
	TrackerOriginImport   = "import"
)

// Tracker host scopes persisted in the trackers.host_scope column.
const (
	TrackerHostScopePublic      = "public"
	TrackerHostScopeLoopback    = "loopback"
	TrackerHostScopePrivate     = "private"
	TrackerHostScopeLinkLocal   = "link_local"
	TrackerHostScopeUnspecified = "unspecified"
)

// privateTrackerRedaction replaces host tokens recognized in a private tracker URL.
const privateTrackerRedaction = "[private tracker]"

// Stable, non-leaking tracker error codes.
const (
	TrackerCodeInvalidArgument   = "invalid_argument"
	TrackerCodeURLEmpty          = "tracker_url_empty"
	TrackerCodeURLInvalid        = "tracker_url_invalid"
	TrackerCodeSchemeUnsupported = "tracker_scheme_unsupported"
	TrackerCodeURLTooLong        = "tracker_url_too_long"
	TrackerCodePrivateForbidden  = "tracker_private_forbidden"
	TrackerCodePrivate           = "tracker_private"
	TrackerCodeLocalForbidden    = "tracker_local_forbidden"
	TrackerCodeLocal             = "tracker_local"
	TrackerCodeNotFound          = "tracker_not_found"
	TrackerCodeLimit             = "tracker_limit"
	TrackerCodeEnabledLimit      = "tracker_enabled_limit"
	TrackerCodeImportEmpty       = "tracker_import_empty"
	TrackerCodeStoreFailed       = "tracker_store_failed"
)

// TrackerError is a typed tracker policy error with a stable code and a fixed,
// locale-free message. Messages never interpolate the submitted URL.
type TrackerError struct {
	Code    string
	Message string
}

// Error implements the error interface.
func (e *TrackerError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// Sentinel tracker errors shared by the store, resolver recorder, and app handlers.
var (
	// ErrTrackerURLEmpty is returned for an empty tracker URL.
	ErrTrackerURLEmpty = &TrackerError{Code: TrackerCodeURLEmpty, Message: "Enter a tracker URL beginning with http://, https://, or udp://."}
	// ErrTrackerURLInvalid is returned for an unparseable tracker URL.
	ErrTrackerURLInvalid = &TrackerError{Code: TrackerCodeURLInvalid, Message: "That tracker URL is not valid."}
	// ErrTrackerSchemeUnsupported is returned for a scheme outside http/https/udp.
	ErrTrackerSchemeUnsupported = &TrackerError{Code: TrackerCodeSchemeUnsupported, Message: "WebSocket and file trackers are not supported. Use http, https, or udp."}
	// ErrTrackerURLTooLong is returned for URLs longer than TrackerMaxURLBytes.
	ErrTrackerURLTooLong = &TrackerError{Code: TrackerCodeURLTooLong, Message: "Tracker URLs longer than 2048 characters are not supported."}
	// ErrTrackerPrivateForbidden is returned when a private URL is added or imported.
	ErrTrackerPrivateForbidden = &TrackerError{Code: TrackerCodePrivateForbidden, Message: "Private trackers are kept only for the torrent they came from and cannot be added to the managed list."}
	// ErrTrackerPrivate is returned when a private row is toggled or copied.
	ErrTrackerPrivate = &TrackerError{Code: TrackerCodePrivate, Message: "This tracker is private and cannot be enabled or copied."}
	// ErrTrackerLocalForbidden is returned for add/import/toggle of a non-public host.
	ErrTrackerLocalForbidden = &TrackerError{Code: TrackerCodeLocalForbidden, Message: "Local-network tracker addresses are not enabled in the managed list. Use a public tracker."}
	// ErrTrackerLocal is returned when a stale local row is toggled.
	ErrTrackerLocal = &TrackerError{Code: TrackerCodeLocal, Message: "This is a local-network tracker and cannot be enabled here."}
	// ErrTrackerNotFound is returned for an unknown or removed tracker id.
	ErrTrackerNotFound = &TrackerError{Code: TrackerCodeNotFound, Message: "Tracker not found. Refresh the list and try again."}
	// ErrTrackerLimit is returned when the record cap is reached with no evictable row.
	ErrTrackerLimit = &TrackerError{Code: TrackerCodeLimit, Message: "The tracker list is full. Remove a tracker first."}
	// ErrTrackerEnabledLimit is returned when enabling would exceed TrackerMaxEnabled.
	ErrTrackerEnabledLimit = &TrackerError{Code: TrackerCodeEnabledLimit, Message: "At most 32 trackers can be enabled at once. Disable one first."}
	// ErrTrackerImportEmpty is returned for empty import text.
	ErrTrackerImportEmpty = &TrackerError{Code: TrackerCodeImportEmpty, Message: "Paste at least one tracker URL or a magnet link."}
	// ErrTrackerStoreFailed is returned for an unexpected database failure.
	ErrTrackerStoreFailed = &TrackerError{Code: TrackerCodeStoreFailed, Message: "The tracker list could not be updated."}
)

// TrackerErrorCode returns the stable code of a tracker error, or "" when err is
// not a *TrackerError.
func TrackerErrorCode(err error) string {
	var trackerErr *TrackerError
	if errors.As(err, &trackerErr) {
		return trackerErr.Code
	}
	return ""
}

// NormalizedTracker is the canonical, classified form of a tracker URL.
type NormalizedTracker struct {
	Canonical  string `json:"canonical"`
	URLHash    string `json:"url_hash"`
	Scheme     string `json:"scheme"`
	Host       string `json:"host"`
	HostScope  string `json:"host_scope"`
	DisplayURL string `json:"display_url"`
	Private    bool   `json:"private"`
}

// TrackerRecord is the QML-safe projection of one persisted tracker row.
type TrackerRecord struct {
	ID              string `json:"id"`
	URL             string `json:"url,omitempty"`
	DisplayURL      string `json:"display_url"`
	Scheme          string `json:"scheme"`
	Host            string `json:"host"`
	HostScope       string `json:"host_scope"`
	Local           bool   `json:"local"`
	Origin          string `json:"origin"`
	Private         bool   `json:"private"`
	Discovered      bool   `json:"discovered"`
	Enabled         bool   `json:"enabled"`
	BoundInfoHash   string `json:"bound_infohash,omitempty"`
	SeenCount       int64  `json:"seen_count"`
	FirstSeenAtUnix int64  `json:"first_seen_at_unix"`
	LastSeenAtUnix  int64  `json:"last_seen_at_unix"`
}

// TrackerCounts is the aggregate tracker summary returned to the UI.
type TrackerCounts struct {
	Total                  int `json:"total"`
	Enabled                int `json:"enabled"`
	Private                int `json:"private"`
	Local                  int `json:"local"`
	Discovered             int `json:"discovered"`
	DiscoveredOpen         int `json:"discovered_open"`
	DiscoveredOpenEnabled  int `json:"discovered_open_enabled"`
	DiscoveredOpenDisabled int `json:"discovered_open_disabled"`
	MaxRecords             int `json:"max_records"`
	MaxEnabled             int `json:"max_enabled"`
}

// TrackerSighting is one tracker observation produced by the resolver recorder.
type TrackerSighting struct {
	URL      string
	Origin   string
	InfoHash string
}

// ObserveResult summarizes an ObserveTrackers batch.
type ObserveResult struct {
	Added         int
	Updated       int
	PrivateAdded  int
	DisabledByCap int
	Skipped       int
}

// AddResult summarizes a manual tracker add.
type AddResult struct {
	Tracker    TrackerRecord
	Created    bool
	CapReached bool
	Counts     TrackerCounts
}

// ImportResult summarizes a bulk tracker import.
type ImportResult struct {
	Imported         int
	Duplicates       int
	PrivateSkipped   int
	LocalSkipped     int
	InvalidSkipped   int
	DisabledByCap    int
	RecordCapReached int
	Counts           TrackerCounts
}

// ScanSummary summarizes a local curation scan.
type ScanSummary struct {
	Found          int   `json:"found"`
	New            int   `json:"new"`
	AlreadyEnabled int   `json:"already_enabled"`
	Private        int   `json:"private"`
	Local          int   `json:"local"`
	Total          int   `json:"total"`
	LastScanAtUnix int64 `json:"last_scan_at_unix"`
	ScannedAtUnix  int64 `json:"scanned_at_unix"`
}

// EnableAllResult summarizes an "Enable All Open Trackers" pass.
type EnableAllResult struct {
	Enabled        int
	AlreadyEnabled int
	LocalSkipped   int
	CapReached     bool
	Counts         TrackerCounts
}

// TrackerStore persists and curates the managed tracker list.
type TrackerStore struct {
	db  *DB
	now func() time.Time
}

// NewTrackerStore constructs a TrackerStore backed by db.
func NewTrackerStore(db *DB) *TrackerStore {
	return &TrackerStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic tests.
func (s *TrackerStore) WithClock(fn func() time.Time) *TrackerStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// List returns the tracker rows and their aggregate counts read in one
// transaction, so the UI list and count row cannot disagree under concurrent
// observation. Private rows are included only when includePrivate is true.
func (s *TrackerStore) List(ctx context.Context, includePrivate bool) ([]TrackerRecord, TrackerCounts, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return nil, TrackerCounts{}, fmt.Errorf("begin list trackers tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	query := `SELECT ` + trackerSelectColumns + ` FROM trackers`
	if !includePrivate {
		query += ` WHERE is_private = 0`
	}
	query += ` ORDER BY enabled DESC, is_private ASC, last_seen_at_unix DESC, id ASC`

	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, TrackerCounts{}, fmt.Errorf("list trackers: %w", err)
	}
	out := make([]TrackerRecord, 0)
	for rows.Next() {
		rec, scanErr := scanTrackerRecord(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, TrackerCounts{}, fmt.Errorf("scan tracker: %w", scanErr)
		}
		out = append(out, rec)
	}
	rowErr := rows.Err()
	_ = rows.Close()
	if rowErr != nil {
		return nil, TrackerCounts{}, fmt.Errorf("iterate trackers: %w", rowErr)
	}

	counts, err := trackerCountsFrom(ctx, tx)
	if err != nil {
		return nil, TrackerCounts{}, fmt.Errorf("count trackers: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, TrackerCounts{}, fmt.Errorf("commit list trackers: %w", err)
	}
	return out, counts, nil
}

// Get returns a single tracker record by id.
func (s *TrackerStore) Get(ctx context.Context, id string) (TrackerRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return TrackerRecord{}, ErrTrackerNotFound
	}
	rec, err := trackerGetFrom(ctx, s.db.SQL(), id)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackerRecord{}, ErrTrackerNotFound
	}
	if err != nil {
		return TrackerRecord{}, fmt.Errorf("get tracker: %w", err)
	}
	return rec, nil
}

// AddManual adds or promotes a user-curated public open tracker.
func (s *TrackerStore) AddManual(ctx context.Context, rawURL string, enabled bool) (AddResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm, err := NormalizeTrackerURL(rawURL)
	if err != nil {
		return AddResult{}, err
	}
	if norm.Private {
		return AddResult{}, ErrTrackerPrivateForbidden
	}
	if norm.HostScope != TrackerHostScopePublic {
		return AddResult{}, ErrTrackerLocalForbidden
	}

	now := s.now().UTC().Unix()
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return AddResult{}, fmt.Errorf("begin add tracker tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result := AddResult{}
	existing, getErr := trackerGetFrom(ctx, tx, norm.URLHash)
	switch {
	case getErr == nil:
		if existing.Private {
			return AddResult{}, ErrTrackerPrivateForbidden
		}
		targetEnabled := enabled
		if targetEnabled && !existing.Enabled {
			enabledCount, countErr := trackerEnabledCountFrom(ctx, tx)
			if countErr != nil {
				return AddResult{}, fmt.Errorf("count enabled trackers: %w", countErr)
			}
			if enabledCount >= TrackerMaxEnabled {
				targetEnabled = false
				result.CapReached = true
			}
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE trackers SET origin = ?, discovered = 0, enabled = ? WHERE id = ?`,
			TrackerOriginManual,
			boolToInt(targetEnabled),
			existing.ID,
		); err != nil {
			return AddResult{}, fmt.Errorf("promote tracker: %w", err)
		}
	case errors.Is(getErr, sql.ErrNoRows):
		targetEnabled := enabled
		if targetEnabled {
			enabledCount, countErr := trackerEnabledCountFrom(ctx, tx)
			if countErr != nil {
				return AddResult{}, fmt.Errorf("count enabled trackers: %w", countErr)
			}
			if enabledCount >= TrackerMaxEnabled {
				targetEnabled = false
				result.CapReached = true
			}
		}
		total, countErr := trackerTotalCountFrom(ctx, tx)
		if countErr != nil {
			return AddResult{}, fmt.Errorf("count trackers: %w", countErr)
		}
		if total >= TrackerMaxRecords {
			evicted, evictErr := evictOldestTrackerFrom(ctx, tx)
			if evictErr != nil {
				return AddResult{}, fmt.Errorf("evict tracker: %w", evictErr)
			}
			if !evicted {
				return AddResult{}, ErrTrackerLimit
			}
		}
		if err := insertTrackerFrom(ctx, tx, trackerInsert{
			ID:              norm.URLHash,
			URLHash:         norm.URLHash,
			URL:             norm.Canonical,
			DisplayURL:      norm.DisplayURL,
			Scheme:          norm.Scheme,
			Host:            norm.Host,
			HostScope:       norm.HostScope,
			Origin:          TrackerOriginManual,
			Private:         false,
			Discovered:      false,
			Enabled:         targetEnabled,
			BoundInfoHash:   "",
			SeenCount:       0,
			FirstSeenAtUnix: now,
			LastSeenAtUnix:  now,
		}); err != nil {
			return AddResult{}, fmt.Errorf("insert tracker: %w", err)
		}
		result.Created = true
	default:
		return AddResult{}, fmt.Errorf("lookup tracker: %w", getErr)
	}

	rec, err := trackerGetFrom(ctx, tx, norm.URLHash)
	if err != nil {
		return AddResult{}, fmt.Errorf("read added tracker: %w", err)
	}
	counts, err := trackerCountsFrom(ctx, tx)
	if err != nil {
		return AddResult{}, fmt.Errorf("count trackers: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return AddResult{}, fmt.Errorf("commit add tracker: %w", err)
	}
	result.Tracker = rec
	result.Counts = counts
	return result, nil
}

// Import validates and inserts a batch of pasted tracker URLs. Inputs beyond
// TrackerMaxImportURLs unique values are ignored; private, local, and invalid
// inputs are counted and skipped. Duplicates never modify existing user state.
func (s *TrackerStore) Import(ctx context.Context, rawURLs []string, enabled bool) (ImportResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	now := s.now().UTC().Unix()
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return ImportResult{}, fmt.Errorf("begin import trackers tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result := ImportResult{}
	seenRaw := make(map[string]bool, len(rawURLs))
	seenCanonical := make(map[string]bool, len(rawURLs))
	enabledCount, err := trackerEnabledCountFrom(ctx, tx)
	if err != nil {
		return ImportResult{}, fmt.Errorf("count enabled trackers: %w", err)
	}
	total, err := trackerTotalCountFrom(ctx, tx)
	if err != nil {
		return ImportResult{}, fmt.Errorf("count trackers: %w", err)
	}

	accepted := 0
	for _, raw := range rawURLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if seenRaw[trimmed] {
			result.Duplicates++
			continue
		}
		seenRaw[trimmed] = true
		accepted++
		if accepted > TrackerMaxImportURLs {
			break
		}
		norm, normErr := NormalizeTrackerURL(trimmed)
		if normErr != nil {
			result.InvalidSkipped++
			continue
		}
		if norm.Private {
			result.PrivateSkipped++
			continue
		}
		if norm.HostScope != TrackerHostScopePublic {
			result.LocalSkipped++
			continue
		}
		if seenCanonical[norm.Canonical] {
			result.Duplicates++
			continue
		}
		seenCanonical[norm.Canonical] = true

		existing, getErr := trackerGetFrom(ctx, tx, norm.URLHash)
		if getErr == nil {
			_ = existing
			result.Duplicates++
			continue
		}
		if !errors.Is(getErr, sql.ErrNoRows) {
			return ImportResult{}, fmt.Errorf("lookup imported tracker: %w", getErr)
		}
		targetEnabled := enabled
		if targetEnabled {
			if enabledCount >= TrackerMaxEnabled {
				targetEnabled = false
				result.DisabledByCap++
			} else {
				enabledCount++
			}
		}
		if total >= TrackerMaxRecords {
			evicted, evictErr := evictOldestTrackerFrom(ctx, tx)
			if evictErr != nil {
				return ImportResult{}, fmt.Errorf("evict tracker: %w", evictErr)
			}
			if !evicted {
				result.RecordCapReached++
				continue
			}
		} else {
			total++
		}
		if err := insertTrackerFrom(ctx, tx, trackerInsert{
			ID:              norm.URLHash,
			URLHash:         norm.URLHash,
			URL:             norm.Canonical,
			DisplayURL:      norm.DisplayURL,
			Scheme:          norm.Scheme,
			Host:            norm.Host,
			HostScope:       norm.HostScope,
			Origin:          TrackerOriginImport,
			Private:         false,
			Discovered:      false,
			Enabled:         targetEnabled,
			BoundInfoHash:   "",
			SeenCount:       0,
			FirstSeenAtUnix: now,
			LastSeenAtUnix:  now,
		}); err != nil {
			return ImportResult{}, fmt.Errorf("insert imported tracker: %w", err)
		}
		result.Imported++
	}

	counts, err := trackerCountsFrom(ctx, tx)
	if err != nil {
		return ImportResult{}, fmt.Errorf("count trackers: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ImportResult{}, fmt.Errorf("commit import trackers: %w", err)
	}
	result.Counts = counts
	return result, nil
}

// ObserveTrackers persists one normalized, classified observation batch in a
// single transaction. Repeated identities inside the batch are counted once.
// Invalid URLs and private URLs without a valid bound infohash are skipped.
func (s *TrackerStore) ObserveTrackers(ctx context.Context, sightings []TrackerSighting, autoEnable bool) (ObserveResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(sightings) == 0 {
		return ObserveResult{}, nil
	}
	now := s.now().UTC().Unix()
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return ObserveResult{}, fmt.Errorf("begin observe trackers tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result := ObserveResult{}
	seen := make(map[string]bool, len(sightings))
	enabledCount, err := trackerEnabledCountFrom(ctx, tx)
	if err != nil {
		return ObserveResult{}, fmt.Errorf("count enabled trackers: %w", err)
	}
	total, err := trackerTotalCountFrom(ctx, tx)
	if err != nil {
		return ObserveResult{}, fmt.Errorf("count trackers: %w", err)
	}

	for _, sighting := range sightings {
		origin := strings.TrimSpace(sighting.Origin)
		switch origin {
		case TrackerOriginMagnet, TrackerOriginMetainfo, TrackerOriginInspect:
		default:
			result.Skipped++
			continue
		}
		norm, normErr := NormalizeTrackerURL(sighting.URL)
		if normErr != nil {
			result.Skipped++
			continue
		}

		var id, boundInfoHash, storedURL string
		if norm.Private {
			infoHash, ok := normalizeTrackerInfoHash(sighting.InfoHash)
			if !ok {
				result.Skipped++
				continue
			}
			id = privateTrackerID(norm.URLHash, infoHash)
			boundInfoHash = infoHash
			storedURL = ""
		} else {
			id = norm.URLHash
			storedURL = norm.Canonical
		}
		dedupeKey := "p:" + id
		if !norm.Private {
			dedupeKey = "o:" + id
		}
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true

		existing, getErr := trackerGetFrom(ctx, tx, id)
		switch {
		case getErr == nil:
			_ = existing
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE trackers SET seen_count = seen_count + 1, last_seen_at_unix = ? WHERE id = ?`,
				now,
				id,
			); err != nil {
				return ObserveResult{}, fmt.Errorf("update seen tracker: %w", err)
			}
			result.Updated++
			continue
		case !errors.Is(getErr, sql.ErrNoRows):
			return ObserveResult{}, fmt.Errorf("lookup observed tracker: %w", getErr)
		}

		targetEnabled := autoEnable && !norm.Private && norm.HostScope == TrackerHostScopePublic
		if targetEnabled {
			if enabledCount >= TrackerMaxEnabled {
				targetEnabled = false
				result.DisabledByCap++
			} else {
				enabledCount++
			}
		}
		if total >= TrackerMaxRecords {
			evicted, evictErr := evictOldestTrackerFrom(ctx, tx)
			if evictErr != nil {
				return ObserveResult{}, fmt.Errorf("evict tracker: %w", evictErr)
			}
			if !evicted {
				result.Skipped++
				continue
			}
		} else {
			total++
		}
		if err := insertTrackerFrom(ctx, tx, trackerInsert{
			ID:              id,
			URLHash:         norm.URLHash,
			URL:             storedURL,
			DisplayURL:      norm.DisplayURL,
			Scheme:          norm.Scheme,
			Host:            norm.Host,
			HostScope:       norm.HostScope,
			Origin:          origin,
			Private:         norm.Private,
			Discovered:      true,
			Enabled:         targetEnabled,
			BoundInfoHash:   boundInfoHash,
			SeenCount:       1,
			FirstSeenAtUnix: now,
			LastSeenAtUnix:  now,
		}); err != nil {
			return ObserveResult{}, fmt.Errorf("insert observed tracker: %w", err)
		}
		result.Added++
		if norm.Private {
			result.PrivateAdded++
		}
	}

	if err := tx.Commit(); err != nil {
		return ObserveResult{}, fmt.Errorf("commit observe trackers: %w", err)
	}
	return result, nil
}

// SetEnabled enables or disables a public open tracker. Private and non-public
// rows can never be enabled. A successful toggle clears the discovered flag.
func (s *TrackerStore) SetEnabled(ctx context.Context, id string, enabled bool) (TrackerRecord, TrackerCounts, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return TrackerRecord{}, TrackerCounts{}, ErrTrackerNotFound
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return TrackerRecord{}, TrackerCounts{}, fmt.Errorf("begin toggle tracker tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rec, err := trackerGetFrom(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackerRecord{}, TrackerCounts{}, ErrTrackerNotFound
	}
	if err != nil {
		return TrackerRecord{}, TrackerCounts{}, fmt.Errorf("lookup toggled tracker: %w", err)
	}
	if rec.Private {
		return TrackerRecord{}, TrackerCounts{}, ErrTrackerPrivate
	}
	if rec.HostScope != TrackerHostScopePublic {
		return TrackerRecord{}, TrackerCounts{}, ErrTrackerLocalForbidden
	}
	if enabled && !rec.Enabled {
		enabledCount, countErr := trackerEnabledCountFrom(ctx, tx)
		if countErr != nil {
			return TrackerRecord{}, TrackerCounts{}, fmt.Errorf("count enabled trackers: %w", countErr)
		}
		if enabledCount >= TrackerMaxEnabled {
			return TrackerRecord{}, TrackerCounts{}, ErrTrackerEnabledLimit
		}
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE trackers SET enabled = ?, discovered = 0 WHERE id = ?`,
		boolToInt(enabled),
		id,
	); err != nil {
		return TrackerRecord{}, TrackerCounts{}, fmt.Errorf("toggle tracker: %w", err)
	}

	rec, err = trackerGetFrom(ctx, tx, id)
	if err != nil {
		return TrackerRecord{}, TrackerCounts{}, fmt.Errorf("read toggled tracker: %w", err)
	}
	counts, err := trackerCountsFrom(ctx, tx)
	if err != nil {
		return TrackerRecord{}, TrackerCounts{}, fmt.Errorf("count trackers: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return TrackerRecord{}, TrackerCounts{}, fmt.Errorf("commit toggle tracker: %w", err)
	}
	return rec, counts, nil
}

// Remove deletes a tracker row by id, including private and local rows.
func (s *TrackerStore) Remove(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrTrackerNotFound
	}
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM trackers WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("remove tracker: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("remove tracker rows: %w", err)
	}
	if n == 0 {
		return ErrTrackerNotFound
	}
	return nil
}

// EnabledOpenTrackers returns at most limit canonical public open enabled URLs,
// user-curated rows first. Private, local, and disabled rows are never returned.
func (s *TrackerStore) EnabledOpenTrackers(ctx context.Context, limit int) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if limit <= 0 || limit > TrackerPerRequestLimit {
		limit = TrackerPerRequestLimit
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT url FROM trackers
		WHERE enabled = 1 AND is_private = 0 AND host_scope = 'public' AND url <> ''
		ORDER BY CASE WHEN origin IN ('manual', 'import') THEN 0 ELSE 1 END,
		         last_seen_at_unix DESC, id ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list enabled trackers: %w", err)
	}
	defer rows.Close()

	out := make([]string, 0, limit)
	seen := make(map[string]bool, limit)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan enabled tracker: %w", err)
		}
		raw = strings.TrimSpace(raw)
		if raw == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		out = append(out, raw)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate enabled trackers: %w", err)
	}
	return out, nil
}

// Scan performs a local curation pass over the tracker table, reports review
// candidates, and advances tracker_scan_state.last_scan_at_unix.
func (s *TrackerStore) Scan(ctx context.Context) (ScanSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return ScanSummary{}, fmt.Errorf("begin scan trackers tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lastScan int64
	err = tx.QueryRowContext(ctx, `SELECT last_scan_at_unix FROM tracker_scan_state WHERE id = 1`).Scan(&lastScan)
	if errors.Is(err, sql.ErrNoRows) {
		lastScan = 0
	} else if err != nil {
		return ScanSummary{}, fmt.Errorf("read tracker scan state: %w", err)
	}

	var summary ScanSummary
	err = tx.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 0 AND first_seen_at_unix > ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN is_private = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN is_private = 0 AND host_scope <> 'public' THEN 1 ELSE 0 END), 0),
			COUNT(1)
		FROM trackers
	`, lastScan).Scan(
		&summary.Found,
		&summary.New,
		&summary.AlreadyEnabled,
		&summary.Private,
		&summary.Local,
		&summary.Total,
	)
	if err != nil {
		return ScanSummary{}, fmt.Errorf("scan tracker counts: %w", err)
	}

	scannedAt := s.now().UTC().Unix()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO tracker_scan_state (id, last_scan_at_unix) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET last_scan_at_unix = excluded.last_scan_at_unix
	`, scannedAt); err != nil {
		return ScanSummary{}, fmt.Errorf("update tracker scan state: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ScanSummary{}, fmt.Errorf("commit scan trackers: %w", err)
	}

	summary.LastScanAtUnix = lastScan
	summary.ScannedAtUnix = scannedAt
	return summary, nil
}

// EnableAllOpenDiscovered enables unreviewed discovered public open trackers up
// to limit and the remaining TrackerMaxEnabled capacity, freshest first. Local
// rows are skipped and never enabled.
func (s *TrackerStore) EnableAllOpenDiscovered(ctx context.Context, limit int) (EnableAllResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return EnableAllResult{}, fmt.Errorf("begin enable all trackers tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	enabledCount, err := trackerEnabledCountFrom(ctx, tx)
	if err != nil {
		return EnableAllResult{}, fmt.Errorf("count enabled trackers: %w", err)
	}
	remaining := TrackerMaxEnabled - enabledCount
	if remaining < 0 {
		remaining = 0
	}
	if limit <= 0 || limit > TrackerPerRequestLimit {
		limit = TrackerPerRequestLimit
	}
	effective := limit
	if effective > remaining {
		effective = remaining
	}

	var eligible, alreadyEnabled, localSkipped int
	if err := tx.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope <> 'public' THEN 1 ELSE 0 END), 0)
		FROM trackers
	`).Scan(&eligible, &alreadyEnabled, &localSkipped); err != nil {
		return EnableAllResult{}, fmt.Errorf("count enable-all trackers: %w", err)
	}

	result := EnableAllResult{
		AlreadyEnabled: alreadyEnabled,
		LocalSkipped:   localSkipped,
	}
	if effective > 0 && eligible > 0 {
		res, err := tx.ExecContext(ctx, `
			UPDATE trackers SET enabled = 1, discovered = 0
			WHERE id IN (
				SELECT id FROM trackers
				WHERE discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 0
				ORDER BY last_seen_at_unix DESC, id ASC
				LIMIT ?
			)
		`, effective)
		if err != nil {
			return EnableAllResult{}, fmt.Errorf("enable all trackers: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return EnableAllResult{}, fmt.Errorf("enable all trackers rows: %w", err)
		}
		result.Enabled = int(n)
	}
	if eligible > result.Enabled && enabledCount+result.Enabled >= TrackerMaxEnabled {
		result.CapReached = true
	}

	counts, err := trackerCountsFrom(ctx, tx)
	if err != nil {
		return EnableAllResult{}, fmt.Errorf("count trackers: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return EnableAllResult{}, fmt.Errorf("commit enable all trackers: %w", err)
	}
	result.Counts = counts
	return result, nil
}

// Counts returns the aggregate tracker counts.
func (s *TrackerStore) Counts(ctx context.Context) (TrackerCounts, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	counts, err := trackerCountsFrom(ctx, s.db.SQL())
	if err != nil {
		return TrackerCounts{}, fmt.Errorf("count trackers: %w", err)
	}
	return counts, nil
}

// ParseTrackerImport splits pasted text into usable public open canonical
// tracker URLs, plus invalid/private/local counters. It accepts tracker URLs
// separated by newlines or commas and magnet URIs whose tr= values are
// extracted. It performs no network I/O and never returns private raw URLs.
func ParseTrackerImport(text string) (urls []string, invalid int, private int, local int) {
	urls = make([]string, 0)
	if len(text) > trackerMaxImportTextBytes {
		text = text[:trackerMaxImportTextBytes]
	}

	seenRaw := make(map[string]bool)
	candidates := make([]string, 0, TrackerMaxImportURLs)
	addCandidate := func(token string) {
		token = strings.TrimSpace(token)
		if token == "" || len(candidates) >= TrackerMaxImportURLs {
			return
		}
		if seenRaw[token] {
			return
		}
		seenRaw[token] = true
		candidates = append(candidates, token)
	}

	for _, token := range strings.FieldsFunc(text, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ','
	}) {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(token), "magnet:") {
			magnetURLs, ok := magnetTrackerValues(token)
			if !ok || len(magnetURLs) == 0 {
				invalid++
				continue
			}
			for _, magnetURL := range magnetURLs {
				addCandidate(magnetURL)
			}
			continue
		}
		addCandidate(token)
	}

	seenCanonical := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		norm, err := NormalizeTrackerURL(candidate)
		if err != nil {
			invalid++
			continue
		}
		if norm.Private {
			private++
			continue
		}
		if norm.HostScope != TrackerHostScopePublic {
			local++
			continue
		}
		if seenCanonical[norm.Canonical] {
			continue
		}
		seenCanonical[norm.Canonical] = true
		urls = append(urls, norm.Canonical)
	}
	return urls, invalid, private, local
}

// NormalizeTrackerURL canonicalizes and classifies a tracker URL. Normalization
// is idempotent and never includes the raw input in an error message.
func NormalizeTrackerURL(raw string) (NormalizedTracker, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return NormalizedTracker{}, ErrTrackerURLEmpty
	}
	if len(trimmed) > TrackerMaxURLBytes {
		return NormalizedTracker{}, ErrTrackerURLTooLong
	}
	if containsControlChar(trimmed) {
		return NormalizedTracker{}, ErrTrackerURLInvalid
	}
	u, err := url.Parse(trimmed)
	if err != nil || !u.IsAbs() {
		return NormalizedTracker{}, ErrTrackerURLInvalid
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "udp":
	default:
		return NormalizedTracker{}, ErrTrackerSchemeUnsupported
	}
	if u.Hostname() == "" {
		return NormalizedTracker{}, ErrTrackerURLInvalid
	}
	hostname, hostport, ok := canonicalTrackerHostPort(u, scheme)
	if !ok {
		return NormalizedTracker{}, ErrTrackerURLInvalid
	}
	scope := HostScope(hostname)
	private, hostToken := classifyTrackerPrivate(u)
	canonical := buildTrackerCanonical(scheme, u, hostport)

	recordHost := hostport
	displayURL := canonical
	if hostToken {
		recordHost = privateTrackerRedaction
		displayURL = privateTrackerRedaction
	} else if private {
		displayURL = scheme + "://" + hostport
	}
	return NormalizedTracker{
		Canonical:  canonical,
		URLHash:    TrackerURLHash(canonical),
		Scheme:     scheme,
		Host:       recordHost,
		HostScope:  scope,
		DisplayURL: displayURL,
		Private:    private,
	}, nil
}

// IsPrivateTracker reports whether raw looks like a credential-bearing tracker
// URL. It is conservative and over-inclusive by design.
func IsPrivateTracker(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > TrackerMaxURLBytes || containsControlChar(trimmed) {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" {
		return false
	}
	private, _ := classifyTrackerPrivate(u)
	return private
}

// TrackerURLHash returns the SHA-256 hex identity hash of a canonical URL.
func TrackerURLHash(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// HostScope derives a safety scope from a hostname (optionally host:port):
// public, loopback, private, link_local, or unspecified. Numeric-only and
// non-canonical IPv4 forms are non-public by construction.
func HostScope(host string) string {
	h := strings.TrimSpace(strings.ToLower(host))
	if h == "" {
		return TrackerHostScopeUnspecified
	}
	if strings.Contains(h, "://") {
		if u, err := url.Parse(h); err == nil && u.Hostname() != "" {
			h = u.Hostname()
		}
	}
	h = hostnameOnly(h)
	if h == "" {
		return TrackerHostScopeUnspecified
	}
	if ip := net.ParseIP(h); ip != nil {
		return classifyIPScope(ip, strings.Contains(h, ":"))
	}
	if h == "localhost" {
		return TrackerHostScopeLoopback
	}
	if isNumericHostForm(h) {
		return TrackerHostScopeUnspecified
	}
	return TrackerHostScopePublic
}

// trackerSelectColumns is the shared column list for tracker row scans.
const trackerSelectColumns = `id, url, display_url, scheme, host, host_scope, origin, is_private, discovered, enabled, bound_infohash, seen_count, first_seen_at_unix, last_seen_at_unix`

// trackerQuerier is the subset of *sql.DB / *sql.Tx used by store helpers.
type trackerQuerier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// trackerRowScanner is implemented by *sql.Row and *sql.Rows.
type trackerRowScanner interface {
	Scan(dest ...any) error
}

// trackerInsert is the internal insert payload for one tracker row.
type trackerInsert struct {
	ID              string
	URLHash         string
	URL             string
	DisplayURL      string
	Scheme          string
	Host            string
	HostScope       string
	Origin          string
	Private         bool
	Discovered      bool
	Enabled         bool
	BoundInfoHash   string
	SeenCount       int64
	FirstSeenAtUnix int64
	LastSeenAtUnix  int64
}

func scanTrackerRecord(scanner trackerRowScanner) (TrackerRecord, error) {
	var (
		rec        TrackerRecord
		isPrivate  int
		discovered int
		enabled    int
	)
	if err := scanner.Scan(
		&rec.ID,
		&rec.URL,
		&rec.DisplayURL,
		&rec.Scheme,
		&rec.Host,
		&rec.HostScope,
		&rec.Origin,
		&isPrivate,
		&discovered,
		&enabled,
		&rec.BoundInfoHash,
		&rec.SeenCount,
		&rec.FirstSeenAtUnix,
		&rec.LastSeenAtUnix,
	); err != nil {
		return TrackerRecord{}, err
	}
	rec.Private = isPrivate != 0
	rec.Discovered = discovered != 0
	rec.Enabled = enabled != 0
	rec.Local = rec.HostScope != TrackerHostScopePublic
	return rec, nil
}

func trackerGetFrom(ctx context.Context, q trackerQuerier, id string) (TrackerRecord, error) {
	row := q.QueryRowContext(ctx, `SELECT `+trackerSelectColumns+` FROM trackers WHERE id = ?`, id)
	return scanTrackerRecord(row)
}

func trackerCountsFrom(ctx context.Context, q trackerQuerier) (TrackerCounts, error) {
	var counts TrackerCounts
	err := q.QueryRowContext(ctx, `
		SELECT
			COUNT(1),
			COALESCE(SUM(CASE WHEN enabled = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN is_private = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN is_private = 0 AND host_scope <> 'public' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN discovered = 1 AND is_private = 0 AND host_scope = 'public' AND enabled = 0 THEN 1 ELSE 0 END), 0)
		FROM trackers
	`).Scan(
		&counts.Total,
		&counts.Enabled,
		&counts.Private,
		&counts.Local,
		&counts.Discovered,
		&counts.DiscoveredOpen,
		&counts.DiscoveredOpenEnabled,
		&counts.DiscoveredOpenDisabled,
	)
	if err != nil {
		return TrackerCounts{}, err
	}
	counts.MaxRecords = TrackerMaxRecords
	counts.MaxEnabled = TrackerMaxEnabled
	return counts, nil
}

func trackerEnabledCountFrom(ctx context.Context, q trackerQuerier) (int, error) {
	var count int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(1) FROM trackers WHERE enabled = 1`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func trackerTotalCountFrom(ctx context.Context, q trackerQuerier) (int, error) {
	var count int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(1) FROM trackers`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func insertTrackerFrom(ctx context.Context, q trackerQuerier, in trackerInsert) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO trackers (
			id, url_hash, url, display_url, scheme, host, host_scope, origin,
			is_private, discovered, enabled, bound_infohash, seen_count,
			first_seen_at_unix, last_seen_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		in.ID,
		in.URLHash,
		in.URL,
		in.DisplayURL,
		in.Scheme,
		in.Host,
		in.HostScope,
		in.Origin,
		boolToInt(in.Private),
		boolToInt(in.Discovered),
		boolToInt(in.Enabled),
		in.BoundInfoHash,
		in.SeenCount,
		in.FirstSeenAtUnix,
		in.LastSeenAtUnix,
	)
	return err
}

// evictOldestTrackerFrom deletes the oldest discovered+disabled row, if any.
// User-curated and reviewed rows are never evicted.
func evictOldestTrackerFrom(ctx context.Context, q trackerQuerier) (bool, error) {
	res, err := q.ExecContext(ctx, `
		DELETE FROM trackers WHERE id = (
			SELECT id FROM trackers
			WHERE discovered = 1 AND enabled = 0
			ORDER BY first_seen_at_unix ASC, id ASC
			LIMIT 1
		)
	`)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// privateTrackerID derives the opaque identity of a private observed tracker.
func privateTrackerID(urlHash, infoHash string) string {
	sum := sha256.Sum256([]byte(urlHash + ":" + infoHash))
	return hex.EncodeToString(sum[:])
}

// normalizeTrackerInfoHash normalizes a 40 or 64 character hex infohash.
func normalizeTrackerInfoHash(raw string) (string, bool) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if len(normalized) != 40 && len(normalized) != 64 {
		return "", false
	}
	if !isHexString(normalized) {
		return "", false
	}
	return normalized, true
}

// canonicalTrackerHostPort lowercases the host, validates and strips default
// ports, and rebuilds IPv6 hosts with brackets.
func canonicalTrackerHostPort(u *url.URL, scheme string) (hostname string, hostport string, ok bool) {
	hostname = strings.ToLower(u.Hostname())
	if hostname == "" {
		return "", "", false
	}
	// u.Hostname() returns IPv6 literals without brackets.
	if !strings.Contains(hostname, ":") {
		hostname = strings.TrimSuffix(hostname, ".")
	}
	if hostname == "" {
		return "", "", false
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", "", false
		}
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		}
	}
	hostport = hostname
	if strings.Contains(hostname, ":") {
		hostport = "[" + hostname + "]"
	}
	if port != "" {
		hostport += ":" + port
	}
	return hostname, hostport, true
}

// buildTrackerCanonical rebuilds the canonical URL preserving path case,
// escaping, and raw query order while stripping the fragment.
func buildTrackerCanonical(scheme string, u *url.URL, hostport string) string {
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	if u.User != nil {
		b.WriteString(u.User.String())
		b.WriteByte('@')
	}
	b.WriteString(hostport)
	b.WriteString(strings.TrimRight(u.EscapedPath(), "/"))
	if u.ForceQuery || u.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	return b.String()
}

// hostnameOnly extracts a bare lowercase hostname from a host or host:port
// string, stripping IPv6 brackets and a single trailing DNS dot.
func hostnameOnly(host string) string {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "[") {
		end := strings.Index(h, "]")
		if end <= 0 {
			return ""
		}
		h = h[1:end]
	} else if net.ParseIP(h) == nil && strings.Count(h, ":") == 1 {
		h = h[:strings.LastIndex(h, ":")]
	}
	h = strings.ToLower(h)
	h = strings.TrimSuffix(h, ".")
	return h
}

func classifyIPScope(ip net.IP, ipv6Literal bool) string {
	if ipv6Literal {
		if v4 := ip.To4(); v4 != nil {
			// IPv4-mapped IPv6 forms are never treated as public; keep the
			// mapped address's internal scope when it has one.
			if v4Scope := classifyIPv4Scope(v4); v4Scope != TrackerHostScopePublic {
				return v4Scope
			}
			return TrackerHostScopeUnspecified
		}
		if ip.IsUnspecified() {
			return TrackerHostScopeUnspecified
		}
		if ip.IsLoopback() {
			return TrackerHostScopeLoopback
		}
		if ip.IsLinkLocalUnicast() {
			return TrackerHostScopeLinkLocal
		}
		if ip.IsPrivate() {
			return TrackerHostScopePrivate
		}
		if ip.IsMulticast() {
			return TrackerHostScopeUnspecified
		}
		return TrackerHostScopePublic
	}
	return classifyIPv4Scope(ip)
}

func classifyIPv4Scope(ip net.IP) string {
	if ip.IsUnspecified() {
		return TrackerHostScopeUnspecified
	}
	if ip.IsLoopback() {
		return TrackerHostScopeLoopback
	}
	if ip.IsPrivate() {
		return TrackerHostScopePrivate
	}
	if ip.IsLinkLocalUnicast() {
		return TrackerHostScopeLinkLocal
	}
	if ip.IsMulticast() {
		return TrackerHostScopeUnspecified
	}
	return TrackerHostScopePublic
}

// isNumericHostForm reports numeric-only / dotted-numeric / hex / octal IPv4
// shorthand that net.ParseIP cannot represent. Such hosts are never public.
func isNumericHostForm(host string) bool {
	if host == "" {
		return true
	}
	if allDigits(host) {
		return true
	}
	if strings.HasPrefix(host, "0x") && isHexString(host[2:]) {
		return true
	}
	parts := strings.Split(host, ".")
	if len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		if allDigits(part) {
			continue
		}
		if strings.HasPrefix(part, "0x") && isHexString(part[2:]) {
			continue
		}
		return false
	}
	return true
}

// classifyTrackerPrivate applies the conservative private-tracker heuristics.
// It returns whether the tracker is private and whether a credential-like host
// token was detected (which must be redacted from stored host/display fields).
func classifyTrackerPrivate(u *url.URL) (private bool, hostToken bool) {
	if u == nil {
		return false, false
	}
	if u.User != nil {
		private = true
	}
	if queryHasSensitiveKey(u.Query()) {
		private = true
	}
	if pathHasCredentialSegment(u.EscapedPath()) {
		private = true
	}
	if hasCredentialLikeHostToken(u.Hostname()) {
		hostToken = true
		private = true
	}
	return private, hostToken
}

var trackerSensitiveQueryTokens = []string{
	"pass",
	"key",
	"token",
	"auth",
	"apikey",
	"api_key",
	"secret",
	"sig",
	"signature",
	"pid",
	"uid",
	"torrent_pass",
	"announce_key",
}

func queryHasSensitiveKey(values url.Values) bool {
	for key := range values {
		lower := strings.ToLower(key)
		for _, token := range trackerSensitiveQueryTokens {
			if strings.Contains(lower, token) {
				return true
			}
		}
	}
	return false
}

var trackerCredentialSegmentNames = map[string]bool{
	"passkey":      true,
	"pass":         true,
	"key":          true,
	"token":        true,
	"auth":         true,
	"secret":       true,
	"sid":          true,
	"uid":          true,
	"pid":          true,
	"torrent_pass": true,
}

func pathHasCredentialSegment(escapedPath string) bool {
	segments := trackerPathSegments(escapedPath)
	for i, segment := range segments {
		if trackerCredentialSegmentNames[strings.ToLower(segment)] && i+1 < len(segments) && strings.TrimSpace(segments[i+1]) != "" {
			return true
		}
	}
	for i, segment := range segments {
		if isCredentialLikePathSegment(segment) {
			return true
		}
		lower := strings.ToLower(segment)
		if (lower == "announce" || lower == "announce.php") && i+1 < len(segments) && isAnnounceTokenSegment(segments[i+1]) {
			return true
		}
	}
	return false
}

func trackerPathSegments(escapedPath string) []string {
	rawSegments := strings.Split(escapedPath, "/")
	segments := make([]string, 0, len(rawSegments))
	for _, segment := range rawSegments {
		if segment == "" {
			continue
		}
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			decoded = segment
		}
		segments = append(segments, decoded)
	}
	return segments
}

func isCredentialLikePathSegment(segment string) bool {
	if len(segment) >= 32 && isHexString(segment) {
		return true
	}
	if isUUIDShape(segment) {
		return true
	}
	if len(segment) >= 20 && isAlnumString(segment) && hasASCIILetter(segment) && hasASCIIDigit(segment) {
		return true
	}
	return false
}

func isAnnounceTokenSegment(segment string) bool {
	if len(segment) < 8 {
		return false
	}
	if isHexString(segment) {
		return true
	}
	if isUUIDShape(segment) {
		return true
	}
	return isAlnumString(segment) && hasASCIILetter(segment) && hasASCIIDigit(segment)
}

func hasCredentialLikeHostToken(hostname string) bool {
	h := strings.TrimSuffix(strings.ToLower(hostname), ".")
	if h == "" {
		return false
	}
	label := h
	if idx := strings.IndexByte(h, '.'); idx >= 0 {
		label = h[:idx]
	}
	if label == "" || net.ParseIP(strings.TrimSuffix(h, ".")) != nil {
		return false
	}
	if isUUIDShape(label) {
		return true
	}
	if len(label) >= 32 && isHexString(label) {
		return true
	}
	if len(label) >= 20 && isAlnumString(label) && hasASCIILetter(label) && hasASCIIDigit(label) {
		return true
	}
	return false
}

// magnetTrackerValues extracts tr= values from a magnet URI.
func magnetTrackerValues(raw string) ([]string, bool) {
	u, err := url.Parse(raw)
	if err != nil || strings.ToLower(u.Scheme) != "magnet" {
		return nil, false
	}
	values := u.Query()["tr"]
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out, true
}

func containsControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isHexString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

func isAlnumString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			continue
		}
		return false
	}
	return true
}

func hasASCIILetter(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return true
		}
	}
	return false
}

func hasASCIIDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}

// isUUIDShape reports the 8-4-4-4-12 lowercase/uppercase hex UUID shape.
func isUUIDShape(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch i {
		case 8, 13, 18, 23:
			if s[i] != '-' {
				return false
			}
		default:
			c := s[i]
			if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
				continue
			}
			return false
		}
	}
	return true
}
