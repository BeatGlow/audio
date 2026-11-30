package alac_test

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/alac"
	"github.com/BeatGlow/audio/tag"
)

func TestMP4ALACPreservesSignedPCMAndTheFinalPartialPacket(t *testing.T) {
	const frames = 4096 + 19
	stereo := audio.StereoLayout
	for _, tc := range []struct {
		name   string
		bits   int
		rate   int
		layout audio.Layout
		noise  bool
	}{
		{name: "16-bit mono", bits: 16, rate: 44100, layout: audio.MonoLayout},
		{name: "20-bit 4.0", bits: 20, rate: 48000, layout: audio.Layout{
			audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackCenter,
		}},
		{name: "24-bit 5.1", bits: 24, rate: 96000, layout: audio.Surround51Layout},
		{name: "32-bit stereo noise", bits: 32, rate: 44100, layout: stereo, noise: true},
		{name: "32-bit 7.1 wide", bits: 32, rate: 192000, layout: audio.Layout{
			audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer,
			audio.SideLeft, audio.SideRight, audio.FrontLeftOfCenter, audio.FrontRightOfCenter,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := audio.Format{
				RateHz:   tc.rate,
				Layout:   tc.layout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: tc.bits},
			}
			pcm := make(audio.Buffer[int32], len(tc.layout))
			random := rand.New(rand.NewPCG(0, 1))
			for ch := range pcm {
				pcm[ch] = make([]int32, frames)
				for i := range frames {
					if tc.noise {
						pcm[ch][i] = int32(random.Uint32())
						continue
					}
					pcm[ch][i] = (int32(i%1024) - 512) * int32(ch+1) << (tc.bits - 16)
				}
				minimum := int32(-1) << (tc.bits - 1)
				copy(pcm[ch][frames-3:], []int32{minimum, ^minimum, -1})
			}

			file, err := os.Create(filepath.Join(t.TempDir(), "audio.m4a"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			metadata := tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"ALAC test"}}}, nil)
			encoder, err := audio.NewEncoder[int32](t.Context(), file, alac.MP4{}, format,
				audio.WithEncodeFrameCount(frames), audio.WithEncodeMetadata(metadata))
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range [][2]int{{0, 17}, {17, frames}} {
				block := make(audio.Buffer[int32], len(pcm))
				for ch := range pcm {
					block[ch] = pcm[ch][part[0]:part[1]]
				}
				if n, err := encoder.WriteFrames(block); n != block.Frames() || err != nil {
					t.Fatalf("write PCM = %d, %v", n, err)
				}
			}
			if err := encoder.Close(); err != nil {
				t.Fatal(err)
			}
			info, err := file.Stat()
			if err != nil {
				t.Fatal(err)
			}
			rawSize := frames * len(tc.layout) * tc.bits / 8
			if !tc.noise && info.Size() >= int64(rawSize) {
				t.Errorf("M4A uses %d bytes for %d bytes of compressible PCM", info.Size(), rawSize)
			}
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			decoder, err := audio.NewDecoder[int32](t.Context(), file)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if got := decoder.PCMFormat(); !got.Equal(format) {
				t.Fatalf("decoded PCM format = %+v, want %+v", got, format)
			}
			if title := decoder.Metadata().Title(); title != "ALAC test" {
				t.Errorf("title = %q, want ALAC test", title)
			}

			start := 0
			for _, n := range []int{4096, 19} {
				decoded, err := decoder.NextBlock()
				if err != nil || decoded.Frames() != n {
					t.Fatalf("decode at frame %d = %d frames, %v, want %d", start, decoded.Frames(), err, n)
				}
				for ch := range pcm {
					if !slices.Equal(decoded[ch], pcm[ch][start:start+n]) {
						t.Errorf("channel %d differs at block starting at frame %d", ch, start)
					}
				}
				start += n
			}
			if _, err := decoder.NextBlock(); !errors.Is(err, io.EOF) {
				t.Fatalf("decode after the final packet = %v, want EOF", err)
			}
		})
	}
}

func TestMP4ALACRequiresSeekableOutput(t *testing.T) {
	var output bytes.Buffer
	format := audio.Format{
		RateHz:   44100,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	_, err := audio.NewEncoder[int32](t.Context(), &output, alac.MP4{}, format)
	if !errors.Is(err, audio.ErrEncodeSeekRequired) || output.Len() != 0 {
		t.Fatalf("open on a forward-only writer = %v after %d output bytes", err, output.Len())
	}
}
