package dsd_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/codec/dsd/header"
)

func TestDSDFormatsDecodeTheSameChannelsAndSeekExactly(t *testing.T) {
	const sourceRate, outputRate = 2822400, 705600
	planes := dsdTones(sourceRate, 8195*8)
	lsb := dsfRecording(sourceRate, 8195*8, planes, true)
	msb := dsfRecording(sourceRate, 8195*8, planes, false)
	dff := dffRecording(sourceRate, planes)
	var reference [][]float64
	for _, tc := range []struct {
		name string
		file []byte
	}{
		{name: "DSF LSB-first", file: lsb},
		{name: "DSF MSB-first", file: msb},
		{name: "DSDIFF", file: dff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Container offsets are relative to the current position.
			reader := bytes.NewReader(append([]byte("prefix"), tc.file...))
			if _, err := reader.Seek(6, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			wantFormatCodec, wantFormatRate := header.Identifier, sourceRate
			if gotCodec, gotRate := audio.ReadSourceFormat(reader); gotCodec != wantFormatCodec || gotRate != wantFormatRate {
				t.Fatalf("source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantFormatCodec, wantFormatRate)
			}
			if gotCodec, gotRate := audio.ReadSourceFormat(bytes.NewBuffer(tc.file)); gotCodec != wantFormatCodec || gotRate != wantFormatRate {
				t.Fatalf("stream source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantFormatCodec, wantFormatRate)
			}
			d := openTestDSD(t, reader, outputRate)
			if format := d.PCMFormat(); format.RateHz != outputRate || !slices.Equal(format.Layout, audio.StereoLayout) {
				t.Fatalf("unexpected PCM format %+v", format)
			}
			if d.Metadata().Title() != "DSD test" {
				t.Fatalf("decoder title = %q", d.Metadata().Title())
			}
			metadata, err := audio.ReadMetadata(t.Context(), bytes.NewReader(tc.file), int64(len(tc.file)))
			if err != nil || metadata.Title() != "DSD test" {
				t.Fatalf("file metadata title = %q, %v", metadata.Title(), err)
			}
			got := readAllDSD(t, d)
			const wantFrames = 8195 * 2
			if count, ok := d.(audio.FrameCounter).FrameCount(); !ok || count != wantFrames || len(got[0]) != wantFrames {
				t.Fatalf("frame count = (%d, %v), decoded %d frames", count, ok, len(got[0]))
			}
			if reference == nil {
				reference = got
				for ch, frequency := range []int{1000, 2000} {
					// Project the stable portion onto a whole number of
					// periods for both tones to check channel isolation.
					window := got[ch][outputRate/100 : outputRate/50]
					amplitude := dsdToneAmplitude(window, outputRate, frequency)
					leakage := dsdToneAmplitude(window, outputRate, 3000-frequency)
					if math.Abs(amplitude-0.35) > 0.005 || leakage > 0.005 {
						t.Fatalf("channel %d amplitude %.6f, other tone %.6f", ch, amplitude, leakage)
					}
				}
			} else if !slices.Equal(got[0], reference[0]) || !slices.Equal(got[1], reference[1]) {
				t.Fatal("containers with the same DSD bits produced different PCM")
			}
			seeker := d.(audio.FrameSeeker)
			for _, frame := range []int64{8194, 0, 15003, wantFrames - 4} {
				if err := seeker.SeekFrame(frame); err != nil {
					t.Fatal(err)
				}
				dst := audio.Buffer[float64]{make([]float64, 4), make([]float64, 4)}
				if n, err := d.ReadFrames(dst); n != 4 || err != nil {
					t.Fatalf("read after seeking to %d = %d, %v", frame, n, err)
				}
				for ch := range dst {
					if !slices.Equal(dst[ch], got[ch][frame:frame+4]) {
						t.Fatalf("channel %d differs from linear playback at frame %d", ch, frame)
					}
				}
			}
			if err := seeker.SeekFrame(wantFrames); err != nil {
				t.Fatal(err)
			}
			if _, err := d.NextBlock(); err != io.EOF {
				t.Fatalf("read after seeking to end returned %v", err)
			}
			stream := openTestDSD(t, bytes.NewBuffer(tc.file), outputRate)
			if _, ok := stream.(audio.FrameSeeker); ok {
				t.Fatal("forward-only decoder advertised seeking")
			}
			streamPCM := readAllDSD(t, stream)
			if !slices.Equal(streamPCM[0], got[0]) || !slices.Equal(streamPCM[1], got[1]) {
				t.Fatal("stream and seekable playback differ")
			}
		})
	}

	t.Run("DSDIFF multichannel", func(t *testing.T) {
		surround := append(slices.Clone(planes), slices.Clone(planes[0]))
		input := dffRecording(sourceRate, surround)
		d := openTestDSD(t, bytes.NewReader(input), 44100)
		layout := audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}
		if !slices.Equal(d.PCMFormat().Layout, layout) {
			t.Fatalf("layout = %v, want %v", d.PCMFormat().Layout, layout)
		}
		got := readAllDSD(t, d)
		if !slices.Equal(got[0], got[2]) || slices.Equal(got[0], got[1]) {
			t.Fatal("multichannel decoder mixed separate DSD planes")
		}
	})
}

func TestDSDSupportsBothRateFamiliesThroughDSD1024AndPCM768(t *testing.T) {
	for _, family := range []int{44100, 48000} {
		for _, multiple := range []int{64, 128, 256, 512, 1024} {
			t.Run(fmt.Sprintf("%d/DSD%d", family, multiple), func(t *testing.T) {
				const samples = 32769 // A partial final byte and a padded DSF block.
				sourceRate := family * multiple
				input := dsfRecording(sourceRate, samples, dsdTones(sourceRate, samples), true)
				rates := []int{0}
				if multiple == 1024 {
					rates = append(rates,
						32000, 44100, 48000, 64000, 88200, 96000, 128000,
						176400, 192000, 256000, 352800, 384000, 512000, 705600, 768000,
					)
				}
				for _, rate := range rates {
					d := openTestDSD(t, bytes.NewReader(input), rate)
					wantRate := rate
					if rate == 0 {
						wantRate = family * 2
					}
					if d.PCMFormat().RateHz != wantRate {
						t.Fatalf("PCM rate = %d, want %d", d.PCMFormat().RateHz, wantRate)
					}
					wantFrames := (int64(samples)*int64(wantRate) + int64(sourceRate) - 1) / int64(sourceRate)
					got := readAllDSD(t, d)
					if count, ok := d.(audio.FrameCounter).FrameCount(); !ok || count != wantFrames || int64(len(got[0])) != wantFrames {
						t.Fatalf("%d Hz: frame count (%d, %v), decoded %d, want %d", wantRate, count, ok, len(got[0]), wantFrames)
					}
					if err := d.Close(); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func TestDSDRejectsTruncatedAudioAndUnsupportedGeometry(t *testing.T) {
	const rate, samples = 2822400, 65536
	input := dsfRecording(rate, samples, dsdTones(rate, samples), true)
	truncated := input[:92+4096*2+14]
	stream := openTestDSD(t, bytes.NewBuffer(truncated), 0)
	if block, err := stream.NextBlock(); block.Frames() != 1024 || err != nil {
		t.Fatalf("complete DSF block before truncation = %d frames, %v", block.Frames(), err)
	}
	if _, err := stream.NextBlock(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated DSF stream returned %v", err)
	}
	if _, err := audio.NewDecoder[float64](t.Context(), bytes.NewReader(truncated)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated DSF file returned %v", err)
	}
	if _, err := audio.NewDecoder[float64](t.Context(), bytes.NewReader(input), audio.WithSampleRate(768001)); !errors.Is(err, audio.ErrUnsupportedSampleRate) {
		t.Fatalf("PCM above 768 kHz returned %v", err)
	}
	input = dffRecording(rate, dsdTones(rate, samples))
	compression := bytes.Index(input, []byte("CMPR"))
	copy(input[compression+12:], "DST ")
	if _, err := audio.NewDecoder[float64](t.Context(), bytes.NewReader(input)); !errors.Is(err, audio.ErrUnsupportedFormat) {
		t.Fatalf("DST-compressed DSDIFF returned %v", err)
	}
}

func openTestDSD(t *testing.T, input io.Reader, rate int) audio.Decoder[float64] {
	t.Helper()
	var opts []audio.DecodeOption
	if rate != 0 {
		opts = append(opts, audio.WithSampleRate(rate))
	}
	d, err := audio.NewDecoder[float64](t.Context(), input, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func readAllDSD(t *testing.T, d audio.Decoder[float64]) [][]float64 {
	t.Helper()
	planes := make([][]float64, len(d.PCMFormat().Layout))
	for {
		block, err := d.NextBlock()
		for ch := range block {
			planes[ch] = append(planes[ch], block[ch]...)
		}
		if err == io.EOF {
			return planes
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func dsdToneAmplitude(pcm []float64, rate, frequency int) float64 {
	var real, imag float64
	for i, sample := range pcm {
		sin, cos := math.Sincos(2 * math.Pi * float64(i*frequency) / float64(rate))
		real += sample * cos
		imag += sample * sin
	}
	return 2 * math.Hypot(real, imag) / float64(len(pcm))
}

// A first-order sigma-delta modulator makes two independent test tones.
func dsdTones(rate, samples int) [][]byte {
	planes := make([][]byte, 2)
	for ch := range planes {
		planes[ch] = make([]byte, (samples+7)/8)
		var state float64
		for i := range samples {
			state += 0.35 * math.Sin(2*math.Pi*float64(i)*float64((ch+1)*1000)/float64(rate))
			if state >= 0 {
				planes[ch][i/8] |= 0x80 >> (i % 8)
				state--
			} else {
				state++
			}
		}
	}
	return planes
}

func dsdID3() []byte {
	return append([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 19}, []byte("TIT2\x00\x00\x00\x09\x00\x00\x00DSD test")...)
}

func dsfRecording(rate, samples int, planes [][]byte, lsb bool) []byte {
	const blockSize = 4096
	id3 := dsdID3()
	payload := (len(planes[0]) + blockSize - 1) / blockSize * blockSize * len(planes)
	data := make([]byte, 92+payload+len(id3))
	le := binary.LittleEndian
	copy(data, "DSD ")
	le.PutUint64(data[4:], 28)
	le.PutUint64(data[12:], uint64(len(data)))
	le.PutUint64(data[20:], uint64(92+payload))
	copy(data[28:], "fmt ")
	le.PutUint64(data[32:], 52)
	le.PutUint32(data[40:], 1)
	le.PutUint32(data[48:], 2)
	le.PutUint32(data[52:], uint32(len(planes)))
	le.PutUint32(data[56:], uint32(rate))
	order := uint32(8)
	if lsb {
		order = 1
	}
	le.PutUint32(data[60:], order)
	le.PutUint64(data[64:], uint64(samples))
	le.PutUint32(data[72:], blockSize)
	copy(data[80:], "data")
	le.PutUint64(data[84:], uint64(12+payload))
	for start := 0; start < len(planes[0]); start += blockSize {
		for ch, plane := range planes {
			offset := 92 + start*len(planes) + ch*blockSize
			for i, value := range plane[start:min(start+blockSize, len(plane))] {
				if lsb {
					value = bits.Reverse8(value)
				}
				data[offset+i] = value
			}
		}
	}
	copy(data[92+payload:], id3)
	return data
}

func dffRecording(rate int, planes [][]byte) []byte {
	be := binary.BigEndian
	dff := func(dst []byte, name string, payload []byte) []byte {
		dst = append(dst, name...)
		dst = be.AppendUint64(dst, uint64(len(payload)))
		dst = append(dst, payload...)
		if len(payload)%2 == 1 {
			dst = append(dst, 0)
		}
		return dst
	}
	properties := dff([]byte("SND "), "FS  ", be.AppendUint32(nil, uint32(rate)))
	channels := []byte("\x00\x02SLFTSRGT")
	if len(planes) == 3 {
		channels = []byte("\x00\x03MLFTMRGTC   ")
	}
	properties = dff(properties, "CHNL", channels)
	properties = dff(properties, "CMPR", []byte("DSD \x0enot compressed"))
	form := dff([]byte("DSD "), "FVER", []byte{1, 5, 0, 0})
	form = dff(form, "PROP", properties)
	payload := make([]byte, len(planes)*len(planes[0]))
	for ch, plane := range planes {
		for i, value := range plane {
			payload[i*len(planes)+ch] = value
		}
	}
	form = dff(form, "DSD ", payload)
	form = dff(form, "ID3 ", dsdID3())
	return dff(nil, "FRM8", form)
}

func BenchmarkDecodeDSD(b *testing.B) {
	for _, profile := range []struct {
		name          string
		input, output int
	}{
		{name: "DSD64-88200", input: 2822400, output: 88200},
		{name: "DSD1024-768000", input: 49152000, output: 768000},
	} {
		b.Run(profile.name, func(b *testing.B) {
			samples := profile.input / 4
			data := dsfRecording(profile.input, samples, dsdTones(profile.input, samples), true)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			ctx := context.Background()
			for b.Loop() {
				decoder, err := audio.NewDecoder[float64](ctx, bytes.NewReader(data), audio.WithSampleRate(profile.output))
				if err != nil {
					b.Fatal(err)
				}
				for {
					_, err := decoder.NextBlock()
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
				if err := decoder.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
