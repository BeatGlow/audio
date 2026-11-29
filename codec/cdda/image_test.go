package cdda_test

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/cdda"
	"github.com/BeatGlow/audio/cue"
)

func TestDecodeBINCUEDiscAndTrackSelection(t *testing.T) {
	dir := t.TempDir()
	writeBIN(t, filepath.Join(dir, "disc side a.bin"), 10, 20, 21, 99, 99)
	writeBIN(t, filepath.Join(dir, "b.bin"), 30)
	cuePath := filepath.Join(dir, "album.CUE")
	sheet := `FILE "./disc side a.bin" BINARY
  TRACK 01 AUDIO
    INDEX 00 00:00:00
    INDEX 01 00:00:01
  TRACK 02 MODE1/2352
    INDEX 00 00:00:03
    INDEX 01 00:00:04
FILE "b.bin" BINARY
  TRACK 03 AUDIO
    INDEX 01 00:00:00
`
	if err := os.WriteFile(cuePath, []byte(sheet), 0600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name    string
		options []audio.DecodeOption
		sectors []int16
		seek    int64
		wantErr error
	}{
		{name: "whole disc excludes data", sectors: []int16{10, 20, 21, 30}, seek: 3*588 - 1},
		{name: "hidden pregap", options: []audio.DecodeOption{audio.WithTrack(0)}, sectors: []int16{10}, seek: 27},
		{name: "track one", options: []audio.DecodeOption{audio.WithTrack(1)}, sectors: []int16{20, 21}, seek: 588 + 2},
		{name: "track three", options: []audio.DecodeOption{audio.WithTrack(3)}, sectors: []int16{30}},
		{name: "data track", options: []audio.DecodeOption{audio.WithTrack(2)}, wantErr: audio.ErrInvalidTrack},
		{name: "absent track", options: []audio.DecodeOption{audio.WithTrack(4)}, wantErr: audio.ErrInvalidTrack},
	} {
		t.Run(test.name, func(t *testing.T) {
			file, err := os.Open(cuePath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			decoder, err := audio.NewDecoder[int16](t.Context(), file, test.options...)
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("open decoder error = %v, want %v", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			format := decoder.PCMFormat()
			if format.RateHz != 44100 || format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) ||
				!slices.Equal(format.Layout, audio.Layout{audio.FrontLeft, audio.FrontRight}) {
				t.Fatalf("CD audio format = %+v", format)
			}
			if count := decoder.Metadata().TrackCount(); count != 2 {
				t.Fatalf("disc audio track count = %d, want 2", count)
			}
			frames, known := decoder.(audio.FrameCounter).FrameCount()
			wantFrames := int64(len(test.sectors) * 588)
			if !known || frames != wantFrames {
				t.Fatalf("frame count = (%d, %v), want (%d, true)", frames, known, wantFrames)
			}
			want := make([]int16, frames)
			for i, sample := range test.sectors {
				for j := range 588 {
					want[i*588+j] = sample
				}
			}
			checkPCM(t, decoder, want)
			if err := decoder.(audio.FrameSeeker).SeekFrame(test.seek); err != nil {
				t.Fatal(err)
			}
			checkPCM(t, decoder, want[test.seek:])
		})
	}
}

func TestDecodeBINCUERejectsMalformedTrackGeometry(t *testing.T) {
	dir := t.TempDir()
	writeBIN(t, filepath.Join(dir, "disc.bin"), 1)
	path := filepath.Join(dir, "bad.cue")
	sheet := "FILE disc.bin BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:01\n"
	if err := os.WriteFile(path, []byte(sheet), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if _, err := audio.NewDecoder[int16](t.Context(), file); !errors.Is(err, cue.ErrSheet) {
		t.Fatalf("open decoder error = %v, want invalid CUE sheet", err)
	}
}

func writeBIN(t *testing.T, path string, samples ...int16) {
	t.Helper()
	data := make([]byte, len(samples)*2352)
	for sector, sample := range samples {
		for frame := range 588 {
			at := sector*2352 + frame*4
			binary.LittleEndian.PutUint16(data[at:], uint16(sample))
			binary.LittleEndian.PutUint16(data[at+2:], uint16(-sample))
		}
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func checkPCM(t *testing.T, decoder audio.Decoder[int16], want []int16) {
	t.Helper()
	buffer := audio.Buffer[int16]{make([]int16, len(want)+1), make([]int16, len(want)+1)}
	got, err := decoder.ReadFrames(buffer)
	if got != len(want) || !errors.Is(err, io.EOF) {
		t.Fatalf("read frames = (%d, %v), want (%d, EOF)", got, err, len(want))
	}
	for i, sample := range want {
		if buffer[0][i] != sample || buffer[1][i] != -sample {
			t.Fatalf("frame %d = (%d, %d), want (%d, %d)", i, buffer[0][i], buffer[1][i], sample, -sample)
		}
	}
}
