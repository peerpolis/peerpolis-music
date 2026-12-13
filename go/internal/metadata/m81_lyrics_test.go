package metadata

import "testing"

// TestM81KaraokeLineSync pins the timed-lyrics source contract that the
// fullscreen karaoke view relies on: sorted millisecond timestamps, a
// file-wide LRC offset, expanded multi-tag lines, preserved gap markers, and
// untouched long gaps. The position -> line index mapping itself lives in the
// Qt AudioController (see ui/tests/test_audio_controller.cpp).
func TestM81KaraokeLineSync(t *testing.T) {
	t.Parallel()

	t.Run("offset before lines", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[offset:1000]\n[00:10.00]First\n[00:20.50]Second\n")
		assertLines(t, lines, []LyricLine{
			{TimestampMS: 11000, Text: "First"},
			{TimestampMS: 21500, Text: "Second"},
		})
	})

	t.Run("offset after lines still shifts every line", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[00:10.00]First\n[00:20.50]Second\n[offset:1000]\n")
		assertLines(t, lines, []LyricLine{
			{TimestampMS: 11000, Text: "First"},
			{TimestampMS: 21500, Text: "Second"},
		})
	})

	t.Run("negative offset clamps at zero and stays ordered", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[offset:-5000]\n[00:01.00]Intro\n[00:02.00]Next\n[00:10.00]Refrain\n")
		if len(lines) != 3 {
			t.Fatalf("expected 3 lines, got %d: %+v", len(lines), lines)
		}
		if lines[0].TimestampMS != 0 || lines[1].TimestampMS != 0 {
			t.Fatalf("expected clamped zero timestamps, got %+v", lines)
		}
		if lines[2].TimestampMS != 5000 {
			t.Fatalf("expected 5000 for the unaffected line, got %+v", lines[2])
		}
	})

	t.Run("fraction widths normalize to milliseconds", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[00:01.5]One digit\n[00:02.50]Two digits\n[00:03.500]Three digits\n")
		assertLines(t, lines, []LyricLine{
			{TimestampMS: 1500, Text: "One digit"},
			{TimestampMS: 2500, Text: "Two digits"},
			{TimestampMS: 3500, Text: "Three digits"},
		})
	})

	t.Run("multi-tag line expands to one entry per timestamp", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[00:05.00][01:15.25]Chorus\n")
		assertLines(t, lines, []LyricLine{
			{TimestampMS: 5000, Text: "Chorus"},
			{TimestampMS: 75250, Text: "Chorus"},
		})
	})

	t.Run("metadata tags are not lyric lines", func(t *testing.T) {
		t.Parallel()
		raw := "[ar:Artist]\n[ti:Title]\n[al:Album]\n[by:Someone]\n[length:03:45]\n[00:10.00]Only line\n"
		lines := ParseLRC(raw)
		assertLines(t, lines, []LyricLine{{TimestampMS: 10000, Text: "Only line"}})
	})

	t.Run("empty-text gap markers are preserved", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[00:10.00]Sung\n[00:12.00]\n[00:15.00]Later\n")
		assertLines(t, lines, []LyricLine{
			{TimestampMS: 10000, Text: "Sung"},
			{TimestampMS: 12000, Text: ""},
			{TimestampMS: 15000, Text: "Later"},
		})
	})

	t.Run("long instrumental gaps are not filled", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[00:05.00]A\n[00:45.00]B\n")
		assertLines(t, lines, []LyricLine{
			{TimestampMS: 5000, Text: "A"},
			{TimestampMS: 45000, Text: "B"},
		})
	})

	t.Run("unsorted input is sorted and equal timestamps stay stable", func(t *testing.T) {
		t.Parallel()
		lines := ParseLRC("[00:20.00]Last\n[00:10.00]First\n[00:10.00]Also first\n")
		assertLines(t, lines, []LyricLine{
			{TimestampMS: 10000, Text: "First"},
			{TimestampMS: 10000, Text: "Also first"},
			{TimestampMS: 20000, Text: "Last"},
		})
	})

	t.Run("blank input yields no lines", func(t *testing.T) {
		t.Parallel()
		if lines := ParseLRC("   \n\t\n"); len(lines) != 0 {
			t.Fatalf("expected no lines, got %+v", lines)
		}
	})
}

func assertLines(t *testing.T, got, want []LyricLine) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("expected %d lines, got %d: %+v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d mismatch: got %+v want %+v", i, got[i], want[i])
		}
	}
}
