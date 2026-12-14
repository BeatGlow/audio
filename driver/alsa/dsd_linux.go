//go:build linux && (amd64 || arm64)

package alsa

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"unsafe"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

type dsdTransport struct {
	format sampleFormat
	bytes  int
	little bool
}

// ALSA portable sample-format numbers from include/uapi/sound/asound.h.
const (
	formatS24PackedLE sampleFormat = 32
	formatDSDU8       sampleFormat = 48
	formatDSDU16LE    sampleFormat = 49
	formatDSDU32LE    sampleFormat = 50
	formatDSDU16BE    sampleFormat = 51
	formatDSDU32BE    sampleFormat = 52
)

func playDSD(ctx context.Context, name string, source media.DSDSource, dsd media.DSDFormat, mode DSDMode) error {
	if mode == DSDOverPCM {
		carrier, err := media.NewDoPReader(source)
		if err != nil {
			return err
		}
		return playDoP(ctx, name, carrier)
	}
	candidates := []dsdTransport{
		{format: formatDSDU32BE, bytes: 4},
		{format: formatDSDU32LE, bytes: 4, little: true},
		{format: formatDSDU16BE, bytes: 2},
		{format: formatDSDU16LE, bytes: 2, little: true},
		{format: formatDSDU8, bytes: 1},
	}
	var failures error
	for _, transport := range candidates {
		if dsd.RateHz%(8*transport.bytes) != 0 {
			continue
		}
		device, err := openExactDSDDevice(ctx, name, dsd.RateHz/(8*transport.bytes), dsd.Layout, transport.format)
		if err == nil {
			err := writeNativeDSD(ctx, device, source, dsd, transport)
			return errors.Join(err, device.close())
		}
		failures = errors.Join(failures, err)
	}
	return failures
}

func openExactDSDDevice(ctx context.Context, name string, rate int, layout audio.Layout, format sampleFormat) (*alsaPlaybackPCM, error) {
	device, actualRate, _, err := openPlaybackDevice(ctx, PlaybackConfig{
		Device: name, RateHz: rate, Channels: len(layout),
		PeriodTime: DefaultPeriodTime, BufferTime: DefaultBufferTime,
	}, format)
	if err != nil {
		return nil, err
	}
	if actualRate != rate {
		return nil, errors.Join(fmt.Errorf("alsa: DSD carrier requires %d Hz, device selected %d Hz", rate, actualRate), device.close())
	}
	actualLayout, _, err := device.channelLayout(len(layout))
	if err == nil && !slices.Equal(layout, actualLayout) {
		err = fmt.Errorf("alsa: DSD channel order %v differs from hardware order %v", layout, actualLayout)
	}
	if err != nil {
		return nil, errors.Join(err, device.close())
	}
	return device, nil
}

func playDoP(ctx context.Context, name string, carrier *media.DoPReader) error {
	format := carrier.PCMFormat()
	channels := len(format.Layout)
	var failures error
	for _, t := range []dsdTransport{{format: formatInt32, bytes: 4}, {format: formatS24PackedLE, bytes: 3}} {
		device, err := openExactDSDDevice(ctx, name, format.RateHz, format.Layout, t.format)
		if err == nil {
			err := writeDoP(ctx, device, carrier, channels, t.bytes)
			return errors.Join(err, device.close())
		}
		failures = errors.Join(failures, err)
	}
	return failures
}

func writeDoP(ctx context.Context, device playbackPCM, carrier io.Reader, channels, width int) error {
	const silence = 0x69
	raw := make([]byte, 1024*3*channels)
	packed := make([]byte, 1024*width*channels)
	write := func(n int) error {
		words := n / 3
		for i := range words {
			copy(packed[(i+1)*width-3:(i+1)*width], raw[3*i:3*i+3])
		}
		return writeDSDFrames(ctx, device, packed[:words*width], width*channels)
	}
	writeLock := func() error {
		// The receiver needs 32 consecutive markers to lock onto DoP.
		marker := byte(0x05)
		for frame := range 32 {
			for ch := range channels {
				i := 3 * (frame*channels + ch)
				raw[i], raw[i+1], raw[i+2] = silence, silence, marker
			}
			marker ^= 0xff
		}
		return write(32 * 3 * channels)
	}
	if err := writeLock(); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(carrier, raw)
		if n%(3*channels) != 0 {
			return io.ErrUnexpectedEOF
		}
		if n > 0 {
			if writeErr := write(n); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return device.drain(ctx, device.generation())
		}
		if err != nil {
			return err
		}
	}
}

func writeNativeDSD(ctx context.Context, device playbackPCM, source io.Reader, format media.DSDFormat, transport dsdTransport) error {
	const silence = 0x69
	channels, width := len(format.Layout), transport.bytes
	frameBytes := channels * width
	raw := make([]byte, 1024*frameBytes)
	packed := make([]byte, len(raw))
	remaining := (format.SampleCount / 8) * int64(channels)
	if format.SampleCount%8 != 0 {
		remaining += int64(channels)
	}
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := int(min(remaining, int64(len(raw))))
		if _, err := io.ReadFull(source, raw[:n]); err != nil {
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		remaining -= int64(n)
		if bits := format.SampleCount % 8; remaining == 0 && bits != 0 {
			mask := byte(0xff << (8 - bits))
			for i := n - channels; i < n; i++ {
				raw[i] = raw[i]&mask | silence&^mask
			}
		}
		frames := (n + frameBytes - 1) / frameBytes
		for i := n; i < frames*frameBytes; i++ {
			raw[i] = silence
		}
		for frame := range frames {
			for ch := range channels {
				in := frame*frameBytes + ch
				out := frame*frameBytes + ch*width
				for j := range width {
					byteIndex := j
					if transport.little {
						byteIndex = width - 1 - j
					}
					packed[out+byteIndex] = raw[in+j*channels]
				}
			}
		}
		if err := writeDSDFrames(ctx, device, packed[:frames*frameBytes], frameBytes); err != nil {
			return err
		}
	}
	return device.drain(ctx, device.generation())
}

func writeDSDFrames(ctx context.Context, device playbackPCM, data []byte, frameBytes int) error {
	if len(data) == 0 {
		return nil
	}
	var pin runtime.Pinner
	pin.Pin(&data[0])
	defer pin.Unpin()
	for len(data) > 0 {
		frames := len(data) / frameBytes
		n, err := device.writeFrames(ctx, device.generation(), unsafe.Pointer(&data[0]), frames)
		if err != nil {
			return err
		}
		if n <= 0 || n > frames {
			return io.ErrNoProgress
		}
		data = data[n*frameBytes:]
	}
	return nil
}
