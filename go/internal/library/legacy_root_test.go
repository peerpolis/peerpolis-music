package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func legacyRootTestTree(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "offline")
	if err := os.MkdirAll(filepath.Join(root, "Artists", "Album"), 0o750); err != nil {
		t.Fatalf("mkdir tree: %v", err)
	}
	return root
}

func TestM27_1InspectLegacyRootEmptyAndHidden(t *testing.T) {
	root := legacyRootTestTree(t)
	st := InspectLegacyRoot(root)
	if !st.Exists || !st.IsDir || !st.Empty || st.IsSymlink {
		t.Fatalf("empty tree status = %+v", st)
	}
	if st.DirCount != 2 {
		t.Fatalf("dir count = %d, want 2", st.DirCount)
	}

	if err := os.WriteFile(filepath.Join(root, "cover.jpg"), []byte("art"), 0o640); err != nil {
		t.Fatal(err)
	}
	st = InspectLegacyRoot(root)
	if st.Empty || st.FileCount != 1 {
		t.Fatalf("non-audio file not counted: %+v", st)
	}

	if err := os.Remove(filepath.Join(root, "cover.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".DS_Store"), []byte("hidden"), 0o640); err != nil {
		t.Fatal(err)
	}
	st = InspectLegacyRoot(root)
	if st.Empty || st.FileCount != 1 {
		t.Fatalf("hidden file not counted: %+v", st)
	}

	if err := os.Remove(filepath.Join(root, ".DS_Store")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	st = InspectLegacyRoot(root)
	if st.Empty || st.FileCount != 1 {
		t.Fatalf("symlink not counted (must never be followed): %+v", st)
	}
}

func TestM27_1RemoveEmptyLegacyRootTree(t *testing.T) {
	root := legacyRootTestTree(t)
	removal, err := RemoveEmptyLegacyRoot(root)
	if err != nil {
		t.Fatalf("remove empty tree: %v", err)
	}
	if removal.RemovedDirs != 3 || !removal.RootRemoved {
		t.Fatalf("removal = %+v, want 3 dirs + root", removal)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root still exists: %v", err)
	}
	again, err := RemoveEmptyLegacyRoot(root)
	if err != nil || again.RemovedDirs != 0 || again.RootRemoved {
		t.Fatalf("second removal = %+v err=%v, want no-op", again, err)
	}
}

func TestM27_1RemoveLegacyRootRefusesFilesSymlinksAndUnknowns(t *testing.T) {
	t.Run("regular file", func(t *testing.T) {
		root := legacyRootTestTree(t)
		if err := os.WriteFile(filepath.Join(root, "track.flac"), []byte("audio"), 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := RemoveEmptyLegacyRoot(root); !errors.Is(err, ErrLegacyRootNotEmpty) {
			t.Fatalf("err = %v, want ErrLegacyRootNotEmpty", err)
		}
		if _, err := os.Stat(filepath.Join(root, "track.flac")); err != nil {
			t.Fatalf("file was deleted: %v", err)
		}
	})

	t.Run("hidden file", func(t *testing.T) {
		root := legacyRootTestTree(t)
		if err := os.WriteFile(filepath.Join(root, ".directory"), []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := RemoveEmptyLegacyRoot(root); !errors.Is(err, ErrLegacyRootNotEmpty) {
			t.Fatalf("err = %v, want ErrLegacyRootNotEmpty", err)
		}
	})

	t.Run("symlink entry", func(t *testing.T) {
		root := legacyRootTestTree(t)
		target := filepath.Join(t.TempDir(), "user-music")
		if err := os.MkdirAll(target, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "keep.flac"), []byte("keep"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, "link")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		if _, err := RemoveEmptyLegacyRoot(root); !errors.Is(err, ErrLegacyRootNotEmpty) {
			t.Fatalf("err = %v, want ErrLegacyRootNotEmpty", err)
		}
		if _, err := os.Stat(filepath.Join(target, "keep.flac")); err != nil {
			t.Fatalf("symlink target was touched: %v", err)
		}
	})

	t.Run("root symlink", func(t *testing.T) {
		target := t.TempDir()
		link := filepath.Join(t.TempDir(), "legacy-link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		if _, err := RemoveEmptyLegacyRoot(link); !errors.Is(err, ErrLegacyRootSymlink) {
			t.Fatalf("err = %v, want ErrLegacyRootSymlink", err)
		}
		if st := InspectLegacyRoot(link); !st.Exists || !st.IsSymlink || st.Empty {
			t.Fatalf("symlink status = %+v", st)
		}
	})

	t.Run("file root", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(path, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := RemoveEmptyLegacyRoot(path); !errors.Is(err, ErrLegacyRootNotDir) {
			t.Fatalf("err = %v, want ErrLegacyRootNotDir", err)
		}
	})
}

func TestM27_1RemoveLegacyRootIsIdempotent(t *testing.T) {
	root := legacyRootTestTree(t)
	if _, err := RemoveEmptyLegacyRoot(root); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "leftover.txt"), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveEmptyLegacyRoot(root); !errors.Is(err, ErrLegacyRootNotEmpty) {
		t.Fatalf("err = %v, want ErrLegacyRootNotEmpty", err)
	}
	if err := os.Remove(filepath.Join(root, "leftover.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveEmptyLegacyRoot(root); err != nil {
		t.Fatalf("remove after manual cleanup: %v", err)
	}
}
