package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// UI Milestone 56: client-local playback session persistence.
//
// The store is deliberately paranoid: it accepts only the nine display fields the
// player bar and queue need, rejects internally inconsistent sessions instead of
// storing them, and bounds everything (items, caps, age). Nothing written here can
// carry a stream URL, token, tracker, share path or group identity because the
// sanitizer builds a fresh map from an allowlist rather than deleting known keys.
const (
	// PlaybackStateSchemaVersion is the only schema version this client reads/writes.
	PlaybackStateSchemaVersion = 1
	// PlaybackStateMaxContextTracks bounds the restored context queue.
	PlaybackStateMaxContextTracks = 2000
	// PlaybackStateMaxManualQueue bounds the restored manual "Play next" list.
	PlaybackStateMaxManualQueue = 500
	// PlaybackStateMaxTrackJSONBytes bounds one stored queue element.
	PlaybackStateMaxTrackJSONBytes = 16 * 1024
	// PlaybackStateMaxPositionMS bounds the persisted playhead (24 h).
	PlaybackStateMaxPositionMS int64 = 86_400_000
	// PlaybackStateMaxAgeSec is how long a stored session stays restorable.
	PlaybackStateMaxAgeSec int64 = 30 * 24 * 60 * 60

	// PlaybackStateQueueKindContext is an album/playlist/search/radio-degraded queue.
	PlaybackStateQueueKindContext = "context"
	// PlaybackStateQueueKindRadio marks a live auto-radio session.
	PlaybackStateQueueKindRadio = "radio"
	// PlaybackStateQueueKindRestoredRadio is what Get reports for a stored radio queue.
	PlaybackStateQueueKindRestoredRadio = "restored_radio"

	// playbackStateUpNextKeep is the minimum future window retained when trimming.
	playbackStateUpNextKeep = 1500
)

// Playback state error codes surfaced as stable command error codes.
const (
	PlaybackStateCodeInvalidRequest     = "invalid_request"
	PlaybackStateCodeUnsupportedSchema  = "unsupported_schema"
	PlaybackStateCodeInvalidOrder       = "invalid_order"
	PlaybackStateCodeInconsistentCursor = "inconsistent_cursor"
	PlaybackStateCodeMissingItems       = "missing_items"
	PlaybackStateCodeDBError            = "db_error"
)

// PlaybackStateError is a typed validation/persistence failure with a stable code.
type PlaybackStateError struct {
	Code string
	Err  error
}

func (e *PlaybackStateError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return e.Code
	}
	return fmt.Sprintf("%s: %v", e.Code, e.Err)
}

func (e *PlaybackStateError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// PlaybackStateErrorCode extracts the stable code from an error chain ("" when absent).
func PlaybackStateErrorCode(err error) string {
	var typed *PlaybackStateError
	if errors.As(err, &typed) && typed != nil {
		return typed.Code
	}
	return ""
}

func playbackStateErr(code string, format string, args ...any) error {
	return &PlaybackStateError{Code: code, Err: fmt.Errorf(format, args...)}
}

// PlaybackTrack is one sanitized queue element (nine allowlisted display fields).
type PlaybackTrack map[string]any

// PlaybackSession is the persisted session envelope stored in playback_state*.
type PlaybackSession struct {
	SchemaVersion int             `json:"schema_version"`
	SavedAtUnix   int64           `json:"saved_at_unix"`
	QueueKind     string          `json:"queue_kind"`
	Shuffle       bool            `json:"shuffle"`
	RepeatMode    string          `json:"repeat_mode"`
	OrderCursor   int             `json:"order_cursor"`
	PlayOrder     []int           `json:"play_order"`
	CurrentIndex  int             `json:"current_index"`
	PositionMS    int64           `json:"position_ms"`
	ContextTracks []PlaybackTrack `json:"context_tracks"`
	ManualQueue   []PlaybackTrack `json:"manual_queue"`
}

// PlaybackSaveResult reports what the store actually persisted.
type PlaybackSaveResult struct {
	Saved          bool
	Reason         string
	SchemaVersion  int
	TracksIncluded bool
	ContextCount   int
	ManualCount    int
	DroppedContext int
	DroppedManual  int
}

type playbackStateItems struct {
	Context []PlaybackTrack `json:"context"`
	Manual  []PlaybackTrack `json:"manual"`
}

// PlaybackStateStore persists the bounded playback session in SQLite.
type PlaybackStateStore struct {
	db      *DB
	now     func() time.Time
	mu      sync.Mutex
	lastErr string
}

// NewPlaybackStateStore constructs a PlaybackStateStore backed by db.
func NewPlaybackStateStore(db *DB) *PlaybackStateStore {
	return &PlaybackStateStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic tests.
func (s *PlaybackStateStore) WithClock(fn func() time.Time) *PlaybackStateStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// LastError returns the stable code of the last failed write ("" after success).
// It is process memory only and never contains payload data.
func (s *PlaybackStateStore) LastError() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// playbackStateStringField is one allowlisted string field and its rune bound.
type playbackStateStringField struct {
	key string
	max int
}

// playbackStateStringFields is the complete persisted string-field set besides title.
var playbackStateStringFields = []playbackStateStringField{
	{key: "track_key", max: 256},
	{key: "recording_mbid", max: 64},
	{key: "artist_name", max: 512},
	{key: "artist_mbid", max: 64},
	{key: "album_title", max: 512},
	{key: "album_mbid", max: 64},
	{key: "cover_path", max: 1024},
}

// NormalizePlaybackTrack builds the allowlisted form of one queue element.
//
// It returns (track, true) when the element is usable and (nil, false) when it must
// be dropped (not an object, no displayable title, or a payload over the item bound).
func NormalizePlaybackTrack(raw map[string]any) (PlaybackTrack, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	title := playbackStateString(raw, "title", 512)
	if title == "" {
		return nil, false
	}
	out := PlaybackTrack{"title": title, "duration_ms": playbackStateInt(raw, "duration_ms")}
	for _, field := range playbackStateStringFields {
		value := playbackStateString(raw, field.key, field.max)
		if value != "" {
			out[field.key] = value
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil || len(encoded) > PlaybackStateMaxTrackJSONBytes {
		return nil, false
	}
	return out, true
}

func playbackStateString(raw map[string]any, key string, max int) string {
	value, ok := raw[key]
	if !ok || value == nil {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		return ""
	}
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text))
	if max > 0 && utf8.RuneCountInString(text) > max {
		runes := []rune(text)
		text = string(runes[:max])
	}
	return text
}

func playbackStateInt(raw map[string]any, key string) int64 {
	value, ok := raw[key]
	if !ok || value == nil {
		return 0
	}
	switch typed := value.(type) {
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0
		}
		return int64(typed)
	case float32:
		return int64(typed)
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	case int64:
		return typed
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0
		}
		return parsed
	default:
		return 0
	}
}

// normalizePlaybackRepeatMode mirrors AudioController::setRepeatMode normalization.
func normalizePlaybackRepeatMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "all":
		return "all"
	case "one":
		return "one"
	default:
		return "off"
	}
}

func normalizePlaybackQueueKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PlaybackStateQueueKindRadio, PlaybackStateQueueKindRestoredRadio:
		return PlaybackStateQueueKindRadio
	default:
		return PlaybackStateQueueKindContext
	}
}

func playbackStateValidOrder(order []int, size int) bool {
	if size == 0 {
		return len(order) == 0
	}
	if len(order) != size {
		return false
	}
	seen := make([]bool, size)
	for _, index := range order {
		if index < 0 || index >= size || seen[index] {
			return false
		}
		seen[index] = true
	}
	return true
}

func playbackStateEqualInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func clampPlaybackPosition(positionMs, durationMs int64) int64 {
	if positionMs < 0 {
		positionMs = 0
	}
	limit := PlaybackStateMaxPositionMS
	if durationMs > 0 && durationMs < limit {
		limit = durationMs
	}
	if positionMs > limit {
		positionMs = limit
	}
	return positionMs
}

// trimPlaybackContext keeps a bounded window around the current track and remaps
// the play order onto the retained context array. The current track is never removed.
func trimPlaybackContext(
	contextTracks []PlaybackTrack,
	order []int,
	cursor int,
	current int,
) ([]PlaybackTrack, []int, int, int, int) {
	size := len(order)
	if size <= PlaybackStateMaxContextTracks {
		return contextTracks, order, cursor, current, 0
	}
	before := PlaybackStateMaxContextTracks - 1 - playbackStateUpNextKeep
	if before < 0 {
		before = 0
	}
	low := cursor - before
	if low < 0 {
		low = 0
	}
	high := cursor + playbackStateUpNextKeep
	if high > size-1 {
		high = size - 1
	}
	// Fill the remaining budget from the already-played side when the future window
	// hit the end of the queue (the retained slice stays a contiguous window).
	if high-low+1 < PlaybackStateMaxContextTracks {
		low = high - PlaybackStateMaxContextTracks + 1
		if low < 0 {
			low = 0
		}
	}
	if high-low+1 < PlaybackStateMaxContextTracks {
		high = low + PlaybackStateMaxContextTracks - 1
		if high > size-1 {
			high = size - 1
		}
	}
	for high-low+1 > PlaybackStateMaxContextTracks {
		if high-cursor >= cursor-low {
			high--
		} else {
			low++
		}
	}
	keptOrder := order[low : high+1]
	kept := make(map[int]struct{}, len(keptOrder))
	for _, index := range keptOrder {
		kept[index] = struct{}{}
	}
	oldToNew := make(map[int]int, len(keptOrder))
	nextContext := make([]PlaybackTrack, 0, len(keptOrder))
	for index, track := range contextTracks {
		if _, ok := kept[index]; !ok {
			continue
		}
		oldToNew[index] = len(nextContext)
		nextContext = append(nextContext, track)
	}
	nextOrder := make([]int, 0, len(keptOrder))
	for _, index := range keptOrder {
		nextOrder = append(nextOrder, oldToNew[index])
	}
	return nextContext, nextOrder, cursor - low, oldToNew[current], size - len(keptOrder)
}

// Get loads the stored session. present=false carries a reason ("none", "expired",
// "corrupt", "unsupported_schema") so the caller can render honest copy.
func (s *PlaybackStateStore) Get(ctx context.Context) (PlaybackSession, bool, string, error) {
	ctx = defaultCtx(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()

	session, present, reason, err := s.load(ctx)
	if err != nil {
		s.lastErr = PlaybackStateCodeDBError
		return PlaybackSession{}, false, "", err
	}
	return session, present, reason, nil
}

func (s *PlaybackStateStore) load(ctx context.Context) (PlaybackSession, bool, string, error) {
	var (
		header struct {
			schemaVersion int
			savedAtUnix   int64
			queueKind     string
			shuffle       int
			repeatMode    string
			orderCursor   int
			currentIndex  int
			positionMS    int64
			contextCount  int
			manualCount   int
		}
	)
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT schema_version, saved_at_unix, queue_kind, shuffle, repeat_mode,
		        order_cursor, current_index, position_ms, context_count, manual_count
		 FROM playback_state WHERE id = 1`).Scan(
		&header.schemaVersion, &header.savedAtUnix, &header.queueKind, &header.shuffle,
		&header.repeatMode, &header.orderCursor, &header.currentIndex, &header.positionMS,
		&header.contextCount, &header.manualCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaybackSession{}, false, "none", nil
	}
	if err != nil {
		return PlaybackSession{}, false, "", fmt.Errorf("load playback state: %w", err)
	}

	switch {
	case header.schemaVersion > PlaybackStateSchemaVersion:
		return PlaybackSession{}, false, "unsupported_schema", nil
	case header.schemaVersion != PlaybackStateSchemaVersion:
		if _, clearErr := s.clearLocked(ctx); clearErr != nil {
			return PlaybackSession{}, false, "", clearErr
		}
		return PlaybackSession{}, false, "corrupt", nil
	}
	if s.now().Unix()-header.savedAtUnix > PlaybackStateMaxAgeSec {
		if _, clearErr := s.clearLocked(ctx); clearErr != nil {
			return PlaybackSession{}, false, "", clearErr
		}
		return PlaybackSession{}, false, "expired", nil
	}

	order, err := s.loadOrder(ctx)
	if err != nil {
		return PlaybackSession{}, false, "", err
	}
	contextTracks, manualQueue, err := s.loadTracks(ctx)
	if err != nil {
		// A damaged JSON payload is corruption, not a database failure: clear it and
		// report it honestly instead of failing the whole command.
		if PlaybackStateErrorCode(err) == PlaybackStateCodeInvalidRequest {
			return playbackStateCorrupt(ctx, s)
		}
		return PlaybackSession{}, false, "", err
	}
	corrupt := func() (PlaybackSession, bool, string, error) {
		return playbackStateCorrupt(ctx, s)
	}
	if len(contextTracks) != header.contextCount || len(manualQueue) != header.manualCount {
		return corrupt()
	}
	if !playbackStateValidOrder(order, len(contextTracks)) {
		return corrupt()
	}
	if len(contextTracks) > 0 {
		if header.currentIndex < 0 || header.currentIndex >= len(contextTracks) ||
			header.orderCursor < 0 || header.orderCursor >= len(order) ||
			order[header.orderCursor] != header.currentIndex {
			return corrupt()
		}
	} else if header.orderCursor != -1 || header.currentIndex != -1 {
		return corrupt()
	}

	queueKind := header.queueKind
	if queueKind == PlaybackStateQueueKindRadio {
		queueKind = PlaybackStateQueueKindRestoredRadio
	}
	if queueKind != PlaybackStateQueueKindRestoredRadio {
		queueKind = PlaybackStateQueueKindContext
	}
	return PlaybackSession{
		SchemaVersion: header.schemaVersion,
		SavedAtUnix:   header.savedAtUnix,
		QueueKind:     queueKind,
		Shuffle:       header.shuffle != 0,
		RepeatMode:    normalizePlaybackRepeatMode(header.repeatMode),
		OrderCursor:   header.orderCursor,
		PlayOrder:     order,
		CurrentIndex:  header.currentIndex,
		PositionMS:    clampPlaybackPosition(header.positionMS, 0),
		ContextTracks: contextTracks,
		ManualQueue:   manualQueue,
	}, true, "", nil
}

// playbackStateCorrupt deletes an unusable row and reports it without failing the command.
func playbackStateCorrupt(ctx context.Context, s *PlaybackStateStore) (PlaybackSession, bool, string, error) {
	if _, err := s.clearLocked(ctx); err != nil {
		return PlaybackSession{}, false, "", err
	}
	return PlaybackSession{}, false, "corrupt", nil
}

func (s *PlaybackStateStore) loadOrder(ctx context.Context) ([]int, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT context_index FROM playback_state_order ORDER BY order_index`)
	if err != nil {
		return nil, fmt.Errorf("load playback order: %w", err)
	}
	defer rows.Close()
	order := make([]int, 0, 16)
	for rows.Next() {
		var index int
		if err := rows.Scan(&index); err != nil {
			return nil, fmt.Errorf("scan playback order: %w", err)
		}
		order = append(order, index)
	}
	return order, rows.Err()
}

func (s *PlaybackStateStore) loadTracks(ctx context.Context) ([]PlaybackTrack, []PlaybackTrack, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT list_kind, track_json FROM playback_state_tracks ORDER BY list_kind, position`)
	if err != nil {
		return nil, nil, fmt.Errorf("load playback tracks: %w", err)
	}
	defer rows.Close()
	contextTracks := make([]PlaybackTrack, 0, 16)
	manualQueue := make([]PlaybackTrack, 0, 4)
	for rows.Next() {
		var kind, encoded string
		if err := rows.Scan(&kind, &encoded); err != nil {
			return nil, nil, fmt.Errorf("scan playback track: %w", err)
		}
		var track PlaybackTrack
		if err := json.Unmarshal([]byte(encoded), &track); err != nil {
			return nil, nil, playbackStateErr(PlaybackStateCodeInvalidRequest, "decode stored track: %v", err)
		}
		if kind == "manual" {
			manualQueue = append(manualQueue, track)
		} else {
			contextTracks = append(contextTracks, track)
		}
	}
	return contextTracks, manualQueue, rows.Err()
}

// Save validates and persists one session. tracksIncluded=false updates only the
// scalars and requires that item rows already exist (the position-tick path).
func (s *PlaybackStateStore) Save(ctx context.Context, session PlaybackSession, tracksIncluded bool) (PlaybackSaveResult, error) {
	ctx = defaultCtx(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()

	result := PlaybackSaveResult{SchemaVersion: PlaybackStateSchemaVersion, TracksIncluded: tracksIncluded}
	if err := s.saveLocked(ctx, &session, tracksIncluded, &result); err != nil {
		code := PlaybackStateErrorCode(err)
		if code == "" {
			code = PlaybackStateCodeDBError
		}
		s.lastErr = code
		return result, err
	}
	s.lastErr = ""
	return result, nil
}

func (s *PlaybackStateStore) saveLocked(ctx context.Context, session *PlaybackSession, tracksIncluded bool, result *PlaybackSaveResult) error {
	if session == nil {
		return playbackStateErr(PlaybackStateCodeInvalidRequest, "playback state is required")
	}
	if session.SchemaVersion != PlaybackStateSchemaVersion {
		return playbackStateErr(PlaybackStateCodeUnsupportedSchema, "unsupported schema version %d", session.SchemaVersion)
	}

	queueKind := normalizePlaybackQueueKind(session.QueueKind)
	repeatMode := normalizePlaybackRepeatMode(session.RepeatMode)

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save playback state: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		storedCount      int
		storedContext    int
		storedManual     int
		storedHash       string
		storedOrder      []int
		haveStoredHeader bool
	)
	headerErr := tx.QueryRowContext(ctx,
		`SELECT context_count, manual_count, tracks_hash FROM playback_state WHERE id = 1`).
		Scan(&storedContext, &storedManual, &storedHash)
	switch {
	case headerErr == nil:
		haveStoredHeader = true
	case errors.Is(headerErr, sql.ErrNoRows):
		haveStoredHeader = false
	default:
		return fmt.Errorf("save playback state: read header: %w", headerErr)
	}

	storedOrder, err = playbackStateLoadOrderTx(ctx, tx)
	if err != nil {
		return err
	}

	contextTracks := session.ContextTracks
	manualQueue := session.ManualQueue
	order := append([]int(nil), session.PlayOrder...)
	cursor := session.OrderCursor
	current := session.CurrentIndex
	positionMS := session.PositionMS
	droppedContext := 0
	droppedManual := 0
	hash := storedHash
	headerContextCount := 0
	headerManualCount := 0

	if tracksIncluded {
		cleanContext := make([]PlaybackTrack, 0, len(contextTracks))
		for _, raw := range contextTracks {
			track, ok := NormalizePlaybackTrack(map[string]any(raw))
			if !ok {
				droppedContext++
				continue
			}
			cleanContext = append(cleanContext, track)
		}
		cleanManual := make([]PlaybackTrack, 0, len(manualQueue))
		for _, raw := range manualQueue {
			track, ok := NormalizePlaybackTrack(map[string]any(raw))
			if !ok {
				droppedManual++
				continue
			}
			cleanManual = append(cleanManual, track)
		}
		contextTracks = cleanContext
		manualQueue = cleanManual

		if len(order) == 0 && len(contextTracks) > 0 {
			order = make([]int, len(contextTracks))
			for i := range order {
				order[i] = i
			}
		}
		if !playbackStateValidOrder(order, len(contextTracks)) {
			return playbackStateErr(PlaybackStateCodeInvalidOrder, "play_order is not a permutation of the %d stored context tracks", len(contextTracks))
		}
		if len(contextTracks) > 0 {
			if cursor < 0 || cursor >= len(order) {
				return playbackStateErr(PlaybackStateCodeInconsistentCursor, "order_cursor %d is outside the play order", cursor)
			}
			if current < 0 || current >= len(contextTracks) || order[cursor] != current {
				return playbackStateErr(PlaybackStateCodeInconsistentCursor, "current_index %d does not match play_order[%d]", current, cursor)
			}
		} else {
			cursor = -1
			current = -1
		}
		if len(contextTracks) > PlaybackStateMaxContextTracks {
			contextTracks, order, cursor, current, droppedContext = trimPlaybackContext(contextTracks, order, cursor, current)
		}
		if len(manualQueue) > PlaybackStateMaxManualQueue {
			droppedManual += len(manualQueue) - PlaybackStateMaxManualQueue
			manualQueue = manualQueue[:PlaybackStateMaxManualQueue]
		}
		durationMS := int64(0)
		if current >= 0 && current < len(contextTracks) {
			durationMS = playbackStateInt(map[string]any(contextTracks[current]), "duration_ms")
		}
		positionMS = clampPlaybackPosition(positionMS, durationMS)
		hash, err = playbackStateItemsHash(contextTracks, manualQueue)
		if err != nil {
			return err
		}
	} else {
		if !haveStoredHeader {
			return playbackStateErr(PlaybackStateCodeMissingItems, "no stored playback items to update")
		}
		var storedItemCount int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(1) FROM playback_state_tracks`).Scan(&storedItemCount); err != nil {
			return fmt.Errorf("save playback state: count items: %w", err)
		}
		if storedItemCount != storedContext+storedManual {
			return playbackStateErr(PlaybackStateCodeMissingItems, "stored playback items are missing")
		}
		storedCount = storedContext
		if len(order) == 0 {
			order = append([]int(nil), storedOrder...)
		}
		if !playbackStateValidOrder(order, storedCount) {
			return playbackStateErr(PlaybackStateCodeInvalidOrder, "play_order is not a permutation of the %d stored context tracks", storedCount)
		}
		if storedCount > 0 {
			if cursor < 0 || cursor >= len(order) {
				return playbackStateErr(PlaybackStateCodeInconsistentCursor, "order_cursor %d is outside the play order", cursor)
			}
			if current < 0 || current >= storedCount || order[cursor] != current {
				return playbackStateErr(PlaybackStateCodeInconsistentCursor, "current_index %d does not match play_order[%d]", current, cursor)
			}
		} else {
			cursor = -1
			current = -1
		}
		positionMS = clampPlaybackPosition(positionMS, 0)
		contextTracks = nil
		manualQueue = nil
	}
	if tracksIncluded {
		headerContextCount = len(contextTracks)
		headerManualCount = len(manualQueue)
	} else {
		headerContextCount = storedContext
		headerManualCount = storedManual
	}

	savedAt := s.now().Unix()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO playback_state (
		     id, schema_version, saved_at_unix, queue_kind, shuffle, repeat_mode,
		     order_cursor, current_index, position_ms, tracks_hash, context_count, manual_count)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		     schema_version = excluded.schema_version,
		     saved_at_unix  = excluded.saved_at_unix,
		     queue_kind     = excluded.queue_kind,
		     shuffle        = excluded.shuffle,
		     repeat_mode    = excluded.repeat_mode,
		     order_cursor   = excluded.order_cursor,
		     current_index  = excluded.current_index,
		     position_ms    = excluded.position_ms,
		     tracks_hash    = excluded.tracks_hash,
		     context_count  = excluded.context_count,
		     manual_count   = excluded.manual_count`,
		PlaybackStateSchemaVersion, savedAt, queueKind, boolToInt(session.Shuffle), repeatMode,
		cursor, current, positionMS, hash, headerContextCount, headerManualCount,
	); err != nil {
		return fmt.Errorf("save playback state: upsert header: %w", err)
	}

	if tracksIncluded && hash != storedHash {
		if err := playbackStateReplaceItemsTx(ctx, tx, contextTracks, manualQueue); err != nil {
			return err
		}
	}
	if tracksIncluded || len(session.PlayOrder) > 0 {
		if !playbackStateEqualInts(storedOrder, order) {
			if err := playbackStateReplaceOrderTx(ctx, tx, order); err != nil {
				return err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save playback state: commit: %w", err)
	}

	result.Saved = true
	result.TracksIncluded = tracksIncluded
	result.ContextCount = len(contextTracks)
	if !tracksIncluded {
		result.ContextCount = storedCount
		result.ManualCount = storedManual
	} else {
		result.ManualCount = len(manualQueue)
	}
	result.DroppedContext = droppedContext
	result.DroppedManual = droppedManual
	return nil
}

func playbackStateItemsHash(contextTracks, manualQueue []PlaybackTrack) (string, error) {
	if contextTracks == nil {
		contextTracks = []PlaybackTrack{}
	}
	if manualQueue == nil {
		manualQueue = []PlaybackTrack{}
	}
	encoded, err := json.Marshal(playbackStateItems{Context: contextTracks, Manual: manualQueue})
	if err != nil {
		return "", fmt.Errorf("hash playback items: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func playbackStateLoadOrderTx(ctx context.Context, tx *sql.Tx) ([]int, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT context_index FROM playback_state_order ORDER BY order_index`)
	if err != nil {
		return nil, fmt.Errorf("save playback state: read order: %w", err)
	}
	defer rows.Close()
	order := make([]int, 0, 16)
	for rows.Next() {
		var index int
		if err := rows.Scan(&index); err != nil {
			return nil, fmt.Errorf("save playback state: scan order: %w", err)
		}
		order = append(order, index)
	}
	return order, rows.Err()
}

func playbackStateReplaceOrderTx(ctx context.Context, tx *sql.Tx, order []int) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM playback_state_order`); err != nil {
		return fmt.Errorf("save playback state: clear order: %w", err)
	}
	for index, contextIndex := range order {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO playback_state_order (order_index, context_index) VALUES (?, ?)`,
			index, contextIndex); err != nil {
			return fmt.Errorf("save playback state: insert order: %w", err)
		}
	}
	return nil
}

func playbackStateReplaceItemsTx(ctx context.Context, tx *sql.Tx, contextTracks, manualQueue []PlaybackTrack) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM playback_state_tracks`); err != nil {
		return fmt.Errorf("save playback state: clear items: %w", err)
	}
	insert := func(kind string, position int, track PlaybackTrack) error {
		encoded, err := json.Marshal(track)
		if err != nil {
			return fmt.Errorf("save playback state: encode track: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO playback_state_tracks (list_kind, position, track_json) VALUES (?, ?, ?)`,
			kind, position, string(encoded)); err != nil {
			return fmt.Errorf("save playback state: insert track: %w", err)
		}
		return nil
	}
	for position, track := range contextTracks {
		if err := insert("context", position, track); err != nil {
			return err
		}
	}
	for position, track := range manualQueue {
		if err := insert("manual", position, track); err != nil {
			return err
		}
	}
	return nil
}

// Clear deletes every stored session row and reports how many rows were removed.
func (s *PlaybackStateStore) Clear(ctx context.Context) (int64, error) {
	ctx = defaultCtx(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	cleared, err := s.clearLocked(ctx)
	if err != nil {
		s.lastErr = PlaybackStateCodeDBError
		return 0, err
	}
	s.lastErr = ""
	return cleared, nil
}

func (s *PlaybackStateStore) clearLocked(ctx context.Context) (int64, error) {
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("clear playback state: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var total int64
	for _, statement := range []string{
		`DELETE FROM playback_state_tracks`,
		`DELETE FROM playback_state_order`,
		`DELETE FROM playback_state`,
	} {
		result, execErr := tx.ExecContext(ctx, statement)
		if execErr != nil {
			return 0, fmt.Errorf("clear playback state: %w", execErr)
		}
		affected, _ := result.RowsAffected()
		total += affected
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("clear playback state: commit: %w", err)
	}
	return total, nil
}
