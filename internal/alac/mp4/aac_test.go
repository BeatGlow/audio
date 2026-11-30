package mp4_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/m4a"
)

func TestFindAACTrackPreservesPacketAndEditTiming(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/aac-lc-stereo-44100.m4a")
	if err != nil {
		t.Fatal(err)
	}
	track, err := mp4.FindAACTrack(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// FFprobe reports the first AAC packet at position 44, size 346.
	if len(track.Samples) != 17 || track.Samples[0] != (mp4.SampleInfo{Offset: 44, Size: 346}) {
		t.Fatalf("unexpected AAC sample index: %v", track.Samples)
	}
	if want := []byte{0x12, 0x10, 0x56, 0xe5, 0x00}; !bytes.Equal(track.Config, want) {
		t.Fatalf("AudioSpecificConfig = %x, want %x", track.Config, want)
	}
	if track.Timescale != 44100 || track.MediaDuration != 16906 ||
		track.MovieTimescale != 1000 || !track.HasEdit ||
		track.EditStart != 1014 || track.EditDuration != 361 {
		t.Fatalf("unexpected timing for AAC stereo fixture: %+v", track)
	}

	data, err = os.ReadFile("../../../testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mp4.FindAACTrack(t.Context(), bytes.NewReader(data)); !errors.Is(err, audio.ErrUnsupportedFormat) {
		t.Fatalf("fragmented AAC must use the fragmented reader, got %v", err)
	}
}

func TestAACWriterPreservesAccessUnitsAndGaplessPresentation(t *testing.T) {
	source, err := os.Open("../../../testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	reader, err := m4a.NewReader(source)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "trimmed.m4a"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	writer, err := mp4.StartWriter(file, 0)
	if err != nil {
		t.Fatal(err)
	}

	const packets = 3
	var written [packets][]byte
	var scratch [8192]byte
	for i := range written {
		n, err := reader.ReadFrameInto(scratch[:])
		if err != nil {
			t.Fatal(err)
		}
		written[i] = bytes.Clone(scratch[:n])
		if err := writer.WritePacket(written[i]); err != nil {
			t.Fatal(err)
		}
	}
	info := reader.Info()
	const priming, presented = 1024, 1234
	err = writer.FinishAAC(mp4.AACDescription{
		Rate: uint32(info.SampleRate), Channels: uint16(info.Channels), Config: info.ASC,
		FramesPerPacket: 1024, Priming: priming, PresentationFrames: presented,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	check, err := m4a.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	got := check.Info()
	if !bytes.Equal(got.ASC, info.ASC) || got.SampleRate != info.SampleRate ||
		got.Channels != info.Channels || got.FrameCount != packets {
		t.Fatalf("unexpected written AAC stream: %+v", got)
	}
	start, frames, err := check.PresentationFramesAt(got.SampleRate)
	if err != nil || start != priming || frames != presented {
		t.Fatalf("AAC playback starts at %d with %d frames, want %d and %d (%v)",
			start, frames, priming, presented, err)
	}
	for i, packet := range written {
		n, err := check.ReadFrameInto(scratch[:])
		if err != nil || !bytes.Equal(scratch[:n], packet) {
			t.Fatalf("AAC packet %d changed during packaging: %x (%v)", i, scratch[:n], err)
		}
	}
}
