// Package demoplay plays or renders synth demos.
package demoplay

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
)

const (
	sampleRate = 48000
	channels   = 2
	blockSize  = 256
)

// Phrase prepares the source and render length at the selected output format.
type Phrase func(audio.Format) (audio.Source[float32], int, error)

// Run plays a phrase on the default device or renders it to a WAV path.
func Run(ctx context.Context, path string, phrase Phrase) (err error) {
	if path != "" {
		return writeWAV(ctx, path, phrase)
	}

	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, device.Close()) }()
	negotiated, err := device.Configure(audio.Format{
		RateHz:   sampleRate,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	})
	if err != nil {
		return err
	}
	voice, frames, err := phrase(negotiated)
	if err != nil {
		return err
	}
	source, sink, err := driver.Connect(device, voice)
	if err != nil {
		return err
	}
	if err := render(ctx, source, sink, frames, blockSize); err != nil {
		return err
	}
	return device.Drain()
}

func render[T audio.Sample](ctx context.Context, source audio.Source[T], sink audio.Sink[T], frames, readSize int) error {
	buffer := make(audio.Buffer[T], len(source.PCMFormat().Layout))
	for i := range buffer {
		buffer[i] = make([]T, readSize)
	}
	for left := frames; left > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := min(left, readSize)
		for i := range buffer {
			buffer[i] = buffer[i][:block]
		}
		n, err := source.ReadFrames(buffer)
		if err != nil && (n != left || !errors.Is(err, io.EOF)) {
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

func writeWAV(ctx context.Context, path string, phrase Phrase) (err error) {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return RenderWAV(ctx, file, phrase)
}

// RenderWAV writes a bounded synth phrase as stereo 16-bit PCM.
func RenderWAV(ctx context.Context, output io.Writer, phrase Phrase) error {
	return RenderWAVAt(ctx, output, sampleRate, blockSize, phrase)
}

// RenderWAVAt writes stereo 16-bit PCM at the supplied rate and PCM read size.
func RenderWAVAt(ctx context.Context, output io.Writer, rate, readSize int, phrase Phrase) error {
	if rate <= 0 || int64(rate) > math.MaxUint32/(channels*2) || readSize <= 0 {
		return errors.New("invalid WAV render rate or read size")
	}
	format := audio.Format{
		RateHz: rate,
		Layout: audio.StereoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	voice, frames, err := phrase(format)
	if err != nil {
		return err
	}
	encoding := audio.Encoding{
		Kind: audio.SignedPCM,
		Bits: 16,
	}
	source, err := audio.ConvertSource[int16](voice, encoding)
	if err != nil {
		return err
	}

	if err := writeWAVHeader(output, frames, rate); err != nil {
		return err
	}
	sink, err := audio.NewRawSink[int16](output, source.PCMFormat(), binary.LittleEndian)
	if err != nil {
		return err
	}
	return render(ctx, source, sink, frames, readSize)
}

func writeWAVHeader(w io.Writer, frames, rate int) error {
	const bytesPerFrame = channels * 2
	if frames < 0 || int64(frames) > (math.MaxUint32-36)/bytesPerFrame {
		return errors.New("PCM data exceeds the RIFF WAV length limit")
	}
	dataBytes := uint32(frames) * bytesPerFrame
	header := [44]byte{}
	le := binary.LittleEndian
	copy(header[0:], "RIFF")
	le.PutUint32(header[4:], 36+dataBytes)
	copy(header[8:], "WAVEfmt ")
	le.PutUint32(header[16:], 16)
	le.PutUint16(header[20:], 1) // Integer PCM.
	le.PutUint16(header[22:], channels)
	le.PutUint32(header[24:], uint32(rate))
	le.PutUint32(header[28:], uint32(rate)*bytesPerFrame)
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
