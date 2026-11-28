package audio_test

import (
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/pcm"
)

type testPCMSource struct {
	format pcm.Format
	values []int16
	chunk  int
}

func (s *testPCMSource) PCMFormat() pcm.Format { return s.format }
func (s *testPCMSource) ReadFrames(dst pcm.Buffer[int16]) (int, error) {
	n := copy(dst[0][:min(s.chunk, len(dst[0]))], s.values)
	s.values = s.values[n:]
	if len(s.values) == 0 {
		return n, io.EOF
	}
	return n, nil
}

type testPCMSink struct {
	format pcm.Format
	values []int16
}

func (s *testPCMSink) PCMFormat() pcm.Format     { return s.format }
func (s *testPCMSink) PreferredBlockFrames() int { return 3 }
func (s *testPCMSink) WriteFrames(src pcm.Buffer[int16]) (int, error) {
	s.values = append(s.values, src[0][0])
	return 1, nil
}

func TestMixerKeepsLongerSourceAndClipsIntegerPeaks(t *testing.T) {
	format := pcm.Format{
		RateHz: 48000, Layout: pcm.ChannelLayout{pcm.Mono},
		Encoding: pcm.Encoding{Kind: pcm.SignedPCM, Bits: 16},
	}
	sink := &testPCMSink{format: format}
	a := &testPCMSource{format: format, values: []int16{30000, -30000}, chunk: 1}
	b := &testPCMSource{format: format, values: []int16{10000, -10000, 20, 30, 40}, chunk: 2}
	mixer, err := audio.NewMixer(sink, a, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := mixer.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []int16{32767, -32768, 20, 30, 40}; !slices.Equal(sink.values, want) {
		t.Fatalf("mixed output %v, want %v", sink.values, want)
	}
}

func TestMixerRejectsAFormatThatNeedsAnAdapter(t *testing.T) {
	format := pcm.Format{
		RateHz: 48000, Layout: pcm.ChannelLayout{pcm.FrontLeft, pcm.FrontRight},
		Encoding: pcm.Encoding{Kind: pcm.SignedPCM, Bits: 16},
	}
	for _, test := range []struct {
		name string
		edit func(*pcm.Format)
	}{
		{"rate", func(f *pcm.Format) { f.RateHz = 44100 }},
		{"layout order", func(f *pcm.Format) { f.Layout[0], f.Layout[1] = f.Layout[1], f.Layout[0] }},
		{"valid bits", func(f *pcm.Format) { f.Encoding.Bits = 12 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := format.Clone()
			test.edit(&input)
			_, err := audio.NewMixer(&testPCMSink{format: format}, &testPCMSource{format: input})
			if !errors.Is(err, pcm.ErrFormat) {
				t.Fatalf("got %v, want a format error", err)
			}
		})
	}
}
