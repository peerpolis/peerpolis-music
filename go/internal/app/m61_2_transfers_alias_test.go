package app

import (
	"strings"
	"testing"
)

// UI M61.2: the one-release compatibility window opened by UI M61 is closed.
// The whole `downloads.*` command namespace is retired from the client command
// surface; the Transfers view uses `transfers.*` for lists, items, stats and the
// explicit row actions.
func TestM61_2DownloadsCommandsRetired(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()

	retired := []string{
		"downloads.list",
		"downloads.items",
		"downloads.stats",
		"downloads.verify",
		"downloads.retry",
		"downloads.trackAction",
		"downloads.removeOffline",
		"downloads.clearHistory",
		"downloads.bulk",
	}
	for _, method := range retired {
		ok, _, errText, _ := h.call(t, method, map[string]any{"tab": "active"})
		if ok {
			t.Fatalf("%s still answers after UI M61.2 retired the command", method)
		}
		if !strings.Contains(errText, "unknown method") {
			t.Fatalf("%s error = %q, want an unknown-method refusal", method, errText)
		}
	}

	ok, data, errText, _ := h.call(t, "transfers.list", map[string]any{"tab": "active"})
	if !ok {
		t.Fatalf("transfers.list active: %s", errText)
	}
	if _, present := data["rows"]; !present {
		t.Fatalf("transfers.list lost its rows payload: %+v", data)
	}
	if tab, _ := data["tab"].(string); tab != "active" {
		t.Fatalf("transfers.list tab = %q, want active", tab)
	}

	if ok, _, errText, _ := h.call(t, "transfers.stats", nil); !ok {
		t.Fatalf("transfers.stats: %s", errText)
	}
	ok, _, errText, code := h.call(t, "transfers.items", map[string]any{})
	if ok {
		t.Fatal("transfers.items accepted a request without download_id")
	}
	if !strings.Contains(errText, "download_id") || code != "invalid_argument" {
		t.Fatalf("transfers.items error = %q code=%q, want the invalid_argument contract", errText, code)
	}
}
