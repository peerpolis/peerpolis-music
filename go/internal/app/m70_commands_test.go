package app

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
)

func newM70Settings(t *testing.T) *config.SettingsStore {
	t.Helper()
	store, err := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	return store
}

func TestM70RemoteControlDefaults(t *testing.T) {
	store := newM70Settings(t)
	r := &Router{}
	dto := r.remoteControlState(nil, store)
	if !dto.Enabled || !dto.ShowCommandToasts {
		t.Fatalf("defaults = %+v", dto)
	}
	if dto.Capability {
		t.Fatal("capability must be false without a connected daemon")
	}
	if len(dto.Consents) != 0 {
		t.Fatalf("default consents = %+v", dto.Consents)
	}
}

func TestM70ConsentGrantPersistsAndRevokes(t *testing.T) {
	store := newM70Settings(t)
	r := &Router{}
	r.storeRemoteRequest(daemon.RemoteConsentRequest{
		RequestID:       "req-1",
		ControllerToken: "tok-phone",
		ControllerLabel: "Henrique's phone",
		Scopes:          []string{"transport", "volume"},
		ExpiresAtMS:     time.Now().Add(time.Minute).UnixMilli(),
	})
	body, _ := json.Marshal(map[string]any{"request_id": "req-1", "scopes": []string{"transport", "volume"}})
	reply := r.handleRemoteConsentGrant(nil, store, body)
	var decoded map[string]any
	if err := json.Unmarshal(reply, &decoded); err != nil {
		t.Fatalf("decode grant reply: %v (%s)", err, reply)
	}
	if decoded["ok"] != true {
		t.Fatalf("grant reply = %s", reply)
	}
	saved := store.Get().RemoteControl.Consents
	if len(saved) != 1 || saved[0].TokenID != "tok-phone" || saved[0].Label != "Henrique's phone" {
		t.Fatalf("persisted consent = %+v", saved)
	}
	if len(saved[0].Scopes) != 2 || saved[0].Scopes[0] != "transport" || saved[0].Scopes[1] != "volume" {
		t.Fatalf("persisted scopes = %+v", saved[0].Scopes)
	}
	if saved[0].ExpiresAtUnixMS <= time.Now().UnixMilli() {
		t.Fatalf("consent must expire in the future: %+v", saved[0])
	}

	revoke, _ := json.Marshal(map[string]any{"token_id": "tok-phone"})
	reply = r.handleRemoteConsentRevoke(nil, store, revoke)
	if err := json.Unmarshal(reply, &decoded); err != nil {
		t.Fatalf("decode revoke reply: %v", err)
	}
	if len(store.Get().RemoteControl.Consents) != 0 {
		t.Fatalf("consent survived revoke: %+v", store.Get().RemoteControl.Consents)
	}
}

func TestM70ConsentRequestExpiryAndScopes(t *testing.T) {
	store := newM70Settings(t)
	r := &Router{}
	r.storeRemoteRequest(daemon.RemoteConsentRequest{
		RequestID:       "req-expired",
		ControllerToken: "tok",
		ControllerLabel: "Phone",
		ExpiresAtMS:     time.Now().Add(-time.Second).UnixMilli(),
	})
	body, _ := json.Marshal(map[string]any{"request_id": "req-expired", "scopes": []string{"transport"}})
	reply := r.handleRemoteConsentGrant(nil, store, body)
	var decoded map[string]any
	_ = json.Unmarshal(reply, &decoded)
	if decoded["ok"] != false {
		t.Fatalf("expired request must be refused: %s", reply)
	}
	if decoded["code"] != "request_expired" {
		t.Fatalf("expired request error = %s", reply)
	}

	// Volume is only granted when the user opts in; transport is always present.
	scopes := normalizeRemoteConsentScopes(nil)
	if len(scopes) != 1 || scopes[0] != "transport" {
		t.Fatalf("default scopes = %+v", scopes)
	}
	scopes = normalizeRemoteConsentScopes([]string{"volume", "transport", "bogus"})
	if len(scopes) != 2 || scopes[0] != "transport" || scopes[1] != "volume" {
		t.Fatalf("normalized scopes = %+v", scopes)
	}
}
