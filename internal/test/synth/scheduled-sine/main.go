// Command scheduled-sine plays or renders a short phrase with timed controls.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/pcm"
	"github.com/BeatGlow/audio/synth"
)

const (
	sampleRate = 48000
	channels   = 2
	blockSize  = 256
)

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *out); err != nil {
		stop()
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, path string) (err error) {
	if path != "" {
		return writeWAV(ctx, path)
	}

	device, err := driver.OpenPlayback(ctx, sampleRate, channels)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, device.Close()) }()
	voice, frames, err := phrase(device.PCMFormat())
	if err != nil {
		return err
	}
	if err := render(ctx, voice, device, frames); err != nil {
		return err
	}
	return device.Drain()
}

func phrase(format audio.PCMFormat) (synth.Voice[float32], int, error) {
	voice, err := (synth.Sine[float32]{}).NewVoice(format)
	if err != nil {
		return nil, 0, err
	}
	at := func(ms int64) int64 { return ms * int64(format.RateHz) / 1000 }
	note := func(ms int64, hz float64) synth.VoiceEvent {
		return synth.TriggerAt(at(ms), synth.Pitch{Kind: synth.PitchHz, Value: hz}, 0.2, 0)
	}
	for _, event := range []synth.VoiceEvent{
		synth.SetPanAt(at(31), -0.65),
		note(31, 440),
		synth.ReleaseAt(at(320)),
		synth.SetPanAt(at(370), 0.65),
		note(370, 554.365),
		synth.ReleaseAt(at(655)),
		synth.SetPanAt(at(705), 0),
		note(705, 659.255),
		synth.FadeAt(at(950), at(110)),
	} {
		if err := voice.Schedule(event); err != nil {
			return nil, 0, err
		}
	}
	return voice, int(at(1140)), nil
}

func render[T audio.Sample](ctx context.Context, source audio.Source[T], sink audio.Sink[T], frames int) error {
	buffer := make(audio.Buffer[T], len(source.PCMFormat().Layout))
	for i := range buffer {
		buffer[i] = make([]T, blockSize)
	}
	for left := frames; left > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := min(left, blockSize)
		for i := range buffer {
			buffer[i] = buffer[i][:block]
		}
		n, err := source.ReadFrames(buffer)
		if err != nil {
			return err
		}
		if n != block {
			return io.ErrUnexpectedEOF
		}
		n, err = sink.WriteFrames(buffer)
		if err != nil {
			return err
		}
		if n != block {
			return io.ErrShortWrite
		}
		left -= block
	}
	return nil
}

func writeWAV(ctx context.Context, path string) (err error) {
	format := audio.PCMFormat{
		RateHz: sampleRate, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
	}
	voice, frames, err := phrase(format)
	if err != nil {
		return err
	}
	encoding := audio.PCMEncoding{Kind: audio.SignedPCM, Bits: 16}
	source, err := pcm.ConvertSource[int16](voice, encoding)
	if err != nil {
		return err
	}

	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err := writeWAVHeader(file, frames); err != nil {
		return err
	}
	sink, err := pcm.NewRawSink[int16](file, source.PCMFormat(), binary.LittleEndian)
	if err != nil {
		return err
	}
	return render(ctx, source, sink, frames)
}

func writeWAVHeader(w io.Writer, frames int) error {
	const bytesPerFrame = channels * 2
	dataBytes := uint32(frames * bytesPerFrame)
	header := [44]byte{}
	le := binary.LittleEndian
	copy(header[0:], "RIFF")
	le.PutUint32(header[4:], 36+dataBytes)
	copy(header[8:], "WAVEfmt ")
	le.PutUint32(header[16:], 16)
	le.PutUint16(header[20:], 1) // Integer PCM.
	le.PutUint16(header[22:], channels)
	le.PutUint32(header[24:], sampleRate)
	le.PutUint32(header[28:], sampleRate*bytesPerFrame)
	le.PutUint16(header[32:], bytesPerFrame)
	le.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	le.PutUint32(header[40:], dataBytes)
	n, err := w.Write(header[:])
	if err == nil && n != len(header) {
		return io.ErrShortWrite
	}
	return err
}
