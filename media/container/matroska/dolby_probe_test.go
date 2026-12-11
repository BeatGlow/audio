package matroska_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
)

// firstDolbyFrame returns the first syncframe of a raw AC-3 or E-AC-3 file.
// The size comes from the syncinfo and bsi of ATSC A/52 section 5.3 (frmsizecod
// for AC-3) and Annex E section E.1.2 (frmsiz for E-AC-3).
func firstDolbyFrame(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "dolby", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	n, err := dolby.SyncframeSize(b)
	if err != nil {
		t.Fatal(err)
	}
	return b[:n]
}

// firstTrueHDUnit returns the first access unit of a raw TrueHD file. It starts
// with a major sync (0xf8726fba) and its length is the 12-bit word count of
// the access unit header, as in the Dolby TrueHD (MLP) bitstream description.
func firstTrueHDUnit(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "truehd", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	n, err := truehd.AccessUnitSize(b)
	if err != nil {
		t.Fatal(err)
	}
	return b[:n]
}

// TestDolbyProbeLabelsCodec checks that the container maps the Dolby track
// types from the first frame alone. The Matroska header claims 44.1 kHz
// stereo, so the rate and channels must come from the frame.
func TestDolbyProbeLabelsCodec(t *testing.T) {
	cases := []struct {
		name     string
		native   string
		frame    []byte
		codec    media.CodecID
		rate     int
		channels int
	}{
		// The 5.1 stream has acmod 7 with the LFE channel on (A/52 table 5.8).
		{"ac3", "A_AC3", firstDolbyFrame(t, "tones-5.1.ac3"), "ac3", 48000, 6},
		// A mono E-AC-3 stream has acmod 1 (A/52 Annex E, table E.1.3).
		{"eac3", "A_EAC3", firstDolbyFrame(t, "tone-mono.eac3"), "eac3", 48000, 1},
		// 48000-51.thd is a 5.1 TrueHD stream at 48 kHz.
		{"truehd", "A_TRUEHD", firstTrueHDUnit(t, "48000-51.thd"), "truehd", 48000, 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := fileDef{
				tracks: []trackDef{{number: 1, uid: 10, codec: c.native, rate: 44100, channels: 2}},
				clusters: []clusterDef{{ts: 0, blocks: []blockDef{
					{track: 1, frames: [][]byte{c.frame}},
				}}},
			}.bytes()
			info, err := media.Probe(context.Background(), bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			if info.Container != "matroska" || len(info.Streams) != 1 {
				t.Fatalf("container %q with %d streams", info.Container, len(info.Streams))
			}
			s := info.Streams[0]
			if s.Codec != c.codec || s.NativeID != c.native {
				t.Errorf("codec %q native %q, want %q %q", s.Codec, s.NativeID, c.codec, c.native)
			}
			if s.Format.RateHz != c.rate || len(s.Format.Layout) != c.channels {
				t.Errorf("format %d Hz with %d channels, want %d Hz with %d", s.Format.RateHz, len(s.Format.Layout), c.rate, c.channels)
			}
			if c.codec != "truehd" && s.Format.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
				t.Errorf("encoding %+v, want 32-bit float", s.Format.Encoding)
			}
			if s.TimeBase != c.rate {
				t.Errorf("time base %d, want %d", s.TimeBase, c.rate)
			}
		})
	}
}

// TestContainerImportsNoCodec checks that the Matroska package does not link
// any codec package. Together with TestDolbyProbeLabelsCodec this shows that
// the container alone labels the Dolby codecs.
func TestContainerImportsNoCodec(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	out, err := exec.Command("go", "list", "-deps", "github.com/BeatGlow/audio/media/container/matroska").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/BeatGlow/audio/media/codec/") {
			t.Errorf("matroska depends on %s", dep)
		}
	}
}

// TestEncodedTrackFallback checks that a track with ContentEncodings
// (Matroska content compression or encryption) keeps its CodecID as the
// native ID and reports no codec, even for a codec the container maps.
func TestEncodedTrackFallback(t *testing.T) {
	track := trackDef{number: 1, uid: 10, codec: "A_AC3", rate: 48000, channels: 6, encoded: true}
	file := fileDef{
		tracks: []trackDef{track},
		clusters: []clusterDef{{ts: 0, blocks: []blockDef{
			{track: 1, frames: [][]byte{firstDolbyFrame(t, "tones-5.1.ac3")}},
		}}},
	}.bytes()
	info, err := media.Probe(context.Background(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Streams) != 1 {
		t.Fatalf("%d streams, want 1", len(info.Streams))
	}
	s := info.Streams[0]
	if s.Codec != "" || s.NativeID != "A_AC3" {
		t.Errorf("codec %q native %q, want an empty codec and A_AC3", s.Codec, s.NativeID)
	}
}
