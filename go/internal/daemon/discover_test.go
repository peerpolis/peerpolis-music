package daemon

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

func createTestUnixSocket(t *testing.T, sockPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(sockPath), err)
	}
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix %q: %v", sockPath, err)
	}
	t.Cleanup(func() {
		_ = lis.Close()
		_ = os.Remove(sockPath)
	})
}

func TestParsePeerPolisdArgs(t *testing.T) {
	t.Parallel()

	// Exact command shape used when launching a custom local peerpolisd node.
	got := parsePeerPolisdArgs([]string{
		"/tmp/peerpolisd",
		"-data-dir", "/tmp/pp-node-a",
		"-device-name", "node-a",
		"-passphrase", "testpass",
		"-grpc-addr", "unix:///tmp/pp-node-a/peerpolis.sock",
		"-http-stream-addr", "127.0.0.1:17420",
	}, "/home/user")
	want := []string{"unix:///tmp/pp-node-a/peerpolis.sock"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parsePeerPolisdArgs explicit unix = %v, want %v", got, want)
	}

	// Custom TCP address with --flag=value syntax.
	gotTCP := parsePeerPolisdArgs([]string{
		"/usr/local/bin/peerpolisd",
		"--grpc-addr=127.0.0.1:18421",
	}, "")
	if !reflect.DeepEqual(gotTCP, []string{"127.0.0.1:18421"}) {
		t.Fatalf("parsePeerPolisdArgs explicit tcp = %v", gotTCP)
	}

	// Only -data-dir specified (relative to cwd) with a config.toml inside.
	base := t.TempDir()
	nodeDir := filepath.Join(base, "pp-node-b")
	if err := os.MkdirAll(nodeDir, 0o755); err != nil {
		t.Fatalf("mkdir nodeDir: %v", err)
	}
	cfgText := "[listen]\ngrpc_addr = \"127.0.0.1:19421\" # custom\n"
	if err := os.WriteFile(filepath.Join(nodeDir, "config.toml"), []byte(cfgText), 0o600); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}
	gotDataDir := parsePeerPolisdArgs([]string{
		"/tmp/peerpolisd",
		"-data-dir", "./pp-node-b",
	}, base)
	wantDataDir := []string{
		"127.0.0.1:19421",
		"unix://" + filepath.Join(nodeDir, "peerpolis.sock"),
	}
	if !reflect.DeepEqual(gotDataDir, wantDataDir) {
		t.Fatalf("parsePeerPolisdArgs data-dir = %v, want %v", gotDataDir, wantDataDir)
	}
}

func TestParseProcNetUnix(t *testing.T) {
	t.Parallel()

	sample := strings.Join([]string{
		"Num       RefCount Protocol Flags    Type St Inode Path",
		"0000000000000000: 00000002 00000000 00010000 0001 01 11111 /tmp/pp-node-b/peerpolis.sock",
		"0000000000000001: 00000002 00000000 00010000 0001 01 11112 /tmp/pp-node-a/peerpolis.sock",
		"0000000000000002: 00000002 00000000 00010000 0001 01 11113 /tmp/pp-node-a/peerpolis.sock",
		"0000000000000003: 00000002 00000000 00000000 0001 03 11114 /tmp/connected-client/peerpolis.sock",
		"0000000000000004: 00000002 00000000 00010000 0002 01 11115 /tmp/dgram/peerpolis.sock",
		"0000000000000005: 00000002 00000000 00010000 0001 01 11116 @peerpolis.sock",
		"0000000000000006: 00000002 00000000 00010000 0001 01 11117 /run/user/1000/bus",
		"0000000000000007: 00000002 00000000 00010000 0001 01 11118 /tmp/my node/peerpolis-alt.sock",
	}, "\n")

	got := parseProcNetUnix(strings.NewReader(sample))
	want := []string{
		"/tmp/my node/peerpolis-alt.sock",
		"/tmp/pp-node-a/peerpolis.sock",
		"/tmp/pp-node-b/peerpolis.sock",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseProcNetUnix() = %v, want %v", got, want)
	}
}

func TestParsePeerPolisConfigGRPCAddr(t *testing.T) {
	t.Parallel()

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	content := strings.Join([]string{
		"[storage]",
		`grpc_addr = "should-be-ignored"`,
		"",
		"[listen]",
		`# comment`,
		`grpc_addr = "127.0.0.1:17429" # inline comment`,
	}, "\n")
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}
	if got := parsePeerPolisConfigGRPCAddr(cfgPath); got != "127.0.0.1:17429" {
		t.Fatalf("parsePeerPolisConfigGRPCAddr() = %q, want 127.0.0.1:17429", got)
	}
}

func TestDiscoverCandidatesPriorityAndSources(t *testing.T) {
	t.Parallel()

	// Use short root path under /tmp so Unix socket paths stay well below sun_path limits.
	root, err := os.MkdirTemp("", "pp-disc-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	rtDir := filepath.Join(root, "rt")
	dataHome := filepath.Join(root, "data")
	tmpDir := filepath.Join(root, "tmp")
	procRoot := filepath.Join(root, "proc")

	rtSock := filepath.Join(rtDir, "peerpolis.sock")
	dataSock := filepath.Join(dataHome, "peerpolis", "peerpolis.sock")
	procNodeASock := filepath.Join(tmpDir, "node-a", "peerpolis.sock")
	netUnixSock := filepath.Join(root, "alt", "peerpolis-custom.sock")
	tmpFallbackSock := filepath.Join(tmpDir, "node-c", "peerpolis.sock")
	regularFileNotSock := filepath.Join(tmpDir, "fake", "peerpolis.sock")

	createTestUnixSocket(t, rtSock)
	createTestUnixSocket(t, dataSock)
	createTestUnixSocket(t, procNodeASock)
	createTestUnixSocket(t, netUnixSock)
	createTestUnixSocket(t, tmpFallbackSock)

	// Regular file (not a Unix socket) must never be emitted.
	if err := os.MkdirAll(filepath.Dir(regularFileNotSock), 0o755); err != nil {
		t.Fatalf("mkdir fake: %v", err)
	}
	if err := os.WriteFile(regularFileNotSock, []byte("not a socket"), 0o600); err != nil {
		t.Fatalf("write fake file: %v", err)
	}

	// Standard data dir config.toml specifying a custom TCP port.
	if err := os.WriteFile(
		filepath.Join(dataHome, "peerpolis", "config.toml"),
		[]byte("[listen]\ngrpc_addr = '127.0.0.1:17425'\n"),
		0o600,
	); err != nil {
		t.Fatalf("write data config.toml: %v", err)
	}

	// Fake Linux /proc/<pid> entries:
	// PID 101: /tmp/peerpolisd -data-dir ... -grpc-addr unix://<procNodeASock>
	pid101 := filepath.Join(procRoot, "101")
	if err := os.MkdirAll(pid101, 0o755); err != nil {
		t.Fatalf("mkdir pid101: %v", err)
	}
	cmd101 := strings.Join([]string{
		"/tmp/peerpolisd",
		"-data-dir", filepath.Dir(procNodeASock),
		"-grpc-addr", "unix://" + procNodeASock,
	}, "\x00") + "\x00"
	if err := os.WriteFile(filepath.Join(pid101, "cmdline"), []byte(cmd101), 0o600); err != nil {
		t.Fatalf("write pid101 cmdline: %v", err)
	}

	// PID 102: /tmp/peerpolisd -grpc-addr 127.0.0.1:17430 (TCP)
	pid102 := filepath.Join(procRoot, "102")
	if err := os.MkdirAll(pid102, 0o755); err != nil {
		t.Fatalf("mkdir pid102: %v", err)
	}
	cmd102 := strings.Join([]string{"/tmp/peerpolisd", "-grpc-addr", "127.0.0.1:17430"}, "\x00") + "\x00"
	if err := os.WriteFile(filepath.Join(pid102, "cmdline"), []byte(cmd102), 0o600); err != nil {
		t.Fatalf("write pid102 cmdline: %v", err)
	}

	// PID 103: unrelated process with -grpc-addr (must be ignored)
	pid103 := filepath.Join(procRoot, "103")
	if err := os.MkdirAll(pid103, 0o755); err != nil {
		t.Fatalf("mkdir pid103: %v", err)
	}
	cmd103 := strings.Join([]string{"/usr/bin/other-daemon", "-grpc-addr", "127.0.0.1:19999"}, "\x00") + "\x00"
	if err := os.WriteFile(filepath.Join(pid103, "cmdline"), []byte(cmd103), 0o600); err != nil {
		t.Fatalf("write pid103 cmdline: %v", err)
	}

	// Fake /proc/net/unix referencing both procNodeASock (dedup check) and netUnixSock.
	if err := os.MkdirAll(filepath.Join(procRoot, "net"), 0o755); err != nil {
		t.Fatalf("mkdir proc/net: %v", err)
	}
	procNetContent := strings.Join([]string{
		"Num RefCount Protocol Flags Type St Inode Path",
		"0000: 00000002 00000000 00010000 0001 01 100 " + procNodeASock,
		"0001: 00000002 00000000 00010000 0001 01 101 " + netUnixSock,
		"0002: 00000002 00000000 00010000 0001 01 102 " + regularFileNotSock,
	}, "\n")
	if err := os.WriteFile(filepath.Join(procRoot, "net", "unix"), []byte(procNetContent), 0o600); err != nil {
		t.Fatalf("write proc/net/unix: %v", err)
	}

	got := discoverCandidates(discoveryEnv{
		goos:          "linux",
		uid:           currentUID(),
		xdgRuntimeDir: rtDir,
		xdgDataHome:   dataHome,
		tempDir:       tmpDir,
		procRoot:      procRoot,
	})

	want := []string{
		"unix://" + rtSock,
		"unix://" + dataSock,
		"127.0.0.1:17425",
		config.DefaultDaemonTCPAddr,
		"unix://" + procNodeASock,
		"127.0.0.1:17430",
		"unix://" + netUnixSock,
		"unix://" + tmpFallbackSock,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("discoverCandidates() =\n  %v\nwant:\n  %v", got, want)
	}
}
