package cue_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/cue"
)

// A two-file album must keep each track's file, sector offset (75 sectors per
// second) and pregap. If this breaks, multi-file rips are split at the wrong
// positions.
func TestParseTwoFileSheet(t *testing.T) {
	sheet := "\ufeffFILE \"one.wav\" WAVE\r\n" +
		"  TRACK 01 AUDIO\r\n    INDEX 01 00:00:00\r\n" +
		"  TRACK 02 AUDIO\r\n    INDEX 00 03:58:00\r\n    INDEX 01 04:00:10\r\n" +
		"FILE two.flac FLAC\r\n" +
		"  TRACK 03 MODE1/2352\r\n    INDEX 01 00:02:00\r\n"
	tracks, err := cue.Parse(context.Background(), strings.NewReader(sheet))
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 3 {
		t.Fatalf("got %d tracks, want 3", len(tracks))
	}
	if got := tracks[1].Index01; got.File != "one.wav" || got.FileID != 1 || got.Sector != (4*60+0)*75+10 {
		t.Errorf("track 2 INDEX 01 = %+v", got)
	}
	if got := tracks[1].Index00; got.FileID != 1 || got.Sector != (3*60+58)*75 {
		t.Errorf("track 2 INDEX 00 = %+v", got)
	}
	if tracks[0].Index00.FileID != 0 {
		t.Errorf("track 1 has no pregap but Index00 = %+v", tracks[0].Index00)
	}
	if got := tracks[2].Index01; got.File != "two.flac" || got.FileType != "FLAC" || got.FileID != 2 || got.Sector != 150 {
		t.Errorf("track 3 INDEX 01 = %+v", got)
	}
	if !tracks[0].Audio() || tracks[2].Audio() {
		t.Errorf("Audio() = %v, %v; want true, false", tracks[0].Audio(), tracks[2].Audio())
	}
}

// Malformed sheets must report ErrSheet so callers can reject them instead of
// seeking to a bogus position.
func TestParseRejectsInvalidSheets(t *testing.T) {
	const file = "FILE \"a.wav\" WAVE\n"
	tests := []struct{ name, sheet string }{
		{"track before file", "TRACK 01 AUDIO\n"},
		{"unquoted file name with spaces", "FILE my song.wav WAVE\n"},
		{"track zero", file + "TRACK 00 AUDIO\n"},
		{"track over 99", file + "TRACK 100 AUDIO\n"},
		{"duplicate track", file + "TRACK 01 AUDIO\nINDEX 01 00:00:00\nTRACK 01 AUDIO\nINDEX 01 00:01:00\n"},
		{"index outside track", file + "INDEX 01 00:00:00\n"},
		{"frames out of range", file + "TRACK 01 AUDIO\nINDEX 01 00:00:75\n"},
		{"seconds out of range", file + "TRACK 01 AUDIO\nINDEX 01 00:60:00\n"},
		{"duplicate index 01", file + "TRACK 01 AUDIO\nINDEX 01 00:00:00\nINDEX 01 00:00:01\n"},
		{"missing index 01", file + "TRACK 01 AUDIO\n"},
		{"out of order starts", file + "TRACK 01 AUDIO\nINDEX 01 00:05:00\nTRACK 02 AUDIO\nINDEX 01 00:05:00\n"},
		{"oversized sheet", file + strings.Repeat("REM x\n", 1<<18)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := cue.Parse(context.Background(), strings.NewReader(tt.sheet))
			if !errors.Is(err, cue.ErrSheet) {
				t.Fatalf("err = %v, want ErrSheet", err)
			}
		})
	}
}

// Older writers emit Windows-1252 file names. If decoding breaks, the
// referenced audio file cannot be found next to the sheet.
func TestParseDecodesWindows1252FileNames(t *testing.T) {
	sheet := "FILE \"caf\xe9 \x93x\x94.wav\" WAVE\nTRACK 01 AUDIO\nINDEX 01 00:00:00\n"
	tracks, err := cue.Parse(context.Background(), strings.NewReader(sheet))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := tracks[0].Index01.File, "café “x”.wav"; got != want {
		t.Errorf("file = %q, want %q", got, want)
	}
}

// A cancelled context must stop parsing and surface the context error.
func TestParseHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := cue.Parse(ctx, strings.NewReader("FILE \"a.wav\" WAVE\n"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
