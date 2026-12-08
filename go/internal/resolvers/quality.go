package resolvers

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// AudioQualityInfo captures technical audio telemetry from either probed
// file/stream headers (Probed == true) or release-title/tag hints (Probed == false).
type AudioQualityInfo struct {
	Codec        string
	BitrateKbps  int
	SampleRateHz int
	BitDepth     int
	Channels     int
	Probed       bool
}

var (
	reSampleRateKHz   = regexp.MustCompile(`(?i)\b(44\.1|48|88\.2|96|176\.4|192)\s*k(?:hz)?\b`)
	reSampleRateHz    = regexp.MustCompile(`(?i)\b(44100|48000|88200|96000|176400|192000)\s*hz\b`)
	reBitDepthToken   = regexp.MustCompile(`(?i)\b(16|24|32)\s*-?\s*bit(?:s)?\b`)
	reSlashHiRes      = regexp.MustCompile(`(?i)\b(16|24|32)\s*[/\-]\s*(44\.1|48|88\.2|96|176\.4|192)(?:\s*k(?:hz)?)?\b`)
	reExplicitBitrate = regexp.MustCompile(`(?i)\b(\d{2,4})\s*kbps\b`)
)

// ParseQualityHintsFromText extracts codec, bitrate, sample rate, bit depth,
// and channel hints from release titles, file names, or addon labels.
func ParseQualityHintsFromText(text string) AudioQualityInfo {
	var info AudioQualityInfo
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return info
	}

	codec, bitrate := inferCodecAndBitrateFromText(text)
	info.Codec = codec
	info.BitrateKbps = bitrate

	if info.BitrateKbps == 0 {
		if m := reExplicitBitrate.FindStringSubmatch(lower); len(m) == 2 {
			if v, err := strconv.Atoi(m[1]); err == nil && v > 0 && v <= 10000 {
				info.BitrateKbps = v
			}
		}
	}

	if m := reSlashHiRes.FindStringSubmatch(lower); len(m) == 3 {
		if bd, err := strconv.Atoi(m[1]); err == nil && isValidBitDepth(bd) {
			info.BitDepth = bd
		}
		if sr := parseKHzString(m[2]); sr > 0 {
			info.SampleRateHz = sr
		}
	}
	if info.BitDepth == 0 {
		if m := reBitDepthToken.FindStringSubmatch(lower); len(m) == 2 {
			if bd, err := strconv.Atoi(m[1]); err == nil && isValidBitDepth(bd) {
				info.BitDepth = bd
			}
		}
	}
	if info.SampleRateHz == 0 {
		if m := reSampleRateHz.FindStringSubmatch(lower); len(m) == 2 {
			info.SampleRateHz, _ = strconv.Atoi(m[1])
		} else if m := reSampleRateKHz.FindStringSubmatch(lower); len(m) == 2 {
			info.SampleRateHz = parseKHzString(m[1])
		}
	}

	switch {
	case strings.Contains(lower, "7.1"):
		info.Channels = 8
	case strings.Contains(lower, "5.1"):
		info.Channels = 6
	case strings.Contains(lower, "mono"):
		info.Channels = 1
	case strings.Contains(lower, "stereo"):
		info.Channels = 2
	}

	return info
}

func isValidBitDepth(bd int) bool {
	return bd == 8 || bd == 16 || bd == 24 || bd == 32
}

func parseKHzString(raw string) int {
	switch strings.TrimSpace(raw) {
	case "44.1":
		return 44100
	case "48":
		return 48000
	case "88.2":
		return 88200
	case "96":
		return 96000
	case "176.4":
		return 176400
	case "192":
		return 192000
	default:
		f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || f <= 0 {
			return 0
		}
		return int(f*1000 + 0.5)
	}
}

// ProbeLocalAudioFile inspects the header of a local audio file on disk
// (pure Go, no CGo/external binary) to populate codec, bitrate, sample rate,
// bit depth, and channels when available.
func ProbeLocalAudioFile(absPath string) AudioQualityInfo {
	var info AudioQualityInfo
	hint := ParseQualityHintsFromText(filepath.Base(absPath))

	f, err := os.Open(absPath)
	if err != nil {
		return hint
	}
	defer f.Close()

	st, statErr := f.Stat()
	var fileSize int64
	if statErr == nil {
		fileSize = st.Size()
	}

	buf := make([]byte, 8192)
	n, _ := io.ReadFull(f, buf)
	if n < 0 {
		n = 0
	}
	head := buf[:n]

	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(absPath), "."))
	switch {
	case len(head) >= 42 && string(head[:4]) == "fLaC":
		info = probeFLACHeader(head, fileSize)
	case len(head) >= 36 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		info = probeWAVHeader(head, fileSize)
	case len(head) >= 32 && string(head[:4]) == "OggS":
		info = probeOggHeader(head, ext)
	case ext == "mp3" || hasID3OrSyncHeader(head):
		info = probeMP3Header(head, fileSize)
	}

	if info.Codec == "" {
		info.Codec = hint.Codec
		if info.Codec == "" && ext != "" {
			switch ext {
			case "flac", "wav", "mp3", "opus", "ogg", "m4a", "aac", "alac":
				info.Codec = strings.ToUpper(ext)
			}
		}
	}
	if info.BitrateKbps == 0 {
		info.BitrateKbps = hint.BitrateKbps
	}
	if info.SampleRateHz == 0 {
		info.SampleRateHz = hint.SampleRateHz
	}
	if info.BitDepth == 0 {
		info.BitDepth = hint.BitDepth
	}
	if info.Channels == 0 {
		info.Channels = hint.Channels
	}
	return info
}

func probeFLACHeader(head []byte, fileSize int64) AudioQualityInfo {
	info := AudioQualityInfo{Codec: "FLAC"}
	pos := 4
	for pos+4 <= len(head) {
		hdr := head[pos]
		blockType := hdr & 0x7f
		isLast := (hdr & 0x80) != 0
		blockLen := int(head[pos+1])<<16 | int(head[pos+2])<<8 | int(head[pos+3])
		pos += 4
		if blockLen < 0 || pos+blockLen > len(head) {
			break
		}
		if blockType == 0 && blockLen >= 18 {
			b := head[pos : pos+18]
			sampleRate := int(b[10])<<12 | int(b[11])<<4 | int(b[12]>>4)
			channels := int((b[12]>>1)&0x07) + 1
			bps := int((b[12]&0x01)<<4|(b[13]>>4)) + 1
			totalSamples := uint64(b[13]&0x0f)<<32 |
				uint64(b[14])<<24 | uint64(b[15])<<16 | uint64(b[16])<<8 | uint64(b[17])
			if sampleRate > 0 {
				info.SampleRateHz = sampleRate
				info.Probed = true
			}
			if channels > 0 {
				info.Channels = channels
			}
			if bps > 0 {
				info.BitDepth = bps
				info.Probed = true
			}
			if fileSize > 0 && sampleRate > 0 && totalSamples > 0 {
				durSec := float64(totalSamples) / float64(sampleRate)
				if durSec > 0.1 {
					info.BitrateKbps = int(float64(fileSize)*8.0/1000.0/durSec + 0.5)
				}
			}
			break
		}
		pos += blockLen
		if isLast {
			break
		}
	}
	return info
}

func probeWAVHeader(head []byte, fileSize int64) AudioQualityInfo {
	info := AudioQualityInfo{Codec: "WAV"}
	pos := 12
	for pos+8 <= len(head) {
		chunkID := string(head[pos : pos+4])
		chunkSize := int(binary.LittleEndian.Uint32(head[pos+4 : pos+8]))
		pos += 8
		if chunkSize < 0 || pos+chunkSize > len(head) {
			break
		}
		if chunkID == "fmt " && chunkSize >= 16 {
			channels := int(binary.LittleEndian.Uint16(head[pos+2 : pos+4]))
			sampleRate := int(binary.LittleEndian.Uint32(head[pos+4 : pos+8]))
			byteRate := int(binary.LittleEndian.Uint32(head[pos+8 : pos+12]))
			bps := int(binary.LittleEndian.Uint16(head[pos+14 : pos+16]))
			if sampleRate > 0 {
				info.SampleRateHz = sampleRate
				info.Probed = true
			}
			if channels > 0 {
				info.Channels = channels
			}
			if bps > 0 {
				info.BitDepth = bps
				info.Probed = true
			}
			if byteRate > 0 {
				info.BitrateKbps = (byteRate * 8) / 1000
			} else if fileSize > 0 && sampleRate > 0 && channels > 0 && bps > 0 {
				info.BitrateKbps = (sampleRate * channels * bps) / 1000
			}
			break
		}
		pos += chunkSize
		if chunkSize%2 == 1 {
			pos++
		}
	}
	return info
}

func probeOggHeader(head []byte, ext string) AudioQualityInfo {
	info := AudioQualityInfo{}
	for i := 0; i+16 < len(head); i++ {
		if i+8 <= len(head) && string(head[i:i+8]) == "OpusHead" && i+16 <= len(head) {
			info.Codec = "OPUS"
			info.Channels = int(head[i+9])
			// RFC 7845: Opus always decodes natively at 48 kHz.
			info.SampleRateHz = 48000
			info.Probed = true
			return info
		}
		if i+29 <= len(head) && head[i] == 0x01 && string(head[i+1:i+7]) == "vorbis" {
			info.Codec = "OGG"
			info.Channels = int(head[i+11])
			info.SampleRateHz = int(binary.LittleEndian.Uint32(head[i+12 : i+16]))
			brNom := int32(binary.LittleEndian.Uint32(head[i+20 : i+24]))
			if brNom > 0 {
				info.BitrateKbps = int(brNom / 1000)
			}
			if info.SampleRateHz > 0 {
				info.Probed = true
			}
			return info
		}
	}
	if ext == "opus" {
		info.Codec = "OPUS"
	} else {
		info.Codec = "OGG"
	}
	return info
}

func hasID3OrSyncHeader(head []byte) bool {
	if len(head) >= 3 && string(head[:3]) == "ID3" {
		return true
	}
	return len(head) >= 2 && head[0] == 0xff && (head[1]&0xe0) == 0xe0
}

func probeMP3Header(head []byte, _ int64) AudioQualityInfo {
	info := AudioQualityInfo{Codec: "MP3"}
	offset := 0
	if len(head) >= 10 && string(head[:3]) == "ID3" {
		size := (int(head[6]&0x7f) << 21) | (int(head[7]&0x7f) << 14) | (int(head[8]&0x7f) << 7) | int(head[9]&0x7f)
		offset = 10 + size
		if offset >= len(head) {
			return info
		}
	}
	bitrateTableV1L3 := []int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	sampleTableV1 := []int{44100, 48000, 32000, 0}
	for i := offset; i+4 <= len(head); i++ {
		if head[i] != 0xff || (head[i+1]&0xe0) != 0xe0 {
			continue
		}
		ver := (head[i+1] >> 3) & 0x03
		layer := (head[i+1] >> 1) & 0x03
		if ver == 1 || layer != 1 {
			continue
		}
		brIdx := (head[i+2] >> 4) & 0x0f
		srIdx := (head[i+2] >> 2) & 0x03
		if brIdx == 0 || brIdx == 15 || srIdx == 3 {
			continue
		}
		sr := sampleTableV1[srIdx]
		if ver == 2 {
			sr /= 2
		} else if ver == 0 {
			sr /= 4
		}
		br := bitrateTableV1L3[brIdx]
		chMode := (head[i+3] >> 6) & 0x03
		ch := 2
		if chMode == 3 {
			ch = 1
		}
		if sr > 0 {
			info.SampleRateHz = sr
			info.BitrateKbps = br
			info.Channels = ch
			info.Probed = true
		}
		return info
	}
	return info
}

func applyAudioQuality(c *StreamCandidate, q AudioQualityInfo) {
	if c == nil {
		return
	}
	if q.Codec != "" && (c.Codec == "" || (q.Probed && !c.QualityProbed)) {
		c.Codec = strings.ToUpper(strings.TrimSpace(q.Codec))
	}
	if q.BitrateKbps > 0 && (c.BitrateKbps == 0 || (q.Probed && !c.QualityProbed)) {
		c.BitrateKbps = q.BitrateKbps
	}
	if q.SampleRateHz > 0 && (c.SampleRateHz == 0 || (q.Probed && !c.QualityProbed)) {
		c.SampleRateHz = q.SampleRateHz
	}
	if q.BitDepth > 0 && (c.BitDepth == 0 || (q.Probed && !c.QualityProbed)) {
		c.BitDepth = q.BitDepth
	}
	if q.Channels > 0 && (c.Channels == 0 || (q.Probed && !c.QualityProbed)) {
		c.Channels = q.Channels
	}
	if q.Probed {
		c.QualityProbed = true
	}
}

func copyMissingCandidateQuality(dst, src *StreamCandidate) {
	if dst == nil || src == nil {
		return
	}
	if dst.Codec == "" {
		dst.Codec = src.Codec
	}
	if dst.BitrateKbps == 0 {
		dst.BitrateKbps = src.BitrateKbps
	}
	if dst.SampleRateHz == 0 {
		dst.SampleRateHz = src.SampleRateHz
	}
	if dst.BitDepth == 0 {
		dst.BitDepth = src.BitDepth
	}
	if dst.Channels == 0 {
		dst.Channels = src.Channels
	}
	if src.QualityProbed {
		dst.QualityProbed = true
	}
}
