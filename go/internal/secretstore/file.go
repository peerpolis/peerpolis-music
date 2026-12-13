package secretstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// FileBackend stores secrets in a single JSON document readable only by the
// current user. It exists for systems without a working Secret Service (headless
// sessions, minimal desktop installs, containers) and is only used after the
// user explicitly consents to it.
type FileBackend struct {
	path string
	mu   sync.Mutex
}

// NewFileBackend returns a file backend rooted at configDir. The secrets live in
// <configDir>/secrets/scrobble.json with mode 0600 inside a 0700 directory.
func NewFileBackend(configDir string) *FileBackend {
	return &FileBackend{path: filepath.Join(filepath.Clean(configDir), "secrets", "scrobble.json")}
}

// Path reports the backing file path. It is used by tests and by the migration
// code; it is never shown to the user or written to a log.
func (f *FileBackend) Path() string { return f.path }

// Backend implements Store.
func (f *FileBackend) Backend() string { return BackendFile }

// Available implements Store. The file backend is always writable when its
// directory can be created; the consent decision belongs to the Vault.
func (f *FileBackend) Available(ctx context.Context) bool {
	if err := ctxErr(ctx); err != nil {
		return false
	}
	return strings.TrimSpace(f.path) != ""
}

// Get implements Store.
func (f *FileBackend) Get(ctx context.Context, key string) (string, error) {
	if err := ctxErr(ctx); err != nil {
		return "", err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	values, err := f.readLocked()
	if err != nil {
		return "", err
	}
	value, ok := values[key]
	if !ok || strings.TrimSpace(value) == "" {
		return "", ErrNotFound
	}
	return value, nil
}

// Put implements Store.
func (f *FileBackend) Put(ctx context.Context, key, value string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		return errors.New("secret value must not be empty")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	values, err := f.readLocked()
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if values == nil {
		values = make(map[string]string)
	}
	values[key] = value
	return f.writeLocked(values)
}

// Delete implements Store.
func (f *FileBackend) Delete(ctx context.Context, key string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	values, err := f.readLocked()
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	delete(values, key)
	if len(values) == 0 {
		if rmErr := os.Remove(f.path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("remove empty secret file: %w", rmErr)
		}
		return nil
	}
	return f.writeLocked(values)
}

// readLocked loads and validates the secret document. A file readable by the
// group or others is rejected instead of silently trusted.
func (f *FileBackend) readLocked() (map[string]string, error) {
	info, err := os.Stat(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %s is accessible by other users", ErrInsecureMode, f.path)
	}
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, ErrNotFound
	}
	values := make(map[string]string)
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return values, nil
}

// writeLocked persists the document atomically with owner-only permissions.
func (f *FileBackend) writeLocked(values map[string]string) error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%w: create secret dir: %v", ErrUnavailable, err)
	}
	encoded, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal secrets: %w", err)
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, "scrobble-secrets-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: create temp secret file: %v", ErrUnavailable, err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%w: write temp secret file: %v", ErrUnavailable, err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%w: chmod temp secret file: %v", ErrUnavailable, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%w: close temp secret file: %v", ErrUnavailable, err)
	}
	if err := os.Rename(tmpPath, f.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("%w: rename secret file: %v", ErrUnavailable, err)
	}
	return nil
}
