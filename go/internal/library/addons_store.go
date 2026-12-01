package library

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	ProviderKindHTTPAddon        = "http_addon"
	ProviderKindTorznab          = "torznab"
	ProviderKindSubprocessPlugin = "subprocess_plugin"
)

// HTTPAddonRecord stores a user-installed Stremio-style HTTP JSON addon.
type HTTPAddonRecord struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	ManifestURL   string   `json:"manifest_url"`
	BaseURL       string   `json:"base_url"`
	Version       string   `json:"version,omitempty"`
	Description   string   `json:"description,omitempty"`
	IDPrefixes    []string `json:"id_prefixes,omitempty"`
	ManifestJSON  string   `json:"manifest_json,omitempty"`
	Enabled       bool     `json:"enabled"`
	PriorityOrder int      `json:"priority_order"`
	CreatedAtUnix int64    `json:"created_at_unix"`
	UpdatedAtUnix int64    `json:"updated_at_unix"`
}

// TorznabIndexerRecord stores a user-configured Torznab indexer (Jackett / Prowlarr).
type TorznabIndexerRecord struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key,omitempty"`
	Categories    string `json:"categories"`
	Enabled       bool   `json:"enabled"`
	PriorityOrder int    `json:"priority_order"`
	CreatedAtUnix int64  `json:"created_at_unix"`
	UpdatedAtUnix int64  `json:"updated_at_unix"`
}

// SubprocessPluginRecord stores a discovered local subprocess search plugin.
type SubprocessPluginRecord struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Version         string   `json:"version,omitempty"`
	Description     string   `json:"description,omitempty"`
	PluginDir       string   `json:"plugin_dir"`
	Executable      string   `json:"executable"`
	Args            []string `json:"args,omitempty"`
	TimeoutMS       int      `json:"timeout_ms"`
	ManifestJSON    string   `json:"manifest_json,omitempty"`
	Enabled         bool     `json:"enabled"`
	PriorityOrder   int      `json:"priority_order"`
	Available       bool     `json:"available"`
	LastScannedUnix int64    `json:"last_scanned_unix"`
}

// ExternalProviderRef uniquely identifies a configured external provider across tables.
type ExternalProviderRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// ExternalProviderSummary is a unified priority-sorted view of all Tier 4 providers.
type ExternalProviderSummary struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Detail        string `json:"detail,omitempty"`
	Version       string `json:"version,omitempty"`
	Enabled       bool   `json:"enabled"`
	Available     bool   `json:"available"`
	PriorityOrder int    `json:"priority_order"`
}

// AddonsSnapshot aggregates all configured external addons, indexers, and local plugins.
type AddonsSnapshot struct {
	HTTPAddons        []HTTPAddonRecord         `json:"http_addons"`
	TorznabIndexers   []TorznabIndexerRecord    `json:"torznab_indexers"`
	SubprocessPlugins []SubprocessPluginRecord  `json:"subprocess_plugins"`
	Providers         []ExternalProviderSummary `json:"providers"`
}

// AddonsStore persists user-configured Tier 4 addons, Torznab indexers, and local plugin states.
type AddonsStore struct {
	db  *DB
	now func() time.Time
}

// NewAddonsStore constructs an AddonsStore backed by db.
func NewAddonsStore(db *DB) *AddonsStore {
	return &AddonsStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic tests.
func (s *AddonsStore) WithClock(fn func() time.Time) *AddonsStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// ListAll returns all configured HTTP addons, Torznab indexers, subprocess plugins,
// and a unified priority-ordered provider list.
func (s *AddonsStore) ListAll(ctx context.Context) (AddonsSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	snap := AddonsSnapshot{
		HTTPAddons:        make([]HTTPAddonRecord, 0),
		TorznabIndexers:   make([]TorznabIndexerRecord, 0),
		SubprocessPlugins: make([]SubprocessPluginRecord, 0),
		Providers:         make([]ExternalProviderSummary, 0),
	}

	httpAddons, err := s.ListHTTPAddons(ctx)
	if err != nil {
		return snap, err
	}
	torznabIndexers, err := s.ListTorznabIndexers(ctx)
	if err != nil {
		return snap, err
	}
	plugins, err := s.ListSubprocessPlugins(ctx)
	if err != nil {
		return snap, err
	}

	snap.HTTPAddons = httpAddons
	snap.TorznabIndexers = torznabIndexers
	snap.SubprocessPlugins = plugins

	for _, a := range httpAddons {
		snap.Providers = append(snap.Providers, ExternalProviderSummary{
			Kind:          ProviderKindHTTPAddon,
			ID:            a.ID,
			Name:          a.Name,
			Detail:        a.ManifestURL,
			Version:       a.Version,
			Enabled:       a.Enabled,
			Available:     true,
			PriorityOrder: a.PriorityOrder,
		})
	}
	for _, t := range torznabIndexers {
		snap.Providers = append(snap.Providers, ExternalProviderSummary{
			Kind:          ProviderKindTorznab,
			ID:            t.ID,
			Name:          t.Name,
			Detail:        t.BaseURL,
			Enabled:       t.Enabled,
			Available:     true,
			PriorityOrder: t.PriorityOrder,
		})
	}
	for _, p := range plugins {
		snap.Providers = append(snap.Providers, ExternalProviderSummary{
			Kind:          ProviderKindSubprocessPlugin,
			ID:            p.ID,
			Name:          p.Name,
			Detail:        p.Executable,
			Version:       p.Version,
			Enabled:       p.Enabled,
			Available:     p.Available,
			PriorityOrder: p.PriorityOrder,
		})
	}

	sort.SliceStable(snap.Providers, func(i, j int) bool {
		if snap.Providers[i].PriorityOrder != snap.Providers[j].PriorityOrder {
			return snap.Providers[i].PriorityOrder < snap.Providers[j].PriorityOrder
		}
		if snap.Providers[i].Kind != snap.Providers[j].Kind {
			return snap.Providers[i].Kind < snap.Providers[j].Kind
		}
		return snap.Providers[i].ID < snap.Providers[j].ID
	})

	return snap, nil
}

// ListHTTPAddons returns installed Stremio HTTP addons ordered by priority.
func (s *AddonsStore) ListHTTPAddons(ctx context.Context) ([]HTTPAddonRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id, name, manifest_url, base_url, version, description,
		       id_prefixes_json, manifest_json, enabled, priority_order,
		       created_at_unix, updated_at_unix
		FROM http_addons
		ORDER BY priority_order ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list http_addons: %w", err)
	}
	defer rows.Close()

	out := make([]HTTPAddonRecord, 0)
	for rows.Next() {
		var (
			rec          HTTPAddonRecord
			prefixesJSON string
			enabledInt   int
		)
		if err := rows.Scan(
			&rec.ID, &rec.Name, &rec.ManifestURL, &rec.BaseURL, &rec.Version, &rec.Description,
			&prefixesJSON, &rec.ManifestJSON, &enabledInt, &rec.PriorityOrder,
			&rec.CreatedAtUnix, &rec.UpdatedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan http_addon: %w", err)
		}
		rec.Enabled = enabledInt != 0
		_ = json.Unmarshal([]byte(prefixesJSON), &rec.IDPrefixes)
		out = append(out, rec)
	}
	return out, rows.Err()
}

// UpsertHTTPAddon installs or updates an HTTP addon record, preserving existing priority/enabled if updating.
func (s *AddonsStore) UpsertHTTPAddon(ctx context.Context, rec HTTPAddonRecord) (HTTPAddonRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rec.ID = strings.TrimSpace(rec.ID)
	rec.Name = strings.TrimSpace(rec.Name)
	rec.ManifestURL = strings.TrimSpace(rec.ManifestURL)
	rec.BaseURL = strings.TrimRight(strings.TrimSpace(rec.BaseURL), "/")
	if rec.ID == "" || rec.Name == "" || rec.ManifestURL == "" || rec.BaseURL == "" {
		return HTTPAddonRecord{}, errors.New("http addon requires id, name, manifest_url, and base_url")
	}

	now := s.now().Unix()
	var existingPriority, existingEnabled int
	var existingCreated int64
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT priority_order, enabled, created_at_unix
		FROM http_addons WHERE id = ? OR manifest_url = ?
		LIMIT 1
	`, rec.ID, rec.ManifestURL).Scan(&existingPriority, &existingEnabled, &existingCreated)

	if err == nil {
		rec.PriorityOrder = existingPriority
		rec.Enabled = existingEnabled != 0
		rec.CreatedAtUnix = existingCreated
	} else if errors.Is(err, sql.ErrNoRows) {
		nextPrio, pErr := s.nextPriorityOrder(ctx)
		if pErr != nil {
			return HTTPAddonRecord{}, pErr
		}
		if rec.PriorityOrder <= 0 {
			rec.PriorityOrder = nextPrio
		}
		rec.Enabled = true
		rec.CreatedAtUnix = now
	} else {
		return HTTPAddonRecord{}, fmt.Errorf("check existing http_addon: %w", err)
	}
	rec.UpdatedAtUnix = now

	prefixesBytes, _ := json.Marshal(rec.IDPrefixes)
	if len(prefixesBytes) == 0 || string(prefixesBytes) == "null" {
		prefixesBytes = []byte("[]")
	}
	if strings.TrimSpace(rec.ManifestJSON) == "" {
		rec.ManifestJSON = "{}"
	}

	_, err = s.db.SQL().ExecContext(ctx, `
		INSERT INTO http_addons (
			id, name, manifest_url, base_url, version, description,
			id_prefixes_json, manifest_json, enabled, priority_order,
			created_at_unix, updated_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			manifest_url = excluded.manifest_url,
			base_url = excluded.base_url,
			version = excluded.version,
			description = excluded.description,
			id_prefixes_json = excluded.id_prefixes_json,
			manifest_json = excluded.manifest_json,
			updated_at_unix = excluded.updated_at_unix
	`,
		rec.ID, rec.Name, rec.ManifestURL, rec.BaseURL, rec.Version, rec.Description,
		string(prefixesBytes), rec.ManifestJSON, boolToInt(rec.Enabled), rec.PriorityOrder,
		rec.CreatedAtUnix, rec.UpdatedAtUnix,
	)
	if err != nil {
		return HTTPAddonRecord{}, fmt.Errorf("upsert http_addon %q: %w", rec.ID, err)
	}
	return rec, nil
}

// RemoveHTTPAddon deletes an installed HTTP addon by ID.
func (s *AddonsStore) RemoveHTTPAddon(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("http addon id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM http_addons WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete http_addon %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("http addon %q not found", id)
	}
	return nil
}

// SetHTTPAddonEnabled toggles an installed HTTP addon's enabled state.
func (s *AddonsStore) SetHTTPAddonEnabled(ctx context.Context, id string, enabled bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("http addon id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(
		ctx,
		`UPDATE http_addons SET enabled = ?, updated_at_unix = ? WHERE id = ?`,
		boolToInt(enabled), s.now().Unix(), id,
	)
	if err != nil {
		return fmt.Errorf("toggle http_addon %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("http addon %q not found", id)
	}
	return nil
}

// ListTorznabIndexers returns configured Torznab indexers ordered by priority.
func (s *AddonsStore) ListTorznabIndexers(ctx context.Context) ([]TorznabIndexerRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id, name, base_url, api_key, categories, enabled, priority_order,
		       created_at_unix, updated_at_unix
		FROM torznab_indexers
		ORDER BY priority_order ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list torznab_indexers: %w", err)
	}
	defer rows.Close()

	out := make([]TorznabIndexerRecord, 0)
	for rows.Next() {
		var (
			rec        TorznabIndexerRecord
			enabledInt int
		)
		if err := rows.Scan(
			&rec.ID, &rec.Name, &rec.BaseURL, &rec.APIKey, &rec.Categories,
			&enabledInt, &rec.PriorityOrder, &rec.CreatedAtUnix, &rec.UpdatedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan torznab_indexer: %w", err)
		}
		rec.Enabled = enabledInt != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// UpsertTorznabIndexer adds or updates a Torznab indexer configuration.
func (s *AddonsStore) UpsertTorznabIndexer(ctx context.Context, rec TorznabIndexerRecord) (TorznabIndexerRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rec.ID = strings.TrimSpace(rec.ID)
	rec.Name = strings.TrimSpace(rec.Name)
	rec.BaseURL = strings.TrimSpace(rec.BaseURL)
	rec.APIKey = strings.TrimSpace(rec.APIKey)
	rec.Categories = strings.TrimSpace(rec.Categories)
	if rec.Categories == "" {
		rec.Categories = "3000,3040"
	}
	if rec.Name == "" || rec.BaseURL == "" {
		return TorznabIndexerRecord{}, errors.New("torznab indexer requires name and base_url")
	}
	if rec.ID == "" {
		rec.ID = newShortID("tz")
	}

	now := s.now().Unix()
	var existingPriority, existingEnabled int
	var existingCreated int64
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT priority_order, enabled, created_at_unix
		FROM torznab_indexers WHERE id = ?
	`, rec.ID).Scan(&existingPriority, &existingEnabled, &existingCreated)

	if err == nil {
		if rec.PriorityOrder <= 0 {
			rec.PriorityOrder = existingPriority
		}
		rec.CreatedAtUnix = existingCreated
		// Preserve existing enabled flag unless caller is creating new.
		rec.Enabled = existingEnabled != 0
	} else if errors.Is(err, sql.ErrNoRows) {
		nextPrio, pErr := s.nextPriorityOrder(ctx)
		if pErr != nil {
			return TorznabIndexerRecord{}, pErr
		}
		if rec.PriorityOrder <= 0 {
			rec.PriorityOrder = nextPrio
		}
		rec.Enabled = true
		rec.CreatedAtUnix = now
	} else {
		return TorznabIndexerRecord{}, fmt.Errorf("check existing torznab_indexer: %w", err)
	}
	rec.UpdatedAtUnix = now

	_, err = s.db.SQL().ExecContext(ctx, `
		INSERT INTO torznab_indexers (
			id, name, base_url, api_key, categories, enabled, priority_order,
			created_at_unix, updated_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			base_url = excluded.base_url,
			api_key = excluded.api_key,
			categories = excluded.categories,
			updated_at_unix = excluded.updated_at_unix
	`,
		rec.ID, rec.Name, rec.BaseURL, rec.APIKey, rec.Categories,
		boolToInt(rec.Enabled), rec.PriorityOrder, rec.CreatedAtUnix, rec.UpdatedAtUnix,
	)
	if err != nil {
		return TorznabIndexerRecord{}, fmt.Errorf("upsert torznab_indexer %q: %w", rec.ID, err)
	}
	return rec, nil
}

// RemoveTorznabIndexer deletes a Torznab indexer by ID.
func (s *AddonsStore) RemoveTorznabIndexer(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("torznab indexer id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM torznab_indexers WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete torznab_indexer %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("torznab indexer %q not found", id)
	}
	return nil
}

// SetTorznabIndexerEnabled toggles a Torznab indexer's enabled state.
func (s *AddonsStore) SetTorznabIndexerEnabled(ctx context.Context, id string, enabled bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("torznab indexer id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(
		ctx,
		`UPDATE torznab_indexers SET enabled = ?, updated_at_unix = ? WHERE id = ?`,
		boolToInt(enabled), s.now().Unix(), id,
	)
	if err != nil {
		return fmt.Errorf("toggle torznab_indexer %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("torznab indexer %q not found", id)
	}
	return nil
}

// ListSubprocessPlugins returns discovered local search plugins ordered by priority.
func (s *AddonsStore) ListSubprocessPlugins(ctx context.Context) ([]SubprocessPluginRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id, name, version, description, plugin_dir, executable,
		       args_json, timeout_ms, manifest_json, enabled, priority_order,
		       available, last_scanned_unix
		FROM subprocess_plugins
		ORDER BY priority_order ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list subprocess_plugins: %w", err)
	}
	defer rows.Close()

	out := make([]SubprocessPluginRecord, 0)
	for rows.Next() {
		var (
			rec          SubprocessPluginRecord
			argsJSON     string
			enabledInt   int
			availableInt int
		)
		if err := rows.Scan(
			&rec.ID, &rec.Name, &rec.Version, &rec.Description, &rec.PluginDir, &rec.Executable,
			&argsJSON, &rec.TimeoutMS, &rec.ManifestJSON, &enabledInt, &rec.PriorityOrder,
			&availableInt, &rec.LastScannedUnix,
		); err != nil {
			return nil, fmt.Errorf("scan subprocess_plugin: %w", err)
		}
		rec.Enabled = enabledInt != 0
		rec.Available = availableInt != 0
		_ = json.Unmarshal([]byte(argsJSON), &rec.Args)
		out = append(out, rec)
	}
	return out, rows.Err()
}

// SyncSubprocessPlugins reconciles the database registry with plugins discovered on disk,
// preserving existing enabled/priority settings and marking missing plugins unavailable.
func (s *AddonsStore) SyncSubprocessPlugins(ctx context.Context, discovered []SubprocessPluginRecord) ([]SubprocessPluginRecord, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	now := s.now().Unix()
	nextPrio, err := s.nextPriorityOrder(ctx)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin sync subprocess_plugins tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE subprocess_plugins SET available = 0, last_scanned_unix = ?`, now); err != nil {
		return nil, fmt.Errorf("mark subprocess_plugins unavailable: %w", err)
	}

	for _, p := range discovered {
		p.ID = strings.TrimSpace(p.ID)
		p.Name = strings.TrimSpace(p.Name)
		if p.ID == "" || p.Name == "" || strings.TrimSpace(p.PluginDir) == "" || strings.TrimSpace(p.Executable) == "" {
			continue
		}
		if p.TimeoutMS <= 0 {
			p.TimeoutMS = 10000
		}
		argsBytes, _ := json.Marshal(p.Args)
		if len(argsBytes) == 0 || string(argsBytes) == "null" {
			argsBytes = []byte("[]")
		}
		manifestJSON := strings.TrimSpace(p.ManifestJSON)
		if manifestJSON == "" {
			manifestJSON = "{}"
		}

		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM subprocess_plugins WHERE id = ?`, p.ID).Scan(&exists); err != nil {
			return nil, fmt.Errorf("check subprocess_plugin %q: %w", p.ID, err)
		}

		if exists > 0 {
			_, err = tx.ExecContext(ctx, `
				UPDATE subprocess_plugins
				SET name = ?, version = ?, description = ?, plugin_dir = ?, executable = ?,
				    args_json = ?, timeout_ms = ?, manifest_json = ?, available = 1, last_scanned_unix = ?
				WHERE id = ?
			`, p.Name, p.Version, p.Description, p.PluginDir, p.Executable,
				string(argsBytes), p.TimeoutMS, manifestJSON, now, p.ID)
		} else {
			prio := nextPrio
			nextPrio++
			_, err = tx.ExecContext(ctx, `
				INSERT INTO subprocess_plugins (
					id, name, version, description, plugin_dir, executable,
					args_json, timeout_ms, manifest_json, enabled, priority_order,
					available, last_scanned_unix
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, 1, ?)
			`, p.ID, p.Name, p.Version, p.Description, p.PluginDir, p.Executable,
				string(argsBytes), p.TimeoutMS, manifestJSON, prio, now)
		}
		if err != nil {
			return nil, fmt.Errorf("sync subprocess_plugin %q: %w", p.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit sync subprocess_plugins: %w", err)
	}
	return s.ListSubprocessPlugins(ctx)
}

// SetSubprocessPluginEnabled toggles a local subprocess plugin's enabled state.
func (s *AddonsStore) SetSubprocessPluginEnabled(ctx context.Context, id string, enabled bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("subprocess plugin id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(
		ctx,
		`UPDATE subprocess_plugins SET enabled = ? WHERE id = ?`,
		boolToInt(enabled), id,
	)
	if err != nil {
		return fmt.Errorf("toggle subprocess_plugin %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("subprocess plugin %q not found", id)
	}
	return nil
}

// ReorderProviders atomically assigns sequential priority_order values (1..N) across
// all external provider tables according to ordered. Any providers omitted from ordered
// retain their relative order after the explicitly ordered ones.
func (s *AddonsStore) ReorderProviders(ctx context.Context, ordered []ExternalProviderRef) (AddonsSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	current, err := s.ListAll(ctx)
	if err != nil {
		return AddonsSnapshot{}, err
	}

	seen := make(map[string]bool, len(ordered))
	finalOrder := make([]ExternalProviderRef, 0, len(current.Providers))
	existingSet := make(map[string]bool, len(current.Providers))
	for _, p := range current.Providers {
		existingSet[p.Kind+":"+p.ID] = true
	}

	for _, ref := range ordered {
		ref.Kind = strings.TrimSpace(ref.Kind)
		ref.ID = strings.TrimSpace(ref.ID)
		key := ref.Kind + ":" + ref.ID
		if !existingSet[key] || seen[key] {
			continue
		}
		seen[key] = true
		finalOrder = append(finalOrder, ref)
	}
	for _, p := range current.Providers {
		key := p.Kind + ":" + p.ID
		if !seen[key] {
			finalOrder = append(finalOrder, ExternalProviderRef{Kind: p.Kind, ID: p.ID})
		}
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return AddonsSnapshot{}, fmt.Errorf("begin reorder tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := s.now().Unix()
	for idx, ref := range finalOrder {
		prio := idx + 1
		switch ref.Kind {
		case ProviderKindHTTPAddon:
			_, err = tx.ExecContext(ctx, `UPDATE http_addons SET priority_order = ?, updated_at_unix = ? WHERE id = ?`, prio, now, ref.ID)
		case ProviderKindTorznab:
			_, err = tx.ExecContext(ctx, `UPDATE torznab_indexers SET priority_order = ?, updated_at_unix = ? WHERE id = ?`, prio, now, ref.ID)
		case ProviderKindSubprocessPlugin:
			_, err = tx.ExecContext(ctx, `UPDATE subprocess_plugins SET priority_order = ? WHERE id = ?`, prio, ref.ID)
		default:
			continue
		}
		if err != nil {
			return AddonsSnapshot{}, fmt.Errorf("update priority for %s:%s: %w", ref.Kind, ref.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return AddonsSnapshot{}, fmt.Errorf("commit reorder tx: %w", err)
	}
	return s.ListAll(ctx)
}

// MoveProvider moves a single provider one position "up" or "down" in global priority order.
func (s *AddonsStore) MoveProvider(ctx context.Context, kind, id, direction string) (AddonsSnapshot, error) {
	snap, err := s.ListAll(ctx)
	if err != nil {
		return AddonsSnapshot{}, err
	}
	refs := make([]ExternalProviderRef, len(snap.Providers))
	idx := -1
	for i, p := range snap.Providers {
		refs[i] = ExternalProviderRef{Kind: p.Kind, ID: p.ID}
		if p.Kind == kind && p.ID == id {
			idx = i
		}
	}
	if idx < 0 {
		return AddonsSnapshot{}, fmt.Errorf("provider %s:%s not found", kind, id)
	}

	dir := strings.ToLower(strings.TrimSpace(direction))
	target := idx
	switch dir {
	case "up":
		if idx > 0 {
			target = idx - 1
		}
	case "down":
		if idx+1 < len(refs) {
			target = idx + 1
		}
	default:
		return AddonsSnapshot{}, fmt.Errorf("invalid reorder direction %q (expected up or down)", direction)
	}

	if target != idx {
		refs[idx], refs[target] = refs[target], refs[idx]
	}
	return s.ReorderProviders(ctx, refs)
}

func (s *AddonsStore) nextPriorityOrder(ctx context.Context) (int, error) {
	var maxPrio sql.NullInt64
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT MAX(p) FROM (
			SELECT COALESCE(MAX(priority_order), 0) AS p FROM http_addons
			UNION ALL
			SELECT COALESCE(MAX(priority_order), 0) AS p FROM torznab_indexers
			UNION ALL
			SELECT COALESCE(MAX(priority_order), 0) AS p FROM subprocess_plugins
		)
	`).Scan(&maxPrio)
	if err != nil {
		return 0, fmt.Errorf("compute next priority_order: %w", err)
	}
	if !maxPrio.Valid {
		return 1, nil
	}
	return int(maxPrio.Int64) + 1, nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func newShortID(prefix string) string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return prefix + "-" + hex.EncodeToString(buf[:])
}
