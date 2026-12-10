// Package module provides byte and PCM helpers for tracker formats.
package module

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

const MaxFileSize = 256 << 20

func Read(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		return nil, errors.New("module exceeds 256 MiB")
	}
	return data, nil
}

func Span(data []byte, offset, size int64) ([]byte, error) {
	if offset < 0 || size < 0 || offset > int64(len(data)) || size > int64(len(data))-offset {
		return nil, fmt.Errorf("module byte range at %d of length %d is out of bounds", offset, size)
	}
	return data[offset : offset+size], nil
}

func U16(data []byte) int   { return int(binary.LittleEndian.Uint16(data)) }
func U32(data []byte) int64 { return int64(binary.LittleEndian.Uint32(data)) }

func Name(data []byte) string {
	name, _, _ := strings.Cut(string(data), "\x00")
	return strings.TrimRight(name, " ")
}

// PCM decodes planar integer samples into normalized PCM. Delta accumulators
// wrap at the source width and restart at each plane.
func PCM(data []byte, offset, frames int64, channels, width int, signed, delta, bigEndian bool) (audio.Buffer[float64], error) {
	raw, err := Span(data, offset, frames*int64(channels*width))
	if err != nil {
		return nil, err
	}
	pcm := make(audio.Buffer[float64], channels)
	var order binary.ByteOrder = binary.LittleEndian
	if bigEndian {
		order = binary.BigEndian
	}
	half := 1 << (8*width - 1)
	mask := 2*half - 1
	for ch := range pcm {
		pcm[ch] = make([]float64, frames)
		var previous int
		for i := range pcm[ch] {
			value := int(raw[0])
			if width == 2 {
				value = int(order.Uint16(raw))
			}
			raw = raw[width:]
			if delta {
				previous = (previous + value) & mask
				value = previous
			}
			if signed {
				value = (value + half) & mask
			}
			pcm[ch][i] = float64(value-half) / float64(half)
		}
	}
	return pcm, nil
}

func Instrument[T audio.Sample](samples audio.Buffer[float64], rate int, loop, sustain *synth.SampleLoop, envelope synth.Envelope) (*synth.PCMInstrument[T, float64], error) {
	layout := audio.Layout{audio.Mono}
	if len(samples) == 2 {
		layout = audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		}
	}
	return synth.NewPCMInstrument[T](synth.PCMInstrumentConfig[float64]{
		Samples: samples,
		Format: audio.Format{
			RateHz: rate,
			Layout: layout,
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 64,
			},
		},
		RootHz:      440,
		Loop:        loop,
		SustainLoop: sustain,
		Envelope:    envelope,
	})
}

func Loop(start, end, frames int64, pingPong bool) (*synth.SampleLoop, error) {
	if start >= end || end > frames {
		return nil, fmt.Errorf("invalid loop %d to %d for %d source frames", start, end, frames)
	}
	loop := &synth.SampleLoop{
		StartFrame: start,
		EndFrame:   end,
	}
	if pingPong {
		loop.Mode = synth.LoopPingPong
	}
	return loop, nil
}

func Trigger(ctx *sequencer.TickContext, channel sequencer.ChannelID, instrument sequencer.InstrumentID, sourceHz, gain, pan float64) error {
	return TriggerAtOffset(ctx, channel, instrument, sourceHz, gain, pan, 0)
}

func TriggerAtOffset(ctx *sequencer.TickContext, channel sequencer.ChannelID, instrument sequencer.InstrumentID, sourceHz, gain, pan float64, offset int64) error {
	voice, err := ctx.StartVoice(channel, instrument, synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchSampleStep,
			Value: sourceHz / float64(ctx.RateHz()),
		},
		Gain:              gain,
		OffsetSourceFrame: offset,
	}, sequencer.CutPrior)
	if err != nil {
		return err
	}
	return ctx.Emit(voice, synth.SetPanAt(ctx.Frame(), pan))
}

func Emit(ctx *sequencer.TickContext, channel sequencer.ChannelID, event synth.VoiceEvent) error {
	voice, ok := ctx.ForegroundVoice(channel)
	if !ok {
		return nil
	}
	return ctx.Emit(voice, event)
}

// Orders resolves the S3M and IT skip and end markers. Each value is the
// index of a playable entry in the native order table.
func Orders(orders []uint8, patterns int) ([]int, error) {
	var playable []int
	for i, pattern := range orders {
		if pattern == 255 {
			break
		}
		if pattern == 254 {
			continue
		}
		if int(pattern) >= patterns {
			return nil, fmt.Errorf("order %d refers to missing pattern %d", i, pattern)
		}
		playable = append(playable, i)
	}
	if len(playable) == 0 {
		return nil, errors.New("module has no playable orders")
	}
	return playable, nil
}

// MaxPCMValues bounds decoded sample memory, including aliased file offsets.
const MaxPCMValues int64 = 16 << 20

func ReservePCM(remaining *int64, values int64) error {
	if values > *remaining {
		return errors.New("module exceeds the 16 million decoded PCM value limit")
	}
	*remaining -= values
	return nil
}

// SetSourceRate changes the sample step without moving the active cursor.
func SetSourceRate(ctx *sequencer.TickContext, channel sequencer.ChannelID, sourceHz float64) error {
	pitch := synth.Pitch{
		Kind:  synth.PitchSampleStep,
		Value: sourceHz / float64(ctx.RateHz()),
	}
	return Emit(ctx, channel, synth.SetPitchAt(ctx.Frame(), pitch))
}

// Approach moves toward target without overshooting.
func Approach(value, target, amount int) int {
	if value < target {
		return min(value+amount, target)
	}
	return max(value-amount, target)
}

// DecimalRow decodes a row number stored as two decimal nibbles.
func DecimalRow(value uint8) int { return int(value>>4)*10 + int(value&15) }

// SlideVolume applies the MOD/XM regular volume-slide nibbles.
func SlideVolume(volume int, param uint8) int {
	if up := int(param >> 4); up != 0 {
		return min(volume+up, 64)
	}
	return max(volume-int(param&15), 0)
}

// ResolveOrder maps an S3M or IT jump target to the next playable order.
func ResolveOrder(orders []int, native int) (int, bool) {
	for i, order := range orders {
		if order >= native {
			return i, true
		}
	}
	return 0, false
}

// Remember updates effect memory for a nonzero parameter.
func Remember(memory *uint8, param uint8) {
	if param != 0 {
		*memory = param
	}
}

// ApproachPeriod is Approach for profiles with fractional periods.
func ApproachPeriod(value, target, amount float64) float64 {
	if value < target {
		return min(value+amount, target)
	}
	return max(value-amount, target)
}
