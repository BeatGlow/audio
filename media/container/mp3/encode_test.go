package mp3_test

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp3"
	"github.com/BeatGlow/audio/tag"
)

func titled(s string) tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{s}, Scope: tag.ScopeTrack}}, nil)
}

func TestWriteRejects(t *testing.T) {
	good := floatFormat(44100, 2)
	pcm := tone(2, 3000, 1)
	for _, tc := range []struct {
		name     string
		kbps     int
		format   audio.Format
		pcm      audio.Buffer[float32]
		declared int64 // zero for none
		forward  bool
		meta     tag.Metadata
		strict   bool
	}{
		{"unsupported rate", 128, floatFormat(22050, 2), tone(2, 3000, 1), 3000, false, tag.Metadata{}, false},
		{"unknown bitrate", 100, good, pcm, 3000, false, tag.Metadata{}, false},
		{"six channels", 128, audio.Format{RateHz: 44100, Layout: audio.Surround51Layout, Encoding: good.Encoding}, tone(6, 100, 1), 100, false, tag.Metadata{}, false},
		{"integer input", 128, audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}, nil, 0, false, tag.Metadata{}, false},
		{"unknown length forward only", 128, good, pcm, 0, true, tag.Metadata{}, false},
		{"strict metadata", 128, good, pcm, 3000, false,
			tag.NewMetadata([]tag.SourceTag{{Key: tag.NowPlaying, Values: []string{"x"}, Scope: tag.ScopeStream}}, nil), true},
		{"no frames", 128, good, tone(2, 0, 1), 0, false, tag.Metadata{}, false},
		{"declared more", 128, good, pcm, 4000, false, tag.Metadata{}, false},
		{"declared fewer", 128, good, pcm, 2000, false, tag.Metadata{}, false},
		{"declared zero frames", 128, good, tone(2, 0, 1), -1, false, tag.Metadata{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var no memFile
			var nw io.Writer = &no
			var nf bytes.Buffer
			if tc.forward {
				nw = struct{ io.Writer }{&nf}
			}
			var nopts []media.WriterOption
			if tc.declared != 0 {
				nopts = append(nopts, media.WithFrameCount(max(tc.declared, 0)))
			}
			nopts = append(nopts, media.WithMetadata(tc.meta))
			if tc.strict {
				nopts = append(nopts, media.WithStrictMetadata())
			}
			pcmIn := tc.pcm
			if pcmIn == nil {
				pcmIn = audio.Buffer[float32]{make([]float32, 10), make([]float32, 10)}
			}
			var ne error
			if tc.format.Encoding.Kind == audio.FloatPCM {
				ne = newEncode(t, nw, tc.kbps, tc.format, pcmIn, nopts...)
			} else {
				// Integer input is a different sample type.
				_, ne = media.NewWriter[int32](t.Context(), nw, mp3.Container{}, newCBR(tc.kbps), tc.format, nopts...)
			}
			if ne == nil {
				t.Fatal("the writer did not fail")
			}
		})
	}
}

func TestWriteThenReadBack(t *testing.T) {
	for _, declared := range []bool{false, true} {
		t.Run(fmt.Sprint("declared=", declared), func(t *testing.T) {
			const frames = 20001
			pcm := tone(2, frames, 3)
			var out memFile
			opts := []media.WriterOption{media.WithMetadata(titled("Round trip"))}
			if declared {
				opts = append(opts, media.WithFrameCount(frames))
			}
			if err := newEncode(t, &out, 192, floatFormat(44100, 2), pcm, opts...); err != nil {
				t.Fatal(err)
			}
			r, err := media.NewReader[float32](t.Context(), bytes.NewReader(out.buf))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if r.Metadata().Title() != "Round trip" {
				t.Errorf("title %q", r.Metadata().Title())
			}
			got, end := drain(r, 2)
			if endClass(end) != "eof" || len(got[0]) != frames {
				t.Fatalf("read %d frames, %v, want %d", len(got[0]), end, frames)
			}
			// The decoded signal follows the input, up to the coding error.
			var worst float64
			for i := range got[0] {
				worst = max(worst, float64(abs32(got[0][i]-pcm[0][i])))
			}
			if worst > 0.2 {
				t.Errorf("decoded signal differs from the input by %.3f", worst)
			}
		})
	}
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}
