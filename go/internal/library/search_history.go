package library

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	// SearchHistoryCap is the hard upper bound of stored recent searches.
	SearchHistoryCap = 20
	// SearchHistoryMaxQueryRunes bounds one stored query string.
	SearchHistoryMaxQueryRunes = 256
)

// SearchHistoryStatus classifies a raw query after normalization.
type SearchHistoryStatus int

const (
	// SearchHistoryOK means the query is recordable.
	SearchHistoryOK SearchHistoryStatus = iota
	// SearchHistoryEmpty means the query has no displayable text.
	SearchHistoryEmpty
	// SearchHistoryTooLong means the query exceeds SearchHistoryMaxQueryRunes.
	SearchHistoryTooLong
)

// SearchHistoryEntry is one recent search as exposed to the bridge.
type SearchHistoryEntry struct {
	Query string `json:"query"`
}

// SearchHistoryRecordResult reports the outcome of a Record call.
type SearchHistoryRecordResult struct {
	Recorded   bool
	Reason     string
	Entry      SearchHistoryEntry
	Generation uint64
}

// SearchHistoryStore persists the bounded, deduplicated recent-search list in SQLite.
//
// The generation counter is process memory only: it lets the command layer reject a
// record that was dispatched before a clear/remove but executed after it, so a delete
// is not undone by an already in-flight write.
type SearchHistoryStore struct {
	db         *DB
	mu         sync.Mutex
	generation uint64
}

// NewSearchHistoryStore creates a SearchHistoryStore backed by db.
func NewSearchHistoryStore(db *DB) *SearchHistoryStore {
	// Generation 0 is reserved for "the client has never loaded the list"; start at 1
	// so the first generated clear/remove token is distinguishable from it.
	return &SearchHistoryStore{db: db, generation: 1}
}

// foldSearchHistoryQuery applies NFKC, Unicode case folding and diacritic removal.
// The transformer chain is built per call because transform.Transformer values are
// stateful and not safe for concurrent use.
func foldSearchHistoryQuery(s string) string {
	chain := transform.Chain(
		norm.NFKC,
		cases.Fold(),
		norm.NFD,
		runes.Remove(runes.In(unicode.Mn)),
		norm.NFC,
	)
	folded, _, err := transform.String(chain, s)
	if err != nil {
		return strings.ToLower(s)
	}
	return folded
}

// collapseSearchHistorySpace trims, collapses every run of Unicode whitespace to one
// ASCII space and drops control characters. Case, diacritics and punctuation survive.
func collapseSearchHistorySpace(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	prevSpace := false
	started := false
	for _, r := range raw {
		if unicode.IsSpace(r) {
			if started && !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		prevSpace = false
		started = true
	}
	return strings.TrimSpace(b.String())
}

// NormalizeSearchHistoryQuery returns (dedupe key, display text, status).
//
// The display text is what the user sees and replays; the key folds Unicode width,
// case and diacritics so variants of the same query share one row. Punctuation and
// quotes stay in the key because they change the provider query the user submitted.
func NormalizeSearchHistoryQuery(raw string) (string, string, SearchHistoryStatus) {
	display := collapseSearchHistorySpace(raw)
	if display == "" {
		return "", "", SearchHistoryEmpty
	}
	if utf8.RuneCountInString(display) > SearchHistoryMaxQueryRunes {
		return "", display, SearchHistoryTooLong
	}
	key := collapseSearchHistorySpace(foldSearchHistoryQuery(display))
	if key == "" {
		// A query made only of combining marks normalizes away; keep it recordable.
		key = display
	}
	return key, display, SearchHistoryOK
}

// Generation returns the current delete-generation counter.
func (s *SearchHistoryStore) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// List returns the most recent entries, newest first.
func (s *SearchHistoryStore) List(ctx context.Context, limit int) ([]SearchHistoryEntry, error) {
	ctx = defaultCtx(ctx)
	if limit <= 0 || limit > SearchHistoryCap {
		limit = SearchHistoryCap
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT query_text FROM search_history ORDER BY recency_seq DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list search history: %w", err)
	}
	defer rows.Close()

	out := make([]SearchHistoryEntry, 0, limit)
	for rows.Next() {
		var item SearchHistoryEntry
		if err := rows.Scan(&item.Query); err != nil {
			return nil, fmt.Errorf("scan search history: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Record upserts one normalized query, bumps its recency and evicts the oldest rows
// beyond SearchHistoryCap - all inside one transaction.
func (s *SearchHistoryStore) Record(ctx context.Context, raw string, seenGeneration uint64) (SearchHistoryRecordResult, error) {
	ctx = defaultCtx(ctx)
	key, display, status := NormalizeSearchHistoryQuery(raw)
	switch status {
	case SearchHistoryEmpty:
		return SearchHistoryRecordResult{Reason: "empty", Generation: s.Generation()}, nil
	case SearchHistoryTooLong:
		return SearchHistoryRecordResult{Reason: "too_long", Generation: s.Generation()}, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if seenGeneration != 0 && seenGeneration < s.generation {
		return SearchHistoryRecordResult{Reason: "cleared", Generation: s.generation}, nil
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return SearchHistoryRecordResult{}, fmt.Errorf("record search history: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var next int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(recency_seq), 0) + 1 FROM search_history`).Scan(&next); err != nil {
		return SearchHistoryRecordResult{}, fmt.Errorf("record search history: next recency: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO search_history (query_key, query_text, recency_seq)
		 VALUES (?, ?, ?)
		 ON CONFLICT(query_key) DO UPDATE SET
		     query_text = excluded.query_text,
		     recency_seq = excluded.recency_seq`,
		key, display, next); err != nil {
		return SearchHistoryRecordResult{}, fmt.Errorf("record search history: upsert: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM search_history
		 WHERE query_key NOT IN (
		     SELECT query_key FROM search_history
		     ORDER BY recency_seq DESC
		     LIMIT ?
		 )`, SearchHistoryCap); err != nil {
		return SearchHistoryRecordResult{}, fmt.Errorf("record search history: trim: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return SearchHistoryRecordResult{}, fmt.Errorf("record search history: commit: %w", err)
	}
	return SearchHistoryRecordResult{
		Recorded:   true,
		Entry:      SearchHistoryEntry{Query: display},
		Generation: s.generation,
	}, nil
}

// Remove deletes one query by its normalized key. It also bumps the delete generation
// so an in-flight record cannot resurrect the removed entry.
func (s *SearchHistoryStore) Remove(ctx context.Context, raw string) (bool, error) {
	ctx = defaultCtx(ctx)
	key, _, status := NormalizeSearchHistoryQuery(raw)
	if status != SearchHistoryOK {
		return false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	res, err := s.db.SQL().ExecContext(ctx,
		`DELETE FROM search_history WHERE query_key = ?`, key)
	if err != nil {
		return false, fmt.Errorf("remove search history: %w", err)
	}
	removed, _ := res.RowsAffected()
	return removed > 0, nil
}

// Clear deletes every stored query and reports how many rows were removed.
func (s *SearchHistoryStore) Clear(ctx context.Context) (int64, error) {
	ctx = defaultCtx(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM search_history`)
	if err != nil {
		return 0, fmt.Errorf("clear search history: %w", err)
	}
	cleared, _ := res.RowsAffected()
	return cleared, nil
}
