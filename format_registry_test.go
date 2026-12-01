package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/wave"
)

func TestApplicationCanRegisterItsOwnDecoder(t *testing.T) {
	const magic = "BG-CUSTOM-PCM"
	audio.Register(audio.Registration{
		Name:  "custom PCM",
		Probe: audio.PrefixProbe(len(magic), func(p []byte) bool { return string(p) == magic }),
		OpenDecoder: func(_ context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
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
	})

	input := append([]byte(magic), 0x00, 0x10, 0x00, 0xc0)
	d, err := audio.NewDecoder[int32](
		t.Context(),
		bytes.NewBuffer(input),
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

func TestRegisterSharesDecoderInputAndListsEncoders(t *testing.T) {
	const signature = "BG-UNIFIED"
	name := fmt.Sprintf("%s/%d", t.Name(), len(audio.RegisteredEncoders()))
	pcm := audio.Format{
		RateHz: 8000, Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	open := func(_ context.Context, r io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
		header := make([]byte, len(signature))
		if _, err := io.ReadFull(r, header); err != nil {
			return audio.DecodeBackend{}, err
		}
		if string(header) != signature || !cfg.FormatRegistered(name) || cfg.FormatRegistered(name+"/encoder") {
			return audio.DecodeBackend{}, audio.ErrUnsupportedFormat
		}
		return audio.DecodeBackend{
			Format: pcm,
			Read: func() (any, error) {
				var sample int16
				if err := binary.Read(r, binary.LittleEndian, &sample); err != nil {
					return nil, err
				}
				return audio.Buffer[int32]{{int32(sample)}}, nil
			},
			Close: func() error { return nil },
		}, nil
	}
	audio.Register(audio.Registration{
		Name: name,
		Probe: func(_ context.Context, r io.ReaderAt) (bool, error) {
			_, err := r.ReadAt(make([]byte, 2), int64(len(signature)))
			return false, err
		},
		OpenDecoder: open,
	})
	ext := []string{".wav"}
	audio.Register(audio.Registration{
		Name: name,
		Probe: func(_ context.Context, r io.ReaderAt) (bool, error) {
			header := make([]byte, len(signature))
			_, err := r.ReadAt(header, 0)
			return string(header) == signature, err
		},
		OpenDecoder: open,
		OpenEncoder: wave.PCM{}.OpenEncoder,
		Extensions:  ext,
	})
	audio.Register(audio.Registration{
		Name: name + "/encoder", OpenEncoder: wave.PCM{}.OpenEncoder, Extensions: ext,
	})
	ext[0] = ".changed"

	data := append([]byte(signature), 0x34, 0x12)
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoder.Close() }()
	block := audio.Buffer[int32]{{0}}
	if n, err := decoder.ReadFrames(block); n != 1 || err != nil || block[0][0] != 0x1234 {
		t.Fatalf("decoded %d frames, sample %d, error %v", n, block[0][0], err)
	}

	encoders := audio.RegisteredEncoders()
	entries := encoders[len(encoders)-2:]
	if entries[0].Name != name || entries[1].Name != name+"/encoder" {
		t.Fatalf("encoder order or filtering is incorrect: %q, %q", entries[0].Name, entries[1].Name)
	}
	if entries[0].Extensions[0] != ".wav" || entries[1].Extensions[0] != ".wav" {
		t.Fatalf("registered extensions changed: %v, %v", entries[0].Extensions, entries[1].Extensions)
	}
	entries[1].Extensions[0] = ".changed"
	encoders = audio.RegisteredEncoders()
	if got := encoders[len(encoders)-1].Extensions[0]; got != ".wav" {
		t.Fatalf("extension snapshot changed the registry: %q", got)
	}
	var dst bytes.Buffer
	encoder, err := audio.NewEncoder[int32](t.Context(), &dst, entries[1].OpenEncoder, pcm, audio.WithEncodeFrameCount(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encoder.WriteFrames(block); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(dst.Bytes(), []byte("RIFF")) {
		t.Fatal("registered encoder did not produce WAVE output")
	}
}
