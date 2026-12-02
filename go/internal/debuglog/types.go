package debuglog

// LogEntry represents a single unified log line captured from Go slog or the Qt/QML UI.
type LogEntry struct {
	Seq       int64          `json:"seq"`
	Timestamp string         `json:"timestamp"`
	Level     string         `json:"level"`
	Source    string         `json:"source"`
	Component string         `json:"component"`
	Message   string         `json:"message"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

// CommandTrace captures a single UI -> Go CoreBridge JSON command invocation.
type CommandTrace struct {
	Seq             int64  `json:"seq"`
	Timestamp       string `json:"timestamp"`
	Command         string `json:"command"`
	DurationMS      int64  `json:"duration_ms"`
	OK              bool   `json:"ok"`
	Error           string `json:"error,omitempty"`
	RequestSummary  string `json:"request_summary,omitempty"`
	ResponseSummary string `json:"response_summary,omitempty"`
}

// ResolverQueryStep records one HTTP query executed by a resolver/addon (e.g., Torznab).
type ResolverQueryStep struct {
	AddonID        string   `json:"addon_id,omitempty"`
	AddonName      string   `json:"addon_name"`
	QueryLabel     string   `json:"query_label"`
	URL            string   `json:"url"`
	HTTPStatus     int      `json:"http_status"`
	RawItems       int      `json:"raw_items"`
	KeptItems      int      `json:"kept_items"`
	DiscardedItems int      `json:"discarded_items"`
	DiscardSamples []string `json:"discard_samples,omitempty"`
	DLFetched      int      `json:"dl_fetched,omitempty"`
	DLFailed       int      `json:"dl_failed,omitempty"`
	DurationMS     int64    `json:"duration_ms"`
	Error          string   `json:"error,omitempty"`
}

// TrackMatchScore captures a candidate audio file score produced by TrackMatcher.
type TrackMatchScore struct {
	FileIndex int     `json:"file_index"`
	Path      string  `json:"path"`
	Score     float64 `json:"score"`
	SizeBytes int64   `json:"size_bytes,omitempty"`
	Format    string  `json:"format,omitempty"`
}

// OpenAttemptTrace records one stream opening attempt (inspect -> match -> open).
type OpenAttemptTrace struct {
	Attempt         int               `json:"attempt"`
	AddonName       string            `json:"addon_name,omitempty"`
	ReleaseTitle    string            `json:"release_title"`
	Tier            string            `json:"tier"`
	RelevanceTier   int               `json:"relevance_tier,omitempty"`
	RelevanceScore  int               `json:"relevance_score,omitempty"`
	RelevanceReason string            `json:"relevance_reason,omitempty"`
	MagnetSummary   string            `json:"magnet_summary,omitempty"`
	InspectFiles    int               `json:"inspect_files,omitempty"`
	InspectMS       int64             `json:"inspect_ms,omitempty"`
	TopMatches      []TrackMatchScore `json:"top_matches,omitempty"`
	SelectedFile    string            `json:"selected_file,omitempty"`
	OpenMS          int64             `json:"open_ms,omitempty"`
	StreamURL       string            `json:"stream_url,omitempty"`
	OK              bool              `json:"ok"`
	Error           string            `json:"error,omitempty"`
}

// ResolverTrace summarizes a full stream resolution and/or open pipeline execution.
type ResolverTrace struct {
	Seq                 int64               `json:"seq"`
	ID                  string              `json:"id"`
	Timestamp           string              `json:"timestamp"`
	TrackID             string              `json:"track_id,omitempty"`
	Artist              string              `json:"artist"`
	Album               string              `json:"album,omitempty"`
	Title               string              `json:"title"`
	DurationMS          int64               `json:"duration_ms,omitempty"`
	Trigger             string              `json:"trigger"`
	TotalDurationMS     int64               `json:"total_duration_ms"`
	QuerySteps          []ResolverQueryStep `json:"query_steps,omitempty"`
	KeptCandidates      int                 `json:"kept_candidates"`
	DiscardedCandidates int                 `json:"discarded_candidates"`
	DiscardSamples      []string            `json:"discard_samples,omitempty"`
	TopCandidates       []string            `json:"top_candidates,omitempty"`
	OpenAttempts        []OpenAttemptTrace  `json:"open_attempts,omitempty"`
	FinalOutcome        string              `json:"final_outcome"`
	FinalError          string              `json:"final_error,omitempty"`
}

// Status reports the live state of Debug Mode, the log file, and ring buffers.
type Status struct {
	Enabled          bool   `json:"enabled"`
	LogFilePath      string `json:"log_file_path"`
	LogDir           string `json:"log_dir"`
	LogFileSizeBytes int64  `json:"log_file_size_bytes"`
	MaxFileSizeBytes int64  `json:"max_file_size_bytes"`
	LogCount         int    `json:"log_count"`
	CommandCount     int    `json:"command_count"`
	TraceCount       int    `json:"trace_count"`
}

// LogFilter controls filtering when querying captured log entries.
type LogFilter struct {
	Level     string `json:"level,omitempty"`
	Component string `json:"component,omitempty"`
	Search    string `json:"search,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// ExportResult holds a redacted diagnostic snapshot and optional saved file path.
type ExportResult struct {
	SnapshotText string `json:"snapshot_text"`
	ExportPath   string `json:"export_path,omitempty"`
	ExportedAt   string `json:"exported_at"`
}
