package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// UI Milestone 65: smart playlists are stored rules, never snapshots. The rule
// document is validated in Go, compiled to parameterized SQL over the client's
// known-track universe, and evaluated on read. playlist_tracks is never written
// for a smart playlist, so a library change can never trigger a rewrite storm.

const (
	PlaylistKindStatic = "static"
	PlaylistKindSmart  = "smart"

	SmartSchemaVersion = 1
	SmartDefaultLimit  = 100
	SmartMaxLimit      = 500
	SmartMaxRules      = 8
	SmartMaxValues     = 50
	SmartMaxDays       = 3650

	SmartFieldGenre        = "genre"
	SmartFieldYear         = "year"
	SmartFieldRating       = "rating"
	SmartFieldLastPlayed   = "last_played"
	SmartFieldSource       = "source"
	SmartFieldAvailability = "availability"

	// smartPreviewTimeout bounds one preview/evaluation so a pathological
	// library cannot block the single SQLite connection indefinitely.
	smartPreviewTimeout = 750 * time.Millisecond
)

var smartSourceValues = map[string]struct{}{
	"local":         {},
	"private_group": {},
	"public_group":  {},
	"external":      {},
	"unknown":       {},
}

var smartSortOrders = map[string]string{
	"added_desc":  "a.added_at_unix DESC, a.track_key ASC",
	"added_asc":   "a.added_at_unix ASC, a.track_key ASC",
	"title_asc":   "a.title COLLATE NOCASE ASC, a.track_key ASC",
	"artist_asc":  "a.artist_name COLLATE NOCASE ASC, a.title COLLATE NOCASE ASC, a.track_key ASC",
	"played_desc": "a.last_played_unix DESC, a.track_key ASC",
	"year_desc":   "a.year DESC, a.title COLLATE NOCASE ASC, a.track_key ASC",
}

// SmartError is a typed validation/evaluation failure with a stable machine code.
type SmartError struct {
	Code    string
	Message string
}

func (e *SmartError) Error() string { return e.Message }

func smartErrorf(code, format string, args ...any) *SmartError {
	return &SmartError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// SmartErrorCode extracts the stable code from an error chain ("" when absent).
func SmartErrorCode(err error) string {
	var typed *SmartError
	if errors.As(err, &typed) && typed != nil {
		return typed.Code
	}
	return ""
}

// SmartRule is one conjunction term. Value accepts both JSON strings and
// numbers, so the UI may send "5" or 5 for a rating/year value.
type SmartRule struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Value  any      `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
	Min    int      `json:"min,omitempty"`
	Max    int      `json:"max,omitempty"`
	Days   int      `json:"days,omitempty"`
}

// SmartRules is the canonical stored rule document.
type SmartRules struct {
	V     int         `json:"v"`
	Match string      `json:"match"`
	Limit int         `json:"limit"`
	Sort  string      `json:"sort"`
	Rules []SmartRule `json:"rules"`
}

// SmartRuleExplanation is the truthful, per-rule preview row.
type SmartRuleExplanation struct {
	Index        int      `json:"index"`
	Field        string   `json:"field"`
	Op           string   `json:"op"`
	Label        string   `json:"label"`
	Matched      int      `json:"matched"`
	Unknown      int      `json:"unknown"`
	UnknownLabel string   `json:"unknown_label"`
	Value        string   `json:"value,omitempty"`
	Values       []string `json:"values,omitempty"`
	Min          int      `json:"min,omitempty"`
	Max          int      `json:"max,omitempty"`
	Days         int      `json:"days,omitempty"`
}

// SmartPreview is the exact count/explanation payload returned before saving.
type SmartPreview struct {
	Total             int                    `json:"total"`
	Matched           int                    `json:"matched"`
	MatchedDurationMS int64                  `json:"matched_duration_ms"`
	Limit             int                    `json:"limit"`
	Truncated         bool                   `json:"truncated"`
	MissingOffline    int                    `json:"missing_offline"`
	ElapsedMS         int64                  `json:"elapsed_ms"`
	Rules             []SmartRuleExplanation `json:"rules"`
}

// NormalizeSmartRules defaults, trims and validates a rule document.
func NormalizeSmartRules(in SmartRules) (SmartRules, error) {
	out := in
	if out.V == 0 {
		out.V = SmartSchemaVersion
	}
	if out.V != SmartSchemaVersion {
		return SmartRules{}, smartErrorf("unsupported_schema", "This smart playlist uses a newer rule format. Update PeerPolis Music to edit it.")
	}
	out.Match = strings.ToLower(strings.TrimSpace(out.Match))
	if out.Match == "" {
		out.Match = "all"
	}
	if out.Match != "all" {
		return SmartRules{}, smartErrorf("unsupported_rule", "Only \"match all\" rules are supported in this version.")
	}
	if out.Limit == 0 {
		out.Limit = SmartDefaultLimit
	}
	if out.Limit < 1 || out.Limit > SmartMaxLimit {
		return SmartRules{}, smartErrorf("invalid_rule", "The limit must be between 1 and %d tracks.", SmartMaxLimit)
	}
	out.Sort = strings.ToLower(strings.TrimSpace(out.Sort))
	if out.Sort == "" {
		out.Sort = "added_desc"
	}
	if _, ok := smartSortOrders[out.Sort]; !ok {
		return SmartRules{}, smartErrorf("invalid_rule", "That sort order is not supported.")
	}
	if len(out.Rules) == 0 {
		return SmartRules{}, smartErrorf("invalid_rule", "Add at least one rule.")
	}
	if len(out.Rules) > SmartMaxRules {
		return SmartRules{}, smartErrorf("rule_too_complex", "A smart playlist can have at most %d rules.", SmartMaxRules)
	}

	normalized := make([]SmartRule, 0, len(out.Rules))
	for i, rule := range out.Rules {
		n, err := normalizeSmartRule(rule)
		if err != nil {
			return SmartRules{}, err
		}
		if n.Field == "" {
			return SmartRules{}, smartErrorf("invalid_rule", "Rule %d is incomplete.", i+1)
		}
		normalized = append(normalized, n)
	}
	out.Rules = normalized
	return out, nil
}

func normalizeSmartRule(in SmartRule) (SmartRule, error) {
	out := in
	out.Field = strings.ToLower(strings.TrimSpace(out.Field))
	out.Op = strings.ToLower(strings.TrimSpace(out.Op))
	out.Values = nil

	switch out.Field {
	case SmartFieldGenre:
		switch out.Op {
		case "eq":
			value, ok := smartStringValue(out.Value)
			if !ok || strings.TrimSpace(value) == "" {
				return SmartRule{}, smartErrorf("invalid_rule", "Choose a genre value.")
			}
			out.Value = strings.ToLower(strings.TrimSpace(value))
		case "in", "not_in":
			values, err := normalizeSmartValues(out.Values)
			if err != nil {
				return SmartRule{}, err
			}
			if len(values) == 0 {
				return SmartRule{}, smartErrorf("invalid_rule", "Choose at least one genre.")
			}
			out.Value = nil
			out.Values = values
		default:
			return SmartRule{}, smartErrorf("unsupported_rule", "That genre operator is not supported.")
		}

	case SmartFieldYear:
		switch out.Op {
		case "eq", "gte", "lte":
			value, ok := smartIntValue(out.Value)
			if !ok || value < 1 || value > 3000 {
				return SmartRule{}, smartErrorf("invalid_rule", "The year must be between 1 and 3000.")
			}
			out.Value = strconv.Itoa(value)
			out.Min, out.Max = 0, 0
		case "between":
			if out.Min < 1 || out.Max > 3000 || out.Min > out.Max {
				return SmartRule{}, smartErrorf("invalid_rule", "Choose a valid year range.")
			}
			out.Value = nil
		default:
			return SmartRule{}, smartErrorf("unsupported_rule", "That year operator is not supported.")
		}

	case SmartFieldRating:
		switch out.Op {
		case "eq", "gte", "lte":
			value, ok := smartIntValue(out.Value)
			if !ok || value < TrackRatingMin || value > TrackRatingMax {
				return SmartRule{}, smartErrorf("invalid_rule", "Choose a rating from 0 to 5 stars.")
			}
			out.Value = strconv.Itoa(value)
			out.Min, out.Max = 0, 0
		case "between":
			if out.Min < TrackRatingMin || out.Max > TrackRatingMax || out.Min > out.Max {
				return SmartRule{}, smartErrorf("invalid_rule", "Choose a rating range from 0 to 5 stars.")
			}
			out.Value = nil
		default:
			return SmartRule{}, smartErrorf("unsupported_rule", "That rating operator is not supported.")
		}

	case SmartFieldLastPlayed:
		switch out.Op {
		case "within_days", "older_than_days":
			if out.Days < 1 || out.Days > SmartMaxDays {
				return SmartRule{}, smartErrorf("invalid_rule", "Choose between 1 and %d days.", SmartMaxDays)
			}
		case "never":
			out.Days = 0
		default:
			return SmartRule{}, smartErrorf("unsupported_rule", "That last-played operator is not supported.")
		}

	case SmartFieldSource:
		if out.Op != "in" && out.Op != "not_in" {
			return SmartRule{}, smartErrorf("unsupported_rule", "That source operator is not supported.")
		}
		values, err := normalizeSmartValues(out.Values)
		if err != nil {
			return SmartRule{}, err
		}
		if len(values) == 0 {
			return SmartRule{}, smartErrorf("invalid_rule", "Choose at least one source.")
		}
		for _, value := range values {
			if _, ok := smartSourceValues[value]; !ok {
				return SmartRule{}, smartErrorf("invalid_rule", "That source value is not supported.")
			}
		}
		out.Value = nil
		out.Values = values

	case SmartFieldAvailability:
		if out.Op != "eq" {
			return SmartRule{}, smartErrorf("unsupported_rule", "That availability operator is not supported.")
		}
		value, ok := smartStringValue(out.Value)
		value = strings.ToLower(strings.TrimSpace(value))
		if !ok || (value != "offline" && value != "not_offline") {
			return SmartRule{}, smartErrorf("invalid_rule", "Choose offline or online availability.")
		}
		out.Value = value

	default:
		return SmartRule{}, smartErrorf("unsupported_rule", "That rule field is not supported by this version.")
	}
	return out, nil
}

func normalizeSmartValues(values []string) ([]string, error) {
	if len(values) > SmartMaxValues {
		return nil, smartErrorf("rule_too_complex", "Choose up to %d values.", SmartMaxValues)
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		norm := strings.ToLower(strings.TrimSpace(value))
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out, nil
}

func smartStringValue(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	case float64:
		if v != float64(int64(v)) {
			return "", false
		}
		return strconv.FormatInt(int64(v), 10), true
	case int:
		return strconv.Itoa(v), true
	case int64:
		return strconv.FormatInt(v, 10), true
	default:
		return "", false
	}
}

func smartIntValue(value any) (int, bool) {
	text, ok := smartStringValue(value)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		return 0, false
	}
	return n, true
}

// smartRuleSQL is one compiled rule: the matching condition and the condition
// that counts tracks whose attribute is simply unknown for that dimension.
type smartRuleSQL struct {
	cond         string
	condArgs     []any
	unknown      string
	unknownArgs  []any
	unknownLabel string
}

func compileSmartRule(rule SmartRule, nowUnix int64) (smartRuleSQL, error) {
	switch rule.Field {
	case SmartFieldGenre:
		unknown := "NOT EXISTS (SELECT 1 FROM track_genres gu WHERE gu.track_key = a.track_key)"
		switch rule.Op {
		case "eq":
			value, _ := smartStringValue(rule.Value)
			return smartRuleSQL{
				cond:         "EXISTS (SELECT 1 FROM track_genres g WHERE g.track_key = a.track_key AND g.genre_norm = ?)",
				condArgs:     []any{value},
				unknown:      unknown,
				unknownLabel: "without genre data",
			}, nil
		case "in", "not_in":
			ph, args := smartPlaceholders(rule.Values)
			if rule.Op == "in" {
				return smartRuleSQL{
					cond:         "EXISTS (SELECT 1 FROM track_genres g WHERE g.track_key = a.track_key AND g.genre_norm IN (" + ph + "))",
					condArgs:     args,
					unknown:      unknown,
					unknownLabel: "without genre data",
				}, nil
			}
			return smartRuleSQL{
				cond:         "EXISTS (SELECT 1 FROM track_genres g WHERE g.track_key = a.track_key) AND NOT EXISTS (SELECT 1 FROM track_genres g WHERE g.track_key = a.track_key AND g.genre_norm IN (" + ph + "))",
				condArgs:     args,
				unknown:      unknown,
				unknownLabel: "without genre data",
			}, nil
		}

	case SmartFieldYear:
		switch rule.Op {
		case "eq", "gte", "lte":
			value, _ := smartIntValue(rule.Value)
			op := map[string]string{"eq": "=", "gte": ">=", "lte": "<="}[rule.Op]
			return smartRuleSQL{
				cond:         "a.year " + op + " ?",
				condArgs:     []any{value},
				unknown:      "a.year = 0",
				unknownLabel: "without a year",
			}, nil
		case "between":
			return smartRuleSQL{
				cond:         "a.year BETWEEN ? AND ?",
				condArgs:     []any{rule.Min, rule.Max},
				unknown:      "a.year = 0",
				unknownLabel: "without a year",
			}, nil
		}

	case SmartFieldRating:
		switch rule.Op {
		case "eq", "gte", "lte":
			value, _ := smartIntValue(rule.Value)
			op := map[string]string{"eq": "=", "gte": ">=", "lte": "<="}[rule.Op]
			return smartRuleSQL{
				cond:         "a.rating " + op + " ?",
				condArgs:     []any{value},
				unknown:      "0",
				unknownLabel: "unrated",
			}, nil
		case "between":
			return smartRuleSQL{
				cond:         "a.rating BETWEEN ? AND ?",
				condArgs:     []any{rule.Min, rule.Max},
				unknown:      "0",
				unknownLabel: "unrated",
			}, nil
		}

	case SmartFieldLastPlayed:
		switch rule.Op {
		case "within_days":
			cutoff := nowUnix - int64(rule.Days)*86400
			return smartRuleSQL{
				cond:         "a.last_played_unix >= ?",
				condArgs:     []any{cutoff},
				unknown:      "a.last_played_unix = 0",
				unknownLabel: "never played",
			}, nil
		case "older_than_days":
			cutoff := nowUnix - int64(rule.Days)*86400
			return smartRuleSQL{
				cond:         "a.last_played_unix > 0 AND a.last_played_unix < ?",
				condArgs:     []any{cutoff},
				unknown:      "a.last_played_unix = 0",
				unknownLabel: "never played",
			}, nil
		case "never":
			return smartRuleSQL{
				cond:         "a.last_played_unix = 0",
				unknown:      "0",
				unknownLabel: "never played",
			}, nil
		}

	case SmartFieldSource:
		ph, args := smartPlaceholders(rule.Values)
		op := "IN"
		if rule.Op == "not_in" {
			op = "NOT IN"
		}
		return smartRuleSQL{
			cond:         "a.source " + op + " (" + ph + ")",
			condArgs:     args,
			unknown:      "0",
			unknownLabel: "without a source class",
		}, nil

	case SmartFieldAvailability:
		value, _ := smartStringValue(rule.Value)
		if value == "offline" {
			return smartRuleSQL{
				cond:         "a.offline = 1",
				unknown:      "0",
				unknownLabel: "not offline",
			}, nil
		}
		return smartRuleSQL{
			cond:         "a.offline = 0",
			unknown:      "0",
			unknownLabel: "not offline",
		}, nil
	}
	return smartRuleSQL{}, smartErrorf("unsupported_rule", "That rule is not supported by this version.")
}

func smartPlaceholders(values []string) (string, []any) {
	if len(values) == 0 {
		return "", nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(values)), ",")
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return ph, args
}

func smartRuleLabel(rule SmartRule) string {
	switch rule.Field {
	case SmartFieldGenre:
		if rule.Op == "eq" {
			value, _ := smartStringValue(rule.Value)
			return fmt.Sprintf("Genre is %q", value)
		}
		verb := "is one of"
		if rule.Op == "not_in" {
			verb = "is none of"
		}
		parts := make([]string, len(rule.Values))
		for i, value := range rule.Values {
			parts[i] = strconv.Quote(value)
		}
		return "Genre " + verb + " " + strings.Join(parts, ", ")
	case SmartFieldYear:
		if rule.Op == "between" {
			return fmt.Sprintf("Year is %d\u2013%d", rule.Min, rule.Max)
		}
		value, _ := smartIntValue(rule.Value)
		switch rule.Op {
		case "eq":
			return fmt.Sprintf("Year is %d", value)
		case "gte":
			return fmt.Sprintf("Year is %d or later", value)
		default:
			return fmt.Sprintf("Year is %d or earlier", value)
		}
	case SmartFieldRating:
		if rule.Op == "between" {
			return fmt.Sprintf("Rating is %d\u2013%d stars", rule.Min, rule.Max)
		}
		value, _ := smartIntValue(rule.Value)
		switch rule.Op {
		case "eq":
			if value == 0 {
				return "Rating is unrated"
			}
			return fmt.Sprintf("Rating is %d stars", value)
		case "gte":
			return fmt.Sprintf("Rating is at least %d", value)
		default:
			return fmt.Sprintf("Rating is at most %d", value)
		}
	case SmartFieldLastPlayed:
		switch rule.Op {
		case "within_days":
			return fmt.Sprintf("Played in the last %d days", rule.Days)
		case "older_than_days":
			return fmt.Sprintf("Not played in the last %d days", rule.Days)
		default:
			return "Never played"
		}
	case SmartFieldSource:
		verb := "is one of"
		if rule.Op == "not_in" {
			verb = "is none of"
		}
		return "Source " + verb + " " + strings.Join(rule.Values, ", ")
	case SmartFieldAvailability:
		value, _ := smartStringValue(rule.Value)
		if value == "offline" {
			return "Available offline"
		}
		return "Not available offline"
	default:
		return "Rule"
	}
}

func smartRuleFromJSON(raw string) (SmartRules, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return SmartRules{}, smartErrorf("smart_rules_invalid", "This smart playlist has no rules.")
	}
	var rules SmartRules
	if err := json.Unmarshal([]byte(trimmed), &rules); err != nil {
		return SmartRules{}, smartErrorf("smart_rules_invalid", "This smart playlist\u2019s rules can\u2019t be read. Edit it to fix them.")
	}
	return NormalizeSmartRules(rules)
}

// smartUniverseCTE is the shared read-only universe: every track the client
// knows about, deduplicated by track_key, with its rule attributes joined in.
const smartUniverseCTE = `
WITH u AS (
    SELECT track_key, title, artist_name, album_title, duration_ms, cover_path,
           recording_mbid, artist_mbid, album_mbid, availability_tier,
           liked_at_unix AS seen_unix
      FROM liked_songs
    UNION ALL
    SELECT track_key, title, artist_name, album_title, duration_ms, cover_path,
           recording_mbid, artist_mbid, album_mbid, availability_tier,
           added_at_unix
      FROM playlist_tracks
    UNION ALL
    SELECT track_key, title, artist_name, album_title, duration_ms, cover_path,
           recording_mbid, artist_mbid, album_mbid, availability_tier,
           played_at_unix
      FROM play_history
),
dedup AS (
    SELECT track_key,
           MAX(title) AS title, MAX(artist_name) AS artist_name,
           MAX(album_title) AS album_title, MAX(duration_ms) AS duration_ms,
           MAX(cover_path) AS cover_path, MAX(recording_mbid) AS recording_mbid,
           MAX(artist_mbid) AS artist_mbid, MAX(album_mbid) AS album_mbid,
           MIN(seen_unix) AS added_at_unix,
           MAX(CASE availability_tier
                 WHEN 'local' THEN 5 WHEN 'private_group' THEN 4
                 WHEN 'public_group' THEN 3 WHEN 'external' THEN 2
                 WHEN 'unknown' THEN 1 ELSE 0 END) AS tier_rank
      FROM u
     GROUP BY track_key
),
last_play AS (
    SELECT track_key, MAX(played_at_unix) AS last_played_unix
      FROM play_history GROUP BY track_key
),
offline AS (
    SELECT track_key FROM offline_pins WHERE status = 'pinned'
    UNION
    SELECT r.track_key FROM library_mirror_refs r
      JOIN library_mirror_items i ON i.content_id = r.content_id
     WHERE i.state = 'present'
),
attrs AS (
    SELECT d.track_key, d.title, d.artist_name, d.album_title, d.duration_ms,
           d.cover_path, d.recording_mbid, d.artist_mbid, d.album_mbid,
           d.added_at_unix,
           CASE d.tier_rank WHEN 5 THEN 'local' WHEN 4 THEN 'private_group'
                WHEN 3 THEN 'public_group' WHEN 2 THEN 'external'
                ELSE 'unknown' END AS source,
           COALESCE(f.year, 0) AS year,
           COALESCE(rt.rating, 0) AS rating,
           COALESCE(lp.last_played_unix, 0) AS last_played_unix,
           CASE WHEN off.track_key IS NOT NULL THEN 1 ELSE 0 END AS offline
      FROM dedup d
      LEFT JOIN track_facets f  ON f.track_key  = d.track_key
      LEFT JOIN track_ratings rt ON rt.track_key = d.track_key
      LEFT JOIN last_play lp    ON lp.track_key  = d.track_key
      LEFT JOIN offline off     ON off.track_key = d.track_key
)
`

// PreviewSmartRules evaluates an unsaved rule document and returns exact counts.
func (s *LibraryStore) PreviewSmartRules(ctx context.Context, rules SmartRules) (SmartPreview, error) {
	ctx, cancel := context.WithTimeout(defaultCtx(ctx), smartPreviewTimeout)
	defer cancel()
	preview, err := s.evaluateSmartRules(ctx, rules, false)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return SmartPreview{}, smartErrorf("preview_timeout", "The preview took too long. Narrow the rules and try again.")
		}
		return SmartPreview{}, err
	}
	return preview, nil
}

// EvaluateSmartPlaylist evaluates a stored smart playlist, including its rows.
func (s *LibraryStore) EvaluateSmartPlaylist(ctx context.Context, playlistID string, limitOverride int) (PlaylistSummary, SmartPreview, []PlaylistTrack, error) {
	ctx = defaultCtx(ctx)
	playlist, err := s.GetPlaylist(ctx, playlistID)
	if err != nil {
		return PlaylistSummary{}, SmartPreview{}, nil, err
	}
	if playlist.Kind != PlaylistKindSmart {
		return PlaylistSummary{}, SmartPreview{}, nil, smartErrorf("playlist_not_smart", "This is a standard playlist, not a smart playlist.")
	}
	rules, err := smartRuleFromJSON(playlist.RulesJSON)
	if err != nil {
		return PlaylistSummary{}, SmartPreview{}, nil, err
	}
	if limitOverride > 0 {
		rules.Limit = limitOverride
		if rules.Limit > SmartMaxLimit {
			rules.Limit = SmartMaxLimit
		}
	}
	queryCtx, cancel := context.WithTimeout(ctx, smartPreviewTimeout)
	defer cancel()
	preview, tracks, err := s.evaluateSmartRulesWithRows(queryCtx, rules)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return PlaylistSummary{}, SmartPreview{}, nil, smartErrorf("preview_timeout", "The playlist took too long to evaluate. Narrow its rules and try again.")
		}
		return PlaylistSummary{}, SmartPreview{}, nil, err
	}
	playlist.TrackCount = preview.Matched
	playlist.TotalDurationMS = preview.MatchedDurationMS
	return playlist, preview, tracks, nil
}

func (s *LibraryStore) evaluateSmartRules(ctx context.Context, rules SmartRules, _ bool) (SmartPreview, error) {
	normalized, err := NormalizeSmartRules(rules)
	if err != nil {
		return SmartPreview{}, err
	}
	preview, _, err := s.evaluateSmartRulesWithRows(ctx, normalized)
	return preview, err
}

func (s *LibraryStore) evaluateSmartRulesWithRows(ctx context.Context, rules SmartRules) (SmartPreview, []PlaylistTrack, error) {
	ctx = defaultCtx(ctx)
	started := time.Now()
	now := s.now().UTC()
	if err := s.refreshSmartFacets(ctx, now); err != nil {
		return SmartPreview{}, nil, err
	}

	compiled := make([]smartRuleSQL, 0, len(rules.Rules))
	for _, rule := range rules.Rules {
		one, err := compileSmartRule(rule, now.Unix())
		if err != nil {
			return SmartPreview{}, nil, err
		}
		compiled = append(compiled, one)
	}

	preview, err := s.querySmartPreview(ctx, compiled, rules)
	if err != nil {
		return SmartPreview{}, nil, err
	}
	preview.ElapsedMS = time.Since(started).Milliseconds()

	tracks, err := s.querySmartTracks(ctx, compiled, rules)
	if err != nil {
		return SmartPreview{}, nil, err
	}
	return preview, tracks, nil
}

func (s *LibraryStore) querySmartPreview(ctx context.Context, compiled []smartRuleSQL, rules SmartRules) (SmartPreview, error) {
	combined, combinedArgs := smartCombinedWhere(compiled)

	var b strings.Builder
	b.WriteString(smartUniverseCTE)
	b.WriteString("SELECT COUNT(*) AS total,\n")
	b.WriteString("COALESCE(SUM(CASE WHEN (")
	b.WriteString(combined)
	b.WriteString(") THEN 1 ELSE 0 END), 0) AS matched,\n")
	b.WriteString("COALESCE(SUM(CASE WHEN (")
	b.WriteString(combined)
	b.WriteString(") THEN a.duration_ms ELSE 0 END), 0) AS matched_duration_ms")
	args := make([]any, 0, len(combinedArgs)*2+len(compiled)*3)
	args = append(args, combinedArgs...)
	args = append(args, combinedArgs...)
	for i, one := range compiled {
		fmt.Fprintf(&b, ",\nCOALESCE(SUM(CASE WHEN (%s) THEN 1 ELSE 0 END), 0) AS r%d", one.cond, i)
		args = append(args, one.condArgs...)
		fmt.Fprintf(&b, ",\nCOALESCE(SUM(CASE WHEN (%s) THEN 1 ELSE 0 END), 0) AS r%du", one.unknown, i)
		args = append(args, one.unknownArgs...)
	}
	b.WriteString(",\nCOALESCE(SUM(CASE WHEN a.offline = 0 AND (")
	b.WriteString("EXISTS (SELECT 1 FROM library_mirror_refs mr JOIN library_mirror_items mi ON mi.content_id = mr.content_id WHERE mr.track_key = a.track_key AND mi.state IN ('missing','corrupt'))")
	b.WriteString(" OR EXISTS (SELECT 1 FROM offline_pins op WHERE op.track_key = a.track_key AND op.status = 'error'))")
	b.WriteString(" THEN 1 ELSE 0 END), 0) AS missing_offline")
	b.WriteString("\nFROM attrs a")

	var total, matched, missingOffline int
	var matchedDuration int64
	dest := make([]any, 0, 3+len(compiled)*2)
	dest = append(dest, &total, &matched, &matchedDuration)
	ruleMatched := make([]int, len(compiled))
	ruleUnknown := make([]int, len(compiled))
	for i := range compiled {
		dest = append(dest, &ruleMatched[i], &ruleUnknown[i])
	}
	dest = append(dest, &missingOffline)
	if err := s.db.SQL().QueryRowContext(ctx, b.String(), args...).Scan(dest...); err != nil {
		return SmartPreview{}, fmt.Errorf("preview smart playlist: %w", err)
	}

	explanations := make([]SmartRuleExplanation, 0, len(rules.Rules))
	for i, rule := range rules.Rules {
		explanations = append(explanations, SmartRuleExplanation{
			Index:        i,
			Field:        rule.Field,
			Op:           rule.Op,
			Label:        smartRuleLabel(rule),
			Matched:      ruleMatched[i],
			Unknown:      ruleUnknown[i],
			UnknownLabel: compiled[i].unknownLabel,
			Value:        smartExplanationValue(rule),
			Values:       rule.Values,
			Min:          rule.Min,
			Max:          rule.Max,
			Days:         rule.Days,
		})
	}
	return SmartPreview{
		Total:             total,
		Matched:           matched,
		MatchedDurationMS: matchedDuration,
		Limit:             rules.Limit,
		Truncated:         matched > rules.Limit,
		MissingOffline:    missingOffline,
		Rules:             explanations,
	}, nil
}

func (s *LibraryStore) querySmartTracks(ctx context.Context, compiled []smartRuleSQL, rules SmartRules) ([]PlaylistTrack, error) {
	combined, args := smartCombinedWhere(compiled)
	order := smartSortOrders[rules.Sort]
	if order == "" {
		order = smartSortOrders["added_desc"]
	}
	query := smartUniverseCTE + `
SELECT a.track_key, a.title, a.artist_name, a.album_title, a.duration_ms, a.cover_path,
       a.recording_mbid, a.artist_mbid, a.album_mbid, a.source, a.rating, a.added_at_unix
  FROM attrs a
 WHERE ` + combined + `
 ORDER BY ` + order + `
 LIMIT ?`
	args = append(args, rules.Limit)

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("evaluate smart playlist: %w", err)
	}
	defer rows.Close()

	out := make([]PlaylistTrack, 0)
	for rows.Next() {
		var (
			pt          PlaylistTrack
			source      string
			rating      int
			addedAtUnix int64
		)
		if err := rows.Scan(
			&pt.TrackKey, &pt.Title, &pt.ArtistName, &pt.AlbumTitle, &pt.DurationMS, &pt.CoverPath,
			&pt.RecordingMBID, &pt.ArtistMBID, &pt.AlbumMBID, &source, &rating, &addedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan smart playlist track: %w", err)
		}
		pt.EntryID = 0
		pt.PlaylistID = ""
		pt.Position = len(out)
		pt.AddedAtUnix = addedAtUnix
		pt.AvailabilityTier = source
		pt.Rating = rating
		out = append(out, pt)
	}
	return out, rows.Err()
}

func smartCombinedWhere(compiled []smartRuleSQL) (string, []any) {
	parts := make([]string, 0, len(compiled))
	args := make([]any, 0)
	for _, one := range compiled {
		parts = append(parts, "("+one.cond+")")
		args = append(args, one.condArgs...)
	}
	return strings.Join(parts, " AND "), args
}

func smartExplanationValue(rule SmartRule) string {
	value, _ := smartStringValue(rule.Value)
	return value
}

// CreateSmartPlaylist stores a new rule-based playlist.
func (s *LibraryStore) CreateSmartPlaylist(ctx context.Context, name, description, folderID string, rules SmartRules) (PlaylistSummary, error) {
	ctx = defaultCtx(ctx)
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return PlaylistSummary{}, errors.New("playlist name must not be empty")
	}
	normalized, err := NormalizeSmartRules(rules)
	if err != nil {
		return PlaylistSummary{}, err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return PlaylistSummary{}, fmt.Errorf("marshal smart rules: %w", err)
	}
	folder, err := s.normalizeFolderID(ctx, folderID)
	if err != nil {
		return PlaylistSummary{}, err
	}

	nowUnix := s.now().UTC().Unix()
	id := newUUID()
	var folderArg any
	if folder != "" {
		folderArg = folder
	}
	if _, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO playlists (id, name, description, cover_path, created_at_unix, updated_at_unix, kind, rules_json, folder_id)
		 VALUES (?, ?, ?, '', ?, ?, 'smart', ?, ?)`,
		id, trimmedName, strings.TrimSpace(description), nowUnix, nowUnix, string(encoded), folderArg,
	); err != nil {
		return PlaylistSummary{}, fmt.Errorf("create smart playlist: %w", err)
	}
	return s.GetPlaylist(ctx, id)
}

// UpdateSmartPlaylist replaces a smart playlist's name/description/folder/rules.
func (s *LibraryStore) UpdateSmartPlaylist(ctx context.Context, playlistID, name, description string, folderID *string, rules SmartRules) (PlaylistSummary, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return PlaylistSummary{}, errors.New("playlist_id must not be empty")
	}
	current, err := s.GetPlaylist(ctx, id)
	if err != nil {
		return PlaylistSummary{}, err
	}
	if current.Kind != PlaylistKindSmart {
		return PlaylistSummary{}, smartErrorf("playlist_not_smart", "This is a standard playlist, not a smart playlist.")
	}
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return PlaylistSummary{}, errors.New("playlist name must not be empty")
	}
	normalized, err := NormalizeSmartRules(rules)
	if err != nil {
		return PlaylistSummary{}, err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return PlaylistSummary{}, fmt.Errorf("marshal smart rules: %w", err)
	}

	var folderArg any = current.FolderID
	if folderID != nil {
		folder, err := s.normalizeFolderID(ctx, *folderID)
		if err != nil {
			return PlaylistSummary{}, err
		}
		folderArg = nil
		if folder != "" {
			folderArg = folder
		}
	}

	res, err := s.db.SQL().ExecContext(ctx,
		`UPDATE playlists
		    SET name = ?, description = ?, rules_json = ?, folder_id = ?, updated_at_unix = ?
		  WHERE id = ?`,
		trimmedName, strings.TrimSpace(description), string(encoded), folderArg, s.now().UTC().Unix(), id,
	)
	if err != nil {
		return PlaylistSummary{}, fmt.Errorf("update smart playlist: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return PlaylistSummary{}, fmt.Errorf("playlist %q not found", id)
	}
	return s.GetPlaylist(ctx, id)
}

// GetSmartPlaylistRules returns the normalized rule document of a smart playlist.
func (s *LibraryStore) GetSmartPlaylistRules(ctx context.Context, playlistID string) (SmartRules, PlaylistSummary, error) {
	ctx = defaultCtx(ctx)
	playlist, err := s.GetPlaylist(ctx, playlistID)
	if err != nil {
		return SmartRules{}, PlaylistSummary{}, err
	}
	if playlist.Kind != PlaylistKindSmart {
		return SmartRules{}, PlaylistSummary{}, smartErrorf("playlist_not_smart", "This is a standard playlist, not a smart playlist.")
	}
	rules, err := smartRuleFromJSON(playlist.RulesJSON)
	if err != nil {
		return SmartRules{}, PlaylistSummary{}, err
	}
	return rules, playlist, nil
}

// MaterializeSmartPlaylist copies the current evaluation into a static playlist.
func (s *LibraryStore) MaterializeSmartPlaylist(ctx context.Context, playlistID, name string) (PlaylistImportWriteResult, error) {
	ctx = defaultCtx(ctx)
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return PlaylistImportWriteResult{}, errors.New("playlist name must not be empty")
	}
	_, preview, tracks, err := s.EvaluateSmartPlaylist(ctx, playlistID, 0)
	if err != nil {
		return PlaylistImportWriteResult{}, err
	}
	if len(tracks) == 0 || preview.Matched == 0 {
		return PlaylistImportWriteResult{}, smartErrorf("smart_empty", "This smart playlist has no matching tracks yet.")
	}
	plain := make([]LibraryTrack, 0, len(tracks))
	for _, track := range tracks {
		plain = append(plain, track.LibraryTrack)
	}
	return s.ImportPlaylistTracks(ctx, PlaylistImportTarget{NewName: trimmedName}, plain)
}

// playlistIsSmart reports whether a playlist is rule-based. Missing playlists
// return an error, matching GetPlaylist.
func (s *LibraryStore) playlistIsSmart(ctx context.Context, playlistID string) (bool, error) {
	ctx = defaultCtx(ctx)
	var kind string
	err := s.db.SQL().QueryRowContext(ctx, `SELECT kind FROM playlists WHERE id = ? LIMIT 1`, strings.TrimSpace(playlistID)).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("playlist %q not found", playlistID)
	}
	if err != nil {
		return false, fmt.Errorf("get playlist kind: %w", err)
	}
	return kind == PlaylistKindSmart, nil
}
