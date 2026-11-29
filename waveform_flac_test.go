package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	mewkiz "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/codec/flac"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/waveform"
)

type flacWaveformFormat struct {
	name   string
	rate   uint32
	bits   uint8
	layout frame.Channels
}

const flacFixturePadding = 5000

var flacWaveformFormats = []flacWaveformFormat{
	{
		"mono-16bit-44kHz",
		44100,
		16,
		frame.ChannelsMono,
	},
	{
		"stereo-16bit-44kHz",
		44100,
		16,
		frame.ChannelsMidSide,
	},
	{
		"stereo-24bit-96kHz",
		96000,
		24,
		frame.ChannelsLeftSide,
	},
	{
		"surround-24bit-48kHz",
		48000,
		24,
		frame.ChannelsLRCLfeLsRs,
	},
}

func BenchmarkFLACWaveForm(b *testing.B) {
	for _, format := range flacWaveformFormats {
		b.Run(format.name, func(b *testing.B) {
			benchmarkFLACWaveForm(b, format, frame.PredFIR)
		})
	}
	b.Run("stereo-16bit-constant", func(b *testing.B) {
		benchmarkFLACWaveForm(b, flacWaveformFormats[1], frame.PredConstant)
	})
	b.Run("stereo-16bit-verbatim", func(b *testing.B) {
		benchmarkFLACWaveForm(b, flacWaveformFormats[1], frame.PredVerbatim)
	})
	b.Run("stereo-24bit-verbatim", func(b *testing.B) {
		format := flacWaveformFormat{
			"stereo-24bit-verbatim",
			96000,
			24,
			frame.ChannelsLR,
		}
		benchmarkFLACWaveForm(b, format, frame.PredVerbatim)
	})
}

func benchmarkFLACWaveForm(b *testing.B, format flacWaveformFormat, prediction frame.Pred) {
	b.Helper()
	data, _ := encodeFLACWaveform(b, format, int(format.rate)*5, prediction)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		reader := bytes.NewReader(data)
		if _, err := waveform.WaveForm(b.Context(), reader, reader.Size(), waveform.Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFLACWaveFormMatchesOriginalPCM(t *testing.T) {
	formats := append(
		slices.Clone(flacWaveformFormats),
		flacWaveformFormat{
			"stereo-20bit-48kHz",
			48000,
			20,
			frame.ChannelsSideRight,
		},
	)
	check := func(t *testing.T, format flacWaveformFormat, prediction frame.Pred) {
		t.Helper()
		t.Run(format.name, func(t *testing.T) {
			data, samples := encodeFLACWaveform(t, format, 8192+97, prediction)
			assertFLACPCM(t, format, data, samples)
			wav := wavFromFLACSamples(format, samples)
			want, err := waveform.WaveForm(t.Context(), bytes.NewReader(wav), int64(len(wav)), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				for i := range min(len(got), len(want)) {
					if got[i] != want[i] {
						t.Fatalf("point %d = %v, want %v from original PCM", i, got[i], want[i])
					}
				}
				t.Fatalf("waveform has %d points, want %d", len(got), len(want))
			}
		})
	}
	for _, format := range formats {
		check(t, format, frame.PredFIR)
	}
	check(
		t,
		flacWaveformFormat{
			"stereo-16bit-verbatim",
			44100,
			16,
			frame.ChannelsLR,
		},
		frame.PredVerbatim,
	)
	check(
		t,
		flacWaveformFormat{
			"stereo-24bit-verbatim",
			96000,
			24,
			frame.ChannelsLR,
		},
		frame.PredVerbatim,
	)
}

func assertFLACPCM(t *testing.T, format flacWaveformFormat, data []byte, samples []int32) {
	t.Helper()
	// Supply only io.Reader to exercise format detection on a stream.
	stream := struct{ io.Reader }{bytes.NewReader(data)}
	decoder, err := audio.NewDecoderContext[int32](t.Context(), stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	channels, depth := len(decoder.PCMFormat().Layout), decoder.PCMFormat().Encoding.Bits
	if channels != format.layout.Count() || depth != int(format.bits) {
		t.Fatalf(
			"decoded %d-ch, %d-bit PCM, want %d-ch, %d-bit PCM",
			channels,
			depth,
			format.layout.Count(),
			format.bits,
		)
	}
	got := make([]int32, 0, len(samples))
	if err := decodeTestPCM(decoder, func(block [][]int32) {
		for i := range block[0] {
			for _, plane := range block {
				got = append(got, plane[i])
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, samples) {
		t.Fatalf(
			"decoded %d PCM samples, want %d identical samples from the original recording",
			len(got),
			len(samples),
		)
	}
}

func decodeTestPCM(decoder audio.BlockDecoder[int32], consume func([][]int32)) (err error) {
	defer func() { err = errors.Join(err, decoder.Close()) }()
	for {
		block, err := decoder.NextBlock()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		consume(block)
	}
}

func TestFLACDecodeStopsBetweenBlocksWhenCanceled(t *testing.T) {
	const frames = 8192
	format := flacWaveformFormats[1]
	data, _ := encodeFLACWaveform(t, format, frames, frame.PredConstant)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	decoder, err := flac.Open(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var delivered int
	err = decoder.Decode(func(block [][]int32) {
		delivered += len(block[0])
		cancel()
	})
	if !errors.Is(err, context.Canceled) || delivered != frames/2 {
		t.Fatalf("decode after cancellation delivered %d frames and returned %v", delivered, err)
	}
}

func TestCodecOpenReportsUnknownAndTruncatedSignatures(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		want         error
	}{
		{
			"unknown",
			"RIFF",
			audio.ErrUnsupportedFormat,
		},
		{
			"truncated",
			"fLa",
			io.ErrUnexpectedEOF,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoder, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewBufferString(tc.header), nil)
			if decoder != nil || !errors.Is(err, tc.want) {
				t.Fatalf("codec.Open = %v, %v, want nil, %v", decoder, err, tc.want)
			}
		})
	}
}

func TestCodecOpenStopsWhenAStreamMakesNoProgress(t *testing.T) {
	decoder, err := audio.NewDecoderContext[int32](t.Context(), emptyFLACReads{}, nil)
	if decoder != nil || !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("codec.Open = %v, %v, want nil, %v", decoder, err, io.ErrNoProgress)
	}
}

type emptyFLACReads struct{}

func (emptyFLACReads) Read([]byte) (int, error) { return 0, nil }

func TestFLACWaveFormRejectsDamagedAudio(t *testing.T) {
	format := flacWaveformFormat{
		"stereo-16bit-verbatim",
		44100,
		16,
		frame.ChannelsLR,
	}
	data, _ := encodeFLACWaveform(t, format, 4096, frame.PredVerbatim)
	const frameStart = 42 + 4 + flacFixturePadding // STREAMINFO followed by padding.
	frameEnd := len(data) - 2
	badHeader := bytes.Clone(data)
	// This fixed-size frame uses coded number zero and no rate or size extension.
	// Repair the body checksum so the header CRC alone rejects it.
	badHeader[frameStart+5] ^= 1
	var repairedCRC uint16
	for _, b := range badHeader[frameStart:frameEnd] {
		repairedCRC = core.Update16(repairedCRC, b)
	}
	binary.BigEndian.PutUint16(badHeader[frameEnd:], repairedCRC)
	badPrefix := bytes.Clone(data)
	badPrefix[frameStart+128] ^= 1 // Changes PCM in a buffer discarded before the footer.
	badCRC := bytes.Clone(data)
	badCRC[len(badCRC)-1] ^= 1
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{
			"header checksum",
			badHeader,
			core.ErrCRCMismatch,
		},
		{
			"body checksum across refills",
			badPrefix,
			core.ErrCRCMismatch,
		},
		{
			"frame checksum",
			badCRC,
			core.ErrCRCMismatch,
		},
		{
			"short frame",
			data[:len(data)-1],
			io.ErrUnexpectedEOF,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peaks, err := waveform.WaveForm(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)), waveform.Options{})
			if peaks != nil || err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("waveform accepted damaged audio or returned the wrong error: %v", err)
			}
		})
	}
}

func encodeFLACWaveform(t testing.TB, format flacWaveformFormat, frames int, prediction frame.Pred) ([]byte, []int32) {
	t.Helper()
	const blockSize = 4096
	channels := format.layout.Count()
	var buffer bytes.Buffer
	encoder, err := mewkiz.NewEncoder(&buffer, &meta.StreamInfo{
		BlockSizeMin:  blockSize,
		BlockSizeMax:  blockSize,
		SampleRate:    format.rate,
		NChannels:     uint8(channels),
		BitsPerSample: format.bits,
		NSamples:      uint64(frames),
	}, &meta.Block{
		Type:   meta.TypePadding,
		Length: flacFixturePadding,
	})
	if err != nil {
		t.Fatal(err)
	}
	encoder.EnablePredictionAnalysis(false)
	original := make([]int32, frames*channels)
	random := rand.New(rand.NewPCG(35, 97))
	amplitude := float64(int32(1) << (format.bits - 3))
	for start := 0; start < frames; start += blockSize {
		count := min(blockSize, frames-start)
		f := &frame.Frame{
			Channels:      format.layout,
			BlockSize:     uint16(count),
			SampleRate:    format.rate,
			BitsPerSample: format.bits,
			Subframes:     make([]*frame.Subframe, channels),
		}
		for ch := range channels {
			samples := make([]int32, count)
			for i := range samples {
				x := float64(start+i) / float64(format.rate)
				if prediction == frame.PredConstant {
					x = float64(start) / float64(format.rate)
				}
				signal := (0.65 + 0.35*math.Cos((x+0.08*float64(ch))*13)) *
					(math.Sin(x*1885) + 0.25*math.Sin(x*3927+float64(ch)*0.22))
				if prediction != frame.PredConstant {
					signal += (random.Float64() - 0.5) * 0.04
				}
				samples[i] = int32(amplitude * signal)
				original[(start+i)*channels+ch] = samples[i]
			}
			f.Subframes[ch] = &frame.Subframe{
				Pred:                 prediction,
				Order:                2,
				CoeffPrec:            3,
				Coeffs:               []int32{2, -1},
				ResidualCodingMethod: frame.ResidualCodingMethodRice2,
				RiceSubframe: &frame.RiceSubframe{
					Partitions: []frame.RicePartition{{Param: uint(format.bits - 8)}},
				},
				Samples:  samples,
				NSamples: count,
			}
		}
		if err := encoder.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes(), original
}

func wavFromFLACSamples(format flacWaveformFormat, samples []int32) []byte {
	channels := uint16(format.layout.Count())
	width := uint16((format.bits + 7) / 8)
	pcmBytes := len(samples) * int(width)
	wav := make([]byte, 44+pcmBytes)
	le := binary.LittleEndian
	copy(wav, "RIFF")
	le.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	le.PutUint32(wav[16:], 16)
	le.PutUint16(wav[20:], 1)
	le.PutUint16(wav[22:], channels)
	le.PutUint32(wav[24:], format.rate)
	le.PutUint32(wav[28:], format.rate*uint32(channels*width))
	le.PutUint16(wav[32:], channels*width)
	le.PutUint16(wav[34:], width*8)
	copy(wav[36:], "data")
	le.PutUint32(wav[40:], uint32(pcmBytes))
	pos := 44
	for _, sample := range samples {
		sample <<= width*8 - uint16(format.bits)
		for j := range width {
			wav[pos] = byte(sample >> (8 * j))
			pos++
		}
	}
	return wav
}
