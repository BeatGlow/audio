package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormPreservesLoudAndQuietSectionsAcrossTheTrack(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{
			"WAV",
			waveformWAV(),
		},
		{
			"FLAC",
			waveformFLAC(t),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(tc.data)
			if _, err := reader.Seek(1, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			wave, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			quiet := [2]float32{0.25, 0.25}
			loud := [2]float32{0.75, 0.75}
			if len(wave) != 2048 || wave[0] != quiet || wave[512] != quiet || wave[1536] != loud || wave[2047] != loud {
				t.Fatalf("waveform length or chronological peak envelope does not match the recording")
			}
			if offset, _ := reader.Seek(0, io.SeekCurrent); offset != 1 {
				t.Fatalf("waveform moved the original reader to %d", offset)
			}
		})
	}
	truncated := bytes.NewReader(waveformWAV()[:47])
	if _, err := waveform.WaveForm(t.Context(), truncated, truncated.Size(), waveform.Options{}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated recording error = %v, want unexpected EOF", err)
	}
}

func TestWaveFormReportsCancellationDuringMetadataRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := cancelWaveformMetadata{
		Reader: bytes.NewReader(waveformWAV()),
		cancel: cancel,
	}
	if _, err := waveform.WaveForm(ctx, reader, reader.Size(), waveform.Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("waveform cancellation error = %v, want context.Canceled", err)
	}
}

type cancelWaveformMetadata struct {
	*bytes.Reader
	cancel context.CancelFunc
}

func (r cancelWaveformMetadata) ReadAt(dst []byte, offset int64) (int, error) {
	if offset != 0 {
		r.cancel()
		return 0, io.ErrUnexpectedEOF
	}
	return r.Reader.ReadAt(dst, offset)
}

func TestWaveFormFoldsSurroundIntoSeparateLeftAndRightPeaks(t *testing.T) {
	const frames, channels = 8192, 6
	data := make([]byte, 68+frames*channels*2)
	le := binary.LittleEndian
	copy(data, "RIFF")
	le.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	le.PutUint32(data[16:], 40)
	le.PutUint16(data[20:], 0xfffe)
	le.PutUint16(data[22:], channels)
	le.PutUint32(data[24:], 48000)
	le.PutUint32(data[28:], 48000*channels*2)
	le.PutUint16(data[32:], channels*2)
	le.PutUint16(data[34:], 16)
	le.PutUint16(data[36:], 22)
	le.PutUint16(data[38:], 16)
	le.PutUint32(data[40:], 0x60f) // Front L/R/C, LFE, side L/R.
	copy(data[44:], []byte{1, 0, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
	copy(data[60:], "data")
	le.PutUint32(data[64:], uint32(len(data)-68))
	for frame := range frames {
		channel := 4
		if frame >= frames/2 {
			channel = 5
		}
		le.PutUint16(data[68+frame*channels*2+channel*2:], 16384)
	}
	wave, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	first, last := wave[0], wave[len(wave)-1]
	if first[0] < 0.35 || first[1] != 0 || last[0] != 0 || last[1] < 0.35 {
		t.Fatal("surround waveform did not preserve independent left- and right-channel peaks")
	}
}

func TestWaveFormKeepsWAVEChannelMasksAndUnclippedFloatMix(t *testing.T) {
	le := binary.LittleEndian
	signedFrame := le.AppendUint16(le.AppendUint16(nil, 16_384), 32_767)
	floatFrame := le.AppendUint32(le.AppendUint32(nil, math.Float32bits(2)), math.Float32bits(-1.5))
	nanFrame := le.AppendUint32(le.AppendUint32(nil, math.Float32bits(0.5)), math.Float32bits(float32(math.NaN())))
	for _, tc := range []struct {
		name  string
		frame []byte
		tag   uint16
		mask  uint32
		want  [2]float32
	}{
		{
			"center stays centered and LFE stays out of stereo",
			signedFrame,
			1,
			0x0c,
			[2]float32{0.35355339, 0.35355339},
		},
		{
			"opposing float samples mix before clipping",
			floatFrame,
			3,
			0x104,
			[2]float32{0.35355339, 0.35355339},
		},
		{
			"NaN silences only its own channel",
			nanFrame,
			3,
			0x03,
			[2]float32{0.5, 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := extensibleStereoWAVE(tc.frame, tc.tag, tc.mask)
			points, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil || len(points) != waveform.DefaultPoints {
				t.Fatalf("waveform has %d points and error %v", len(points), err)
			}
			for _, point := range points {
				if math.Abs(float64(point[0]-tc.want[0])) > 1e-6 || math.Abs(float64(point[1]-tc.want[1])) > 1e-6 {
					t.Fatalf("peak = %v, want %v", point, tc.want)
				}
			}
		})
	}
}

func TestCodecOpenRecognizesWAVEFromAReader(t *testing.T) {
	data := waveformWAV()
	d, err := audio.NewDecoderContext[int32](
		t.Context(),
		struct{ io.Reader }{bytes.NewReader(data)},
		nil,
		audio.WithBlockConversion(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if channels, depth := len(d.PCMFormat().Layout), d.PCMFormat().Encoding.Bits; channels != 1 || depth != 16 {
		t.Fatalf("decoded format = %d channels at %d bits, want mono at 16 bits", channels, depth)
	}
	var frames int
	if err := decodeTestPCM(d, func(block [][]int32) { frames += len(block[0]) }); err != nil || frames != (len(data)-44)/2 {
		t.Fatalf("decoded %d frames with error %v, want %d frames", frames, err, (len(data)-44)/2)
	}
}

func extensibleStereoWAVE(frame []byte, tag uint16, mask uint32) []byte {
	const rate, channels = 48_000, 2
	le := binary.LittleEndian
	data := make([]byte, 68, 68+len(frame))
	copy(data, "RIFF")
	le.PutUint32(data[4:], uint32(60+len(frame)))
	copy(data[8:], "WAVEfmt ")
	le.PutUint32(data[16:], 40)
	le.PutUint16(data[20:], 0xfffe)
	le.PutUint16(data[22:], channels)
	le.PutUint32(data[24:], rate)
	le.PutUint32(data[28:], uint32(rate*len(frame)))
	le.PutUint16(data[32:], uint16(len(frame)))
	depth := uint16(len(frame) * 8 / channels)
	le.PutUint16(data[34:], depth)
	le.PutUint16(data[36:], 22)
	le.PutUint16(data[38:], depth)
	le.PutUint32(data[40:], mask)
	le.PutUint16(data[44:], tag)
	copy(data[46:], []byte{0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71})
	copy(data[60:], "data")
	le.PutUint32(data[64:], uint32(len(frame)))
	return append(data, frame...)
}

func waveformWAV() []byte {
	const frames = 16_384
	data := make([]byte, 44+frames*2)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 16_000)
	binary.LittleEndian.PutUint32(data[28:], 32_000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], frames*2)
	for i := range frames {
		amplitude := uint16(8192)
		if i >= frames/2 {
			amplitude = 24576
		}
		binary.LittleEndian.PutUint16(data[44+2*i:], amplitude)
	}
	return data
}

func waveformFLAC(t *testing.T) []byte {
	t.Helper()
	const block = 4096
	var buffer bytes.Buffer
	encoder, err := flac.NewEncoder(&buffer, &meta.StreamInfo{
		BlockSizeMin:  block,
		BlockSizeMax:  block,
		SampleRate:    16000,
		NChannels:     1,
		BitsPerSample: 16,
		NSamples:      4 * block,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, amplitude := range []int32{8192, 8192, -24576, -24576} {
		samples := make([]int32, block)
		for i := range samples {
			samples[i] = amplitude
		}
		if err := encoder.WriteFrame(&frame.Frame{
			Channels:      frame.ChannelsMono,
			BlockSize:     block,
			SampleRate:    16000,
			BitsPerSample: 16,
			Subframes:     []*frame.Subframe{{Samples: samples, NSamples: len(samples)}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestWaveFormOptionsChangePointCountAndResampleBeforeMeasuring(t *testing.T) {
	data := waveformWAV()
	// Alternate polarity at the input Nyquist frequency.
	for i := 44; i < len(data); i += 4 {
		binary.LittleEndian.PutUint16(data[i:], 24576)
		binary.LittleEndian.PutUint16(data[i+2:], 40960)
	}
	reader := bytes.NewReader(data)
	options := waveform.Options{Points: 8}
	native, err := waveform.WaveForm(t.Context(), reader, reader.Size(), options)
	if err != nil || len(native) != 8 || native[4] != [2]float32{0.75, 0.75} {
		t.Fatalf("native peaks = %v, error %v", native, err)
	}
	options.SampleRate = 8000
	resampled, err := waveform.WaveForm(t.Context(), reader, reader.Size(), options)
	if err != nil || len(resampled) != 8 {
		t.Fatalf("resampled peaks = %v, error %v", resampled, err)
	}
	if middle := resampled[4]; middle[0] > 0.025 || middle[1] > 0.025 {
		t.Fatalf("downsampled peak in the middle of the file = %v, want Nyquist tone attenuated", middle)
	}
}
