package flac_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
)

var (
	surround51 = audio.LayoutFromMask(6, 0x3f)
	surround71 = audio.LayoutFromMask(8, 0x63f)
	discrete   = audio.Layout{"channel-1", "channel-3", "channel-2"}
	// Speakers out of mask order, and speakers mixed with discrete channels.
	swapped = audio.Layout{audio.FrontRight, audio.FrontLeft}
	mixed   = audio.Layout{"extra-b", audio.FrontRight, "extra-a", audio.FrontLeft, audio.FrontCenter}
	layouts = []audio.Layout{
		audio.MonoLayout, audio.StereoLayout, audio.LayoutFromMask(3, 0), audio.LayoutFromMask(4, 0),
		audio.LayoutFromMask(5, 0), surround51, surround71, discrete, swapped, mixed,
	}
	frameCounts = []int{0, 1, 63, 4095, 4096, 4097, 9000}
)

// encodeFormats lists the PCM formats the writer is run with.
func encodeFormats() []audio.Format {
	var formats []audio.Format
	for _, layout := range layouts {
		for _, bits := range []int{8, 12, 16, 20, 24, 32} {
			if len(layout) > 2 && bits != 16 && bits != 24 {
				continue
			}
			formats = append(formats, signedFormat(44100, layout, bits))
		}
	}
	for _, rate := range []int{8000, 22050, 48000, 96000, 192000, 1<<20 - 1} {
		formats = append(formats, signedFormat(rate, audio.StereoLayout, 16))
	}
	return formats
}

// decodeChecks counts the files read back by checkDecode.
var decodeChecks atomic.Int64

func TestWriteReadsBack(t *testing.T) {
	files := 0
	for _, f := range encodeFormats() {
		t.Run(describe(f)+"/"+layoutName(f.Layout), func(t *testing.T) {
			checkWrite(t, f, &files)
		})
	}
	t.Logf("wrote %d files and read back %d", files, decodeChecks.Load())
}

func layoutName(l audio.Layout) string {
	var b bytes.Buffer
	for i, c := range l {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(string(c))
	}
	return b.String()
}

func checkWrite(t *testing.T, f audio.Format, files *int) {
	ctx := t.Context()
	counts := frameCounts
	if len(f.Layout) > 2 || f.RateHz != 44100 {
		counts = []int{0, 4097, 9000}
	}
	for _, frames := range counts {
		in := signal(f, frames)
		modes := []struct {
			name    string
			known   bool
			forward bool
			origin  int
			meta    bool
		}{
			{"known", true, false, 0, false},
			{"patched", false, false, 0, false},
			{"patched-origin", false, false, 5, false},
			{"known-meta", true, false, 0, true},
			{"patched-meta", false, false, 0, true},
			{"forward-known", true, true, 0, false},
			{"forward-unknown", false, true, 0, true},
		}
		for _, m := range modes {
			var nopts []media.WriterOption
			if m.known {
				nopts = append(nopts, media.WithFrameCount(int64(frames)))
			}
			if m.meta {
				nopts = append(nopts, media.WithMetadata(testMetadata()))
			}
			var no []byte
			var nerr error
			if m.forward {
				var nb bytes.Buffer
				nerr = newEncode(ctx, struct{ io.Writer }{&nb}, f, in, nopts...)
				no = nb.Bytes()
			} else {
				nw := &memFile{buf: bytes.Repeat([]byte{0xee}, m.origin)}
				nw.pos = int64(m.origin)
				nerr = newEncode(ctx, nw, f, in, nopts...)
				no = nw.buf
			}
			if nerr != nil {
				// The writer refuses an input it cannot hold.
				continue
			}
			*files++
			if m.name == "known" || m.name == "known-meta" || m.name == "patched" && frames == 4097 {
				checkDecode(t, no[m.origin:], f, in, m.meta)
			}
		}
	}
}

// checkDecode reads a file with media.NewReader and checks the format,
// length, metadata and probe result, then seeks against slices of the full
// decode. want is the PCM the file was made from in the layout of src, when
// known.
func checkDecode(t *testing.T, file []byte, src audio.Format, want audio.Buffer[int32], meta bool) {
	t.Helper()
	decodeChecks.Add(1)
	ctx := t.Context()
	cur, err := media.NewReader[int32](ctx, bytes.NewReader(file))
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	t.Cleanup(func() { _ = cur.Close() })
	nf, nok := any(cur).(audio.FrameCounter).FrameCount()
	if meta && len(cur.Metadata().Artwork()) != 1 {
		t.Fatal("artwork lost")
	}

	// Probe reports the codec and length without decoding.
	info, err := media.Probe(ctx, bytes.NewReader(file))
	if err != nil || info.Container != flac.Name || len(info.Streams) != 1 {
		t.Fatalf("probe = %+v, %v", info, err)
	}
	s := info.Streams[0]
	if s.Codec != flac.CodecFLAC || len(s.Config) != 34 || s.TimeBase != cur.PCMFormat().RateHz ||
		!slices.Equal(s.Format.Layout, cur.PCMFormat().Layout) {
		t.Fatalf("stream = %+v", s)
	}
	if s.Frames != media.NoTime && (!nok || s.Frames != nf) {
		t.Fatalf("stream frames = %d, reader %d/%v", s.Frames, nf, nok)
	}
	sameMetadata(t, info.Metadata, cur.Metadata())

	// The decoded PCM is what the file was made from.
	full := drain[int32](t, cur, 1237)
	if !nok || nf != int64(full.Frames()) {
		t.Fatalf("frame count = %d/%v, decoded %d frames", nf, nok, full.Frames())
	}
	if want != nil {
		// The decoder presents speaker channels in mask order, so match by label.
		layout := cur.PCMFormat().Layout
		if len(layout) != len(src.Layout) {
			t.Fatalf("layout = %v, source %v", layout, src.Layout)
		}
		byLabel := make(audio.Buffer[int32], len(layout))
		for i, label := range layout {
			j := slices.Index(src.Layout, label)
			if j < 0 {
				t.Fatalf("layout = %v, source %v", layout, src.Layout)
			}
			byLabel[i] = want[j]
		}
		if !equalBuffers(full, byLabel) {
			t.Fatal("decoded PCM differs from the source")
		}
	}
	checkForward(t, file, full, cur.PCMFormat())
	checkSeeks(t, cur, full)
}

// checkForward reads the same file without random access.
func checkForward(t *testing.T, file []byte, full audio.Buffer[int32], format audio.Format) {
	t.Helper()
	for _, in := range []io.Reader{forwardOnly(file), iotest.HalfReader(forwardOnly(file)), iotest.OneByteReader(bytes.NewReader(file))} {
		fwd, err := media.NewReader[int32](t.Context(), in)
		if err != nil {
			t.Fatalf("forward-only reader: %v", err)
		}
		if _, ok := fwd.(audio.FrameSeeker); ok {
			t.Error("forward-only reader can seek")
		}
		got := drain[int32](t, fwd, 999)
		if !equalBuffers(got, full) {
			t.Error("forward-only PCM differs")
		}
		if !fwd.PCMFormat().Equal(format) {
			t.Errorf("forward-only format = %+v", fwd.PCMFormat())
		}
		_ = fwd.Close()
	}
}

// checkSeeks seeks and reads, in an order that goes backward and forward,
// and compares with the same range of the full decode.
func checkSeeks(t *testing.T, cur media.Reader[int32], full audio.Buffer[int32]) {
	t.Helper()
	seeker, ok := cur.(audio.FrameSeeker)
	if !ok {
		t.Fatal("reader cannot seek")
	}
	nf := int64(full.Frames())
	targets := []int64{0, 1, 4095, 4096, 4097, 8191, 8192, nf / 2, nf - 1, nf, 3, nf / 3, 0, nf}
	for _, chunk := range []int{1, 100, 5000} {
		for _, at := range targets {
			if at < 0 || at > nf {
				continue
			}
			if err := seeker.SeekFrame(at); err != nil {
				t.Fatalf("seek %d: %v", at, err)
			}
			n := chunk + int(at%7)
			got, err := readSome(cur, n)
			if err != nil && err != io.EOF {
				t.Fatalf("seek %d then read: %v", at, err)
			}
			if wantPart := slice(full, int(at), int(at)+n); !equalBuffers(got, wantPart) {
				t.Fatalf("seek %d then read %d: %d frames differ from the full decode (%d frames)", at, n, got.Frames(), wantPart.Frames())
			}
		}
	}
	if err := seeker.SeekFrame(nf + 1); err == nil {
		t.Fatal("seek past the end succeeded")
	}
	if err := seeker.SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	if !equalBuffers(drain[int32](t, cur, 1237), full) {
		t.Fatal("decoded PCM differs after seeking back to the start")
	}
}

func TestFixtureReadsBack(t *testing.T) {
	file, err := os.ReadFile("../../../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	checkDecode(t, file, audio.Format{}, nil, false)
	cur, err := media.NewReader[int32](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
	// The golden record of the fixture.
	if f := cur.PCMFormat(); f.RateHz != 16000 || len(f.Layout) != 1 || f.Layout[0] != audio.Mono || f.Encoding.Bits != 16 {
		t.Errorf("format = %+v", f)
	}
	if n, ok := cur.(audio.FrameCounter).FrameCount(); n != 16384 || !ok {
		t.Errorf("frame count = %d/%v, want 16384", n, ok)
	}
	if d, _ := cur.(audio.DurationSource).Duration(); d.Milliseconds() != 1024 {
		t.Errorf("duration = %v, want 1.024s", d)
	}
	if got := drain[int32](t, cur, 4096); got.Frames() != 16384 {
		t.Errorf("decoded %d frames", got.Frames())
	}
}

func TestForwardOnlyMetadata(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	in := signal(f, 5000)
	file := &memFile{}
	if err := newEncode(t.Context(), file, f, in, media.WithMetadata(testMetadata())); err != nil {
		t.Fatal(err)
	}
	cur, err := media.NewReader[int32](t.Context(), forwardOnly(file.buf))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
	if len(cur.Metadata().Artwork()) != 1 || cur.Metadata().Title() != "A title" {
		t.Errorf("metadata = %+v", cur.Metadata())
	}
}

func TestWriterRefusesUnsupportedInput(t *testing.T) {
	ctx := t.Context()
	good := signedFormat(44100, audio.StereoLayout, 16)
	for _, c := range []struct {
		name    string
		format  audio.Format
		count   int64
		wantErr error // Nil means the writer opens.
		class   error
	}{
		{"float", audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}, 10, errRefused, audio.ErrFormat},
		{"unsigned", audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}}, 10, errRefused, audio.ErrFormat},
		{"4 bits", signedFormat(44100, audio.StereoLayout, 4), 10, errRefused, audio.ErrFormat},
		{"rate zero", signedFormat(0, audio.StereoLayout, 16), 10, errRefused, audio.ErrFormat},
		{"rate too high", signedFormat(1<<20, audio.StereoLayout, 16), 10, errRefused, audio.ErrFormat},
		{"nine channels", signedFormat(44100, audio.LayoutFromMask(9, 0), 16), 10, errRefused, audio.ErrFormat},
		{"duplicate channel", signedFormat(44100, audio.Layout{audio.FrontLeft, audio.FrontLeft}, 16), 10, errRefused, audio.ErrFormat},
		{"unmappable speaker", signedFormat(44100, audio.Layout{audio.FrontLeft, audio.WideFrontLeft}, 16), 10, errRefused, audio.ErrFormat},
		{"count too large", good, 1 << 36, errRefused, media.ErrFrameCount},
		{"count exact limit", good, 1<<36 - 1, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := openNew(ctx, c.format, c.count)
			if (err != nil) != (c.wantErr != nil) {
				t.Fatalf("error = %v, want one: %v", err, c.wantErr != nil)
			}
			if err != nil && !errors.Is(err, c.class) {
				t.Errorf("error %v is not in class %v", err, c.class)
			}
		})
	}
}

var errRefused = errors.New("refused")

func openNew(ctx context.Context, f audio.Format, count int64) error {
	codec, _ := media.LookupCodec(flac.CodecFLAC)
	w, err := media.NewWriter[int32](ctx, &memFile{}, flac.Container{}, codec.(media.EncodeCodec), f, media.WithFrameCount(count))
	if err != nil {
		return err
	}
	return w.Abort()
}
