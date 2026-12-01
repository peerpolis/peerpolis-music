package resolvers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

const (
	defaultSubprocessTimeoutMS = 10000
	minSubprocessTimeoutMS     = 500
	maxSubprocessTimeoutMS     = 30000
	maxSubprocessStdoutBytes   = 2 << 20 // 2 MiB
	maxSubprocessStderrBytes   = 64 << 10
)

var reValidPluginID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// SubprocessPluginManifest represents <plugins_dir>/<plugin_id>/plugin.json.
type SubprocessPluginManifest struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version,omitempty"`
	Description string   `json:"description,omitempty"`
	Executable  string   `json:"executable"`
	Args        []string `json:"args,omitempty"`
	TimeoutMS   int      `json:"timeout_ms,omitempty"`
}

// SubprocessPluginQuery is written as JSON to the plugin's stdin.
type SubprocessPluginQuery struct {
	RecordingMBID  string `json:"recording_mbid,omitempty"`
	ISRC           string `json:"isrc,omitempty"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Album          string `json:"album,omitempty"`
	TrackNumber    int    `json:"track_number,omitempty"`
	DiscNumber     int    `json:"disc_number,omitempty"`
	DurationMS     int64  `json:"duration_ms,omitempty"`
	QualityProfile string `json:"quality_profile,omitempty"`
}

type rawPluginCandidate struct {
	Title       string   `json:"title"`
	Name        string   `json:"name"`
	FileName    string   `json:"file_name"`
	InfoHash    string   `json:"info_hash"`
	InfoHashAlt string   `json:"infoHash"`
	Magnet      string   `json:"magnet"`
	MagnetURI   string   `json:"magnet_uri"`
	FileIndex   *int32   `json:"file_index"`
	FileIdx     *int32   `json:"fileIdx"`
	Codec       string   `json:"codec"`
	BitrateKbps int      `json:"bitrate_kbps"`
	BitrateAlt  int      `json:"bitrateKbps"`
	Seeders     int      `json:"seeders"`
	Leechers    int      `json:"leechers"`
	SizeBytes   uint64   `json:"size_bytes"`
	SizeAlt     uint64   `json:"sizeBytes"`
	Trackers    []string `json:"trackers"`
	Sources     []string `json:"sources"`
}

// ScanSubprocessPlugins scans pluginsDir/<plugin_id>/plugin.json for valid local search plugins.
// Non-fatal manifest issues are returned in warnings rather than aborting the scan.
func ScanSubprocessPlugins(pluginsDir string) ([]library.SubprocessPluginRecord, []string, error) {
	dir := strings.TrimSpace(pluginsDir)
	if dir == "" {
		return nil, nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("read plugins dir %q: %w", dir, err)
	}

	records := make([]library.SubprocessPluginRecord, 0)
	warnings := make([]string, 0)

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pluginDir := filepath.Join(dir, entry.Name())
		manifestPath := filepath.Join(pluginDir, "plugin.json")
		raw, err := os.ReadFile(manifestPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			warnings = append(warnings, fmt.Sprintf("plugin %s: read plugin.json: %v", entry.Name(), err))
			continue
		}
		if len(raw) > maxSubprocessStderrBytes {
			warnings = append(warnings, fmt.Sprintf("plugin %s: plugin.json exceeds maximum size", entry.Name()))
			continue
		}

		var manifest SubprocessPluginManifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			warnings = append(warnings, fmt.Sprintf("plugin %s: invalid plugin.json: %v", entry.Name(), err))
			continue
		}

		if manifest.ID == "" {
			manifest.ID = entry.Name()
		}
		manifest.ID = strings.TrimSpace(manifest.ID)
		manifest.Name = strings.TrimSpace(manifest.Name)
		manifest.Executable = strings.TrimSpace(manifest.Executable)

		if !reValidPluginID.MatchString(manifest.ID) {
			warnings = append(warnings, fmt.Sprintf("plugin %s: invalid plugin id %q", entry.Name(), manifest.ID))
			continue
		}
		if manifest.Name == "" {
			warnings = append(warnings, fmt.Sprintf("plugin %s: missing manifest name", entry.Name()))
			continue
		}
		if _, err := resolveSafePluginExecutable(pluginDir, manifest.Executable); err != nil {
			warnings = append(warnings, fmt.Sprintf("plugin %s: %v", entry.Name(), err))
			continue
		}

		timeoutMS := clampPluginTimeoutMS(manifest.TimeoutMS)
		records = append(records, library.SubprocessPluginRecord{
			ID:           manifest.ID,
			Name:         manifest.Name,
			Version:      strings.TrimSpace(manifest.Version),
			Description:  strings.TrimSpace(manifest.Description),
			PluginDir:    pluginDir,
			Executable:   manifest.Executable,
			Args:         append([]string(nil), manifest.Args...),
			TimeoutMS:    timeoutMS,
			ManifestJSON: string(bytes.TrimSpace(raw)),
			Available:    true,
		})
	}

	return records, warnings, nil
}

// resolveSafePluginExecutable ensures executable stays inside pluginDir with zero path traversal.
func resolveSafePluginExecutable(pluginDir, executable string) (string, error) {
	if strings.TrimSpace(executable) == "" {
		return "", errors.New("executable must not be empty")
	}
	if filepath.IsAbs(executable) {
		return "", fmt.Errorf("executable %q must be relative to plugin directory", executable)
	}
	cleanRel := filepath.Clean(executable)
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("executable %q escapes plugin directory", executable)
	}
	absDir, err := filepath.Abs(pluginDir)
	if err != nil {
		return "", fmt.Errorf("resolve plugin dir: %w", err)
	}
	fullPath := filepath.Join(absDir, cleanRel)
	relCheck, err := filepath.Rel(absDir, fullPath)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("executable %q escapes plugin directory", executable)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return "", fmt.Errorf("stat executable %q: %w", executable, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("executable %q is a directory", executable)
	}
	return fullPath, nil
}

func clampPluginTimeoutMS(ms int) int {
	if ms <= 0 {
		return defaultSubprocessTimeoutMS
	}
	if ms < minSubprocessTimeoutMS {
		return minSubprocessTimeoutMS
	}
	if ms > maxSubprocessTimeoutMS {
		return maxSubprocessTimeoutMS
	}
	return ms
}

// SubprocessPluginResolver invokes a user-installed local executable directly via exec.CommandContext
// (never through a shell), exchanging JSON over stdin/stdout with strict timeout and output caps.
type SubprocessPluginResolver struct {
	record         library.SubprocessPluginRecord
	maxStdoutBytes int
	extraEnv       []string
}

// NewSubprocessPluginResolver creates a local subprocess plugin resolver from a persisted record.
func NewSubprocessPluginResolver(rec library.SubprocessPluginRecord) *SubprocessPluginResolver {
	return &SubprocessPluginResolver{
		record:         rec,
		maxStdoutBytes: maxSubprocessStdoutBytes,
	}
}

// WithExtraEnv appends extra KEY=VALUE pairs (primarily for hermetic TestHelperProcess tests).
func (r *SubprocessPluginResolver) WithExtraEnv(env ...string) *SubprocessPluginResolver {
	r.extraEnv = append(append([]string(nil), r.extraEnv...), env...)
	return r
}

// WithMaxStdoutBytes overrides the stdout cap (used by unit tests).
func (r *SubprocessPluginResolver) WithMaxStdoutBytes(limit int) *SubprocessPluginResolver {
	if limit > 0 {
		r.maxStdoutBytes = limit
	}
	return r
}

func (r *SubprocessPluginResolver) ID() string    { return r.record.ID }
func (r *SubprocessPluginResolver) Kind() string  { return ProviderKindSubprocessPlugin }
func (r *SubprocessPluginResolver) Name() string  { return r.record.Name }
func (r *SubprocessPluginResolver) Priority() int { return r.record.PriorityOrder }

// Resolve executes the local plugin with JSON query on stdin and parses JSON candidates from stdout.
func (r *SubprocessPluginResolver) Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) ([]StreamCandidate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	execPath, err := resolveSafePluginExecutable(r.record.PluginDir, r.record.Executable)
	if err != nil {
		return nil, fmt.Errorf("plugin %q invalid executable: %w", r.record.Name, err)
	}

	timeout := time.Duration(clampPluginTimeoutMS(r.record.TimeoutMS)) * time.Millisecond
	if opts.ProviderTimeout > 0 && opts.ProviderTimeout < timeout {
		timeout = opts.ProviderTimeout
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	queryBytes, err := json.Marshal(SubprocessPluginQuery{
		RecordingMBID:  track.RecordingMBID,
		ISRC:           track.ISRC,
		Title:          track.Title,
		Artist:         track.ArtistName,
		Album:          track.AlbumTitle,
		TrackNumber:    track.TrackNumber,
		DiscNumber:     track.DiscNumber,
		DurationMS:     track.DurationMS,
		QualityProfile: normalizeQuality(opts.QualityProfile),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal plugin query: %w", err)
	}

	// Execute binary directly without any shell wrapper (no sh -c / cmd /c).
	cmd := exec.CommandContext(runCtx, execPath, r.record.Args...)
	cmd.Dir = r.record.PluginDir
	cmd.Env = buildMinimalPluginEnv(r.record.ID, r.extraEnv)
	cmd.Stdin = bytes.NewReader(queryBytes)

	stdoutCap := r.maxStdoutBytes
	if stdoutCap <= 0 {
		stdoutCap = maxSubprocessStdoutBytes
	}
	stdoutBuf := &cappedBuffer{limit: stdoutCap}
	stderrBuf := &cappedBuffer{limit: maxSubprocessStderrBytes}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	runErr := cmd.Run()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("plugin %q timed out after %s", r.record.Name, timeout)
	}
	if runCtx.Err() != nil {
		return nil, fmt.Errorf("plugin %q canceled: %w", r.record.Name, runCtx.Err())
	}
	if stdoutBuf.truncated {
		return nil, fmt.Errorf("plugin %q stdout exceeded %d byte limit", r.record.Name, stdoutCap)
	}
	if runErr != nil {
		stderrMsg := strings.TrimSpace(stderrBuf.buf.String())
		if stderrMsg != "" {
			return nil, fmt.Errorf("plugin %q failed (%v): %s", r.record.Name, runErr, stderrMsg)
		}
		return nil, fmt.Errorf("plugin %q failed: %w", r.record.Name, runErr)
	}

	rawOut := bytes.TrimSpace(stdoutBuf.buf.Bytes())
	if len(rawOut) == 0 {
		return nil, nil
	}

	items, err := decodePluginCandidates(rawOut)
	if err != nil {
		return nil, fmt.Errorf("parse plugin %q output: %w", r.record.Name, err)
	}

	candidates := make([]StreamCandidate, 0, len(items))
	for _, item := range items {
		magnet := firstNonEmpty(item.Magnet, item.MagnetURI)
		infoHash := normalizeInfoHash(firstNonEmpty(item.InfoHash, item.InfoHashAlt))
		if infoHash == "" && magnet != "" {
			infoHash = extractInfoHashFromMagnet(magnet)
		}
		if infoHash == "" && magnet == "" {
			continue
		}
		trackers := collectTrackers(item.Trackers, item.Sources, magnet)
		if magnet == "" && infoHash != "" {
			magnet = buildMagnetURI(infoHash, firstNonEmpty(item.Title, item.Name), trackers)
		}
		fileIdx := item.FileIndex
		if fileIdx == nil {
			fileIdx = item.FileIdx
		}
		codec := strings.ToUpper(strings.TrimSpace(item.Codec))
		bitrate := item.BitrateKbps
		if bitrate == 0 {
			bitrate = item.BitrateAlt
		}
		inferredCodec, inferredBitrate := inferCodecAndBitrateFromText(firstNonEmpty(item.Title, item.Name, item.FileName))
		if codec == "" {
			codec = inferredCodec
		}
		if bitrate == 0 {
			bitrate = inferredBitrate
		}
		sizeBytes := item.SizeBytes
		if sizeBytes == 0 {
			sizeBytes = item.SizeAlt
		}
		cand := StreamCandidate{
			Tier:             TierExternal,
			AvailabilityTier: metadata.AvailabilityExternal,
			SourceLabel:      "Local Plugin",
			ProviderID:       r.record.ID,
			ProviderKind:     ProviderKindSubprocessPlugin,
			ProviderName:     r.record.Name,
			ProviderPriority: r.record.PriorityOrder,
			Visibility:       "PUBLIC_OPEN",
			InfoHash:         infoHash,
			MagnetURI:        magnet,
			Trackers:         trackers,
			FileIndex:        cloneInt32Ptr(fileIdx),
			ReleaseTitle:     firstNonEmpty(item.Title, item.Name, item.FileName),
			FileName:         strings.TrimSpace(item.FileName),
			Codec:            codec,
			BitrateKbps:      bitrate,
			SizeBytes:        sizeBytes,
			Seeders:          max(0, item.Seeders),
			Leechers:         max(0, item.Leechers),
			ActivePeers:      max(0, item.Seeders) + max(0, item.Leechers),
			RequiresInspect:  fileIdx == nil || *fileIdx < 0,
		}
		cand.CandidateID = buildExternalCandidateID(cand)
		candidates = append(candidates, cand)
	}
	return candidates, nil
}

func decodePluginCandidates(raw []byte) ([]rawPluginCandidate, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[0] == '[' {
		var list []rawPluginCandidate
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, err
		}
		return list, nil
	}
	var wrapper struct {
		Streams    []rawPluginCandidate `json:"streams"`
		Candidates []rawPluginCandidate `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return nil, err
	}
	if len(wrapper.Streams) > 0 {
		return wrapper.Streams, nil
	}
	return wrapper.Candidates, nil
}

func buildMinimalPluginEnv(pluginID string, extra []string) []string {
	env := make([]string, 0, 8+len(extra))
	for _, key := range []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL"} {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	env = append(env, "PEERPOLIS_PLUGIN_ID="+pluginID)
	env = append(env, extra...)
	return env
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	remaining := c.limit - c.buf.Len()
	if remaining <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = c.buf.Write(p[:remaining])
		c.truncated = true
		return len(p), nil
	}
	return c.buf.Write(p)
}
