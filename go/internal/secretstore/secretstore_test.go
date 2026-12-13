package secretstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestM79KeyringFallbackAndFailure(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// 1. No keyring and no consent: writes must fail with ErrNoConsent and must
	// not create any file on disk.
	primary := NewMemory()
	primary.SetUnavailable(true)
	consent := false
	vault := NewVault(VaultOptions{
		Primary:  primary,
		Fallback: NewFileBackend(dir),
		Consent:  func() bool { return consent },
	})
	if err := vault.Put(ctx, KeyLastFMSession, "session-abc"); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("expected ErrNoConsent without consent, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets", "scrobble.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no secret file may exist without consent, stat err=%v", err)
	}
	if vault.Available(ctx) {
		t.Fatalf("vault must report unavailable without a backend")
	}

	// 2. With consent the file backend stores the secret at 0600.
	consent = true
	if err := vault.Put(ctx, KeyLastFMSession, "session-abc"); err != nil {
		t.Fatalf("Put with consent: %v", err)
	}
	path := filepath.Join(dir, "secrets", "scrobble.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat secret file: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("secret file mode = %o, want 600", got)
	}
	if info, err := os.Stat(filepath.Join(dir, "secrets")); err == nil && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("secret dir mode = %o, want 700", info.Mode().Perm())
	}
	if vault.Backend() != BackendFile {
		t.Fatalf("backend = %q, want file", vault.Backend())
	}
	value, err := vault.Get(ctx, KeyLastFMSession)
	if err != nil || value != "session-abc" {
		t.Fatalf("Get = (%q,%v), want session-abc", value, err)
	}

	// 3. A file readable by others must be rejected, not trusted.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if _, err := vault.Get(ctx, KeyLastFMSession); !errors.Is(err, ErrInsecureMode) {
		t.Fatalf("expected ErrInsecureMode for a 0644 secret file, got %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod back: %v", err)
	}

	// 4. Delete removes only the requested key and empties the file.
	if err := vault.Put(ctx, KeyListenBrainzToken, "lb-token"); err != nil {
		t.Fatalf("Put lb: %v", err)
	}
	if err := vault.Delete(ctx, KeyLastFMSession); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := vault.Get(ctx, KeyLastFMSession); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if value, err := vault.Get(ctx, KeyListenBrainzToken); err != nil || value != "lb-token" {
		t.Fatalf("unrelated secret must survive, got (%q,%v)", value, err)
	}
	if err := vault.Delete(ctx, KeyListenBrainzToken); err != nil {
		t.Fatalf("Delete lb: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty secret file must be removed, stat err=%v", err)
	}
}

func TestM79SecretStorePromotesToKeyring(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	primary := NewMemory()
	primary.SetUnavailable(true)
	consent := true
	vault := NewVault(VaultOptions{
		Primary:  primary,
		Fallback: NewFileBackend(dir),
		Consent:  func() bool { return consent },
	})
	if err := vault.Put(ctx, KeyLastFMSession, "promote-me"); err != nil {
		t.Fatalf("Put fallback: %v", err)
	}

	// The keyring comes back: a read must promote the value and stop using the
	// weaker backend for that key.
	primary.SetUnavailable(false)
	value, err := vault.Get(ctx, KeyLastFMSession)
	if err != nil || value != "promote-me" {
		t.Fatalf("Get after keyring recovery = (%q,%v)", value, err)
	}
	if stored, err := primary.Get(ctx, KeyLastFMSession); err != nil || stored != "promote-me" {
		t.Fatalf("value must be promoted into the keyring, got (%q,%v)", stored, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets", "scrobble.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("promoted secret must leave the file backend, stat err=%v", err)
	}
}

func TestM79SecretKeyValidation(t *testing.T) {
	for _, bad := range []string{"", "  ", "../escape", "with space", "UPPER", "a/b"} {
		if _, err := NormalizeKey(bad); err == nil {
			t.Fatalf("expected key %q to be rejected", bad)
		}
	}
	for _, good := range []string{"lastfm.session", "listenbrainz.token", "a_b-c.1"} {
		if _, err := NormalizeKey(good); err != nil {
			t.Fatalf("expected key %q to be accepted: %v", good, err)
		}
	}
}

func TestM79MemoryStoreInjection(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	if err := mem.Put(ctx, "k", "v"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	mem.FailGet(errors.New("boom"))
	if _, err := mem.Get(ctx, "k"); err == nil {
		t.Fatalf("expected injected Get failure")
	}
	mem.FailGet(nil)
	mem.FailPut(errors.New("boom"))
	if err := mem.Put(ctx, "k", "v2"); err == nil {
		t.Fatalf("expected injected Put failure")
	}
	mem.FailPut(nil)
	if got := mem.Keys(); len(got) != 1 || got[0] != "k" {
		t.Fatalf("Keys() = %v", got)
	}
}
