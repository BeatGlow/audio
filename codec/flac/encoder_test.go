package flac_test

import (
	"bytes"
	"crypto/md5"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	mewkiz "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac"
)

func TestNativePreservesPCMAndFinalizesStreamInfo(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                         string
		frames, channels, bits, rate int
		seekable, declared, pipe     bool
	}{
		{name: "seekable stereo with a one-sample tail", frames: 8193, channels: 2, bits: 24, rate: 48000, seekable: true},
		{name: "seekable empty stream", channels: 1, bits: 16, rate: 44100, seekable: true, declared: true},
		{name: "pipe with a single short block", frames: 3, channels: 1, bits: 8, rate: 8000, declared: true, pipe: true},
		{name: "forward-only full surround block", frames: 4096, channels: 8, bits: 12, rate: 44100},
		{name: "forward-only uncommon sample rate", frames: 17, channels: 1, bits: 20, rate: 65537},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := audio.Format{
				RateHz: tc.rate, Layout: audio.LayoutFromMask(tc.channels, 0),
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: tc.bits},
			}
			want := flacTestPCM(tc.channels, tc.frames, tc.bits)
			var options []audio.EncodeOption
			if tc.declared {
				options = append(options, audio.WithEncodeFrameCount(int64(tc.frames)))
			}
			var buf bytes.Buffer
			var out io.Writer = &buf
			var file *os.File
			var pipeReader, pipeWriter *os.File
			const prefix = "FLAC starts here: "
			if tc.seekable {
				var err error
				file, err = os.Create(filepath.Join(t.TempDir(), "audio.bin"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = file.Close() })
				if _, err := file.WriteString(prefix); err != nil {
					t.Fatal(err)
				}
				out = file
			}
			if tc.pipe {
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					_ = reader.Close()
					_ = writer.Close()
				})
				pipeReader, pipeWriter, out = reader, writer, writer
			}
			enc, err := audio.NewEncoder[int32](t.Context(), out, flac.Native{}, format, options...)
			if err != nil {
				t.Fatal(err)
			}
			for start := 0; start < tc.frames; {
				end := min(start+997, tc.frames)
				view := make(audio.Buffer[int32], tc.channels)
				for ch := range view {
					view[ch] = slices.Clone(want[ch][start:end])
				}
				n, err := enc.WriteFrames(view)
				if err != nil || n != end-start {
					t.Fatalf("WriteFrames = %d, %v", n, err)
				}
				for _, plane := range view {
					clear(plane) // The encoder has returned the borrowed input.
				}
				start = end
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}

			data := buf.Bytes()
			if pipeReader != nil {
				if err := pipeWriter.Close(); err != nil {
					t.Fatalf("close pipe after encoder close: %v", err)
				}
				data, err = io.ReadAll(pipeReader)
				if err != nil {
					t.Fatal(err)
				}
			}
			if file != nil {
				const suffix = "end"
				if _, err := file.WriteString(suffix); err != nil {
					t.Fatalf("write after encoder close: %v", err)
				}
				data, err = os.ReadFile(file.Name())
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.HasPrefix(data, []byte(prefix)) || !bytes.HasSuffix(data, []byte(suffix)) {
					t.Fatal("finishing the embedded FLAC stream damaged the surrounding bytes")
				}
				data = data[len(prefix) : len(data)-len(suffix)]
			}
			stream, err := mewkiz.New(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			info := stream.Info
			if info.BlockSizeMin != 4096 || info.BlockSizeMax != 4096 {
				t.Fatalf("STREAMINFO block sizes = %d, %d", info.BlockSizeMin, info.BlockSizeMax)
			}
			var samples uint64
			if tc.seekable || tc.declared {
				samples = uint64(tc.frames)
			}
			if info.NSamples != samples {
				t.Fatalf("STREAMINFO sample count = %d, want %d", info.NSamples, samples)
			}
			if tc.seekable {
				checkFinalStreamInfo(t, data, info, want, tc.bits)
			} else if info.FrameSizeMin != 0 || info.FrameSizeMax != 0 || info.MD5sum != [md5.Size]byte{} {
				t.Fatalf("forward-only STREAMINFO = %+v", info)
			}

			dec, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			if got := dec.PCMFormat(); !got.Equal(format) {
				t.Fatalf("decoded PCM format = %+v, want %+v", got, format)
			}
			dst := make(audio.Buffer[int32], tc.channels)
			for ch := range dst {
				dst[ch] = make([]int32, tc.frames+1)
			}
			n, err := dec.ReadFrames(dst)
			if n != tc.frames || !errors.Is(err, io.EOF) {
				t.Fatalf("decoded %d frames and %v, want %d and EOF", n, err, tc.frames)
			}
			for ch, plane := range dst {
				if !slices.Equal(plane[:n], want[ch]) {
					t.Errorf("decoded plane %d differs from the input", ch)
				}
			}
		})
	}
}

func flacTestPCM(channels, frames, bits int) audio.Buffer[int32] {
	planes := make(audio.Buffer[int32], channels)
	half := 1 << (bits - 1)
	for ch := range planes {
		planes[ch] = make([]int32, frames)
		for i := range planes[ch] {
			planes[ch][i] = int32(((i*(643+ch*6) + ch*107) & (2*half - 1)) - half)
		}
	}
	return planes
}

func checkFinalStreamInfo(t *testing.T, data []byte, info *meta.StreamInfo, pcm audio.Buffer[int32], bits int) {
	t.Helper()
	reader := bytes.NewReader(data[42:]) // These streams have a single 34-byte metadata block.
	var minSize uint32 = math.MaxUint32
	var maxSize uint32
	for index := 0; reader.Len() != 0; index++ {
		before := reader.Len()
		f, err := frame.Parse(reader)
		if err != nil {
			t.Fatal(err)
		}
		wantSize := min(4096, pcm.Frames()-index*4096)
		if !f.HasFixedBlockSize || f.Num != uint64(index) || int(f.BlockSize) != wantSize {
			t.Fatalf("frame %d has wrong number or block size: %+v", index, f.Header)
		}
		size := uint32(before - reader.Len())
		minSize, maxSize = min(minSize, size), max(maxSize, size)
	}
	if maxSize == 0 {
		minSize = 0
	}
	if info.FrameSizeMin != minSize || info.FrameSizeMax != maxSize {
		t.Fatalf("STREAMINFO frame size range = %d to %d, want %d to %d",
			info.FrameSizeMin, info.FrameSizeMax, minSize, maxSize)
	}
	packed := make([]byte, 0, pcm.Frames()*len(pcm)*((bits+7)/8))
	for i := range pcm.Frames() {
		for _, plane := range pcm {
			for shift := 0; shift < bits; shift += 8 {
				packed = append(packed, byte(plane[i]>>shift))
			}
		}
	}
	if want := md5.Sum(packed); info.MD5sum != want {
		t.Fatalf("STREAMINFO MD5 = %x, want %x", info.MD5sum, want)
	}
}

func TestNativeRejectsInvalidConfigBeforeWriting(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		format audio.Format
		opts   []audio.EncodeOption
		err    error
	}{
		{
			name:   "unsupported bit depth",
			format: audio.Format{RateHz: 44100, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 32}},
			err:    audio.ErrFormat,
		},
		{
			name:   "reversed stereo planes",
			format: audio.Format{RateHz: 44100, Layout: audio.Layout{audio.FrontRight, audio.FrontLeft}, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
			err:    audio.ErrFormat,
		},
		{
			name:   "sample count overflows STREAMINFO",
			format: audio.Format{RateHz: 44100, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
			opts:   []audio.EncodeOption{audio.WithEncodeFrameCount(1 << 36)},
			err:    audio.ErrEncodeFrameCount,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			_, err := audio.NewEncoder[int32](t.Context(), &output, flac.Native{}, tc.format, tc.opts...)
			if !errors.Is(err, tc.err) || output.Len() != 0 {
				t.Fatalf("NewEncoder wrote %d bytes and returned %v, want %v", output.Len(), err, tc.err)
			}
		})
	}
}
