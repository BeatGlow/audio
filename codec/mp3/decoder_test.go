package mp3_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"testing"

	waxaudio "github.com/colespringer/waxflow/audio"
	"github.com/colespringer/waxflow/codec"
	waxmp3 "github.com/colespringer/waxflow/codec/mp3"

	"github.com/BeatGlow/audio/codec/mp3"
)

func TestDecodePlaysEightKilohertzMixedBlocks(t *testing.T) {
	const frameBytes = 72
	const frameCount = 3
	frame := make([]byte, frameBytes)
	copy(frame, "\xff\xe3\x18\xc0") // MPEG-2.5 Layer III, 8 kbps, 8 kHz, mono.
	sideInfo := frame[mp3.HeaderSize:]
	sideInfo[5] = 0x01 // Window switching.
	sideInfo[6] = 0xa0 // Short block type and mixed block flag.

	decoder, err := mp3.Open(t.Context(), bytes.NewReader(bytes.Repeat(frame, frameCount)))
	if err != nil {
		t.Fatal(err)
	}
	if format := decoder.PCMFormat(); format.RateHz != 8000 || len(format.Layout) != 1 {
		t.Fatalf("decoded format = %+v, want 8 kHz mono", format)
	}
	var samples int
	err = decoder.Decode(func(block [][]int32) {
		for _, sample := range block[0] {
			if sample != 0 {
				t.Fatalf("sample %d = %d, want silence", samples, sample)
			}
			samples++
		}
	})
	if want := frameCount * 576; err != nil || samples != want {
		t.Fatalf("decoded %d samples, want %d: %v", samples, want, err)
	}
}

func TestDecodeKeepsAllAudioBeforeTrailingMetadata(t *testing.T) {
	id3v1 := make([]byte, 128)
	copy(id3v1, "TAG")
	const largeSize = 32 << 10
	id3v2 := make([]byte, 10+largeSize)
	copy(id3v2, "ID3\x04\x00\x00\x00\x02\x00\x00") // 32 KiB synchsafe size.
	ape := make([]byte, largeSize)
	writeAPE := func(header []byte, flags uint32) {
		copy(header, "APETAGEX")
		binary.LittleEndian.PutUint32(header[8:], 2000)
		binary.LittleEndian.PutUint32(header[12:], largeSize-32)
		binary.LittleEndian.PutUint32(header[20:], flags)
	}
	writeAPE(ape, 1<<31|1<<29)
	writeAPE(ape[len(ape)-32:], 1<<31)

	for _, tc := range []struct {
		name    string
		trailer []byte
		frames  int
		resume  bool
	}{
		{name: "short stream with ID3v1", trailer: id3v1, frames: 4},
		{name: "short stream with appended ID3v2", trailer: id3v2, frames: 4},
		{name: "established stream with APEv2", trailer: ape, frames: 20},
		{name: "established stream with zero padding", trailer: make([]byte, largeSize), frames: 20},
		{name: "audio resumes after one padding byte", trailer: make([]byte, 1), frames: 20, resume: true},
		{name: "audio resumes after a short zero gap", trailer: make([]byte, 4), frames: 20, resume: true},
		{name: "audio resumes after a long zero gap", trailer: make([]byte, largeSize), frames: 20, resume: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, frames := untaggedMP3(t, tc.frames)
			input := append(raw, tc.trailer...)
			if tc.resume {
				input = append(input, raw...)
				frames *= 2
			}
			decoder, err := mp3.Open(t.Context(), bytes.NewBuffer(input))
			if err != nil {
				t.Fatal(err)
			}
			var samples int
			err = decoder.Decode(func(block [][]int32) {
				samples += len(block[0])
			})
			if err != nil || samples != frames*1152 {
				t.Fatalf("decoded %d samples, want %d before the trailer: %v", samples, frames*1152, err)
			}
		})
	}
}

func TestDecodeStopsWithoutDeliveringAnotherBlock(t *testing.T) {
	raw, frames := untaggedMP3(t, 4)
	t.Run("cancellation stops after the first block", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		decoder, err := mp3.Open(ctx, bytes.NewBuffer(raw))
		if err != nil {
			t.Fatal(err)
		}
		var samples int
		err = decoder.Decode(func(block [][]int32) {
			samples += len(block[0])
			cancel()
		})
		if !errors.Is(err, context.Canceled) || samples != 1152 {
			t.Fatalf("decoded %d samples, want 1152 before cancellation: %v", samples, err)
		}
	})
	t.Run("a cut frame produces no partial PCM", func(t *testing.T) {
		decoder, err := mp3.Open(t.Context(), bytes.NewBuffer(raw[:len(raw)-2]))
		if err != nil {
			t.Fatal(err)
		}
		var samples int
		err = decoder.Decode(func(block [][]int32) {
			samples += len(block[0])
		})
		want := (frames - 1) * 1152
		if !errors.Is(err, mp3.ErrCorruptStream) || samples != want {
			t.Fatalf("decoded %d samples, want %d from complete frames: %v", samples, want, err)
		}
	})
	t.Run("read failure preserves complete buffered frames", func(t *testing.T) {
		failure := errors.New("source lost")
		reader := terminalErrorReader{reader: bytes.NewReader(raw), err: failure}
		decoder, err := mp3.Open(t.Context(), reader)
		if err != nil {
			t.Fatal(err)
		}
		var samples int
		err = decoder.Decode(func(block [][]int32) {
			samples += len(block[0])
		})
		if !errors.Is(err, failure) || samples != frames*1152 {
			t.Fatalf("decoded %d samples, want %d before the source failure: %v", samples, frames*1152, err)
		}
	})
}

type terminalErrorReader struct {
	reader *bytes.Reader
	err    error
}

func (r terminalErrorReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if r.reader.Len() == 0 {
		return n, r.err
	}
	return n, err
}

func untaggedMP3(t *testing.T, frameCount int) (raw []byte, frames int) {
	t.Helper()
	format := waxaudio.Format{Rate: 44_100, Channels: 1, Type: waxaudio.Float, BitDepth: 32}
	encoder, err := waxmp3.NewEncoder(format, nil)
	if err != nil {
		t.Fatal(err)
	}
	samples := frameCount * 1152
	input := waxaudio.Get(encoder.InputFormat(), samples)
	defer waxaudio.Put(input)
	input.N = samples
	mono := input.ChanF(0)
	for i := range mono {
		mono[i] = 0.5 * float32(math.Sin(2*math.Pi*440*float64(i)/44_100))
	}
	emit := func(packet codec.Packet) error {
		raw = append(raw, packet.Data...)
		frames++
		return nil
	}
	if err := encoder.Encode(input, emit); err != nil {
		t.Fatal(err)
	}
	if _, err := encoder.Finish(emit); err != nil {
		t.Fatal(err)
	}
	return raw, frames
}
