package synth_test

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

func TestSequencerOverlapsTracksAndKeepsReleaseThroughRests(t *testing.T) {
	format := testClipFormat(8)
	envelope, err := synth.NewADSR(0, 0, 1, 250*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	releasing := constantClip[float32](t, format, 1, envelope)
	gated := constantClip[float32](t, format, 1, nil)
	tracks := []synth.Track[float32]{
		{
			Instrument: releasing,
			Notes: []synth.Note{
				synth.Silence(60 * time.Millisecond), {
					Duration:    140 * time.Millisecond,
					FrequencyHz: 2,
					Gain:        .5,
				},
				{
					Duration:    220 * time.Millisecond,
					FrequencyHz: 2,
					Gain:        .25,
				}, synth.Silence(400 * time.Millisecond),
			},
		},
		{
			Instrument: gated,
			Notes: []synth.Note{
				synth.Silence(250 * time.Millisecond), {
					Duration:    250 * time.Millisecond,
					FrequencyHz: 2,
					Gain:        .5,
				},
			},
		},
	}
	want := []float32{.5, .25, .75, .75, .125, 0, 0}
	for _, size := range []int{1, 3, 10} {
		seq, err := synth.NewSequencer(format, 880*time.Millisecond, tracks...)
		if err != nil {
			t.Fatal(err)
		}
		got := readScore(t, seq, size)
		if !slices.Equal(got, want) {
			t.Fatalf("size %d: got %v, want %v", size, got, want)
		}
	}
}

func TestSequencerSilentScoresAndExclusiveEndAtOutputRate(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		format := audio.Format{
			RateHz: rate,
			Layout: audio.Layout{audio.Mono},
			Encoding: audio.Encoding{
				Kind: audio.UnsignedPCM,
				Bits: 8,
			},
		}
		seq, err := synth.NewSequencer[uint8](format, time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]uint8, 50)
		n, err := seq.ReadFrames(audio.Buffer[uint8]{buf})
		if n != rate/1000 || !errors.Is(err, io.EOF) {
			t.Fatalf("at %d Hz got %d frames with %v", rate, n, err)
		}
		for i, value := range buf {
			want := uint8(0)
			if i < n {
				want = 128
			}
			if value != want {
				t.Fatalf("at %d Hz frame %d: got %d, want %d", rate, i, value, want)
			}
		}
		empty, err := synth.NewSequencer[uint8](format, 0)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := empty.ReadFrames(nil); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("empty score got %d frames with %v", n, err)
		}
	}
}

func TestSequencerClipsLikeAudioMixer(t *testing.T) {
	t.Run("floating point", func(t *testing.T) {
		compareMixes(t, testClipFormat(8), []float32{.75, .75, -.125}, float32(1))
	})
	t.Run("unsigned midpoint", func(t *testing.T) {
		compareMixes(t, audio.Format{
			RateHz: 8,
			Layout: audio.Layout{audio.Mono},
			Encoding: audio.Encoding{
				Kind: audio.UnsignedPCM,
				Bits: 8,
			},
		}, []uint8{228, 228, 128}, uint8(255))
	})
	t.Run("signed lower limit", func(t *testing.T) {
		compareMixes(t, audio.Format{
			RateHz: 8,
			Layout: audio.Layout{audio.Mono},
			Encoding: audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 16,
			},
		}, []int16{-26000, -26000, 1000}, int16(-32768))
	})
}

func compareMixes[T audio.Sample](t *testing.T, format audio.Format, values []T, clipped T) {
	t.Helper()
	const duration = 250 * time.Millisecond
	tracks := make([]synth.Track[T], 0, len(values))
	sources := make([]audio.Source[T], 0, len(values))
	for _, value := range values {
		instrument := constantClip(t, format, value, nil)
		tracks = append(tracks, synth.Track[T]{
			Instrument: instrument,
			Notes: []synth.Note{
				{
					Duration:    duration,
					FrequencyHz: 2,
					Gain:        1,
				},
			},
		})
		voice, err := instrument.NewVoice(format)
		if err != nil {
			t.Fatal(err)
		}
		if err := voice.Schedule(synth.TriggerAt(0, synth.Pitch{
			Kind:  synth.PitchHz,
			Value: 2,
		}, 1, 0)); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, ioLimitedVoice[T]{
			Source: voice,
			frames: 2,
		})
	}
	sink := &collectMix[T]{format: format}
	mixer, err := audio.NewMixer[T](sink, sources...)
	if err != nil {
		t.Fatal(err)
	}
	if err := mixer.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	seq, err := synth.NewSequencer(format, duration, tracks...)
	if err != nil {
		t.Fatal(err)
	}
	got := readScore(t, seq, 1)
	if !slices.Equal(got, sink.pcm) || !slices.Equal(got, []T{clipped, clipped}) {
		t.Fatalf("score %v and mixer %v, want two clipped samples at %v", got, sink.pcm, clipped)
	}
}

func constantClip[T audio.Sample](
	t *testing.T, format audio.Format, value T, envelope synth.Envelope,
) *synth.PCMInstrument[T, T] {
	t.Helper()
	instrument, err := synth.NewPCMInstrument[T](synth.PCMInstrumentConfig[T]{
		Samples: audio.Buffer[T]{{value}},
		Format:  format,
		RootHz:  2,
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   1,
		},
		Envelope: envelope,
	})
	if err != nil {
		t.Fatal(err)
	}
	return instrument
}

func readScore[T audio.Sample](t *testing.T, seq *synth.Sequencer[T], size int) []T {
	t.Helper()
	var got []T
	block := make([]T, size)
	for {
		n, err := seq.ReadFrames(audio.Buffer[T]{block})
		got = append(got, block[:n]...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || n == 0 {
			t.Fatalf("read %d frames with %v", n, err)
		}
	}
	if n, err := seq.ReadFrames(audio.Buffer[T]{block}); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("after score end read %d with %v", n, err)
	}
	return got
}

type ioLimitedVoice[T audio.Sample] struct {
	audio.Source[T]
	frames int
}

func (s ioLimitedVoice[T]) ReadFrames(out audio.Buffer[T]) (int, error) {
	n, err := s.Source.ReadFrames(audio.Buffer[T]{out[0][:s.frames]})
	if err != nil {
		return n, err
	}
	return n, io.EOF
}

type collectMix[T audio.Sample] struct {
	format audio.Format
	pcm    []T
}

func (s *collectMix[T]) PCMFormat() audio.Format { return s.format }

func (s *collectMix[T]) WriteFrames(in audio.Buffer[T]) (int, error) {
	s.pcm = append(s.pcm, in[0]...)
	return len(in[0]), nil
}
