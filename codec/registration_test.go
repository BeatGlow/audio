package codec_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func TestApplicationCanRegisterItsOwnDecoder(t *testing.T) {
	const magic = "BG-CUSTOM-PCM"
	audio.RegisterFormat(
		"custom PCM",
		magic,
		func(_ context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
			if _, err := io.ReadFull(r, make([]byte, len(magic))); err != nil {
				return audio.DecodeBackend{}, err
			}
			return audio.DecodeBackend{
				Format: audio.Format{
					RateHz: cfg.SampleRate,
					Layout: audio.Layout{audio.Mono},
					Encoding: audio.Encoding{
						Kind: audio.SignedPCM,
						Bits: 16,
					},
				},
				Read: func() (any, error) {
					var frame [2]byte
					if _, err := io.ReadFull(r, frame[:]); err != nil {
						return nil, err
					}
					return audio.Buffer[int32]{{int32(int16(binary.LittleEndian.Uint16(frame[:])))}}, nil
				},
				Close: func() error { return nil },
			}, nil
		},
	)

	input := append([]byte(magic), 0x00, 0x10, 0x00, 0xc0)
	d, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(input),

		audio.WithSampleRate(32000),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if format := d.PCMFormat(); format.RateHz != 32000 || !slices.Equal(format.Layout, audio.Layout{audio.Mono}) {
		t.Fatalf("custom decoder format = %+v", format)
	}
	block := audio.Buffer[int32]{make([]int32, 2)}
	if n, err := d.ReadFrames(block); err != nil || n != 2 || !slices.Equal(block[0], []int32{4096, -16384}) {
		t.Fatalf("custom decoder returned %d frames, %v, %v", n, block, err)
	}
}

func TestApplicationCanRegisterItsOwnTracker(t *testing.T) {
	const magic, songName = "BG-TRACK", "Test tune"
	type module struct {
		key      byte
		songName string
	}
	tracker.RegisterFormat(
		"custom tracker",
		len(magic),
		func(prefix []byte) bool { return string(prefix) == magic },
		func(r io.Reader) (*module, error) {
			header := make([]byte, len(magic)+1)
			if _, err := io.ReadFull(r, header); err != nil {
				return nil, err
			}
			if string(header[:len(magic)]) != magic {
				return nil, errors.New("invalid custom tracker signature")
			}
			size := int(header[len(magic)])
			data := make([]byte, size+1)
			if _, err := io.ReadFull(r, data); err != nil {
				return nil, err
			}
			return &module{
				key:      data[size],
				songName: string(data[:size]),
			}, nil
		},
		func(m *module) (customReplay, tracker.ReplayConfig[int32], error) {
			return customReplay{key: m.key}, tracker.ReplayConfig[int32]{
				Channels:   1,
				VoiceLimit: 1,
				OrderRows:  []int{1},
				InitialTiming: tracker.TickTiming{
					SecondsPerTick: .02,
					TicksPerRow:    1,
				},
				Instruments: map[tracker.InstrumentID]synth.Instrument[int32]{1: synth.Sine[int32]{}},
			}, nil
		},
		func(m *module) tag.Metadata {
			return tag.NewMetadata([]tag.SourceTag{{
				Key:        tag.Title,
				Namespace:  "custom tracker",
				Name:       "song name",
				Values:     []string{m.songName},
				Normalized: []string{strings.ToUpper(m.songName)},
			}}, nil)
		},
	)

	_, err := audio.NewDecoder[int32](t.Context(), strings.NewReader(magic))
	if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.HasPrefix(err.Error(), "tracker: open custom tracker: ") {
		t.Errorf("opening truncated tracker returned %v", err)
	}

	input := append([]byte(magic), byte(len(songName)))
	input = append(input, songName...)
	input = append(input, 69)
	d, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(input), audio.WithSampleRate(24000))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if d.Metadata().Title() != "TEST TUNE" || d.PCMFormat().RateHz != 24000 {
		t.Fatalf("custom tracker title = %q, format = %+v", d.Metadata().Title(), d.PCMFormat())
	}
	if tags := d.Metadata().SourceTags(); len(tags) != 1 || tags[0].Name != "song name" ||
		!slices.Equal(tags[0].Values, []string{songName}) {
		t.Fatalf("custom tracker source tags = %+v", tags)
	}
	block, err := d.NextBlock()
	if err != nil || len(block) != 2 || !slices.ContainsFunc(block[0], func(v int32) bool { return v != 0 }) {
		t.Fatalf("custom tracker returned %d channels without an audible note, error %v", len(block), err)
	}
	input[len(input)-1] = 0
	bad, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bad.Close() })
	if _, err := bad.NextBlock(); !errors.Is(err, errors.ErrUnsupported) || !strings.HasPrefix(err.Error(), "tracker: replay custom tracker: ") {
		t.Errorf("rendering the invalid module returned %v", err)
	}
}

var trackerCancellationTestID atomic.Uint64

func TestRegisteredTrackerStopsReadingOnCancellation(t *testing.T) {
	// The decoder registry retains registrations for the life of the process.
	// Use a fresh signature when the Go test runner repeats this test.
	magic := string(binary.BigEndian.AppendUint64(
		[]byte("AUDIT-TRACKER-CANCEL"),
		trackerCancellationTestID.Add(1),
	))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := strings.NewReader(magic + "payload")
	positionBeforeCancel := 0
	tracker.RegisterFormat(
		"cancelable tracker",
		len(magic),
		func(prefix []byte) bool { return string(prefix) == magic },
		func(r io.Reader) (*byte, error) {
			header := make([]byte, len(magic))
			if _, err := io.ReadFull(r, header); err != nil {
				return nil, err
			}
			positionBeforeCancel = input.Len()
			cancel()
			var payload [1]byte
			_, err := io.ReadFull(r, payload[:])
			return &payload[0], err
		},
		func(*byte) (customReplay, tracker.ReplayConfig[int32], error) {
			return customReplay{}, tracker.ReplayConfig[int32]{}, errors.New("configured a canceled tracker")
		},
		nil,
	)
	decoder, err := audio.NewDecoder[int16](ctx, input)
	if decoder != nil {
		_ = decoder.Close()
	}
	if !errors.Is(err, context.Canceled) || positionBeforeCancel != len("payload") || input.Len() != positionBeforeCancel {
		t.Fatalf("decoder returned %v with %d bytes remaining, want cancellation with the payload unread", err, input.Len())
	}
}

type customReplay struct{ key byte }

func (customReplay) Reset() error { return nil }

func (r customReplay) StepTick(tick *tracker.TickContext) error {
	if r.key == 0 {
		return errors.ErrUnsupported
	}
	_, err := tick.StartVoice(0, 1, synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchHz,
			Value: 440 * math.Exp2((float64(r.key)-69)/12),
		},
		Gain: .4,
	}, tracker.CutPrior)
	return err
}
