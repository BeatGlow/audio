package bitstream

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	"github.com/BeatGlow/audio/codec/aac/config"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/m4a"
)

func openProgressiveAAC(ctx context.Context, stream *io.SectionReader) (*Decoder, error) {
	track, err := mp4.FindAACTrack(ctx, stream)
	if errors.Is(err, mp4.ErrSampleLimit) {
		return nil, fmt.Errorf("%w: %w: %w", errPacketLimit, m4a.ErrSampleLimit, err)
	}
	if err != nil {
		return nil, err
	}
	config, err := config.ParseASC(track.Config)
	if err != nil {
		return nil, FormatError(err)
	}
	var core *aaclc.Decoder
	if config.SBR != 1 {
		core, err = heaac.NewCoreDecoder(config)
		if err != nil {
			return nil, FormatError(err)
		}
	}
	var cursor int
	limit := maxADTSFrame
	readPacket := func(buffer []byte) ([]byte, error) {
		if cursor == len(track.Samples) {
			return nil, io.EOF
		}
		sample := track.Samples[cursor]
		if sample.Size == 0 || uint64(sample.Size) > uint64(min(limit, len(buffer))) {
			return nil, fmt.Errorf("%w: AAC access unit size %d", audio.ErrUnsupportedFormat, sample.Size)
		}
		packet := buffer[:sample.Size]
		if _, err := stream.ReadAt(packet, int64(sample.Offset)); err != nil {
			return nil, err
		}
		cursor++
		return packet, nil
	}
	if config.SBR < 0 && len(track.Samples) > 0 {
		if err := probeAACExtension(readPacket, config, core, len(track.Samples)); err != nil {
			return nil, err
		}
		cursor = 0
	}

	var d *Decoder
	framesPerPacket := aaclc.SamplesPerFrame
	if config.SBR == 1 {
		d, err = newMP4HEAAC(ctx, config, core)
		if err != nil {
			return nil, err
		}
		framesPerPacket *= d.format.RateHz / config.SamplingFrequency
	} else {
		d = newAACLCStream(ctx, core)
		if d.integer != nil {
			limit -= adts.HeaderSize
		}
	}
	d.readPacket = readPacket
	rate := d.format.RateHz
	available := int64(len(track.Samples)) * int64(framesPerPacket)
	duration := aacTimeToFrames(track.MediaDuration, track.Timescale, rate, available)
	if track.HasEdit {
		d.skip = aacTimeToFrames(track.EditStart, track.Timescale, rate, duration)
		duration = aacTimeToFrames(track.EditDuration, track.MovieTimescale, rate, duration-d.skip)
	}
	d.remaining, d.count = duration, duration
	return d, nil
}

// Convert with round-to-nearest and clamp to the decoded extent before
// multiplying, so malicious container time values cannot overflow.
func aacTimeToFrames(ticks uint64, scale uint32, rate int, available int64) int64 {
	whole, fraction := ticks/uint64(scale), ticks%uint64(scale)
	if whole > uint64(available/int64(rate)) {
		return available
	}
	samples := int64(whole)*int64(rate) +
		int64((fraction*uint64(rate)+uint64(scale)/2)/uint64(scale))
	return min(samples, available)
}
