// Package version exposes the PeerPolis Music program version.
//
// VERSION at the repository root is the single source of truth. The committed
// version_gen.go file is generated from it; development builds add SemVer build
// metadata (+dev), while release builds override Version with the bare release
// value via -ldflags -X.
package version

//go:generate go run ./versiongen

// Version is the semantic program version reported by runtime telemetry
// (core.version, core.ping, StartResult). Development builds append +dev;
// release builds inject the bare release version via linker -X.
var Version = releaseVersion + "+dev"

// Release returns the bare semantic release version generated from VERSION
// (never includes +dev or -dev). Public protocol surfaces such as HTTP
// User-Agent headers always use Release.
func Release() string {
	return releaseVersion
}

// Short returns the semantic version string, including +dev for development
// builds.
func Short() string {
	return Version
}

// String returns the human-readable version string.
func String() string {
	return Version
}
