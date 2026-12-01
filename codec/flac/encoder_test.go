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
	"strconv"
	"testing"

	mewkiz "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac"
	flacheader "github.com/BeatGlow/audio/codec/flac/header"
	flacformat "github.com/BeatGlow/audio/internal/flac"
)

func TestNativeRoundTripsEveryPCMDepthAndChecksum(t *testing.T) {
	t.Parallel()
	for bits := 8; bits <= 32; bits++ {
		t.Run(strconv.Itoa(bits)+"-bit", func(t *testing.T) {
			// The tail crosses byte boundaries at non-byte-aligned depths.
			const channels, frames = 3, 4099
			format := audio.Format{
				RateHz:   48000,
				Layout:   audio.LayoutFromMask(channels, 0),
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
			}
			pcm := flacTestPCM(channels, frames, bits)
			minimum := int32(-(int64(1) << (bits - 1)))
			edges := []int32{minimum, ^minimum, -1}
			copy(pcm[0], edges)
			copy(pcm[0][frames-len(edges):], edges)
			for i := range pcm[1] {
				pcm[1][i] = -3
			}

			file, err := os.Create(filepath.Join(t.TempDir(), "audio.flac"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			enc, err := audio.NewEncoder[int32](t.Context(), file, flac.Native{}, format)
			if err != nil {
				t.Fatal(err)
			}
			if n, err := enc.WriteFrames(pcm); n != frames || err != nil {
				t.Fatalf("WriteFrames = %d, %v, want %d frames", n, err, frames)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(file.Name())
			if err != nil {
				t.Fatal(err)
			}
			metadata, err := mewkiz.New(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			info := metadata.Info
			if int(info.BitsPerSample) != bits || info.NSamples != frames {
				t.Fatalf("STREAMINFO = %d bits, %d samples, want %d bits, %d samples",
					info.BitsPerSample, info.NSamples, bits, frames)
			}
			checkPCMChecksum(t, info.MD5sum, pcm, bits)

			dec, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			if got := dec.PCMFormat(); !got.Equal(format) {
				t.Fatalf("decoded PCM format = %+v, want %+v", got, format)
			}
			pos := 0
			for _, blockSize := range []int{4096, 3} {
				block, err := dec.NextBlock()
				if err != nil || block.Frames() != blockSize {
					t.Fatalf("decoded block at %d = %d frames, %v, want %d", pos, block.Frames(), err, blockSize)
				}
				for ch, want := range pcm {
					if !slices.Equal(block[ch], want[pos:pos+blockSize]) {
						t.Errorf("decoded samples differ in channel %d at frame %d", ch, pos)
					}
				}
				pos += blockSize
			}
			if _, err := dec.NextBlock(); !errors.Is(err, io.EOF) {
				t.Fatalf("NextBlock after the tail = %v, want EOF", err)
			}
		})
	}
}

func TestNativeCompressesPCMAndPreservesEverySample(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		depth        int
		fill         func([]int32)
		wantVerbatim bool
	}{
		{
			name:  "9-bit correlated PCM",
			depth: 9,
			fill: func(plane []int32) {
				for i := range plane {
					plane[i] = int32(i%128 - 64)
				}
			},
		},
		{
			name:  "18-bit correlated PCM",
			depth: 18,
			fill: func(plane []int32) {
				for i := range plane {
					plane[i] = int32((i%128 - 64) * 257)
				}
			},
		},
		{
			name:  "32-bit PCM with wide Rice residuals",
			depth: 32,
			fill: func(plane []int32) {
				state := uint32(1)
				for i := range plane {
					state = state*1664525 + 1013904223
					plane[i] = int32(state>>10) - 1<<21
				}
			},
		},
		{
			name:  "32-bit extremes require verbatim coding",
			depth: 32,
			fill: func(plane []int32) {
				extremes := [...]int32{math.MinInt32, math.MaxInt32}
				for i := range plane {
					plane[i] = extremes[i%len(extremes)]
				}
			},
			wantVerbatim: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const frames = 4099
			samples := make([]int32, frames)
			tc.fill(samples)
			format := audio.Format{
				RateHz: 48000, Layout: audio.MonoLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: tc.depth},
			}
			var output bytes.Buffer
			enc, err := audio.NewEncoder[int32](t.Context(), &output, flac.Native{}, format)
			if err != nil {
				t.Fatal(err)
			}
			if n, err := enc.WriteFrames(audio.Buffer[int32]{samples}); n != frames || err != nil {
				t.Fatalf("WriteFrames = %d, %v, want %d frames", n, err, frames)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			pcmBytes := (frames*tc.depth + 7) / 8
			if tc.wantVerbatim {
				if output.Len() < pcmBytes {
					t.Errorf("encoded %d bytes, want room for %d bytes of verbatim PCM", output.Len(), pcmBytes)
				}
			} else if output.Len() >= pcmBytes*4/5 {
				t.Errorf("encoded %d bytes, want under 80%% of %d PCM bytes", output.Len(), pcmBytes)
			}

			dec, err := audio.NewDecoder[int32](t.Context(), &output)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			dst := make([]int32, frames+1)
			n, err := dec.ReadFrames(audio.Buffer[int32]{dst})
			if n != frames || !errors.Is(err, io.EOF) || !slices.Equal(dst[:n], samples) {
				t.Fatalf("expected %d bit-perfect PCM samples, got %d samples and %v", frames, n, err)
			}
		})
	}
}

func TestNativePreservesPCMAndFinalizesStreamInfo(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                         string
		frames, channels, bits, rate int
		seekable, declared, pipe     bool
	}{
		{name: "seekable stereo with a one-sample tail", frames: 8193, channels: 2, bits: 24, rate: 48000, seekable: true},
		{name: "seekable 32-bit PCM with a one-sample tail", frames: 8193, channels: 2, bits: 32, rate: 123450, seekable: true},
		{name: "seekable empty stream", channels: 1, bits: 16, rate: 44100, seekable: true, declared: true},
		{name: "pipe with a single short block", frames: 3, channels: 1, bits: 8, rate: 8000, declared: true, pipe: true},
		{name: "forward-only full surround block", frames: 4096, channels: 8, bits: 12, rate: 44100},
		{name: "forward-only uncommon sample rate", frames: 17, channels: 1, bits: 20, rate: 65537},
		{name: "forward-only 32-bit PCM uses STREAMINFO rate", frames: 257, channels: 1, bits: 32, rate: 65537},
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
	half := int64(1) << (bits - 1)
	for ch := range planes {
		planes[ch] = make([]int32, frames)
		for i := range planes[ch] {
			planes[ch][i] = int32((int64(i*(643+ch*6)+ch*107) & (2*half - 1)) - half)
		}
		if bits == 32 {
			copy(planes[ch], []int32{math.MinInt32, math.MaxInt32, -1, 0, 1})
		}
	}
	return planes
}

func checkFinalStreamInfo(t *testing.T, data []byte, info *meta.StreamInfo, pcm audio.Buffer[int32], bits int) {
	t.Helper()
	reader := bytes.NewReader(data[42:]) // These streams have a single 34-byte metadata block.
	var readBlockSize func(int) int
	bytesLeft := reader.Len
	if bits == 32 {
		wire := flacformat.NewReaderSize(reader, 4096)
		si := flacheader.StreamInfo{Channels: len(pcm), SampleRate: int(info.SampleRate), BitDepth: bits}
		var decoded flacformat.Frame
		bytesLeft = func() int { return reader.Len() + wire.BufferedInput() }
		readBlockSize = func(_ int) int {
			if err := flacformat.Decode(wire, si, &decoded); err != nil {
				t.Fatal(err)
			}
			return decoded.BlockSize
		}
	} else {
		readBlockSize = func(index int) int {
			f, err := frame.Parse(reader)
			if err != nil {
				t.Fatal(err)
			}
			if !f.HasFixedBlockSize || f.Num != uint64(index) {
				t.Fatalf("frame %d has wrong number: %+v", index, f.Header)
			}
			return int(f.BlockSize)
		}
	}
	var minSize uint32 = math.MaxUint32
	var maxSize uint32
	for index := 0; bytesLeft() != 0; index++ {
		before := bytesLeft()
		size := readBlockSize(index)
		wantSize := min(4096, pcm.Frames()-index*4096)
		if size != wantSize {
			t.Fatalf("frame %d contains %d samples, want %d", index, size, wantSize)
		}
		wireSize := uint32(before - bytesLeft())
		minSize, maxSize = min(minSize, wireSize), max(maxSize, wireSize)
	}
	if maxSize == 0 {
		minSize = 0
	}
	if info.FrameSizeMin != minSize || info.FrameSizeMax != maxSize {
		t.Fatalf("STREAMINFO frame size range = %d to %d, want %d to %d",
			info.FrameSizeMin, info.FrameSizeMax, minSize, maxSize)
	}
	checkPCMChecksum(t, info.MD5sum, pcm, bits)
}

func checkPCMChecksum(t *testing.T, checksum [md5.Size]byte, pcm audio.Buffer[int32], bits int) {
	t.Helper()
	packed := make([]byte, 0, pcm.Frames()*len(pcm)*((bits+7)/8))
	for i := range pcm.Frames() {
		for _, plane := range pcm {
			for shift := 0; shift < bits; shift += 8 {
				packed = append(packed, byte(plane[i]>>shift))
			}
		}
	}
	if want := md5.Sum(packed); checksum != want {
		t.Fatalf("STREAMINFO MD5 = %x, want %x", checksum, want)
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
			format: audio.Format{RateHz: 44100, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 7}},
			err:    audio.ErrFormat,
		},
		{
			name:   "layout without a WAVE speaker mapping",
			format: audio.Format{RateHz: 44100, Layout: audio.Layout{audio.FrontLeft, audio.SecondSubwoofer}, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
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

func TestNativeRoundTripsChannelLayouts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		input, output audio.Layout
		wantMask      string
		bits          int
	}{
		{
			name:   "reordered standard stereo",
			input:  audio.Layout{audio.FrontRight, audio.FrontLeft},
			output: audio.StereoLayout,
		},
		{
			name:     "reordered quad with height speakers",
			input:    audio.Layout{audio.TopFrontRight, audio.FrontRight, audio.TopFrontLeft, audio.FrontLeft},
			output:   audio.Layout{audio.FrontLeft, audio.FrontRight, audio.TopFrontLeft, audio.TopFrontRight},
			wantMask: "0x5003",
		},
		{
			name:     "partially assigned in FLAC order",
			input:    audio.Layout{audio.FrontLeft, audio.FrontRight, "channel-3"},
			output:   audio.Layout{audio.FrontLeft, audio.FrontRight, "channel-3"},
			wantMask: "0x3",
			bits:     24,
		},
		{
			name:     "partially assigned with interleaved discrete channels",
			input:    audio.Layout{"room", audio.FrontRight, "dialog", audio.FrontLeft},
			output:   audio.Layout{"room", audio.FrontRight, "dialog", audio.FrontLeft},
			wantMask: "0x3",
		},
		{
			name:     "fully discrete in channel order",
			input:    audio.Layout{"channel-1", "channel-2"},
			output:   audio.Layout{"channel-1", "channel-2"},
			wantMask: "0x0",
		},
		{
			name:     "single discrete channel instead of mono",
			input:    audio.Layout{"channel-1"},
			output:   audio.Layout{"channel-1"},
			wantMask: "0x0",
		},
		{
			name:     "fully discrete with custom channel labels",
			input:    audio.Layout{"room", "music", "dialog"},
			output:   audio.Layout{"room", "music", "dialog"},
			wantMask: "0x0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			depth := tc.bits
			if depth == 0 {
				depth = 32
			}
			format := audio.Format{
				RateHz: 48000, Layout: tc.input,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: depth},
			}
			src := make(audio.Buffer[int32], len(tc.input))
			const frames = 4097
			for ch := range src {
				src[ch] = make([]int32, frames)
				for i := range src[ch] {
					src[ch][i] = int32(100*i + ch + 1)
				}
			}
			var output bytes.Buffer
			enc, err := audio.NewEncoder[int32](t.Context(), &output, flac.Native{}, format, audio.WithStrictEncodeMetadata())
			if err != nil {
				t.Fatal(err)
			}
			if n, err := enc.WriteFrames(src); err != nil || n != frames {
				t.Fatalf("WriteFrames = %d, %v", n, err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			for _, in := range []io.Reader{bytes.NewBuffer(output.Bytes()), bytes.NewReader(output.Bytes())} {
				dec, err := audio.NewDecoder[int32](t.Context(), in)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = dec.Close() })
				if got := dec.PCMFormat().Layout; !slices.Equal(got, tc.output) {
					t.Fatalf("decoded layout = %v, want %v", got, tc.output)
				}
				var mask string
				for _, field := range dec.Metadata().SourceTags() {
					if field.Name == flacformat.ChannelMaskTag {
						mask = field.Values[0]
					}
				}
				if mask != tc.wantMask {
					t.Fatalf("channel mask = %q, want %q", mask, tc.wantMask)
				}
				pcm := make(audio.Buffer[int32], len(tc.output))
				for ch := range pcm {
					pcm[ch] = make([]int32, frames)
				}
				if n, err := dec.ReadFrames(pcm); n != frames || err != nil {
					t.Fatalf("ReadFrames = %d, %v", n, err)
				}
				for ch, speaker := range tc.output {
					if want := src[slices.Index(tc.input, speaker)]; !slices.Equal(pcm[ch], want) {
						t.Errorf("%s decoded into the wrong plane", speaker)
					}
				}
			}
		})
	}
}
