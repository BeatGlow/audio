package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aiff"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/tag"
)

func TestPCMEncodersWriteCompleteFiles(t *testing.T) {
	type sample24 int32
	stereo := audio.Buffer[sample24]{{-8388608, 0x123456}, {8388607, -2}}
	for _, example := range []struct {
		name  string
		codec audio.EncoderSpec
		sound []byte
	}{
		{"WAVE", wave.PCM{}, []byte{0, 0, 0x80, 0xff, 0xff, 0x7f, 0x56, 0x34, 0x12, 0xfe, 0xff, 0xff}},
		{"AIFF", aiff.PCM{}, []byte{0x80, 0, 0, 0x7f, 0xff, 0xff, 0x12, 0x34, 0x56, 0xff, 0xff, 0xfe}},
	} {
		t.Run(example.name+" 24-bit stereo", func(t *testing.T) {
			checkPCMFileModes(t, example.codec, streamFormat(48000, audio.StereoLayout, audio.SignedPCM, 24),
				stereo, example.sound)
		})
	}
	t.Run("WAVE odd unsigned PCM", func(t *testing.T) {
		checkPCMFileModes(t, wave.PCM{}, streamFormat(44100, audio.MonoLayout, audio.UnsignedPCM, 8),
			audio.Buffer[uint8]{{0, 128, 255}}, []byte{0, 128, 255, 0})
	})
	t.Run("AIFF odd signed PCM", func(t *testing.T) {
		checkPCMFileModes(t, aiff.PCM{}, streamFormat(44100, audio.MonoLayout, audio.SignedPCM, 8),
			audio.Buffer[int8]{{-128, 0, 127}}, []byte{128, 0, 127, 0})
	})
	t.Run("WAVE empty signed PCM", func(t *testing.T) {
		checkPCMFileModes(t, wave.PCM{}, streamFormat(48000, audio.MonoLayout, audio.SignedPCM, 16),
			audio.Buffer[int16]{{}}, nil)
	})
	t.Run("AIFF full-width signed PCM", func(t *testing.T) {
		checkPCMFileModes(t, aiff.PCM{}, streamFormat(44100, audio.MonoLayout, audio.SignedPCM, 32),
			audio.Buffer[int32]{{math.MinInt32, math.MaxInt32}}, []byte{0x80, 0, 0, 0, 0x7f, 0xff, 0xff, 0xff})
	})
}

func checkPCMFileModes[T audio.Sample](
	t *testing.T, codec audio.EncoderSpec, pcm audio.Format, samples audio.Buffer[T], sound []byte,
) {
	t.Helper()
	frames := samples.Frames()
	var forward bytes.Buffer
	encodeTestPCM(t, &forward, codec, pcm, samples, audio.WithEncodeFrameCount(int64(frames)))
	encoded := forward.Bytes()
	if len(encoded) < 44 {
		t.Fatalf("incomplete PCM file: %x", encoded)
	}
	var order binary.ByteOrder = binary.LittleEndian
	headerSize := 44
	switch codec.(type) {
	case wave.PCM:
		if string(encoded[:4]) != "RIFF" || string(encoded[8:16]) != "WAVEfmt " || string(encoded[36:40]) != "data" {
			t.Fatalf("unexpected WAVE header: %x", encoded)
		}
		if got := order.Uint32(encoded[40:]); int(got) != frames*len(pcm.Layout)*pcm.Encoding.Bits/8 {
			t.Fatalf("WAVE data size = %d", got)
		}
	case aiff.PCM:
		order = binary.BigEndian
		headerSize = 54
		if len(encoded) < headerSize || string(encoded[:4]) != "FORM" ||
			string(encoded[8:16]) != "AIFFCOMM" || string(encoded[38:42]) != "SSND" {
			t.Fatalf("unexpected AIFF header: %x", encoded)
		}
		if got := order.Uint32(encoded[22:]); int(got) != frames {
			t.Fatalf("AIFF COMM frame count = %d, want %d", got, frames)
		}
		if got := order.Uint32(encoded[42:]); int(got) != 8+frames*len(pcm.Layout)*pcm.Encoding.Bits/8 {
			t.Fatalf("AIFF SSND size = %d", got)
		}
	}
	if int(order.Uint32(encoded[4:])) != len(encoded)-8 || !bytes.Equal(encoded[headerSize:], sound) {
		t.Fatalf("file size or serialized PCM does not match: %x", encoded)
	}

	path := filepath.Join(t.TempDir(), "stream")
	dst, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dst.Close() })
	const prefix = "prefix"
	if _, err := dst.WriteString(prefix); err != nil {
		t.Fatal(err)
	}
	encodeTestPCM(t, dst, codec, pcm, samples)
	const suffix = "suffix"
	if _, err := dst.WriteString(suffix); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	gotFile, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Concat([]byte(prefix), encoded, []byte(suffix))
	if _, ok := codec.(wave.PCM); ok {
		// An unknown-length WAVE reserves space for the RF64 size table.
		order := binary.LittleEndian
		junk := append([]byte("JUNK"), 28, 0, 0, 0)
		junk = append(junk, make([]byte, 28)...)
		want = slices.Concat([]byte(prefix), encoded[:12], junk, encoded[12:], []byte(suffix))
		order.PutUint32(want[len(prefix)+4:], uint32(len(encoded)+len(junk)-8))
	}
	if !bytes.Equal(gotFile, want) {
		t.Fatalf("backpatch at a nonzero offset: got %x, want %x", gotFile, want)
	}

	decoder, err := audio.NewDecoder[T](t.Context(), bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if got := decoder.PCMFormat(); !got.Equal(pcm) {
		t.Fatalf("decoded PCM format = %+v, want %+v", got, pcm)
	}
	read := make(audio.Buffer[T], len(samples))
	for ch := range read {
		read[ch] = make([]T, frames+1)
	}
	n, err := decoder.ReadFrames(read)
	if n != frames || !errors.Is(err, io.EOF) {
		t.Fatalf("decoded %d frames with %v, want %d frames and EOF", n, err, frames)
	}
	for ch := range read {
		if !slices.Equal(read[ch][:n], samples[ch]) {
			t.Fatalf("channel %d: decoded %v, want %v", ch, read[ch][:n], samples[ch])
		}
	}
}

func encodeTestPCM[T audio.Sample](
	t *testing.T, dst io.Writer, codec audio.EncoderSpec, pcm audio.Format, samples audio.Buffer[T], options ...audio.EncodeOption,
) {
	t.Helper()
	encoder, err := audio.NewEncoder[T](t.Context(), dst, codec, pcm, options...)
	if err != nil {
		t.Fatal(err)
	}
	for index := range samples.Frames() {
		block := make(audio.Buffer[T], len(samples))
		for ch := range samples {
			block[ch] = samples[ch][index : index+1]
		}
		if n, err := encoder.WriteFrames(block); n != 1 || err != nil {
			t.Fatalf("write frame %d: accepted %d with %v", index, n, err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
}

func TestEncoderRejectsBadInputBeforeDamagingOutput(t *testing.T) {
	pcm := streamFormat(48000, audio.StereoLayout, audio.SignedPCM, 24)
	metadata := tag.NewMetadata([]tag.SourceTag{{Key: tag.Station, Values: []string{"Live station"}}}, nil)
	for _, format := range []struct {
		name  string
		codec audio.EncoderSpec
	}{{"WAVE", wave.PCM{}}, {"AIFF", aiff.PCM{}}} {
		t.Run(format.name, func(t *testing.T) {
			var dst bytes.Buffer
			if _, err := audio.NewEncoder[int32](t.Context(), &dst, format.codec, pcm); !errors.Is(err, audio.ErrEncodeSeekRequired) || dst.Len() != 0 {
				t.Fatalf("unknown length on a forward-only writer: %v, %d bytes", err, dst.Len())
			}
			if _, err := audio.NewEncoder[int32](t.Context(), &dst, format.codec, pcm,
				audio.WithEncodeFrameCount(math.MaxInt64)); !errors.Is(err, audio.ErrEncodeFrameCount) || dst.Len() != 0 {
				t.Fatalf("oversized declared output: %v, %d bytes", err, dst.Len())
			}
			if _, err := audio.NewEncoder[int32](t.Context(), &dst, format.codec, pcm,
				audio.WithEncodeFrameCount(1), audio.WithEncodeMetadata(metadata), audio.WithStrictEncodeMetadata()); !errors.Is(err, audio.ErrUnsupportedEncodeOption) || dst.Len() != 0 {
				t.Fatalf("strict metadata: %v, %d bytes", err, dst.Len())
			}
			encoder, err := audio.NewEncoder[int32](t.Context(), &dst, format.codec, pcm,
				audio.WithEncodeFrameCount(1), audio.WithEncodeMetadata(metadata))
			if err != nil {
				t.Fatal(err)
			}
			start := dst.Len()
			for _, invalid := range []struct {
				samples audio.Buffer[int32]
				want    error
			}{
				{audio.Buffer[int32]{{1}, {1, 2}}, audio.ErrFormat},
				{audio.Buffer[int32]{{1 << 23}, {0}}, audio.ErrFormat},
				{audio.Buffer[int32]{{1, 2}, {1, 2}}, audio.ErrEncodeFrameCount},
			} {
				n, err := encoder.WriteFrames(invalid.samples)
				if n != 0 || !errors.Is(err, invalid.want) || dst.Len() != start {
					t.Fatalf("invalid input %v: accepted %d, error %v, length %d", invalid.samples, n, err, dst.Len())
				}
			}
			if n, err := encoder.WriteFrames(audio.Buffer[int32]{{1}, {-1}}); n != 1 || err != nil {
				t.Fatalf("corrected input: accepted %d with %v", n, err)
			}
			if err := encoder.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEncoderKeepsTerminalErrorsAndLeavesDestinationOpen(t *testing.T) {
	pcm := streamFormat(48000, audio.MonoLayout, audio.SignedPCM, 16)
	for _, tc := range []struct {
		name string
		run  func(*audio.Encoder[int16], *shortPCMWriter, context.CancelFunc) error
		want error
	}{
		{"short byte write", func(enc *audio.Encoder[int16], dst *shortPCMWriter, _ context.CancelFunc) error {
			dst.short = true
			n, err := enc.WriteFrames(audio.Buffer[int16]{{100, 200}})
			if n != 1 {
				return errors.New("short byte write lost the accepted frame count")
			}
			return err
		}, io.ErrShortWrite},
		{"underfilled output", func(enc *audio.Encoder[int16], _ *shortPCMWriter, _ context.CancelFunc) error {
			return enc.Close()
		}, audio.ErrEncodeFrameCount},
		{"canceled output", func(enc *audio.Encoder[int16], _ *shortPCMWriter, cancel context.CancelFunc) error {
			cancel()
			_, err := enc.WriteFrames(audio.Buffer[int16]{{100, 200}})
			return err
		}, context.Canceled},
		{"aborted output", func(enc *audio.Encoder[int16], _ *shortPCMWriter, _ context.CancelFunc) error {
			if err := enc.Abort(); err != nil {
				return err
			}
			return enc.Close()
		}, audio.ErrEncoderAborted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var dst shortPCMWriter
			enc, err := audio.NewEncoder[int16](ctx, &dst, wave.PCM{}, pcm, audio.WithEncodeFrameCount(2))
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.run(enc, &dst, cancel); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			length := dst.Len()
			if err := enc.Close(); !errors.Is(err, tc.want) || dst.Len() != length {
				t.Fatalf("repeated Close got %v and length %d", err, dst.Len())
			}
			if err := enc.Abort(); err != nil || dst.Len() != length || dst.closed {
				t.Fatalf("Abort got %v, length %d, writer closed = %t", err, dst.Len(), dst.closed)
			}
			if _, err := dst.WriteString("still open"); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("failed header patch", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "seek-failure")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		dst := &seekErrorPCMWriter{File: file}
		enc, err := audio.NewEncoder[int16](t.Context(), dst, aiff.PCM{}, pcm)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := enc.WriteFrames(audio.Buffer[int16]{{123}}); n != 1 || err != nil {
			t.Fatalf("write accepted %d frames with %v", n, err)
		}
		dst.seekErr = errors.New("destination lost seek access")
		for range 2 {
			if err := enc.Close(); !errors.Is(err, dst.seekErr) {
				t.Fatalf("Close got %v, want %v", err, dst.seekErr)
			}
		}
		if _, err := file.WriteString("still open"); err != nil {
			t.Fatal(err)
		}
	})
}

type shortPCMWriter struct {
	bytes.Buffer
	short  bool
	closed bool
}

func (w *shortPCMWriter) Write(p []byte) (int, error) {
	if w.short {
		p = p[:min(len(p), 3)]
	}
	return w.Buffer.Write(p)
}

func (w *shortPCMWriter) Close() error {
	w.closed = true
	return nil
}

type seekErrorPCMWriter struct {
	*os.File
	seekErr error
}

func (w *seekErrorPCMWriter) Seek(offset int64, whence int) (int64, error) {
	if w.seekErr != nil {
		return 0, w.seekErr
	}
	return w.File.Seek(offset, whence)
}

func TestEncoderValidatesTheCodecStreamType(t *testing.T) {
	for _, depth := range []int{32, 64} {
		pcm := streamFormat(48000, audio.MonoLayout, audio.FloatPCM, depth)
		var output bytes.Buffer
		var stream floatEncoderTestStream
		spec := encoderSpecFunc(func(_ context.Context, w io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
			format := cfg.PCMFormat()
			format.Encoding.Bits = 64
			sink, err := audio.NewRawSink[float64](w, format, binary.LittleEndian)
			if err != nil {
				return nil, err
			}
			stream.Sink = sink
			return &stream, nil
		})
		if depth == 32 {
			_, err := audio.NewEncoder[float32](t.Context(), &output, spec, pcm)
			if !errors.Is(err, audio.ErrFormat) || !stream.released || stream.finished || output.Len() != 0 {
				t.Fatalf("wrong backend format: %v, released %t, finished %t", err, stream.released, stream.finished)
			}
			continue
		}

		type precise float64
		value := math.Float64frombits(0x3ff0000000000001)
		encodeTestPCM(t, &output, spec, pcm, audio.Buffer[precise]{{precise(value)}})
		if !stream.released || !stream.finished || output.Len() != 8 ||
			binary.LittleEndian.Uint64(output.Bytes()) != math.Float64bits(value) {
			t.Fatalf("typed float stream: output %x, released %t, finished %t", output.Bytes(), stream.released, stream.finished)
		}
	}
}

type encoderSpecFunc func(context.Context, io.Writer, audio.EncodeConfig) (audio.EncodeBackend, error)

func (f encoderSpecFunc) OpenEncoder(ctx context.Context, dst io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
	return f(ctx, dst, cfg)
}

type floatEncoderTestStream struct {
	audio.Sink[float64]
	finished bool
	released bool
}

func (s *floatEncoderTestStream) Finish() error {
	s.finished = true
	return nil
}

func (s *floatEncoderTestStream) Release() error {
	s.released = true
	return nil
}
