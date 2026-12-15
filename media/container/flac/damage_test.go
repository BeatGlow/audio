package flac_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/crc"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
)

// outcome is what a decoder does with a file: how it opens, how many frames
// it decodes and how it ends.
type outcome struct {
	open   string
	frames int
	end    string
	sum    uint32 // A digest of the decoded samples.
}

func errClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected-eof"
	case errors.Is(err, core.ErrCRCMismatch):
		return "crc"
	case errors.Is(err, core.ErrSampleOutOfRange):
		return "range"
	case errors.Is(err, core.ErrUnsupported):
		return "unsupported"
	case errors.Is(err, media.ErrUnsupported), errors.Is(err, media.ErrUnsupported):
		return "unsupported-format"
	}
	return "other"
}

func summarize(open func() (audio.Source[int32], error)) outcome {
	src, err := open()
	if err != nil {
		return outcome{open: errClass(err)}
	}
	out := outcome{open: "ok"}
	dst := audio.Buffer[int32]{}
	for range len(src.PCMFormat().Layout) {
		dst = append(dst, make([]int32, 1021))
	}
	for {
		n, err := src.ReadFrames(dst)
		out.frames += n
		for ch := range dst {
			for _, v := range dst[ch][:n] {
				out.sum = out.sum*31 + uint32(v)
			}
		}
		if err != nil {
			out.end = errClass(err)
			break
		}
		if n == 0 {
			out.end = "stalled"
			break
		}
	}
	if c, ok := src.(io.Closer); ok {
		_ = c.Close()
	}
	return out
}

func newOutcome(data []byte, forward bool) outcome {
	return summarize(func() (audio.Source[int32], error) {
		var r io.Reader = bytes.NewReader(data)
		if forward {
			r = forwardOnly(data)
		}
		d, err := media.NewReader[int32](context.Background(), r)
		if err != nil {
			return nil, err
		}
		return d, nil
	})
}

// sampleFile is a small stereo file with a few frames and metadata.
func sampleFile(t testing.TB, frames int) []byte {
	t.Helper()
	f := signedFormat(44100, audio.StereoLayout, 16)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, signal(f, frames)); err != nil {
		t.Fatal(err)
	}
	return m.buf
}

// TestFalseSyncInsideFrames puts a complete valid frame header inside the
// samples of a verbatim subframe. The CRC-16 of the frame before it must
// reject it.
// TestTruncationEndsWithoutStalling cuts a file at many lengths. Each cut
// opens or fails, and a file that opens ends without stalling and delivers
// no more frames than the whole file.
func TestTruncationEndsWithoutStalling(t *testing.T) {
	mono, err := os.ReadFile("../../../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"fixture": mono, "encoded": sampleFile(t, 9000)}
	for name, file := range files {
		step := 1
		if len(file) > 3000 {
			step = 7
		}
		for _, forward := range []bool{false, true} {
			whole := newOutcome(file, forward)
			for cut := 0; cut <= len(file); cut += step {
				got := newOutcome(file[:cut], forward)
				if got.end == "stalled" || got.frames > whole.frames {
					t.Errorf("%s cut at %d (forward %v): %+v, whole file %+v", name, cut, forward, got, whole)
				}
			}
		}
	}
}

// TestDamageEndsWithoutStalling flips one byte at a time.
func TestDamageEndsWithoutStalling(t *testing.T) {
	file := sampleFile(t, 9000)
	step := 7
	if testing.Short() {
		step = 53
	}
	for i := 0; i < len(file); i += step {
		for _, flip := range []byte{0x01, 0x80, 0xff} {
			damaged := bytes.Clone(file)
			damaged[i] ^= flip
			for _, forward := range []bool{false, true} {
				if got := newOutcome(damaged, forward); got.end == "stalled" {
					t.Errorf("byte %d ^ %#x (forward %v): %+v", i, flip, forward, got)
				}
			}
		}
	}
}

// TestTrailingBytesAreIgnored appends bytes after the last frame, such as an
// ID3v1 tag. The reader stops at the length in STREAMINFO.
func TestTrailingBytesAreIgnored(t *testing.T) {
	file := sampleFile(t, 9000)
	for _, tail := range [][]byte{
		{0},
		{0xff},
		{0xff, 0xf8},
		bytes.Repeat([]byte{0}, 128),
		append([]byte("TAG"), make([]byte, 125)...),
		file[len(file)-30:], // A copy of the last bytes of a frame.
	} {
		data := append(bytes.Clone(file), tail...)
		for _, forward := range []bool{false, true} {
			want, got := newOutcome(file, forward), newOutcome(data, forward)
			if want.frames != got.frames || want.sum != got.sum || got.end != "eof" {
				t.Errorf("tail %x (forward %v): %+v, without the tail %+v", tail[:min(len(tail), 4)], forward, got, want)
			}
		}
	}
}

func TestFalseSyncInsideFrames(t *testing.T) {
	f := signedFormat(44100, audio.MonoLayout, 16)
	noise := func(frames int) audio.Buffer[int32] {
		r := rng(99)
		out := audio.Buffer[int32]{make([]int32, frames)}
		for i := range out[0] {
			out[0][i] = int32(int16(r.next()))
		}
		return out
	}
	in := noise(3 * 4096)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, in); err != nil {
		t.Fatal(err)
	}
	frames := splitFrames(t, m.buf)
	if len(frames) != 3 {
		t.Fatalf("%d frames", len(frames))
	}
	// The header of frame 1 up to its CRC-8: sync, codes, number, checksum.
	header := frames[1].data[:6]
	for _, at := range []int{0, 5, 100, 4000} {
		planted := noise(3 * 4096)
		for i := range 3 {
			planted[0][at+i] = int32(int16(uint16(header[2*i])<<8 | uint16(header[2*i+1])))
		}
		m := &memFile{}
		if err := newEncode(t.Context(), m, f, planted); err != nil {
			t.Fatal(err)
		}
		got := splitFrames(t, m.buf)
		if len(got) != 3 {
			t.Fatalf("planted at %d: %d frames", at, len(got))
		}
		checkDecode(t, m.buf, f, planted, false)
	}
}

// TestSplitterHandlesAnyReadSize reads with sources that return short reads.
func TestSplitterHandlesAnyReadSize(t *testing.T) {
	file := sampleFile(t, 40_000)
	want := splitFrames(t, file)
	for _, wrap := range []func(io.Reader) io.Reader{
		iotest.OneByteReader, iotest.HalfReader, iotest.DataErrReader,
	} {
		d, err := flac.Container{}.NewDemuxer(t.Context(), media.Input{Reader: wrap(bytes.NewReader(file)), Size: -1}, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var got []frameInfo
		for {
			p, err := d.ReadPacket()
			if err != nil {
				if err != io.EOF {
					t.Fatal(err)
				}
				break
			}
			got = append(got, frameInfo{p.PTS, p.Offset, bytes.Clone(p.Data)})
		}
		if len(got) != len(want) {
			t.Fatalf("%d frames, want %d", len(got), len(want))
		}
		for i := range got {
			if got[i].pts != want[i].pts || got[i].offset != want[i].offset || !bytes.Equal(got[i].data, want[i].data) {
				t.Fatalf("frame %d differs", i)
			}
		}
	}
}

// TestCheckedPacketsPassTheirCRC damages a file at many bytes. Every packet
// the demuxer marks Checked must have a zero CRC-16 remainder over its bytes,
// which is RFC 9639's frame check, because the decoder then skips it. A clean
// file marks every frame.
func TestCheckedPacketsPassTheirCRC(t *testing.T) {
	file := sampleFile(t, 9000)
	packets := func(data []byte) (checked, total int) {
		r := bytes.NewReader(data)
		d, err := flac.Container{}.NewDemuxer(t.Context(), media.Input{Reader: r, At: r, Size: int64(len(data))}, media.DemuxOptions{})
		if err != nil {
			return 0, 0
		}
		defer func() { _ = d.Close() }()
		for {
			p, err := d.ReadPacket()
			if err != nil {
				return checked, total
			}
			total++
			if !p.Checked {
				continue
			}
			checked++
			if crc.Checksum16(p.Data) != 0 {
				t.Fatalf("packet %d at offset %d is Checked but fails its CRC-16", total, p.Offset)
			}
		}
	}
	if checked, total := packets(file); total == 0 || checked != total {
		t.Fatalf("clean file: %d of %d packets checked", checked, total)
	}
	step := 11
	if testing.Short() {
		step = 97
	}
	for i := 0; i < len(file); i += step {
		damaged := bytes.Clone(file)
		damaged[i] ^= 0x10
		packets(damaged)
	}
}
