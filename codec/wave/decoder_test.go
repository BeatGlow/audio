package wave_test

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
	"github.com/BeatGlow/audio/codec/wave/header"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

func TestDecodePreservesChannelsInWAVEContainers(t *testing.T) {
	stereo16 := []byte{0x00, 0x80, 0xff, 0x7f, 0xff, 0xff, 0x03, 0x00}
	stereo24 := []byte{0x00, 0x00, 0x80, 0xff, 0xff, 0x7f, 0xff, 0xff, 0xff, 0x03, 0x00, 0x00}
	for _, tc := range []struct {
		name, container     string
		tag, depth, decoded uint16
		mask                uint32
		payload             []byte
		left, right         []int32
	}{
		{
			"RIFF stereo",
			"RIFF",
			1,
			16,
			16,
			0,
			stereo16,
			[]int32{-32768, -1},
			[]int32{32767, 3},
		},
		{
			"RF64 back speakers",
			"RF64",
			1,
			24,
			24,
			0x30,
			stereo24,
			[]int32{-8388608, -1},
			[]int32{8388607, 3},
		},
		{
			"BW64 stereo",
			"BW64",
			1,
			16,
			16,
			0,
			stereo16,
			[]int32{-32768, -1},
			[]int32{32767, 3},
		},
		{
			"G.711 A-law",
			"RIFF",
			6,
			8,
			16,
			0,
			[]byte{0xd5, 0x55},
			[]int32{8},
			[]int32{-8},
		},
		{
			"G.711 mu-law",
			"RIFF",
			7,
			8,
			16,
			0,
			[]byte{0x80, 0x00},
			[]int32{32124},
			[]int32{-32124},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := waveFixture(tc.container, tc.tag, tc.depth, tc.mask, tc.payload)
			d, err := iffchunks.Open(t.Context(), struct{ io.Reader }{bytes.NewReader(file)})
			if err != nil {
				t.Fatal(err)
			}
			if channels, depth := d.Format(); channels != 2 || depth != int(tc.decoded) || d.SampleRate() != 48000 || d.ChannelMask() != tc.mask {
				t.Fatalf(
					"decoded %d channels, %d bits, %d Hz, mask %#x",
					channels,
					depth,
					d.SampleRate(),
					d.ChannelMask(),
				)
			}
			var left, right []int32
			err = d.Decode(func(block [][]int32) {
				left = append(left, block[0]...)
				right = append(right, block[1]...)
			})
			if err != nil || !slices.Equal(left, tc.left) || !slices.Equal(right, tc.right) {
				t.Fatalf("decoded left %v and right %v, error %v", left, right, err)
			}
		})
	}
}

func TestDecodePreservesFloatHeadroomAndRejectsIncompleteAudio(t *testing.T) {
	t.Run("IEEE float headroom", func(t *testing.T) {
		payload := binary.LittleEndian.AppendUint32(nil, math.Float32bits(1.5))
		payload = binary.LittleEndian.AppendUint32(payload, math.Float32bits(-2))
		file := waveFixture("RIFF", 3, 32, 0, payload)
		d, err := iffchunks.Open(t.Context(), bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		var left, right []float32
		err = d.DecodeFloat(func(block [][]float32) {
			left = append(left, block[0]...)
			right = append(right, block[1]...)
		})
		if err != nil || !slices.Equal(left, []float32{1.5}) || !slices.Equal(right, []float32{-2}) {
			t.Fatalf("decoded left %v and right %v, error %v", left, right, err)
		}
	})
	t.Run("truncated declared data", func(t *testing.T) {
		file := waveFixture("RIFF", 1, 16, 0, make([]byte, 8))
		d, err := iffchunks.Open(t.Context(), bytes.NewReader(file[:len(file)-4]))
		if err != nil {
			t.Fatal(err)
		}
		err = d.Decode(func(_ [][]int32) {})
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("truncated audio error = %v, want unexpected EOF", err)
		}
	})
	t.Run("empty RF64 data before metadata", func(t *testing.T) {
		file := waveFixture("RF64", 1, 16, 0, nil)
		file = append(file, 'J', 'U', 'N', 'K', 4, 0, 0, 0, 1, 2, 3, 4)
		binary.LittleEndian.PutUint64(file[20:28], uint64(len(file)-8))
		d, err := iffchunks.Open(t.Context(), bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Decode(func(_ [][]int32) {
			t.Fatal("trailing metadata was decoded as audio")
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("canceled after a block", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		file := waveFixture("RIFF", 1, 16, 0, make([]byte, 1<<18))
		d, err := iffchunks.Open(ctx, bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		var frames int
		err = d.Decode(func(block [][]int32) {
			frames += len(block[0])
			cancel()
		})
		if !errors.Is(err, context.Canceled) || frames <= 0 || frames >= 1<<16 {
			t.Fatalf("decoded %d frames, error %v", frames, err)
		}
	})
}

func TestBW64PrefersSizedDataAndResolvesExtendedChunks(t *testing.T) {
	order := binary.LittleEndian
	payload := []byte{1, 0, 2, 0}
	base := waveFixture("BW64", 1, 16, 0, payload)
	// A table entry supplies the size of an earlier chunk. The data chunk
	// carries its own usable size, which takes precedence over ds64 dataSize.
	file := slices.Concat(base[:48], []byte("JUNK"), order.AppendUint64(nil, 3),
		[]byte("JUNK\xff\xff\xff\xffabc\x00"), base[48:])
	order.PutUint32(file[16:], 40)
	order.PutUint64(file[20:], uint64(len(file)-8))
	order.PutUint64(file[28:], 8192)
	order.PutUint32(file[44:], 1)
	order.PutUint32(file[len(file)-len(payload)-4:], uint32(len(payload)))

	d, err := iffchunks.Open(t.Context(), struct{ io.Reader }{bytes.NewReader(file)})
	if err != nil {
		t.Fatal(err)
	}
	if count, known := d.FrameCount(); count != 1 || !known {
		t.Fatalf("data chunk reports %d frames, known=%v", count, known)
	}
	block, err := d.NextBlock()
	if err != nil || !slices.Equal(block.(audio.Buffer[int32])[0], []int32{1}) ||
		!slices.Equal(block.(audio.Buffer[int32])[1], []int32{2}) {
		t.Fatalf("decoded %v with %v", block, err)
	}

	order.PutUint32(file[44:], 2)
	if _, err := iffchunks.Open(t.Context(), bytes.NewReader(file)); !errors.Is(err, header.ErrInvalidHeader) {
		t.Fatalf("ds64 with a missing table entry: %v", err)
	}
}

func waveFixture(container string, tag, depth uint16, mask uint32, payload []byte) []byte {
	const channels, rate = 2, 48000
	order := binary.LittleEndian
	stream := append([]byte(container), 0, 0, 0, 0)
	stream = append(stream, "WAVE"...)
	if container != "RIFF" {
		stream = append(stream, "ds64"...)
		stream = order.AppendUint32(stream, 28)
		riffSize := len(payload) + 72
		if mask != 0 {
			riffSize += 24
		}
		stream = order.AppendUint64(stream, uint64(riffSize))
		stream = order.AppendUint64(stream, uint64(len(payload)))
		stream = order.AppendUint64(stream, uint64(len(payload))/uint64(channels*(depth/8)))
		stream = order.AppendUint32(stream, 0)
	}
	stream = append(stream, "fmt "...)
	if mask == 0 {
		stream = order.AppendUint32(stream, 16)
		stream = order.AppendUint16(stream, tag)
	} else {
		stream = order.AppendUint32(stream, 40)
		stream = order.AppendUint16(stream, 0xfffe)
	}
	stream = order.AppendUint16(stream, channels)
	stream = order.AppendUint32(stream, rate)
	stride := channels * (depth / 8)
	stream = order.AppendUint32(stream, rate*uint32(stride))
	stream = order.AppendUint16(stream, stride)
	stream = order.AppendUint16(stream, depth)
	if mask != 0 {
		stream = order.AppendUint16(stream, 22)
		stream = order.AppendUint16(stream, depth)
		stream = order.AppendUint32(stream, mask)
		stream = order.AppendUint32(stream, uint32(tag))
		stream = append(stream, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71)
	}
	stream = append(stream, "data"...)
	if container != "RIFF" {
		order.PutUint32(stream[4:8], math.MaxUint32)
		stream = order.AppendUint32(stream, math.MaxUint32)
	} else {
		order.PutUint32(stream[4:8], uint32(len(stream)+len(payload)-4))
		stream = order.AppendUint32(stream, uint32(len(payload)))
	}
	return append(stream, payload...)
}
