package library

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 89: download provenance preservation, availability/origin
// separation, and probed audio quality persistence on offline_pins.

// OfflinePinProvenance is the sanitized display-only provenance stored for one
// offline pin. It never carries URLs, filesystem paths, magnets, trackers,
// passkeys, tokens, or raw logs.
type OfflinePinProvenance struct {
	ProviderKind   string
	ProviderName   string
	Delivery       string
	DebridProvider string
	SourceLabel    string
	ReleaseTitle   string
	GroupName      string
	InfoHash       string
}

// OfflineAudioQuality is the probed or daemon-reported audio quality of a pin.
type OfflineAudioQuality struct {
	Codec        string
	BitrateKbps  int
	SampleRateHz int
	BitDepth     int
	Channels     int
	Probed       bool
}

// DaemonLibraryProvenance is the daemon-reported provenance/quality/seeding
// snapshot used by the idempotent startup backfill.
type DaemonLibraryProvenance struct {
	Provenance     OfflinePinProvenance
	Quality        OfflineAudioQuality
	SeedingActive  bool
	UploadedBytes  uint64
	SeedLinksCount uint32
}

var allowedOfflineProviderKinds = map[string]bool{
	"peerpolis":         true,
	"torznab":           true,
	"debrid":            true,
	"archive_org":       true,
	"youtube_music":     true,
	"http_addon":        true,
	"subprocess_plugin": true,
	"local":             true,
}

var allowedOfflineDeliveries = map[string]bool{
	"peerpolis":     true,
	"swarm":         true,
	"debrid":        true,
	"archive":       true,
	"youtube_music": true,
	"direct":        true,
}

var offlineLosslessCodecs = map[string]bool{
	"FLAC": true,
	"ALAC": true,
	"WAV":  true,
	"AIFF": true,
	"WV":   true,
	"APE":  true,
	"PCM":  true,
	"DSD":  true,
}

var genericProvenanceNames = map[string]bool{
	"":                               true,
	"offline pin":                    true,
	"offline pinned":                 true,
	"offline library":                true,
	"daemon library":                 true,
	"local library":                  true,
	"local library (origin unknown)": true,
	"local":                          true,
	"external":                       true,
	"private group":                  true,
	"public group":                   true,
	"local / pool":                   true,
	"album download":                 true,
}

// IsGenericProvenanceName reports whether raw is only a storage/tier label
// rather than a real provider name.
func IsGenericProvenanceName(raw string) bool {
	return genericProvenanceNames[strings.ToLower(strings.TrimSpace(raw))]
}

// NormalizeOfflineProviderKind normalizes a provider kind to the closed
// vocabulary, mapping the legacy origin names onto it.
func NormalizeOfflineProviderKind(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "archive", "archive.org", "archive_org":
		return "archive_org"
	case "youtube", "youtube_music", "youtube music":
		return "youtube_music"
	case "external", "torrent", "swarm", "torznab", "bittorrent":
		return "torznab"
	case "peerpolis", "group", "public_group", "private_group":
		return "peerpolis"
	case "debrid":
		return "debrid"
	case "http_addon", "subprocess_plugin", "local":
		return v
	case "offline_pin", "daemon_library":
		// Legacy fallback kinds are not real providers; normalize to empty so
		// callers can decide on the honest "origin unknown" fallback.
		return ""
	default:
		if allowedOfflineProviderKinds[v] {
			return v
		}
		return ""
	}
}

// NormalizeOfflineDelivery normalizes a delivery mode to the closed vocabulary.
func NormalizeOfflineDelivery(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if allowedOfflineDeliveries[v] {
		return v
	}
	switch v {
	case "torrent", "external":
		return "swarm"
	case "archive.org":
		return "archive"
	case "youtube":
		return "youtube_music"
	case "group", "peerpolis_group", "public_group", "private_group":
		return "peerpolis"
	default:
		return ""
	}
}

func defaultOfflineDeliveryForKind(kind string) string {
	switch kind {
	case "peerpolis":
		return "peerpolis"
	case "torznab":
		return "swarm"
	case "debrid":
		return "debrid"
	case "archive_org":
		return "archive"
	case "youtube_music":
		return "youtube_music"
	case "local", "http_addon", "subprocess_plugin":
		return "direct"
	default:
		return ""
	}
}

func sanitizeProvenanceText(raw string, maxRunes int) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r < 0x20 || r == 0x7F || unicode.Is(unicode.Cf, r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	fields := strings.Fields(b.String())
	kept := make([]string, 0, len(fields))
	for _, tok := range fields {
		lower := strings.ToLower(tok)
		if strings.Contains(lower, "http://") || strings.Contains(lower, "https://") ||
			strings.Contains(lower, "magnet:") || strings.Contains(lower, "file://") ||
			strings.Contains(lower, "passkey=") || strings.Contains(lower, "apikey=") ||
			strings.Contains(lower, "token=") {
			continue
		}
		if strings.Contains(tok, "/home/") || strings.Contains(tok, "/Users/") ||
			strings.Contains(tok, "/tmp/") || strings.Contains(lower, `c:\`) ||
			strings.Contains(tok, `\\`) {
			continue
		}
		if idx := strings.IndexAny(tok, "?#"); idx >= 0 {
			tok = tok[:idx]
		}
		if idx := indexAnyFold(tok, "passkey=", "apikey=", "token="); idx >= 0 {
			tok = tok[:idx]
		}
		tok = strings.Trim(tok, "[](){}<>\"',;|")
		tok = strings.ReplaceAll(tok, "/", " ")
		tok = strings.ReplaceAll(tok, `\`, " ")
		for _, sub := range strings.Fields(tok) {
			if sub != "" {
				kept = append(kept, sub)
			}
		}
	}
	out := strings.Join(kept, " ")
	if maxRunes > 0 && utf8.RuneCountInString(out) > maxRunes {
		out = string([]rune(out)[:maxRunes])
	}
	return strings.TrimSpace(out)
}

func indexAnyFold(s string, needles ...string) int {
	best := -1
	for _, n := range needles {
		if n == "" {
			continue
		}
		for i := 0; i+len(n) <= len(s); i++ {
			if strings.EqualFold(s[i:i+len(n)], n) {
				if best < 0 || i < best {
					best = i
				}
				break
			}
		}
	}
	return best
}

func sanitizeProvenanceInfoHash(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if len(v) != 40 && len(v) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(v); err != nil {
		return ""
	}
	return v
}

// NormalizeOfflineProvenance sanitizes every field and drops generic tier
// labels from the provider name so they never replace a real provider.
func NormalizeOfflineProvenance(p OfflinePinProvenance) OfflinePinProvenance {
	kind := NormalizeOfflineProviderKind(p.ProviderKind)
	name := sanitizeProvenanceText(p.ProviderName, 128)
	if kind == "" && IsGenericProvenanceName(name) {
		name = ""
	}
	delivery := NormalizeOfflineDelivery(p.Delivery)
	if delivery == "" && kind != "" {
		delivery = defaultOfflineDeliveryForKind(kind)
	}
	debrid := sanitizeProvenanceText(p.DebridProvider, 64)
	label := sanitizeProvenanceText(p.SourceLabel, 128)
	if IsGenericProvenanceName(label) {
		label = ""
	}
	if label == "" {
		switch {
		case debrid != "":
			label = debrid
		case !IsGenericProvenanceName(name):
			label = name
		}
	}
	release := sanitizeProvenanceText(p.ReleaseTitle, 256)
	group := sanitizeProvenanceText(p.GroupName, 128)
	hash := sanitizeProvenanceInfoHash(p.InfoHash)
	return OfflinePinProvenance{
		ProviderKind:   kind,
		ProviderName:   name,
		Delivery:       delivery,
		DebridProvider: debrid,
		SourceLabel:    label,
		ReleaseTitle:   release,
		GroupName:      group,
		InfoHash:       hash,
	}
}

// NormalizeOfflineAudioQuality sanitizes a probed audio quality record.
func NormalizeOfflineAudioQuality(q OfflineAudioQuality) OfflineAudioQuality {
	codec := strings.ToUpper(strings.TrimSpace(q.Codec))
	if codec != "" {
		codec = strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return r
			}
			return -1
		}, codec)
		if len(codec) > 16 {
			codec = codec[:16]
		}
	}
	if q.BitrateKbps < 0 || q.BitrateKbps > 100000 {
		q.BitrateKbps = 0
	}
	if q.SampleRateHz < 0 || q.SampleRateHz > 1000000 {
		q.SampleRateHz = 0
	}
	if q.BitDepth < 0 || q.BitDepth > 128 {
		q.BitDepth = 0
	}
	if q.Channels < 0 || q.Channels > 64 {
		q.Channels = 0
	}
	q.Codec = codec
	return q
}

func normalizePinProvenanceFields(pin *OfflinePin) {
	if pin == nil {
		return
	}
	prov := NormalizeOfflineProvenance(OfflinePinProvenance{
		ProviderKind:   pin.OriginProviderKind,
		ProviderName:   pin.OriginProviderName,
		Delivery:       pin.OriginDelivery,
		DebridProvider: pin.OriginDebridProvider,
		SourceLabel:    pin.OriginSourceLabel,
		ReleaseTitle:   pin.OriginReleaseTitle,
		GroupName:      pin.OriginGroupName,
		InfoHash:       pin.OriginInfoHash,
	})
	q := NormalizeOfflineAudioQuality(OfflineAudioQuality{
		Codec:        pin.Codec,
		BitrateKbps:  pin.BitrateKbps,
		SampleRateHz: pin.SampleRateHz,
		BitDepth:     pin.BitDepth,
		Channels:     pin.Channels,
	})
	applyProvenanceToPin(pin, prov)
	pin.Codec = q.Codec
	pin.BitrateKbps = q.BitrateKbps
	pin.SampleRateHz = q.SampleRateHz
	pin.BitDepth = q.BitDepth
	pin.Channels = q.Channels
}

func applyProvenanceToPin(pin *OfflinePin, prov OfflinePinProvenance) {
	if pin == nil {
		return
	}
	pin.OriginProviderKind = prov.ProviderKind
	pin.OriginProviderName = prov.ProviderName
	pin.OriginDelivery = prov.Delivery
	pin.OriginDebridProvider = prov.DebridProvider
	pin.OriginSourceLabel = prov.SourceLabel
	pin.OriginReleaseTitle = prov.ReleaseTitle
	pin.OriginGroupName = prov.GroupName
	pin.OriginInfoHash = prov.InfoHash
}

func applyProvenanceToSource(src *OfflineResolvedSource, prov OfflinePinProvenance) {
	if src == nil {
		return
	}
	src.ProviderKind = prov.ProviderKind
	src.ProviderName = prov.ProviderName
	src.Delivery = prov.Delivery
	src.DebridProviderName = prov.DebridProvider
	if src.SourceLabel == "" {
		src.SourceLabel = prov.SourceLabel
	}
	if src.ReleaseTitle == "" {
		src.ReleaseTitle = prov.ReleaseTitle
	}
	if src.GroupName == "" {
		src.GroupName = prov.GroupName
	}
	if src.InfoHash == "" {
		src.InfoHash = prov.InfoHash
	}
}

// ProvenanceForOfflineSource derives sanitized provenance from a resolved
// source, filling known engine defaults when the opener only supplied locator
// metadata.
func ProvenanceForOfflineSource(src *OfflineResolvedSource) OfflinePinProvenance {
	if src == nil {
		return OfflinePinProvenance{}
	}
	kind := src.ProviderKind
	name := src.ProviderName
	delivery := src.Delivery
	debrid := src.DebridProviderName
	label := src.SourceLabel
	group := src.GroupName
	release := src.ReleaseTitle
	infoHash := src.InfoHash
	if infoHash == "" {
		infoHash = src.InfoHashV2Hex
	}
	switch {
	case strings.TrimSpace(src.YouTubeVideoID) != "" || strings.EqualFold(delivery, "youtube_music") ||
		strings.EqualFold(kind, "youtube_music"):
		kind = "youtube_music"
		delivery = "youtube_music"
		if IsGenericProvenanceName(name) {
			name = "YouTube Music"
		}
		if label == "" {
			label = name
		}
	case strings.EqualFold(delivery, "archive") || strings.EqualFold(kind, "archive_org"):
		kind = "archive_org"
		delivery = "archive"
		if IsGenericProvenanceName(name) {
			name = "Internet Archive"
		}
		if label == "" {
			label = name
		}
	case strings.EqualFold(delivery, "debrid") || strings.EqualFold(kind, "debrid") || debrid != "":
		kind = "debrid"
		delivery = "debrid"
		if IsGenericProvenanceName(name) && debrid != "" {
			name = debrid
		}
	}
	if strings.TrimSpace(label) == "" {
		label = name
	}
	return NormalizeOfflineProvenance(OfflinePinProvenance{
		ProviderKind:   kind,
		ProviderName:   name,
		Delivery:       delivery,
		DebridProvider: debrid,
		SourceLabel:    label,
		ReleaseTitle:   release,
		GroupName:      group,
		InfoHash:       infoHash,
	})
}

// QualityForOfflineSource projects source quality hints into the stored model.
func QualityForOfflineSource(src *OfflineResolvedSource) OfflineAudioQuality {
	if src == nil {
		return OfflineAudioQuality{}
	}
	return NormalizeOfflineAudioQuality(OfflineAudioQuality{
		Codec:        src.Codec,
		BitrateKbps:  src.BitrateKbps,
		SampleRateHz: src.SampleRateHz,
		BitDepth:     src.BitDepth,
		Channels:     src.Channels,
		Probed:       src.QualityProbed || src.BitrateKbps > 0 || src.SampleRateHz > 0 || src.BitDepth > 0,
	})
}

// SourceLabelForOfflineSource picks the most specific human source label.
func SourceLabelForOfflineSource(src *OfflineResolvedSource) string {
	if src == nil {
		return ""
	}
	prov := ProvenanceForOfflineSource(src)
	if !IsGenericProvenanceName(prov.ProviderName) {
		return prov.ProviderName
	}
	if prov.DebridProvider != "" {
		return prov.DebridProvider
	}
	if !IsGenericProvenanceName(prov.SourceLabel) {
		return prov.SourceLabel
	}
	return ""
}

// ValidateOfflineInfoHash returns the normalized 40/64-char hex hash, or "".
func ValidateOfflineInfoHash(raw string) string {
	return sanitizeProvenanceInfoHash(raw)
}

// ProvenanceFromOrigin maps a Core LibraryItemInfo.origin (or legacy origin
// string) onto the honest display provenance.
func ProvenanceFromOrigin(origin string) OfflinePinProvenance {
	switch strings.ToLower(strings.TrimSpace(origin)) {
	case "archive", "archive_org", "archive_org_item":
		return OfflinePinProvenance{ProviderKind: "archive_org", ProviderName: "Internet Archive", Delivery: "archive", SourceLabel: "Internet Archive"}
	case "youtube", "youtube_music":
		return OfflinePinProvenance{ProviderKind: "youtube_music", ProviderName: "YouTube Music", Delivery: "youtube_music", SourceLabel: "YouTube Music"}
	case "debrid":
		return OfflinePinProvenance{ProviderKind: "debrid", ProviderName: "Debrid", Delivery: "debrid", SourceLabel: "Debrid"}
	case "external", "torznab", "swarm":
		return OfflinePinProvenance{ProviderKind: "torznab", ProviderName: "BitTorrent", Delivery: "swarm", SourceLabel: "BitTorrent"}
	case "torrent", "peerpolis":
		return OfflinePinProvenance{ProviderKind: "peerpolis", ProviderName: "PeerPolis Group", Delivery: "peerpolis", SourceLabel: "PeerPolis Group"}
	case "legacy_import", "local":
		return OfflinePinProvenance{ProviderKind: "local", ProviderName: "Local Import", Delivery: "direct", SourceLabel: "Local Import"}
	default:
		return OfflinePinProvenance{}
	}
}

// ProvenanceFromProto maps Core M44 LibraryProvenanceHint plus the item origin
// (for pre-M44 daemons where the hint is absent) onto normalized provenance.
func ProvenanceFromProto(hint *pbv1.LibraryProvenanceHint, origin string) OfflinePinProvenance {
	if hint != nil {
		raw := OfflinePinProvenance{
			ProviderKind:   strings.TrimSpace(hint.GetProviderKind()),
			ProviderName:   strings.TrimSpace(hint.GetProviderName()),
			Delivery:       strings.TrimSpace(hint.GetDelivery()),
			DebridProvider: strings.TrimSpace(hint.GetDebridProvider()),
			ReleaseTitle:   strings.TrimSpace(hint.GetReleaseTitle()),
		}
		if raw.ProviderKind != "" || raw.ProviderName != "" || raw.DebridProvider != "" || raw.ReleaseTitle != "" {
			if raw.ProviderKind == "" {
				raw.ProviderKind = NormalizeOfflineProviderKind(ProvenanceFromOrigin(origin).ProviderKind)
			}
			if raw.ProviderName == "" {
				raw.ProviderName = ProvenanceFromOrigin(origin).ProviderName
			}
			return NormalizeOfflineProvenance(raw)
		}
	}
	return NormalizeOfflineProvenance(ProvenanceFromOrigin(origin))
}

// ProvenanceFromDaemonItem maps a LibraryItemInfo onto normalized provenance
// and quality. It is shared by the resolver, daemon pinner and backfill.
func ProvenanceFromDaemonItem(it *pbv1.LibraryItemInfo) DaemonLibraryProvenance {
	if it == nil {
		return DaemonLibraryProvenance{}
	}
	prov := ProvenanceFromProto(it.GetProvenance(), it.GetOrigin())
	if prov.ProviderKind == "" && prov.ProviderName == "" {
		prov = OfflinePinProvenance{}
	}
	return DaemonLibraryProvenance{
		Provenance: prov,
		Quality: NormalizeOfflineAudioQuality(OfflineAudioQuality{
			Codec:        it.GetCodec(),
			BitrateKbps:  int(it.GetBitrateKbps()),
			SampleRateHz: int(it.GetSampleRateHz()),
			BitDepth:     int(it.GetBitDepth()),
			Channels:     int(it.GetChannels()),
			Probed:       it.GetBitrateKbps() > 0 || it.GetSampleRateHz() > 0 || it.GetBitDepth() > 0 || strings.TrimSpace(it.GetCodec()) != "",
		}),
		SeedingActive:  it.GetSeedingActive(),
		UploadedBytes:  it.GetUploadedBytes(),
		SeedLinksCount: it.GetSeedLinksCount(),
	}
}

// IsLosslessCodec reports whether codec is in the lossless audio family.
func IsLosslessCodec(codec string) bool {
	return offlineLosslessCodecs[strings.ToUpper(strings.TrimSpace(codec))]
}

// MergeOfflineAudioQuality combines source-provided hints with probed headers;
// probed values always win when present.
func MergeOfflineAudioQuality(base, probed OfflineAudioQuality) OfflineAudioQuality {
	out := NormalizeOfflineAudioQuality(base)
	p := NormalizeOfflineAudioQuality(probed)
	if p.Codec != "" {
		out.Codec = p.Codec
	}
	if p.BitrateKbps > 0 {
		out.BitrateKbps = p.BitrateKbps
	}
	if p.SampleRateHz > 0 {
		out.SampleRateHz = p.SampleRateHz
	}
	if p.BitDepth > 0 {
		out.BitDepth = p.BitDepth
	}
	if p.Channels > 0 {
		out.Channels = p.Channels
	}
	out.Probed = out.Probed || p.Probed
	return out
}

// ProbeAudioFile inspects the header of a local audio file (pure Go) to
// populate codec, bitrate, sample rate, bit depth and channels.
func ProbeAudioFile(absPath string) OfflineAudioQuality {
	absPath = strings.TrimSpace(absPath)
	if absPath == "" {
		return OfflineAudioQuality{}
	}
	var info OfflineAudioQuality
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(absPath), "."))
	hint := offlineQualityHintFromText(filepath.Base(absPath))

	f, err := os.Open(absPath)
	if err != nil {
		info.Codec = hint.Codec
		return NormalizeOfflineAudioQuality(info)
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
	switch {
	case len(head) >= 42 && string(head[:4]) == "fLaC":
		info = probeOfflineFLACHeader(head, fileSize)
	case len(head) >= 36 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		info = probeOfflineWAVHeader(head, fileSize)
	case len(head) >= 32 && string(head[:4]) == "OggS":
		info = probeOfflineOggHeader(head, ext)
	case ext == "mp3" || offlineHasID3OrSyncHeader(head):
		info = probeOfflineMP3Header(head)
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
	return NormalizeOfflineAudioQuality(info)
}

var (
	reOfflineSampleRate = regexp.MustCompile(`(?i)\b(44\.1|48|88\.2|96|176\.4|192)\s*k(?:hz)?\b`)
	reOfflineBitrate    = regexp.MustCompile(`(?i)\b(\d{2,4})\s*kbps\b`)
	reOfflineBitDepth   = regexp.MustCompile(`(?i)\b(16|24|32)\s*-?\s*bit(?:s)?\b`)
)

func offlineQualityHintFromText(text string) OfflineAudioQuality {
	var q OfflineAudioQuality
	lower := strings.ToLower(text)
	for _, c := range []struct{ token, codec string }{
		{"flac", "FLAC"}, {"alac", "ALAC"}, {"wav", "WAV"}, {"aiff", "AIFF"},
		{"opus", "OPUS"}, {"ogg", "OGG"}, {"mp3", "MP3"}, {"m4a", "M4A"}, {"aac", "AAC"},
	} {
		if strings.Contains(lower, c.token) {
			q.Codec = c.codec
			break
		}
	}
	if m := reOfflineBitrate.FindStringSubmatch(lower); len(m) == 2 {
		if v, err := strconv.Atoi(m[1]); err == nil && v > 0 && v <= 10000 {
			q.BitrateKbps = v
		}
	}
	if m := reOfflineBitDepth.FindStringSubmatch(lower); len(m) == 2 {
		if v, err := strconv.Atoi(m[1]); err == nil {
			q.BitDepth = v
		}
	}
	if m := reOfflineSampleRate.FindStringSubmatch(lower); len(m) == 2 {
		switch m[1] {
		case "44.1":
			q.SampleRateHz = 44100
		case "48":
			q.SampleRateHz = 48000
		case "88.2":
			q.SampleRateHz = 88200
		case "96":
			q.SampleRateHz = 96000
		case "176.4":
			q.SampleRateHz = 176400
		case "192":
			q.SampleRateHz = 192000
		}
	}
	return q
}

func probeOfflineFLACHeader(head []byte, fileSize int64) OfflineAudioQuality {
	info := OfflineAudioQuality{Codec: "FLAC"}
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

func probeOfflineWAVHeader(head []byte, fileSize int64) OfflineAudioQuality {
	info := OfflineAudioQuality{Codec: "WAV"}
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

func probeOfflineOggHeader(head []byte, ext string) OfflineAudioQuality {
	info := OfflineAudioQuality{}
	for i := 0; i+16 < len(head); i++ {
		if i+8 <= len(head) && string(head[i:i+8]) == "OpusHead" && i+16 <= len(head) {
			info.Codec = "OPUS"
			info.Channels = int(head[i+9])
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

func offlineHasID3OrSyncHeader(head []byte) bool {
	if len(head) >= 3 && string(head[:3]) == "ID3" {
		return true
	}
	return len(head) >= 2 && head[0] == 0xff && (head[1]&0xe0) == 0xe0
}

func probeOfflineMP3Header(head []byte) OfflineAudioQuality {
	info := OfflineAudioQuality{Codec: "MP3"}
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

func pinProvenanceFromFields(pin OfflinePin) OfflinePinProvenance {
	return NormalizeOfflineProvenance(OfflinePinProvenance{
		ProviderKind:   pin.OriginProviderKind,
		ProviderName:   pin.OriginProviderName,
		Delivery:       pin.OriginDelivery,
		DebridProvider: pin.OriginDebridProvider,
		SourceLabel:    pin.OriginSourceLabel,
		ReleaseTitle:   pin.OriginReleaseTitle,
		GroupName:      pin.OriginGroupName,
		InfoHash:       pin.OriginInfoHash,
	})
}

func pinQualityFromFields(pin OfflinePin) OfflineAudioQuality {
	return NormalizeOfflineAudioQuality(OfflineAudioQuality{
		Codec:        pin.Codec,
		BitrateKbps:  pin.BitrateKbps,
		SampleRateHz: pin.SampleRateHz,
		BitDepth:     pin.BitDepth,
		Channels:     pin.Channels,
	})
}

// UpdatePinProvenance records sanitized provenance on one pin without ever
// overwriting a specific provider name with a generic tier label.
func (s *OfflinePinStore) UpdatePinProvenance(ctx context.Context, pinID string, prov OfflinePinProvenance) error {
	return s.UpdatePinProvenanceAndQuality(ctx, pinID, prov, OfflineAudioQuality{})
}

// UpdatePinQuality records probed/daemon audio quality on one pin.
func (s *OfflinePinStore) UpdatePinQuality(ctx context.Context, pinID string, q OfflineAudioQuality) error {
	return s.UpdatePinProvenanceAndQuality(ctx, pinID, OfflinePinProvenance{}, q)
}

// UpdatePinProvenanceAndQuality persists sanitized provenance and quality.
func (s *OfflinePinStore) UpdatePinProvenanceAndQuality(ctx context.Context, pinID string, prov OfflinePinProvenance, q OfflineAudioQuality) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("offline pin store is not initialized")
	}
	pinID = strings.TrimSpace(pinID)
	if pinID == "" {
		return nil
	}
	p := NormalizeOfflineProvenance(prov)
	q = NormalizeOfflineAudioQuality(q)
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE offline_pins SET
			origin_provider_kind = CASE
				WHEN ? != '' AND (origin_provider_kind = '' OR origin_provider_kind IN ('offline_pin','daemon_library')) THEN ?
				ELSE origin_provider_kind END,
			origin_provider_name = CASE
				WHEN ? != '' AND (origin_provider_name = ''
					OR LOWER(origin_provider_name) IN ('offline pin','offline pinned','offline library','daemon library','local library','local','external','private group','public group'))
				THEN ? ELSE origin_provider_name END,
			origin_delivery = CASE
				WHEN ? != '' AND (origin_delivery = '' OR LOWER(origin_delivery) = 'direct') THEN ?
				ELSE origin_delivery END,
			origin_debrid_provider = CASE WHEN ? != '' AND origin_debrid_provider = '' THEN ? ELSE origin_debrid_provider END,
			origin_source_label = CASE
				WHEN ? != '' AND (origin_source_label = ''
					OR LOWER(origin_source_label) IN ('offline pin','offline pinned','offline library','daemon library','local library','local','external','private group','public group'))
				THEN ? ELSE origin_source_label END,
			origin_release_title = CASE WHEN ? != '' AND origin_release_title = '' THEN ? ELSE origin_release_title END,
			origin_group_name = CASE WHEN ? != '' AND origin_group_name = '' THEN ? ELSE origin_group_name END,
			origin_info_hash = CASE WHEN ? != '' AND origin_info_hash = '' THEN ? ELSE origin_info_hash END,
			codec = CASE WHEN ? != '' THEN ? ELSE codec END,
			bitrate_kbps = CASE WHEN ? > 0 THEN ? ELSE bitrate_kbps END,
			sample_rate_hz = CASE WHEN ? > 0 THEN ? ELSE sample_rate_hz END,
			bit_depth = CASE WHEN ? > 0 THEN ? ELSE bit_depth END,
			channels = CASE WHEN ? > 0 THEN ? ELSE channels END
		 WHERE pin_id = ?`,
		p.ProviderKind, p.ProviderKind,
		p.ProviderName, p.ProviderName,
		p.Delivery, p.Delivery,
		p.DebridProvider, p.DebridProvider,
		p.SourceLabel, p.SourceLabel,
		p.ReleaseTitle, p.ReleaseTitle,
		p.GroupName, p.GroupName,
		p.InfoHash, p.InfoHash,
		q.Codec, q.Codec,
		q.BitrateKbps, q.BitrateKbps,
		q.SampleRateHz, q.SampleRateHz,
		q.BitDepth, q.BitDepth,
		q.Channels, q.Channels,
		pinID,
	)
	if err != nil {
		return err
	}
	return nil
}

type affinityBackfillRow struct {
	Kind             string `json:"kind"`
	ProviderKind     string `json:"provider_kind"`
	ProviderName     string `json:"provider_name"`
	InfoHash         string `json:"info_hash"`
	ReleaseTitle     string `json:"release_title"`
	DebridProviderID string `json:"debrid_provider_id"`
	DebridProvider   string `json:"debrid_provider_name"`
}

func provenanceFromAffinityJSON(raw string) (OfflinePinProvenance, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return OfflinePinProvenance{}, false
	}
	var rec affinityBackfillRow
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return OfflinePinProvenance{}, false
	}
	kind := strings.ToLower(strings.TrimSpace(rec.ProviderKind))
	name := strings.TrimSpace(rec.ProviderName)
	delivery := ""
	debrid := strings.TrimSpace(rec.DebridProvider)
	switch strings.ToLower(strings.TrimSpace(rec.Kind)) {
	case "youtube_music":
		kind = "youtube_music"
		delivery = "youtube_music"
		if name == "" {
			name = "YouTube Music"
		}
	case "archive":
		kind = "archive_org"
		delivery = "archive"
		if name == "" {
			name = "Internet Archive"
		}
	case "debrid", "debrid_cached":
		kind = "debrid"
		delivery = "debrid"
		if name == "" {
			name = debrid
		}
		if name == "" {
			name = "Debrid"
		}
		if debrid == "" {
			debrid = name
		}
	case "public_swarm", "torrent":
		kind = "torznab"
		delivery = "swarm"
		if name == "" {
			name = "BitTorrent"
		}
	case "peerpolis_group":
		kind = "peerpolis"
		delivery = "peerpolis"
		if name == "" {
			name = "PeerPolis Group"
		}
	}
	p := NormalizeOfflineProvenance(OfflinePinProvenance{
		ProviderKind:   kind,
		ProviderName:   name,
		Delivery:       delivery,
		DebridProvider: debrid,
		ReleaseTitle:   rec.ReleaseTitle,
		InfoHash:       rec.InfoHash,
		GroupName: func() string {
			if NormalizeOfflineProviderKind(kind) == "peerpolis" {
				return name
			}
			return ""
		}(),
	})
	if p.ProviderKind == "" && p.ProviderName == "" {
		return OfflinePinProvenance{}, false
	}
	return p, true
}

type sessionBackfillRow struct {
	ProviderName  string
	ReleaseTitle  string
	SourceCodec   string
	SourceQuality string
	SourceTier    int
	Visibility    string
	TransferIDs   string
	TrackLabel    string
}

// ProvenanceFromDownloadSessionMetadata is the exported shared inference used
// by startup backfill and the Library Sources analytics command.
func ProvenanceFromDownloadSessionMetadata(providerName, releaseTitle, sourceCodec, sourceQuality string, sourceTier int, visibility, transferIDs, trackLabel string) (OfflinePinProvenance, OfflineAudioQuality) {
	return provenanceFromDownloadSession(sessionBackfillRow{
		ProviderName: providerName, ReleaseTitle: releaseTitle,
		SourceCodec: sourceCodec, SourceQuality: sourceQuality,
		SourceTier: sourceTier, Visibility: visibility,
		TransferIDs: transferIDs, TrackLabel: trackLabel,
	})
}

func provenanceFromDownloadSession(row sessionBackfillRow) (OfflinePinProvenance, OfflineAudioQuality) {
	name := strings.TrimSpace(row.ProviderName)
	if name == "" {
		name = strings.TrimSpace(row.TrackLabel)
	}
	lower := strings.ToLower(name)
	kind := ""
	delivery := ""
	debrid := ""
	switch {
	case strings.Contains(lower, "youtube"):
		kind, delivery = "youtube_music", "youtube_music"
		if name == "" {
			name = "YouTube Music"
		}
	case strings.Contains(lower, "internet archive") || strings.Contains(lower, "archive.org") || strings.Contains(lower, "archive_org"):
		kind, delivery = "archive_org", "archive"
		if name == "" {
			name = "Internet Archive"
		}
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(row.TransferIDs)), "[") && strings.Contains(strings.ToLower(row.TransferIDs), "debrid:"):
		kind, delivery = "debrid", "debrid"
		if name == "" {
			name = "Debrid"
		}
	case currentSessionUsesDebrid(row.TransferIDs):
		kind, delivery = "debrid", "debrid"
		if name == "" {
			name = "Debrid"
		}
	case strings.Contains(lower, "peerpolis"):
		kind, delivery = "peerpolis", "peerpolis"
		if name == "" {
			name = "PeerPolis"
		}
	case row.SourceTier == 1 || row.SourceTier == 2 || row.SourceTier == 3:
		kind, delivery = "peerpolis", "peerpolis"
		if name == "" {
			name = "PeerPolis"
		}
	default:
		if name != "" {
			kind, delivery = "torznab", "swarm"
		}
	}
	prov := NormalizeOfflineProvenance(OfflinePinProvenance{
		ProviderKind:   kind,
		ProviderName:   name,
		Delivery:       delivery,
		DebridProvider: debrid,
		ReleaseTitle:   row.ReleaseTitle,
	})
	q := OfflineAudioQuality{}
	if codec := strings.ToUpper(strings.TrimSpace(row.SourceCodec)); codec != "" {
		q.Codec = codec
	}
	if row.SourceQuality != "" {
		parsed := offlineQualityHintFromText(row.SourceQuality)
		if q.Codec == "" {
			q.Codec = parsed.Codec
		}
		if q.BitrateKbps == 0 {
			q.BitrateKbps = parsed.BitrateKbps
		}
		if q.SampleRateHz == 0 {
			q.SampleRateHz = parsed.SampleRateHz
		}
		if q.BitDepth == 0 {
			q.BitDepth = parsed.BitDepth
		}
	}
	return prov, NormalizeOfflineAudioQuality(q)
}

func currentSessionUsesDebrid(transferIDsJSON string) bool {
	raw := strings.TrimSpace(transferIDsJSON)
	if raw == "" {
		return false
	}
	var ids []string
	if json.Unmarshal([]byte(raw), &ids) != nil {
		return strings.Contains(strings.ToLower(raw), "debrid:")
	}
	for _, id := range ids {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(id)), "debrid:") {
			return true
		}
	}
	return false
}

// BackfillProvenance idempotently fills provenance and quality for existing
// pinned rows whose origin_provider_kind is empty. It never deletes or
// downgrades rows and never fails startup on partial matches.
func (s *OfflinePinStore) BackfillProvenance(ctx context.Context, daemonLookup func(context.Context) map[string]DaemonLibraryProvenance) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("offline pin store is not initialized")
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT pin_id, track_key, recording_mbid, scope_type, scope_id, content_id, local_path, status
		 FROM offline_pins
		 WHERE status = 'pinned' AND origin_provider_kind = ''`)
	if err != nil {
		return err
	}
	type candidate struct {
		pinID, trackKey, recordingMBID, scopeType, scopeID, contentID, localPath string
	}
	var targets []candidate
	for rows.Next() {
		var c candidate
		var status string
		if scanErr := rows.Scan(&c.pinID, &c.trackKey, &c.recordingMBID, &c.scopeType, &c.scopeID, &c.contentID, &c.localPath, &status); scanErr != nil {
			_ = rows.Close()
			return scanErr
		}
		targets = append(targets, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(targets) == 0 {
		return nil
	}

	var daemonMap map[string]DaemonLibraryProvenance
	if daemonLookup != nil {
		daemonMap = daemonLookup(ctx)
	}

	for _, t := range targets {
		if ctx.Err() != nil {
			return nil
		}
		var (
			prov OfflinePinProvenance
			q    OfflineAudioQuality
			got  bool
		)
		// 1. track_source_affinity by track_key or recording_mbid.
		if raw, ok := s.backfillAffinityRaw(ctx, t.trackKey, t.recordingMBID); ok {
			if p, valid := provenanceFromAffinityJSON(raw); valid {
				prov, got = p, true
			}
		}
		// 2. Latest completed download session for this track or album scope.
		if !got {
			if row, ok := s.backfillLatestSessionRow(ctx, t.trackKey, t.recordingMBID, t.scopeType, t.scopeID); ok {
				p, pq := provenanceFromDownloadSession(row)
				if p.ProviderKind != "" || p.ProviderName != "" {
					prov, q, got = p, pq, true
				} else if pq.Codec != "" || pq.BitrateKbps > 0 || pq.SampleRateHz > 0 || pq.BitDepth > 0 {
					q = pq
				}
			}
		}
		// 3. Connected Core M44 daemon provenance when available.
		if !got && daemonMap != nil {
			if d, ok := daemonMap[strings.ToLower(strings.TrimSpace(t.contentID))]; ok {
				if d.Provenance.ProviderKind != "" || d.Provenance.ProviderName != "" {
					prov, got = d.Provenance, true
				}
				if q.Codec == "" && q.BitrateKbps == 0 && q.SampleRateHz == 0 && q.BitDepth == 0 && q.Channels == 0 {
					q = d.Quality
				}
			}
		}
		// Optionally probe the local file for quality when provenance/quality
		// is missing. Failures never block startup.
		if q.Codec == "" && strings.TrimSpace(t.localPath) != "" {
			if probed := ProbeAudioFile(t.localPath); probed.Codec != "" || probed.BitrateKbps > 0 || probed.SampleRateHz > 0 {
				q = MergeOfflineAudioQuality(q, probed)
			}
		}
		if !got && q.Codec == "" && q.BitrateKbps == 0 && q.SampleRateHz == 0 && q.BitDepth == 0 && q.Channels == 0 {
			continue
		}
		if got {
			prov = NormalizeOfflineProvenance(prov)
		}
		if err := s.UpdatePinProvenanceAndQuality(ctx, t.pinID, prov, q); err != nil {
			continue
		}
	}
	return nil
}

func (s *OfflinePinStore) backfillAffinityRaw(ctx context.Context, trackKey, recordingMBID string) (string, bool) {
	trackKey = strings.TrimSpace(trackKey)
	recordingMBID = strings.TrimSpace(recordingMBID)
	var raw string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT affinity_json FROM track_source_affinity
		 WHERE track_key = ?
		    OR (? != '' AND track_key = ?)
		 ORDER BY updated_at_unix DESC LIMIT 1`,
		trackKey, recordingMBID, recordingMBID,
	).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false
		}
		return "", false
	}
	return raw, strings.TrimSpace(raw) != ""
}

func (s *OfflinePinStore) backfillLatestSessionRow(ctx context.Context, trackKey, recordingMBID, scopeType, scopeID string) (sessionBackfillRow, bool) {
	trackKey = strings.TrimSpace(trackKey)
	recordingMBID = strings.TrimSpace(recordingMBID)
	scopeType = strings.ToLower(strings.TrimSpace(scopeType))
	scopeID = strings.TrimSpace(scopeID)
	var row sessionBackfillRow
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT s.source_provider_name, s.source_release_title, s.source_codec, s.source_quality,
		        s.source_tier, s.source_visibility, s.transfer_ids_json, COALESCE(t.source_label, '')
		 FROM download_sessions s
		 LEFT JOIN download_session_tracks t ON t.session_id = s.session_id
		 WHERE s.state IN ('completed', 'partial')
		   AND (
		        (t.track_key IS NOT NULL AND t.track_key = ?)
		     OR (? != '' AND t.recording_mbid = ?)
		     OR (? = 'album' AND ? != '' AND s.scope_type = 'album' AND s.scope_id = ?)
		   )
		   AND (s.source_provider_name != '' OR t.source_label != '')
		 ORDER BY COALESCE(NULLIF(s.finished_at, 0), s.updated_at) DESC
		 LIMIT 1`,
		trackKey, recordingMBID, recordingMBID, scopeType, scopeID, scopeID,
	).Scan(&row.ProviderName, &row.ReleaseTitle, &row.SourceCodec, &row.SourceQuality,
		&row.SourceTier, &row.Visibility, &row.TransferIDs, &row.TrackLabel)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sessionBackfillRow{}, false
		}
		return sessionBackfillRow{}, false
	}
	return row, true
}

// ParseOfflineInfoHash is a small exported alias used by app wiring/tests.
func ParseOfflineInfoHash(raw string) string { return sanitizeProvenanceInfoHash(raw) }
