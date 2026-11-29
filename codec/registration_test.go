package codec_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
)

func TestApplicationCanRegisterItsOwnDecoder(t *testing.T) {
	const magic = "BG-CUSTOM-PCM"
	audio.RegisterFormat("custom PCM", magic, func(_ context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
		if _, err := io.ReadFull(r, make([]byte, len(magic))); err != nil {
			return audio.DecodeBackend{}, err
		}
		return audio.DecodeBackend{
			Format: audio.Format{
				RateHz: cfg.SampleRate, Layout: audio.Layout{audio.Mono},
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			},
			Read: func() (any, error) {
				var frame [2]byte
				if _, err := io.ReadFull(r, frame[:]); err != nil {
					return nil, err
				}
				return audio.Block[int32]{{int32(int16(binary.LittleEndian.Uint16(frame[:])))}}, nil
			},
			Close: func() error { return nil },
		}, nil
	})

	input := append([]byte(magic), 0x00, 0x10, 0x00, 0xc0)
	d, err := audio.NewDecoder(bytes.NewBuffer(input), audio.Block[int32]{make([]int32, 2)}, audio.WithSampleRate(32000))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if format := d.PCMFormat(); format.RateHz != 32000 || !slices.Equal(format.Layout, audio.Layout{audio.Mono}) {
		t.Fatalf("custom decoder format = %+v", format)
	}
	block, err := d.NextBlock()
	if err != nil || len(block) != 1 || !slices.Equal(block[0], []int32{4096, -16384}) {
		t.Fatalf("custom decoder returned %v, %v", block, err)
	}
}

func TestApplicationCanRegisterItsOwnTracker(t *testing.T) {
	const magic, title = "BG-TRACK", "Test tune"
	tracker.RegisterFormat("custom tracker", len(magic), func(prefix []byte) bool { return string(prefix) == magic },
		len(magic), len(magic)+len(title),
		func(r io.Reader) (*byte, error) {
			data := make([]byte, len(magic)+len(title)+1)
			if _, err := io.ReadFull(r, data); err != nil {
				return nil, err
			}
			if string(data[:len(magic)]) != magic {
				return nil, errors.New("invalid custom tracker signature")
			}
			return &data[len(data)-1], nil
		},
		func(note *byte) (customReplay, tracker.ReplayConfig[int32], error) {
			return customReplay{key: *note}, tracker.ReplayConfig[int32]{
				Channels: 1, VoiceLimit: 1, OrderRows: []int{1},
				InitialTiming: tracker.TickTiming{SecondsPerTick: .02, TicksPerRow: 1},
				Instruments:   map[tracker.InstrumentID]synth.Instrument[int32]{1: synth.Sine[int32]{}},
			}, nil
		})

	input := bytes.NewReader(append([]byte(magic+title), 69))
	d, err := audio.NewDecoder[int32](input, nil, audio.WithSampleRate(24000))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if d.Metadata().Title() != title || d.PCMFormat().RateHz != 24000 {
		t.Fatalf("custom tracker title = %q, format = %+v", d.Metadata().Title(), d.PCMFormat())
	}
	block, err := d.NextBlock()
	if err != nil || len(block) != 2 || !slices.ContainsFunc(block[0], func(v int32) bool { return v != 0 }) {
		t.Fatalf("custom tracker returned %d channels without an audible note, error %v", len(block), err)
	}
}

type customReplay struct{ key byte }

func (customReplay) Reset() error { return nil }

func (r customReplay) StepTick(tick *tracker.TickContext) error {
	_, err := tick.StartVoice(0, 1, synth.Trigger{
		Pitch: synth.Pitch{Kind: synth.PitchHz, Value: 440 * math.Exp2((float64(r.key)-69)/12)},
		Gain:  .4,
	}, tracker.CutPrior)
	return err
}
