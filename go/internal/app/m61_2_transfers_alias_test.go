package app

import (
	"strings"
	"testing"
)

// UI M61.2: the one-release compatibility window opened by UI M61 is closed.
// `downloads.list` must be unknown and `transfers.list` must remain the only
// list command for the Transfers surface.
func TestM61_2DownloadsListAliasRetired(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()

	ok, _, errText, _ := h.call(t, "downloads.list", map[string]any{"tab": "active"})
	if ok {
		t.Fatal("downloads.list still answers after UI M61.2 retired the alias")
	}
	if !strings.Contains(errText, "unknown method") {
		t.Fatalf("downloads.list error = %q, want an unknown-method refusal", errText)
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
}
