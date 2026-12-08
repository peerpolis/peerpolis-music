package resolvers

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestM43ParseQualityHintsFromText(t *testing.T) {
	t.Parallel()

	hiRes := ParseQualityHintsFromText("Daft Punk - Discovery [FLAC 24bit-96kHz]")
	if hiRes.Codec != "FLAC" || hiRes.BitDepth != 24 || hiRes.SampleRateHz != 96000 || hiRes.Probed {
		t.Fatalf("hiRes=%+v, want FLAC 24-bit 96000Hz Probed=false", hiRes)
	}

	slash := ParseQualityHintsFromText("Album (WEB 16/44.1 FLAC)")
	if slash.Codec != "FLAC" || slash.BitDepth != 16 || slash.SampleRateHz != 44100 || slash.Probed {
		t.Fatalf("slash=%+v, want FLAC 16-bit 44100Hz Probed=false", slash)
	}

	mp3 := ParseQualityHintsFromText("Artist - Track [MP3 320kbps] Stereo")
	if mp3.Codec != "MP3" || mp3.BitrateKbps != 320 || mp3.Channels != 2 || mp3.Probed {
		t.Fatalf("mp3=%+v, want MP3 320kbps 2ch Probed=false", mp3)
	}
}

func TestM43ProbeLocalAudioFileFLACAndWAV(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	// Synthetic FLAC: "fLaC" + last metadata block STREAMINFO (type 0, length 34)
	flacPath := filepath.Join(dir, "sample.flac")
	flacData := make([]byte, 4+4+34)
	copy(flacData[:4], "fLaC")
	flacData[4] = 0x80 // last-metadata-block flag + type 0 (STREAMINFO)
	flacData[5] = 0x00
	flacData[6] = 0x00
	flacData[7] = 34
	info := flacData[8 : 8+34]
	// Pack sampleRate=96000 (20 bits), channels=2 (encoded as 1, 3 bits), bps=24 (encoded as 23, 5 bits),
	// totalSamples=96000*10 = 960000 (36 bits) across bytes 10..17.
	sr := uint32(96000)
	ch := uint32(2 - 1)
	bps := uint32(24 - 1)
	samples := uint64(960000)
	info[10] = byte(sr >> 12)
	info[11] = byte(sr >> 4)
	info[12] = byte((sr&0x0f)<<4) | byte((ch&0x07)<<1) | byte((bps>>4)&0x01)
	info[13] = byte((bps&0x0f)<<4) | byte((samples>>32)&0x0f)
	binary.BigEndian.PutUint32(info[14:18], uint32(samples&0xffffffff))
	if err := os.WriteFile(flacPath, flacData, 0o600); err != nil {
		t.Fatalf("write flac: %v", err)
	}

	probedFLAC := ProbeLocalAudioFile(flacPath)
	if !probedFLAC.Probed || probedFLAC.Codec != "FLAC" || probedFLAC.SampleRateHz != 96000 || probedFLAC.BitDepth != 24 || probedFLAC.Channels != 2 {
		t.Fatalf("probedFLAC=%+v", probedFLAC)
	}

	// Synthetic WAV: RIFF/WAVE with 16-bit 44100 Hz stereo fmt chunk
	wavPath := filepath.Join(dir, "sample.wav")
	wavData := make([]byte, 44)
	copy(wavData[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wavData[4:8], 36)
	copy(wavData[8:12], "WAVE")
	copy(wavData[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wavData[16:20], 16)
	binary.LittleEndian.PutUint16(wavData[20:22], 1)     // PCM
	binary.LittleEndian.PutUint16(wavData[22:24], 2)     // channels
	binary.LittleEndian.PutUint32(wavData[24:28], 44100) // sample rate
	binary.LittleEndian.PutUint32(wavData[28:32], 176400)
	binary.LittleEndian.PutUint16(wavData[32:34], 4)
	binary.LittleEndian.PutUint16(wavData[34:36], 16) // bit depth
	if err := os.WriteFile(wavPath, wavData, 0o600); err != nil {
		t.Fatalf("write wav: %v", err)
	}

	probedWAV := ProbeLocalAudioFile(wavPath)
	if !probedWAV.Probed || probedWAV.Codec != "WAV" || probedWAV.SampleRateHz != 44100 || probedWAV.BitDepth != 16 || probedWAV.Channels != 2 || probedWAV.BitrateKbps != 1411 {
		t.Fatalf("probedWAV=%+v", probedWAV)
	}
}

func TestM43MapYouTubeCandidateQualityFields(t *testing.T) {
	t.Parallel()

	track := metadata.TrackMeta{Title: "Track", ArtistName: "Artist"}
	cand := &pbv1.YouTubeCandidate{
		VideoId:      "vid-123",
		Title:        "Track",
		Codec:        "OPUS",
		BitrateKbps:  160,
		SampleRateHz: 48000,
		BitDepth:     0,
		Channels:     2,
	}
	mapped := MapYouTubeCandidateToStream(track, cand)
	if mapped.Codec != "OPUS" || mapped.BitrateKbps != 160 || mapped.SampleRateHz != 48000 || mapped.Channels != 2 || !mapped.QualityProbed {
		t.Fatalf("mapped=%+v", mapped)
	}
}

func TestM43AlbumSourceDominantQualityAndDedupeCopy(t *testing.T) {
	t.Parallel()

	tracks := []metadata.TrackMeta{
		{RecordingMBID: "rec-1", Title: "One", ArtistName: "A"},
		{RecordingMBID: "rec-2", Title: "Two", ArtistName: "A"},
	}
	hiRes := StreamCandidate{
		CandidateID:   "c1",
		Tier:          1,
		Codec:         "FLAC",
		BitrateKbps:   2800,
		SampleRateHz:  96000,
		BitDepth:      24,
		Channels:      2,
		QualityProbed: true,
		ReleaseTitle:  "Album [FLAC 24bit-96kHz]",
	}
	g := &albumGroup{
		primary:    hiRes,
		cands:      []StreamCandidate{hiRes},
		covers:     map[string]bool{"rec-1": true, "rec-2": true},
		trackCands: map[string]StreamCandidate{"rec-1": hiRes, "rec-2": hiRes},
	}
	src := g.toSource(tracks)
	if src.Codec != "FLAC" || src.BitrateKbps != 2800 || src.SampleRateHz != 96000 || src.BitDepth != 24 || !src.QualityProbed {
		t.Fatalf("src=%+v", src)
	}

	dst := StreamCandidate{CandidateID: "c1", Codec: "FLAC"}
	copyMissingCandidateQuality(&dst, &hiRes)
	if dst.BitrateKbps != 2800 || dst.SampleRateHz != 96000 || dst.BitDepth != 24 || dst.Channels != 2 || !dst.QualityProbed {
		t.Fatalf("dst after copy=%+v", dst)
	}
}
