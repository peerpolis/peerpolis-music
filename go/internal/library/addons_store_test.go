package library

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAddonsStoreMigrationEmptyDefaultsAndCRUD(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	store := NewAddonsStore(db).WithClock(func() time.Time {
		return time.Unix(1700000000, 0).UTC()
	})

	// Confirm zero preinstalled trackers or default external providers.
	emptySnap, err := store.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll empty: %v", err)
	}
	if len(emptySnap.HTTPAddons) != 0 || len(emptySnap.TorznabIndexers) != 0 || len(emptySnap.SubprocessPlugins) != 0 || len(emptySnap.Providers) != 0 {
		t.Fatalf("expected zero preinstalled providers, got %+v", emptySnap)
	}

	// 1. HTTP Addon CRUD
	addon, err := store.UpsertHTTPAddon(ctx, HTTPAddonRecord{
		ID:           "org.example.music",
		Name:         "Example Stream Addon",
		ManifestURL:  "http://127.0.0.1:9999/manifest.json",
		BaseURL:      "http://127.0.0.1:9999",
		Version:      "1.0.0",
		Description:  "Local test addon",
		IDPrefixes:   []string{"mbid:", "query:"},
		ManifestJSON: `{"id":"org.example.music"}`,
	})
	if err != nil || !addon.Enabled || addon.PriorityOrder != 1 {
		t.Fatalf("UpsertHTTPAddon unexpected: addon=%+v err=%v", addon, err)
	}

	// 2. Torznab Indexer CRUD
	tz, err := store.UpsertTorznabIndexer(ctx, TorznabIndexerRecord{
		Name:    "Local Jackett",
		BaseURL: "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab",
		APIKey:  "secret-key",
	})
	if err != nil || tz.ID == "" || tz.Categories != "3000,3040" || tz.PriorityOrder != 2 {
		t.Fatalf("UpsertTorznabIndexer unexpected: tz=%+v err=%v", tz, err)
	}

	// 3. Subprocess Plugin Sync & preservation of enabled state
	plugins, err := store.SyncSubprocessPlugins(ctx, []SubprocessPluginRecord{
		{
			ID:         "local-helper",
			Name:       "Local Helper Plugin",
			Version:    "0.1.0",
			PluginDir:  "/tmp/plugins/local-helper",
			Executable: "run.sh",
			Args:       []string{"--json"},
			TimeoutMS:  8000,
		},
	})
	if err != nil || len(plugins) != 1 || !plugins[0].Enabled || !plugins[0].Available || plugins[0].PriorityOrder != 3 {
		t.Fatalf("SyncSubprocessPlugins unexpected: plugins=%+v err=%v", plugins, err)
	}

	if err := store.SetSubprocessPluginEnabled(ctx, "local-helper", false); err != nil {
		t.Fatalf("SetSubprocessPluginEnabled: %v", err)
	}

	// Re-scanning preserves enabled=false and priority=3 while updating version.
	plugins, err = store.SyncSubprocessPlugins(ctx, []SubprocessPluginRecord{
		{
			ID:         "local-helper",
			Name:       "Local Helper Plugin",
			Version:    "0.2.0",
			PluginDir:  "/tmp/plugins/local-helper",
			Executable: "run.sh",
			TimeoutMS:  8000,
		},
	})
	if err != nil || len(plugins) != 1 || plugins[0].Enabled || plugins[0].Version != "0.2.0" || plugins[0].PriorityOrder != 3 {
		t.Fatalf("rescan did not preserve enabled/priority: %+v err=%v", plugins, err)
	}

	// 4. Atomic ReorderProviders & MoveProvider
	reordered, err := store.ReorderProviders(ctx, []ExternalProviderRef{
		{Kind: ProviderKindTorznab, ID: tz.ID},
		{Kind: ProviderKindSubprocessPlugin, ID: "local-helper"},
		{Kind: ProviderKindHTTPAddon, ID: addon.ID},
	})
	if err != nil || len(reordered.Providers) != 3 {
		t.Fatalf("ReorderProviders failed: snap=%+v err=%v", reordered, err)
	}
	if reordered.Providers[0].Kind != ProviderKindTorznab || reordered.Providers[1].Kind != ProviderKindSubprocessPlugin || reordered.Providers[2].Kind != ProviderKindHTTPAddon {
		t.Fatalf("unexpected priority order after ReorderProviders: %+v", reordered.Providers)
	}

	moved, err := store.MoveProvider(ctx, ProviderKindHTTPAddon, addon.ID, "up")
	if err != nil || moved.Providers[1].ID != addon.ID {
		t.Fatalf("MoveProvider up failed: %+v err=%v", moved.Providers, err)
	}

	// 5. Toggle & Remove
	if err := store.SetHTTPAddonEnabled(ctx, addon.ID, false); err != nil {
		t.Fatalf("SetHTTPAddonEnabled: %v", err)
	}
	if err := store.SetTorznabIndexerEnabled(ctx, tz.ID, false); err != nil {
		t.Fatalf("SetTorznabIndexerEnabled: %v", err)
	}
	if err := store.RemoveHTTPAddon(ctx, addon.ID); err != nil {
		t.Fatalf("RemoveHTTPAddon: %v", err)
	}
	if err := store.RemoveTorznabIndexer(ctx, tz.ID); err != nil {
		t.Fatalf("RemoveTorznabIndexer: %v", err)
	}
	afterDel, err := store.ListAll(ctx)
	if err != nil || len(afterDel.HTTPAddons) != 0 || len(afterDel.TorznabIndexers) != 0 || len(afterDel.SubprocessPlugins) != 1 {
		t.Fatalf("unexpected state after removals: %+v err=%v", afterDel, err)
	}
}
