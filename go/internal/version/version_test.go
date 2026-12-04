package version

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var semVerWithOptionalDevRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(\+dev)?$`)

func TestVersionDefaultsAndHelpers(t *testing.T) {
	if Release() != releaseVersion {
		t.Fatalf("Release() = %q, want %q", Release(), releaseVersion)
	}
	if strings.Contains(Release(), "+dev") || strings.Contains(Release(), "-dev") {
		t.Fatalf("Release() must be bare, got %q", Release())
	}
	if Version != releaseVersion+"+dev" {
		t.Fatalf("default Version = %q, want %q", Version, releaseVersion+"+dev")
	}
	if strings.Contains(Version, "-dev") {
		t.Fatalf("Version must use +dev build metadata, never -dev: %q", Version)
	}
	if !semVerWithOptionalDevRE.MatchString(Version) {
		t.Fatalf("Version %q is not valid SemVer", Version)
	}
	if Short() != Version {
		t.Fatalf("Short() = %q, want %q", Short(), Version)
	}
	if String() != Version {
		t.Fatalf("String() = %q, want %q", String(), Version)
	}
}

func TestVersionOverrideKeepsReleaseBare(t *testing.T) {
	orig := Version
	t.Cleanup(func() { Version = orig })

	Version = releaseVersion
	if Short() != releaseVersion || String() != releaseVersion {
		t.Fatalf("overridden Short()/String() = (%q, %q), want %q", Short(), String(), releaseVersion)
	}
	if Release() != releaseVersion {
		t.Fatalf("Release() = %q, want %q", Release(), releaseVersion)
	}

	Version = "9.9.9+custom"
	if Release() != releaseVersion {
		t.Fatalf("Release() must stay bound to releaseVersion %q, got %q", releaseVersion, Release())
	}
}

func TestVersionMatchesRootFile(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	want := strings.TrimSuffix(string(raw), "\n")
	if releaseVersion != want {
		t.Fatalf("releaseVersion = %q, root VERSION = %q; run 'make version'", releaseVersion, want)
	}
}
