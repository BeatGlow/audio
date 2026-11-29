package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

func TestRawSourceKeepsPacked24BitValuesAndChannelOrder(t *testing.T) {
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 24,
		},
	}
	for _, test := range []struct {
		name  string
		order binary.ByteOrder
		data  []byte
	}{
		{
			"little",
			binary.LittleEndian,
			[]byte{0, 0, 0x80, 0xff, 0xff, 0x7f, 1},
		},
		{
			"big",
			binary.BigEndian,
			[]byte{0x80, 0, 0, 0x7f, 0xff, 0xff, 1},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			source, err := audio.NewRawSource[int32](bytes.NewReader(test.data), format, test.order)
			if err != nil {
				t.Fatal(err)
			}
			samples := audio.Buffer[int32]{{0, 0}, {0, 0}}
			n, err := source.ReadFrames(samples)
			if n != 1 || !errors.Is(err, io.ErrUnexpectedEOF) ||
				!slices.Equal(samples[0], []int32{-8388608, 0}) || !slices.Equal(samples[1], []int32{8388607, 0}) {
				t.Fatalf("got %d frames, %v, %v", n, samples, err)
			}
		})
	}
}

func TestRawPCMSeekUsesMediaStartAndReturnsAlignedTime(t *testing.T) {
	data := bytes.NewReader([]byte{99, 1, 2, 3})
	if _, err := data.Seek(1, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	source, err := audio.NewRawReadSeeker[uint8](data, format, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	duration, known := source.Duration()
	if !known || duration != 62500*time.Nanosecond {
		t.Fatalf("duration %v, known %v", duration, known)
	}
	at, err := source.SeekTime(45 * time.Microsecond)
	if err != nil || at != 41667*time.Nanosecond {
		t.Fatalf("seek landed at %v, %v", at, err)
	}
	dst := audio.Buffer[uint8]{{0}}
	if n, err := source.ReadFrames(dst); n != 1 || err != nil || dst[0][0] != 3 {
		t.Fatalf("read %d frames, %v, %v", n, dst, err)
	}
}

func TestRawSinkWritesPacked24BitStereo(t *testing.T) {
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 24,
		},
	}
	var output bytes.Buffer
	sink, err := audio.NewRawSink[int32](&output, format, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	n, err := sink.WriteFrames(audio.Buffer[int32]{{-8388608, 1}, {8388607, -1}})
	want := []byte{0, 0, 0x80, 0xff, 0xff, 0x7f, 1, 0, 0, 0xff, 0xff, 0xff}
	if n != 2 || err != nil || !bytes.Equal(output.Bytes(), want) {
		t.Fatalf("wrote %d frames, % x, %v; want % x", n, output.Bytes(), err, want)
	}
}
