package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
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
