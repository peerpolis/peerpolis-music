package debuglog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	DefaultLogCapacity      = 1000
	DefaultCommandCapacity  = 200
	DefaultTraceCapacity    = 20
	DefaultMaxFileSizeBytes = int64(10 * 1024 * 1024) // 10 MiB
	defaultNotifyInterval   = 250 * time.Millisecond
)

// Options configures a unified Debug Mode manager.
type Options struct {
	Enabled          bool
	LogFilePath      string
	MaxFileSizeBytes int64
	LogCapacity      int
	CommandCapacity  int
	TraceCapacity    int
	Stderr           io.Writer
	ExtraHandler     slog.Handler
	Emit             func(eventType string, payload any)
}

// Manager provides a custom slog.Handler, mandatory secret redaction, stderr
// debug output, size-rotated 0600 file logging, bounded in-memory ring buffers
// for logs/commands/traces, and throttled UI push notifications.
type Manager struct {
	enabled atomic.Bool

	mu               sync.Mutex
	closed           bool
	logFilePath      string
	maxFileSizeBytes int64
	file             *os.File
	fileSize         int64
	stderr           io.Writer
	extraHandler     slog.Handler
	emit             func(eventType string, payload any)

	logCap   int
	cmdCap   int
	traceCap int

	logSeq   int64
	cmdSeq   int64
	traceSeq int64

	logs     []LogEntry
	commands []CommandTrace
	traces   []ResolverTrace

	notifyTimer   *time.Timer
	notifyPending bool
	notifyWG      sync.WaitGroup
}

// NewManager creates and initializes a debuglog Manager.
func NewManager(opts Options) *Manager {
	if opts.LogCapacity <= 0 {
		opts.LogCapacity = DefaultLogCapacity
	}
	if opts.CommandCapacity <= 0 {
		opts.CommandCapacity = DefaultCommandCapacity
	}
	if opts.TraceCapacity <= 0 {
		opts.TraceCapacity = DefaultTraceCapacity
	}
	if opts.MaxFileSizeBytes <= 0 {
		opts.MaxFileSizeBytes = DefaultMaxFileSizeBytes
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}

	m := &Manager{
		logFilePath:      strings.TrimSpace(opts.LogFilePath),
		maxFileSizeBytes: opts.MaxFileSizeBytes,
		stderr:           opts.Stderr,
		extraHandler:     opts.ExtraHandler,
		emit:             opts.Emit,
		logCap:           opts.LogCapacity,
		cmdCap:           opts.CommandCapacity,
		traceCap:         opts.TraceCapacity,
		logs:             make([]LogEntry, 0, min(opts.LogCapacity, 128)),
		commands:         make([]CommandTrace, 0, min(opts.CommandCapacity, 64)),
		traces:           make([]ResolverTrace, 0, opts.TraceCapacity),
	}
	if opts.Enabled {
		m.enabled.Store(true)
		if m.logFilePath != "" {
			_ = m.openLogFileLocked()
		}
	}
	return m
}

// Logger returns a *slog.Logger backed by this Manager.
func (m *Manager) Logger() *slog.Logger {
	return slog.New(&slogHandler{mgr: m})
}

// Handler returns a slog.Handler backed by this Manager.
func (m *Manager) Handler() slog.Handler {
	return &slogHandler{mgr: m}
}

// IsEnabled reports whether Debug Mode is currently enabled.
func (m *Manager) IsEnabled() bool {
	if m == nil {
		return false
	}
	return m.enabled.Load()
}

// SetEnabled dynamically toggles Debug Mode at runtime, opening or closing the
// debug log file accordingly.
func (m *Manager) SetEnabled(enabled bool) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	prev := m.enabled.Swap(enabled)
	var err error
	if enabled {
		if m.logFilePath != "" && m.file == nil {
			err = m.openLogFileLocked()
		}
	} else {
		if m.file != nil {
			_ = m.file.Close()
			m.file = nil
		}
		if m.notifyTimer != nil {
			if m.notifyTimer.Stop() {
				m.notifyWG.Done()
			}
			m.notifyTimer = nil
			m.notifyPending = false
		}
	}
	emitFn := m.emit
	status := m.statusLocked()
	m.mu.Unlock()

	if prev != enabled && emitFn != nil {
		emitFn("debug.updated", map[string]any{
			"enabled": status.Enabled,
			"status":  status,
		})
	}
	return err
}

// Close flushes and closes the debug log file and cancels pending notifications.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	m.closed = true
	if m.notifyTimer != nil {
		if m.notifyTimer.Stop() {
			m.notifyWG.Done()
		}
		m.notifyTimer = nil
		m.notifyPending = false
	}
	var err error
	if m.file != nil {
		err = m.file.Close()
		m.file = nil
	}
	m.mu.Unlock()

	m.notifyWG.Wait()
	return err
}

// Status returns the current Debug Mode status, file size, and ring counts.
func (m *Manager) Status() Status {
	if m == nil {
		return Status{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *Manager) statusLocked() Status {
	size := m.fileSize
	if m.logFilePath != "" {
		if fi, err := os.Stat(m.logFilePath); err == nil {
			size = fi.Size()
			m.fileSize = size
		} else if os.IsNotExist(err) {
			size = 0
			m.fileSize = 0
		}
	}
	logDir := ""
	if m.logFilePath != "" {
		logDir = filepath.Dir(m.logFilePath)
	}
	return Status{
		Enabled:          m.enabled.Load(),
		LogFilePath:      m.logFilePath,
		LogDir:           logDir,
		LogFileSizeBytes: size,
		MaxFileSizeBytes: m.maxFileSizeBytes,
		LogCount:         len(m.logs),
		CommandCount:     len(m.commands),
		TraceCount:       len(m.traces),
	}
}

func (m *Manager) openLogFileLocked() error {
	if m.logFilePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.logFilePath), 0o755); err != nil {
		return fmt.Errorf("create debug log dir: %w", err)
	}
	f, err := os.OpenFile(m.logFilePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open debug log file: %w", err)
	}
	_ = f.Chmod(0o600)
	if fi, statErr := f.Stat(); statErr == nil {
		m.fileSize = fi.Size()
	}
	m.file = f
	return nil
}

func (m *Manager) writeLineToFileLocked(line string) {
	if !m.enabled.Load() || m.logFilePath == "" || m.closed {
		return
	}
	if m.file == nil {
		if err := m.openLogFileLocked(); err != nil {
			return
		}
	}
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	if m.maxFileSizeBytes > 0 && m.fileSize+int64(len(line)) > m.maxFileSizeBytes {
		m.rotateLogFileLocked()
		if m.file == nil {
			return
		}
	}
	n, err := m.file.WriteString(line)
	if err == nil {
		m.fileSize += int64(n)
	}
}

func (m *Manager) rotateLogFileLocked() {
	if m.file != nil {
		_ = m.file.Close()
		m.file = nil
	}
	backupPath := m.logFilePath + ".1"
	_ = os.Remove(backupPath)
	_ = os.Rename(m.logFilePath, backupPath)
	_ = os.Chmod(backupPath, 0o600)
	m.fileSize = 0
	_ = m.openLogFileLocked()
}

func (m *Manager) scheduleNotifyLocked() {
	if m.closed || m.emit == nil || !m.enabled.Load() {
		return
	}
	if m.notifyPending {
		return
	}
	m.notifyPending = true
	m.notifyWG.Add(1)
	m.notifyTimer = time.AfterFunc(defaultNotifyInterval, func() {
		defer m.notifyWG.Done()

		m.mu.Lock()
		m.notifyPending = false
		m.notifyTimer = nil
		if m.closed || m.emit == nil || !m.enabled.Load() {
			m.mu.Unlock()
			return
		}
		emitFn := m.emit
		status := m.statusLocked()
		m.mu.Unlock()

		emitFn("debug.updated", map[string]any{
			"enabled": status.Enabled,
			"status":  status,
		})
	})
}

func (m *Manager) appendLogEntryLocked(entry LogEntry) LogEntry {
	m.logSeq++
	entry.Seq = m.logSeq
	if len(m.logs) >= m.logCap {
		copy(m.logs, m.logs[1:])
		m.logs[len(m.logs)-1] = entry
	} else {
		m.logs = append(m.logs, entry)
	}
	return entry
}

// AppendClientLog records a log entry forwarded from the Qt/QML/Audio UI layer.
func (m *Manager) AppendClientLog(level, source, component, message string) LogEntry {
	if m == nil {
		return LogEntry{}
	}
	lvl := normalizeLevel(level)
	src := strings.TrimSpace(source)
	if src == "" {
		src = "qt"
	}
	comp := inferComponent(component, src, message, nil)
	msg := SanitizeText(strings.TrimSpace(message))
	if msg == "" {
		return LogEntry{}
	}
	now := time.Now().UTC()
	entry := LogEntry{
		Timestamp: now.Format(time.RFC3339Nano),
		Level:     lvl,
		Source:    src,
		Component: comp,
		Message:   msg,
	}

	line := formatLogLine(entry)

	m.mu.Lock()
	entry = m.appendLogEntryLocked(entry)
	m.writeLineToFileLocked(line)
	m.scheduleNotifyLocked()
	m.mu.Unlock()

	return entry
}

// RecordCommand records a UI -> Go CoreBridge command execution in the ring buffer.
func (m *Manager) RecordCommand(cmd string, duration time.Duration, ok bool, errMsg string, reqRaw json.RawMessage, respAny any) {
	if m == nil {
		return
	}
	c := strings.TrimSpace(cmd)
	if c == "" {
		return
	}
	// Skip noisy self-polling / client-log forwarding commands so the RPC view stays clean.
	switch c {
	case "debug.appendClientLog", "debug.logs", "debug.traces", "debug.commands", "debug.status":
		return
	}

	var reqSummary, respSummary string
	if IsSensitiveCommand(c) {
		lowerCmd := strings.ToLower(c)
		if strings.HasPrefix(lowerCmd, "identity.") ||
			strings.HasPrefix(lowerCmd, "trackers.") ||
			strings.HasPrefix(lowerCmd, "search.history.") ||
			strings.HasPrefix(lowerCmd, "playback.state.") ||
			// UI M71: device names, queue titles and artists never reach the
			// debug trace or an export verbatim.
			strings.HasPrefix(lowerCmd, "continuity.") ||
			strings.HasPrefix(lowerCmd, "library.playlists.import") ||
			strings.HasPrefix(lowerCmd, "library.import.") ||
			lowerCmd == "library.playlists.export" ||
			lowerCmd == "library.playlists.exportsave" ||
			// UI M58: cloud cache submissions carry album titles and torrent file
			// paths (the scope key is "path", which is not a sensitive key name),
			// so the whole family is redacted verbatim.
			strings.HasPrefix(lowerCmd, "debrid.cloud.") ||
			// UI M61.1: transfer list/peer payloads carry album/artist identity
			// and info hashes; redact them verbatim like the other catalog-bearing
			// families.
			strings.HasPrefix(lowerCmd, "transfers.list") ||
			strings.HasPrefix(lowerCmd, "transfers.peers") ||
			lowerCmd == "catalog.search" ||
			lowerCmd == "clipboard.tracker" {
			reqSummary = "[REDACTED PAYLOAD]"
			respSummary = "[REDACTED PAYLOAD]"
		} else {
			reqSummary = SanitizeJSONBytes(reqRaw, 240)
			respSummary = SummarizeValue(respAny, 240)
		}
	} else {
		reqSummary = SanitizeJSONBytes(reqRaw, 320)
		respSummary = SummarizeValue(respAny, 320)
	}

	cleanErr := SanitizeText(strings.TrimSpace(errMsg))
	now := time.Now().UTC()

	m.mu.Lock()
	m.cmdSeq++
	trace := CommandTrace{
		Seq:             m.cmdSeq,
		Timestamp:       now.Format(time.RFC3339Nano),
		Command:         c,
		DurationMS:      duration.Milliseconds(),
		OK:              ok,
		Error:           cleanErr,
		RequestSummary:  reqSummary,
		ResponseSummary: respSummary,
	}
	if len(m.commands) >= m.cmdCap {
		copy(m.commands, m.commands[1:])
		m.commands[len(m.commands)-1] = trace
	} else {
		m.commands = append(m.commands, trace)
	}
	if m.enabled.Load() {
		statusWord := "ok"
		if !ok {
			statusWord = "error"
		}
		line := fmt.Sprintf("%s [DEBUG] [go/RPC] cmd=%s status=%s duration_ms=%d", now.Format(time.RFC3339), c, statusWord, trace.DurationMS)
		if cleanErr != "" {
			line += " err=" + cleanErr
		}
		m.writeLineToFileLocked(line)
	}
	m.scheduleNotifyLocked()
	m.mu.Unlock()
}

// RecordTrace inserts or updates (when trace.ID matches an existing trace) a
// resolver/playback pipeline trace in the bounded trace ring buffer.
func (m *Manager) RecordTrace(trace ResolverTrace) ResolverTrace {
	if m == nil {
		return trace
	}
	trace = sanitizeTrace(trace)
	now := time.Now().UTC()
	if trace.Timestamp == "" {
		trace.Timestamp = now.Format(time.RFC3339Nano)
	}

	m.mu.Lock()
	updatedIdx := -1
	if trace.ID != "" {
		for i := range m.traces {
			if m.traces[i].ID == trace.ID {
				updatedIdx = i
				break
			}
		}
	}
	if updatedIdx >= 0 {
		trace.Seq = m.traces[updatedIdx].Seq
		m.traces[updatedIdx] = trace
	} else {
		m.traceSeq++
		trace.Seq = m.traceSeq
		if trace.ID == "" {
			trace.ID = fmt.Sprintf("trace-%d", trace.Seq)
		}
		if len(m.traces) >= m.traceCap {
			copy(m.traces, m.traces[1:])
			m.traces[len(m.traces)-1] = trace
		} else {
			m.traces = append(m.traces, trace)
		}
	}
	if m.enabled.Load() {
		line := fmt.Sprintf(
			"%s [DEBUG] [go/Resolver] trace=%s trigger=%s track=%q artist=%q album=%q kept=%d discarded=%d attempts=%d outcome=%s",
			now.Format(time.RFC3339), trace.ID, trace.Trigger, trace.Title, trace.Artist, trace.Album,
			trace.KeptCandidates, trace.DiscardedCandidates, len(trace.OpenAttempts), trace.FinalOutcome,
		)
		if trace.FinalError != "" {
			line += " err=" + trace.FinalError
		}
		m.writeLineToFileLocked(line)
	}
	m.scheduleNotifyLocked()
	m.mu.Unlock()

	return trace
}

// Logs returns a filtered snapshot of captured log entries (oldest to newest).
func (m *Manager) Logs(filter LogFilter) []LogEntry {
	if m == nil {
		return []LogEntry{}
	}
	lvlFilter := strings.ToUpper(strings.TrimSpace(filter.Level))
	if lvlFilter == "ALL" {
		lvlFilter = ""
	}
	compFilter := strings.ToLower(strings.TrimSpace(filter.Component))
	if compFilter == "all" {
		compFilter = ""
	}
	searchFilter := strings.ToLower(strings.TrimSpace(filter.Search))

	m.mu.Lock()
	snapshot := make([]LogEntry, len(m.logs))
	copy(snapshot, m.logs)
	m.mu.Unlock()

	out := make([]LogEntry, 0, len(snapshot))
	for _, entry := range snapshot {
		if lvlFilter != "" && !strings.EqualFold(entry.Level, lvlFilter) {
			continue
		}
		if compFilter != "" && !componentMatchesFilter(entry.Component, entry.Source, compFilter) {
			continue
		}
		if searchFilter != "" {
			haystack := strings.ToLower(entry.Message + " " + entry.Component + " " + entry.Source + " " + formatAttrs(entry.Attrs))
			if !strings.Contains(haystack, searchFilter) {
				continue
			}
		}
		out = append(out, entry)
	}
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[len(out)-filter.Limit:]
	}
	return out
}

// Commands returns recent CoreBridge command traces (newest first when newestFirst=true, else oldest first).
func (m *Manager) Commands(limit int) []CommandTrace {
	if m == nil {
		return []CommandTrace{}
	}
	m.mu.Lock()
	n := len(m.commands)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]CommandTrace, n)
	// Return newest first for UI table readability.
	for i := 0; i < n; i++ {
		out[i] = m.commands[len(m.commands)-1-i]
	}
	m.mu.Unlock()
	return out
}

// Traces returns recent resolver/playback pipeline traces (newest first).
func (m *Manager) Traces(limit int) []ResolverTrace {
	if m == nil {
		return []ResolverTrace{}
	}
	m.mu.Lock()
	n := len(m.traces)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]ResolverTrace, n)
	for i := 0; i < n; i++ {
		out[i] = m.traces[len(m.traces)-1-i]
	}
	m.mu.Unlock()
	return out
}

// Clear resets the in-memory log, command, and trace ring buffers.
func (m *Manager) Clear() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.logs = m.logs[:0]
	m.commands = m.commands[:0]
	m.traces = m.traces[:0]
	emitFn := m.emit
	status := m.statusLocked()
	m.mu.Unlock()

	if emitFn != nil && status.Enabled {
		emitFn("debug.updated", map[string]any{
			"enabled": status.Enabled,
			"status":  status,
		})
	}
}

// Export builds a redacted plain-text diagnostic bundle containing status,
// resolver traces, recent commands, and recent logs. When writeFile is true and
// a log directory is configured, it also writes a snapshot file with 0600 perms.
func (m *Manager) Export(writeFile bool) (ExportResult, error) {
	if m == nil {
		return ExportResult{}, nil
	}
	now := time.Now().UTC()
	status := m.Status()
	traces := m.Traces(0)
	cmds := m.Commands(0)
	logs := m.Logs(LogFilter{})

	var b strings.Builder
	b.WriteString("=== PeerPolis Music Debug Snapshot ===\n")
	b.WriteString("Exported At: " + now.Format(time.RFC3339) + "\n")
	fmt.Fprintf(&b, "Debug Mode: %v\n", status.Enabled)
	if status.LogFilePath != "" {
		fmt.Fprintf(&b, "Log File: %s (%d bytes)\n", status.LogFilePath, status.LogFileSizeBytes)
	}
	fmt.Fprintf(&b, "Counts: logs=%d commands=%d traces=%d\n\n", status.LogCount, status.CommandCount, status.TraceCount)

	b.WriteString("--- Resolver & Playback Traces (newest first) ---\n")
	if len(traces) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, tr := range traces {
			fmt.Fprintf(&b, "\n[%s] %s | %s - %s (album: %s) | trigger=%s outcome=%s total=%dms kept=%d discarded=%d\n",
				tr.Timestamp, tr.ID, tr.Artist, tr.Title, tr.Album, tr.Trigger, tr.FinalOutcome, tr.TotalDurationMS, tr.KeptCandidates, tr.DiscardedCandidates)
			if tr.FinalError != "" {
				fmt.Fprintf(&b, "  Final Error: %s\n", tr.FinalError)
			}
			for _, q := range tr.QuerySteps {
				fmt.Fprintf(&b, "  Query [%s / %s]: HTTP %d raw=%d kept=%d discarded=%d dl=%d/%d (%dms) url=%s\n",
					q.AddonName, q.QueryLabel, q.HTTPStatus, q.RawItems, q.KeptItems, q.DiscardedItems, q.DLFetched, q.DLFailed, q.DurationMS, q.URL)
				if q.Error != "" {
					fmt.Fprintf(&b, "    Error: %s\n", q.Error)
				}
				for _, d := range q.DiscardSamples {
					fmt.Fprintf(&b, "    Discarded: %s\n", d)
				}
			}
			for _, a := range tr.OpenAttempts {
				fmt.Fprintf(&b, "  Open Attempt #%d [%s] tier=%s rel=%d/%d (%s) ok=%v inspect=%d files (%dms) open=%dms\n",
					a.Attempt, a.ReleaseTitle, a.Tier, a.RelevanceTier, a.RelevanceScore, a.RelevanceReason, a.OK, a.InspectFiles, a.InspectMS, a.OpenMS)
				if a.SelectedFile != "" {
					fmt.Fprintf(&b, "    Selected File: %s\n", a.SelectedFile)
				}
				for _, tm := range a.TopMatches {
					fmt.Fprintf(&b, "    Match #%d score=%.2f path=%s\n", tm.FileIndex, tm.Score, tm.Path)
				}
				if a.Error != "" {
					fmt.Fprintf(&b, "    Error: %s\n", a.Error)
				}
			}
		}
	}

	b.WriteString("\n--- CoreBridge RPCs (newest first) ---\n")
	if len(cmds) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, c := range cmds {
			okLabel := "OK"
			if !c.OK {
				okLabel = "ERR"
			}
			fmt.Fprintf(&b, "[%s] %s %s (%dms)", c.Timestamp, okLabel, c.Command, c.DurationMS)
			if c.Error != "" {
				fmt.Fprintf(&b, " err=%s", c.Error)
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("\n--- Unified Logs (oldest to newest) ---\n")
	if len(logs) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, entry := range logs {
			b.WriteString(formatLogLine(entry))
			b.WriteString("\n")
		}
	}

	res := ExportResult{
		SnapshotText: b.String(),
		ExportedAt:   now.Format(time.RFC3339),
	}

	if writeFile && status.LogDir != "" {
		if err := os.MkdirAll(status.LogDir, 0o755); err != nil {
			return res, fmt.Errorf("create export dir: %w", err)
		}
		filename := fmt.Sprintf("peerpolis-music-debug-snapshot-%s.txt", now.Format("20060102-150405"))
		exportPath := filepath.Join(status.LogDir, filename)
		if err := os.WriteFile(exportPath, []byte(res.SnapshotText), 0o600); err != nil {
			return res, fmt.Errorf("write debug snapshot: %w", err)
		}
		res.ExportPath = exportPath
	}

	return res, nil
}

// --- slog.Handler implementation ---

type slogHandler struct {
	mgr    *Manager
	attrs  []slog.Attr
	groups []string
}

func (h *slogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h == nil || h.mgr == nil {
		return false
	}
	if h.mgr.IsEnabled() {
		return true
	}
	if level >= slog.LevelInfo {
		return true
	}
	if h.mgr.extraHandler != nil {
		return h.mgr.extraHandler.Enabled(ctx, level)
	}
	return false
}

func (h *slogHandler) Handle(ctx context.Context, rec slog.Record) error {
	if h == nil || h.mgr == nil {
		return nil
	}

	attrsMap := make(map[string]any)
	redactedRec := slog.NewRecord(rec.Time, rec.Level, SanitizeText(rec.Message), rec.PC)
	prefix := ""
	if len(h.groups) > 0 {
		prefix = strings.Join(h.groups, ".") + "."
	}

	collectAttr := func(a slog.Attr) {
		a.Value = a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			return
		}
		fullKey := prefix + a.Key
		sanitizedAttr := sanitizeSlogAttr(a)
		redactedRec.AddAttrs(sanitizedAttr)
		attrsMap[fullKey] = slogValueToAny(sanitizedAttr.Value)
	}

	for _, a := range h.attrs {
		collectAttr(a)
	}
	rec.Attrs(func(a slog.Attr) bool {
		collectAttr(a)
		return true
	})

	var explicitComp string
	if c, ok := attrsMap["component"].(string); ok {
		explicitComp = c
	}

	ts := rec.Time
	if ts.IsZero() {
		ts = time.Now().UTC()
	} else {
		ts = ts.UTC()
	}

	entry := LogEntry{
		Timestamp: ts.Format(time.RFC3339Nano),
		Level:     slogLevelString(rec.Level),
		Source:    "go",
		Component: inferComponent(explicitComp, "go", redactedRec.Message, attrsMap),
		Message:   redactedRec.Message,
	}
	if len(attrsMap) > 0 {
		entry.Attrs = attrsMap
	}

	line := formatLogLine(entry)
	isDebugMode := h.mgr.IsEnabled()

	h.mgr.mu.Lock()
	if isDebugMode || rec.Level >= slog.LevelInfo {
		h.mgr.appendLogEntryLocked(entry)
	}
	if isDebugMode {
		h.mgr.writeLineToFileLocked(line)
	}
	if h.mgr.stderr != nil && h.mgr.extraHandler == nil && (isDebugMode || rec.Level >= slog.LevelInfo) {
		_, _ = io.WriteString(h.mgr.stderr, line+"\n")
	}
	extra := h.mgr.extraHandler
	if isDebugMode {
		h.mgr.scheduleNotifyLocked()
	}
	h.mgr.mu.Unlock()

	if extra != nil && extra.Enabled(ctx, rec.Level) {
		_ = extra.Handle(ctx, redactedRec)
	}
	return nil
}

func (h *slogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	nextAttrs := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	nextAttrs = append(nextAttrs, h.attrs...)
	nextAttrs = append(nextAttrs, attrs...)
	return &slogHandler{
		mgr:    h.mgr,
		attrs:  nextAttrs,
		groups: append([]string(nil), h.groups...),
	}
}

func (h *slogHandler) WithGroup(name string) slog.Handler {
	if strings.TrimSpace(name) == "" {
		return h
	}
	nextGroups := append(append([]string(nil), h.groups...), name)
	return &slogHandler{
		mgr:    h.mgr,
		attrs:  append([]slog.Attr(nil), h.attrs...),
		groups: nextGroups,
	}
}

func sanitizeSlogAttr(a slog.Attr) slog.Attr {
	if IsSensitiveKey(a.Key) {
		if a.Value.Kind() == slog.KindString && strings.TrimSpace(a.Value.String()) == "" {
			return slog.String(a.Key, "")
		}
		return slog.String(a.Key, RedactedPlaceholder)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, SanitizeText(a.Value.String()))
	case slog.KindGroup:
		group := a.Value.Group()
		cleaned := make([]any, 0, len(group))
		for _, ga := range group {
			cleaned = append(cleaned, sanitizeSlogAttr(ga))
		}
		return slog.Group(a.Key, cleaned...)
	case slog.KindAny:
		if errVal, ok := a.Value.Any().(error); ok && errVal != nil {
			return slog.String(a.Key, SanitizeText(errVal.Error()))
		}
		return slog.Any(a.Key, SanitizeAny(a.Value.Any()))
	default:
		return a
	}
}

func slogValueToAny(v slog.Value) any {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindBool:
		return v.Bool()
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindGroup:
		m := make(map[string]any, len(v.Group()))
		for _, a := range v.Group() {
			m[a.Key] = slogValueToAny(a.Value)
		}
		return m
	default:
		return v.Any()
	}
}

func sanitizeTrace(tr ResolverTrace) ResolverTrace {
	tr.FinalError = SanitizeText(tr.FinalError)
	if len(tr.QuerySteps) > 0 {
		steps := make([]ResolverQueryStep, len(tr.QuerySteps))
		copy(steps, tr.QuerySteps)
		for i := range steps {
			steps[i].URL = SanitizeURL(steps[i].URL)
			steps[i].Error = SanitizeText(steps[i].Error)
		}
		tr.QuerySteps = steps
	}
	if len(tr.OpenAttempts) > 0 {
		attempts := make([]OpenAttemptTrace, len(tr.OpenAttempts))
		copy(attempts, tr.OpenAttempts)
		for i := range attempts {
			attempts[i].MagnetSummary = SanitizeText(attempts[i].MagnetSummary)
			attempts[i].StreamURL = SanitizeURL(attempts[i].StreamURL)
			attempts[i].Error = SanitizeText(attempts[i].Error)
		}
		tr.OpenAttempts = attempts
	}
	return tr
}

func slogLevelString(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "DEBUG"
	case level < slog.LevelWarn:
		return "INFO"
	case level < slog.LevelError:
		return "WARN"
	default:
		return "ERROR"
	}
}

func normalizeLevel(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "DEBUG", "TRACE":
		return "DEBUG"
	case "WARN", "WARNING":
		return "WARN"
	case "ERROR", "ERR", "CRITICAL", "FATAL":
		return "ERROR"
	default:
		return "INFO"
	}
}

func inferComponent(explicit, source, msg string, attrs map[string]any) string {
	if c := strings.TrimSpace(explicit); c != "" {
		switch strings.ToLower(c) {
		case "resolver", "resolvers", "torznab", "addon", "addons":
			return "Resolver"
		case "daemon", "peerpolisd", "grpc":
			return "Daemon"
		case "metadata", "catalog", "musicbrainz", "artwork", "lyrics":
			return "Metadata"
		case "audio", "mpv", "qtmultimedia", "playback":
			return "Audio"
		case "qml", "qt", "qml/qt", "ui", "bridge":
			return "QML/Qt"
		default:
			return c
		}
	}
	src := strings.ToLower(strings.TrimSpace(source))
	if src == "audio" {
		return "Audio"
	}
	if src == "qt" || src == "qml" {
		return "QML/Qt"
	}
	lowerMsg := strings.ToLower(msg)
	if strings.Contains(lowerMsg, "torznab") || strings.Contains(lowerMsg, "resolver") || strings.Contains(lowerMsg, "candidate") || strings.Contains(lowerMsg, "addon") || strings.Contains(lowerMsg, "stream") {
		return "Resolver"
	}
	if strings.Contains(lowerMsg, "daemon") || strings.Contains(lowerMsg, "peerpolisd") || strings.Contains(lowerMsg, "grpc") {
		return "Daemon"
	}
	if strings.Contains(lowerMsg, "metadata") || strings.Contains(lowerMsg, "musicbrainz") || strings.Contains(lowerMsg, "artwork") || strings.Contains(lowerMsg, "lyrics") || strings.Contains(lowerMsg, "catalog") {
		return "Metadata"
	}
	if strings.Contains(lowerMsg, "mpv") || strings.Contains(lowerMsg, "audio") || strings.Contains(lowerMsg, "playback") {
		return "Audio"
	}
	if attrs != nil {
		if _, ok := attrs["addon"]; ok {
			return "Resolver"
		}
		if _, ok := attrs["addr"]; ok {
			return "Daemon"
		}
	}
	return "App"
}

func componentMatchesFilter(component, source, filterLower string) bool {
	compLower := strings.ToLower(strings.TrimSpace(component))
	if compLower == filterLower {
		return true
	}
	if filterLower == "qml/qt" && (compLower == "qml/qt" || strings.EqualFold(source, "qt") || strings.EqualFold(source, "qml")) {
		return true
	}
	return strings.Contains(compLower, filterLower)
}

func formatLogLine(e LogEntry) string {
	var b strings.Builder
	b.WriteString(e.Timestamp)
	b.WriteString(" [")
	b.WriteString(e.Level)
	b.WriteString("] [")
	b.WriteString(e.Source)
	if e.Component != "" {
		b.WriteByte('/')
		b.WriteString(e.Component)
	}
	b.WriteString("] ")
	b.WriteString(e.Message)
	if len(e.Attrs) > 0 {
		b.WriteByte(' ')
		b.WriteString(formatAttrs(e.Attrs))
	}
	return b.String()
}

func formatAttrs(attrs map[string]any) string {
	if len(attrs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, attrs[k]))
	}
	return strings.Join(parts, " ")
}
