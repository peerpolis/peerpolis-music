package daemon

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// discoveryEnv abstracts host paths and process metadata for hermetic testing.
type discoveryEnv struct {
	goos          string
	uid           int
	xdgRuntimeDir string
	xdgDataHome   string
	homeDir       string
	tempDir       string
	procRoot      string
}

func hostDiscoveryEnv() discoveryEnv {
	homeDir, _ := os.UserHomeDir()
	procRoot := ""
	if runtime.GOOS == "linux" {
		procRoot = "/proc"
	}
	return discoveryEnv{
		goos:          runtime.GOOS,
		uid:           currentUID(),
		xdgRuntimeDir: strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")),
		xdgDataHome:   strings.TrimSpace(os.Getenv("XDG_DATA_HOME")),
		homeDir:       strings.TrimSpace(homeDir),
		tempDir:       strings.TrimSpace(os.TempDir()),
		procRoot:      procRoot,
	}
}

// DiscoverCandidates returns a prioritized, deduplicated list of local peerpolisd
// gRPC endpoints to try in Auto-Discovery mode.
//
// Priority order:
//  1. Standard XDG runtime socket (unix://$XDG_RUNTIME_DIR/peerpolis.sock)
//  2. Standard PeerPolis data-dir socket and config.toml grpc_addr
//  3. Standard loopback TCP endpoint (127.0.0.1:17421)
//  4. Running local peerpolisd processes owned by the current user (Linux /proc)
//  5. Active listening peerpolis*.sock Unix sockets owned by the current user (Linux /proc/net/unix)
//  6. Temp-directory fallback sockets ($TMPDIR/peerpolis.sock, $TMPDIR/*/peerpolis.sock)
func DiscoverCandidates() []string {
	return discoverCandidates(hostDiscoveryEnv())
}

func discoverCandidates(env discoveryEnv) []string {
	var (
		out  []string
		seen = make(map[string]struct{})
	)
	add := func(raw string, requireLiveSocket bool) {
		canon := canonicalizeEndpoint(raw)
		if canon == "" {
			return
		}
		if sockPath, isUnix := unixSocketPath(canon); isUnix {
			if requireLiveSocket && !isOwnedUnixSocket(sockPath, env.uid) {
				return
			}
		}
		if _, exists := seen[canon]; exists {
			return
		}
		seen[canon] = struct{}{}
		out = append(out, canon)
	}

	// 1. Standard XDG runtime socket (non-Windows).
	if env.goos != "windows" && env.xdgRuntimeDir != "" {
		rtSock := filepath.Join(filepath.Clean(env.xdgRuntimeDir), "peerpolis.sock")
		add("unix://"+rtSock, true)
	}

	// 2. Standard PeerPolis XDG data directory socket and config.toml.
	if dataDir := peerPolisDataDir(env); dataDir != "" {
		if env.goos != "windows" {
			add("unix://"+filepath.Join(dataDir, "peerpolis.sock"), true)
		}
		if cfgAddr := parsePeerPolisConfigGRPCAddr(filepath.Join(dataDir, "config.toml")); cfgAddr != "" {
			add(cfgAddr, true)
		}
	}

	// 3. Standard default loopback TCP endpoint.
	add(config.DefaultDaemonTCPAddr, false)

	// 4. Running local peerpolisd processes (Linux /proc, current user only).
	if env.goos == "linux" && env.procRoot != "" {
		for _, addr := range discoverFromProc(env.procRoot, env.uid) {
			add(addr, true)
		}
	}

	// 5. Listening peerpolis*.sock Unix sockets from /proc/net/unix (Linux, current user only).
	if env.goos == "linux" && env.procRoot != "" {
		for _, sockPath := range discoverFromProcNetUnix(filepath.Join(env.procRoot, "net", "unix")) {
			add("unix://"+sockPath, true)
		}
	}

	// 6. Temp-directory fallback ($TMPDIR/peerpolis.sock and $TMPDIR/*/peerpolis.sock).
	if env.goos != "windows" && env.tempDir != "" {
		for _, sockPath := range discoverTempDirSockets(env.tempDir, env.uid) {
			add("unix://"+sockPath, true)
		}
	}

	return out
}

func peerPolisDataDir(env discoveryEnv) string {
	if env.xdgDataHome != "" {
		return filepath.Join(filepath.Clean(env.xdgDataHome), "peerpolis")
	}
	if env.homeDir != "" {
		return filepath.Join(filepath.Clean(env.homeDir), ".local", "share", "peerpolis")
	}
	return ""
}

func canonicalizeEndpoint(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(trimmed, "unix://"):
		path := strings.TrimPrefix(trimmed, "unix://")
		if path == "" {
			return ""
		}
		return "unix://" + filepath.Clean(path)
	case strings.HasPrefix(trimmed, "unix:"):
		path := strings.TrimPrefix(trimmed, "unix:")
		if path == "" {
			return ""
		}
		return "unix://" + filepath.Clean(path)
	case strings.HasPrefix(trimmed, "/"):
		return "unix://" + filepath.Clean(trimmed)
	default:
		return trimmed
	}
}

func unixSocketPath(addr string) (string, bool) {
	trimmed := strings.TrimSpace(addr)
	switch {
	case strings.HasPrefix(trimmed, "unix://"):
		p := strings.TrimPrefix(trimmed, "unix://")
		return p, p != ""
	case strings.HasPrefix(trimmed, "unix:"):
		p := strings.TrimPrefix(trimmed, "unix:")
		return p, p != ""
	case strings.HasPrefix(trimmed, "/"):
		return trimmed, true
	default:
		return "", false
	}
}

func isOwnedUnixSocket(path string, uid int) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSocket == 0 {
		return false
	}
	return isOwnedByUID(info, uid)
}

func isPeerPolisSocketName(base string) bool {
	lower := strings.ToLower(strings.TrimSpace(base))
	return lower == "peerpolis.sock" || (strings.HasPrefix(lower, "peerpolis") && strings.HasSuffix(lower, ".sock"))
}

func isPeerPolisdProcess(argv0, comm string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(argv0)))
	if base == "peerpolisd" || base == "peerpolisd.exe" || strings.HasPrefix(base, "peerpolisd-") || strings.HasPrefix(base, "peerpolisd.") {
		return true
	}
	trimmedComm := strings.ToLower(strings.TrimSpace(comm))
	return trimmedComm == "peerpolisd"
}

func discoverFromProc(procRoot string, uid int) []string {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}

	var pids []int
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, convErr := strconv.Atoi(entry.Name())
		if convErr != nil || pid <= 0 {
			continue
		}
		pids = append(pids, pid)
	}
	sort.Ints(pids)

	var out []string
	for _, pid := range pids {
		pidDir := filepath.Join(procRoot, strconv.Itoa(pid))
		if uid >= 0 {
			info, statErr := os.Stat(pidDir)
			if statErr != nil || !isOwnedByUID(info, uid) {
				continue
			}
		}

		rawCmd, readErr := os.ReadFile(filepath.Join(pidDir, "cmdline"))
		if readErr != nil || len(rawCmd) == 0 {
			continue
		}
		args := splitNullTerminatedArgs(rawCmd)
		if len(args) == 0 {
			continue
		}

		commBytes, _ := os.ReadFile(filepath.Join(pidDir, "comm"))
		if !isPeerPolisdProcess(args[0], string(commBytes)) {
			continue
		}

		cwd, _ := os.Readlink(filepath.Join(pidDir, "cwd"))
		out = append(out, parsePeerPolisdArgs(args, cwd)...)
	}

	return out
}

func splitNullTerminatedArgs(raw []byte) []string {
	parts := bytes.Split(raw, []byte{0})
	args := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		args = append(args, string(p))
	}
	return args
}

// parsePeerPolisdArgs extracts gRPC endpoint candidates from a peerpolisd argv slice.
func parsePeerPolisdArgs(args []string, cwd string) []string {
	if len(args) <= 1 {
		return nil
	}

	var (
		grpcAddr string
		dataDir  string
	)
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		trimmed := strings.TrimLeft(arg, "-")
		name, val, hasEq := strings.Cut(trimmed, "=")
		switch name {
		case "grpc-addr":
			if hasEq {
				grpcAddr = strings.TrimSpace(val)
			} else if i+1 < len(args) {
				i++
				grpcAddr = strings.TrimSpace(args[i])
			}
		case "data-dir":
			if hasEq {
				dataDir = strings.TrimSpace(val)
			} else if i+1 < len(args) {
				i++
				dataDir = strings.TrimSpace(args[i])
			}
		}
	}

	var out []string
	if grpcAddr != "" {
		if strings.HasPrefix(grpcAddr, "unix://") {
			p := strings.TrimPrefix(grpcAddr, "unix://")
			if p != "" && !filepath.IsAbs(p) && cwd != "" {
				grpcAddr = "unix://" + filepath.Join(cwd, p)
			}
		}
		if canon := canonicalizeEndpoint(grpcAddr); canon != "" {
			out = append(out, canon)
		}
		return out
	}

	if dataDir != "" {
		if !filepath.IsAbs(dataDir) && cwd != "" {
			dataDir = filepath.Join(cwd, dataDir)
		}
		dataDir = filepath.Clean(dataDir)
		if cfgAddr := parsePeerPolisConfigGRPCAddr(filepath.Join(dataDir, "config.toml")); cfgAddr != "" {
			out = append(out, canonicalizeEndpoint(cfgAddr))
		}
		out = append(out, "unix://"+filepath.Join(dataDir, "peerpolis.sock"))
	}

	return out
}

func discoverFromProcNetUnix(procNetUnixPath string) []string {
	f, err := os.Open(procNetUnixPath)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	return parseProcNetUnix(f)
}

// parseProcNetUnix extracts filesystem paths of listening SOCK_STREAM Unix sockets
// whose basename matches peerpolis*.sock from Linux /proc/net/unix output.
func parseProcNetUnix(r io.Reader) []string {
	scanner := bufio.NewScanner(r)
	var (
		paths []string
		seen  = make(map[string]struct{})
	)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "Num") {
			continue
		}
		fields, rest := splitFirstNFields(line, 7)
		if len(fields) < 7 {
			continue
		}
		sockPath := strings.TrimSpace(rest)
		if !strings.HasPrefix(sockPath, "/") {
			continue
		}
		// fields: [0]=Num [1]=RefCount [2]=Protocol [3]=Flags [4]=Type [5]=St [6]=Inode
		flags, err := strconv.ParseUint(fields[3], 16, 64)
		if err != nil || (flags&0x10000) == 0 { // SO_ACCEPTCON (listening)
			continue
		}
		if fields[4] != "0001" { // SOCK_STREAM
			continue
		}
		if !isPeerPolisSocketName(filepath.Base(sockPath)) {
			continue
		}
		cleaned := filepath.Clean(sockPath)
		if _, ok := seen[cleaned]; !ok {
			seen[cleaned] = struct{}{}
			paths = append(paths, cleaned)
		}
	}
	sort.Strings(paths)
	return paths
}

func splitFirstNFields(s string, n int) ([]string, string) {
	fields := make([]string, 0, n)
	i := 0
	for len(fields) < n && i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		fields = append(fields, s[start:i])
	}
	return fields, s[i:]
}

func discoverTempDirSockets(tempDir string, uid int) []string {
	cleanedTmp := filepath.Clean(tempDir)
	var paths []string
	seen := make(map[string]struct{})
	addIfSocket := func(p string) {
		if !isOwnedUnixSocket(p, uid) {
			return
		}
		cp := filepath.Clean(p)
		if _, ok := seen[cp]; !ok {
			seen[cp] = struct{}{}
			paths = append(paths, cp)
		}
	}

	addIfSocket(filepath.Join(cleanedTmp, "peerpolis.sock"))

	entries, err := os.ReadDir(cleanedTmp)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			addIfSocket(filepath.Join(cleanedTmp, entry.Name(), "peerpolis.sock"))
		}
	}

	sort.Strings(paths)
	return paths
}

// parsePeerPolisConfigGRPCAddr reads [listen].grpc_addr from a peerpolisd config.toml file.
func parsePeerPolisConfigGRPCAddr(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	if len(raw) > 64*1024 {
		raw = raw[:64*1024]
	}

	section := ""
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if end := strings.IndexByte(line, ']'); end > 1 {
				section = strings.ToLower(strings.TrimSpace(line[1:end]))
			}
			continue
		}
		if section != "listen" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "grpc_addr" {
			continue
		}
		val = stripTOMLInlineComment(strings.TrimSpace(val))
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		return strings.TrimSpace(val)
	}
	return ""
}

func stripTOMLInlineComment(val string) string {
	inDouble := false
	inSingle := false
	escaped := false
	for i := 0; i < len(val); i++ {
		ch := val[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		switch ch {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '#':
			return strings.TrimSpace(val[:i])
		}
	}
	return strings.TrimSpace(val)
}
