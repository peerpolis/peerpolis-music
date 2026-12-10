package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// FFmpegLoudnessProbe reads tags through ffprobe and measures EBU R128 through
// ffmpeg. Both binaries are optional; absence degrades to tags-only or a no-op
// and never affects playback or library writes.
type FFmpegLoudnessProbe struct {
	FFmpegPath  string
	FFprobePath string
}

// NewFFmpegLoudnessProbe discovers ffmpeg/ffprobe on PATH.
func NewFFmpegLoudnessProbe() *FFmpegLoudnessProbe {
	ffmpegPath, _ := exec.LookPath("ffmpeg")
	ffprobePath, _ := exec.LookPath("ffprobe")
	return &FFmpegLoudnessProbe{FFmpegPath: ffmpegPath, FFprobePath: ffprobePath}
}

// Available reports whether EBU R128 measurement is possible.
func (p *FFmpegLoudnessProbe) Available() bool {
	return p != nil && strings.TrimSpace(p.FFmpegPath) != ""
}

// ReadTags returns the format/stream tags reported by ffprobe. When ffprobe is
// absent it returns no tags and no error so an ffmpeg-only host can still
// measure loudness.
func (p *FFmpegLoudnessProbe) ReadTags(ctx context.Context, absPath string) (map[string]string, error) {
	if p == nil || strings.TrimSpace(p.FFprobePath) == "" {
		return nil, nil
	}
	path, err := validateLoudnessPath(absPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, p.FFprobePath,
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"-protocol_whitelist", "file",
		path,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read local loudness tags: %w", err)
	}
	return parseFFprobeTags(out)
}

// MeasureEBUR128 runs ffmpeg's ebur128 filter and parses its summary.
func (p *FFmpegLoudnessProbe) MeasureEBUR128(ctx context.Context, absPath string) (LoudnessMeasurement, error) {
	if p == nil || strings.TrimSpace(p.FFmpegPath) == "" {
		return LoudnessMeasurement{}, ErrLoudnessProbeUnavailable
	}
	path, err := validateLoudnessPath(absPath)
	if err != nil {
		return LoudnessMeasurement{}, err
	}
	cmd := exec.CommandContext(ctx, p.FFmpegPath,
		"-nostdin",
		"-hide_banner",
		"-v", "info",
		"-nostats",
		"-protocol_whitelist", "file",
		"-i", path,
		"-filter_complex", "ebur128=peak=true",
		"-f", "null",
		"-",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return LoudnessMeasurement{}, fmt.Errorf("measure local loudness: %w", err)
	}
	return parseFFmpegEBUR128Output(string(out))
}

type ffprobeDocument struct {
	Format struct {
		Tags map[string]string `json:"tags"`
	} `json:"format"`
	Streams []struct {
		Tags map[string]string `json:"tags"`
	} `json:"streams"`
}

func parseFFprobeTags(raw []byte) (map[string]string, error) {
	var doc ffprobeDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse local loudness tags: %w", err)
	}
	out := make(map[string]string, len(doc.Format.Tags))
	for _, stream := range doc.Streams {
		for k, v := range stream.Tags {
			if _, exists := out[k]; !exists {
				out[k] = v
			}
		}
	}
	for k, v := range doc.Format.Tags {
		out[k] = v
	}
	return out, nil
}

var (
	ffmpegIntegratedRE = regexp.MustCompile(`(?m)^\s*I:\s*(-?(?:[0-9]+(?:\.[0-9]+)?|inf))\s+LUFS\s*$`)
	ffmpegPeakRE       = regexp.MustCompile(`(?m)^\s*Peak:\s*(-?(?:[0-9]+(?:\.[0-9]+)?|inf))\s+dBFS\s*$`)
)

func parseFFmpegEBUR128Output(output string) (LoudnessMeasurement, error) {
	summaryAt := strings.LastIndex(output, "Integrated loudness:")
	if summaryAt < 0 {
		return LoudnessMeasurement{}, errors.New("local loudness output did not include integrated loudness")
	}
	summary := output[summaryAt:]
	integratedMatches := ffmpegIntegratedRE.FindAllStringSubmatch(summary, -1)
	if len(integratedMatches) == 0 {
		return LoudnessMeasurement{}, errors.New("local loudness output did not include integrated loudness")
	}
	rawIntegrated := strings.ToLower(strings.TrimSpace(integratedMatches[len(integratedMatches)-1][1]))
	integrated := math.Inf(-1)
	if rawIntegrated != "-inf" && rawIntegrated != "inf" {
		parsed, parseErr := strconv.ParseFloat(rawIntegrated, 64)
		if parseErr != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return LoudnessMeasurement{}, errors.New("local loudness output contained an invalid integrated value")
		}
		integrated = parsed
	}
	measurement := LoudnessMeasurement{IntegratedLUFS: integrated}
	peakMatches := ffmpegPeakRE.FindAllStringSubmatch(summary, -1)
	if len(peakMatches) > 0 {
		rawPeak := strings.ToLower(strings.TrimSpace(peakMatches[len(peakMatches)-1][1]))
		if rawPeak != "-inf" && rawPeak != "inf" {
			peak, peakErr := strconv.ParseFloat(rawPeak, 64)
			if peakErr == nil && !math.IsNaN(peak) && !math.IsInf(peak, 0) {
				measurement.TruePeakDBFS = peak
				measurement.HasTruePeak = true
			}
		}
	}
	return measurement, nil
}

func validateLoudnessPath(absPath string) (string, error) {
	path := strings.TrimSpace(absPath)
	if path == "" || strings.Contains(path, "://") || !filepath.IsAbs(path) {
		return "", errors.New("local loudness probe requires an absolute local path")
	}
	if !isSupportedLoudnessPath(path) {
		return "", errors.New("local loudness probe requires a supported audio file")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("local loudness probe requires a readable regular file")
	}
	return filepath.Clean(path), nil
}
