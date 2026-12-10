package flac_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
)

// The golden records under internal/test/golden hold what the legacy API
// produced. These tests rebuild the inputs of the FLAC records and check the
// media API against the recorded digests, so the records and the new path
// agree without touching the legacy harness.

const goldenDir = "../../../internal/test/golden/testdata/golden/"

func readGolden(t *testing.T, name string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(goldenDir + name)
	if err != nil {
		t.Fatal(err)
	}
	record := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if key, value, ok := strings.Cut(line, " = "); ok {
			record[key] = value
		}
	}
	return record
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// goldenSignal is the signal of the golden encoder records: full scale signed
// 32-bit planes made with integer arithmetic.
func goldenSignal(channels, frames int) [][]int32 {
	planes := make([][]int32, channels)
	state := uint32(0x5d024ba2)
	for ch := range planes {
		planes[ch] = make([]int32, frames)
	}
	for i := range frames {
		for ch := range planes {
			period := int64(97 + 46*ch)
			phase := int64(i) % period
			wave := phase << 31 / period
			if wave > 1<<30 {
				wave = 1<<31 - wave
			}
			wave -= 1 << 29
			state = state*1664525 + 1013904223
			planes[ch][i] = int32(wave + int64(int32(state)>>8))
		}
	}
	for i, v := range []int32{1<<31 - 1, -1 << 31, 0, -1, 1} {
		if i < frames {
			for ch := range planes {
				planes[ch][i] = v
			}
		}
	}
	return planes
}

func goldenLayout(channels int) audio.Layout {
	switch channels {
	case 1:
		return audio.MonoLayout
	case 2:
		return audio.StereoLayout
	}
	return audio.LayoutFromMask(channels, 0)
}

type goldenCase struct {
	channels, bits, rate int
	frames               int
	declared             *int64
	forward              bool
	prefix               int
	chunk                int
	abort                bool
}

// run mirrors the golden encoder harness and renders its record line.
func (c goldenCase) run(t *testing.T) (line string, output []byte) {
	t.Helper()
	dst := &memFile{buf: bytes.Repeat([]byte{0xa5}, c.prefix)}
	dst.pos = int64(c.prefix)
	var forward bytes.Buffer
	var w interface {
		Write([]byte) (int, error)
	} = dst
	if c.forward {
		w = struct{ *bytes.Buffer }{&forward}
	}
	format := signedFormat(c.rate, goldenLayout(c.channels), c.bits)
	codec, _ := media.LookupCodec("flac")
	opts := []media.WriterOption{}
	if c.declared != nil {
		opts = append(opts, media.WithFrameCount(*c.declared))
	}
	out := func() []byte {
		if c.forward {
			return forward.Bytes()
		}
		return dst.buf
	}
	e, err := media.NewWriter[int32](t.Context(), w, flac.Container{}, codec.(media.EncodeCodec), format, opts...)
	if err != nil {
		return fmt.Sprintf("open=%s bytes=%d", errorClass(err), len(out())), out()
	}
	write, written := "ok", 0
	planes := goldenSignal(c.channels, c.frames)
	chunk := c.chunk
	if chunk == 0 {
		chunk = 1000
	}
	for written < c.frames {
		n := min(chunk, c.frames-written)
		view := make(audio.Buffer[int32], len(planes))
		for ch := range view {
			part := planes[ch][written : written+n]
			view[ch] = make([]int32, n)
			for i, v := range part {
				view[ch][i] = v >> (32 - c.bits)
			}
		}
		got, err := e.WriteFrames(view)
		written += got
		if err != nil || got == 0 {
			write = errorClass(err)
			break
		}
	}
	var finish, again string
	if c.abort {
		finish, again = errorClass(e.Abort()), errorClass(e.Close())
	} else {
		finish, again = errorClass(e.Close()), errorClass(e.Close())
	}
	result := out()
	return fmt.Sprintf("open=ok written=%d write=%s finish=%s again=%s bytes=%d sha256=%s",
		written, write, finish, again, len(result), digest(result)), result
}

// errorClass names an error as the golden records do, for the classes the
// FLAC records use.
func errorClass(err error) string {
	var names []string
	seen := map[string]bool{}
	for _, s := range []struct {
		name string
		err  error
	}{
		{"pcm-format", audio.ErrFormat},
		{"encode-frame-count", media.ErrFrameCount},
		{"encode-frame-count", media.ErrFrameCount},
		{"encoder-aborted", media.ErrAborted},
		{"nil-context", audio.ErrNilContext},
		{"canceled", context.Canceled},
	} {
		if errors.Is(err, s.err) && !seen[s.name] {
			seen[s.name] = true
			names = append(names, s.name)
		}
	}
	switch {
	case err == nil:
		return "ok"
	case len(names) == 0:
		return "other"
	}
	return strings.Join(names, "+")
}

func TestGoldenEncoderRecord(t *testing.T) {
	record := readGolden(t, "encoders/flac.txt")
	checked := 0
	check := func(key string, c goldenCase) {
		t.Helper()
		want, ok := record[key]
		if !ok {
			t.Fatalf("golden record has no %q", key)
		}
		got, _ := c.run(t)
		if got != want {
			t.Errorf("%s:\n got  %s\n want %s", key, got, want)
		}
		checked++
	}
	declare := func(n int) *int64 { v := int64(n); return &v }

	encodings := []struct {
		name string
		bits int
	}{{"s16", 16}, {"s24", 24}, {"s32", 32}, {"s20", 20}, {"s8", 8}}
	for _, e := range encodings {
		for _, channels := range []int{2, 1, 6} {
			for _, rate := range []int{48000, 44100} {
				key := fmt.Sprintf("matrix.%s.%dch.%d", e.name, channels, rate)
				check(key, goldenCase{channels: channels, bits: e.bits, rate: rate, frames: 1024, declared: declare(1024)})
			}
		}
	}
	for _, rate := range []int{8000, 22050, 32000, 88200, 96000, 176400, 192000, 384000} {
		check(fmt.Sprintf("rate.%d", rate), goldenCase{channels: 2, bits: 16, rate: rate, frames: 512, declared: declare(512)})
	}
	for _, channels := range []int{3, 4, 8} {
		check(fmt.Sprintf("channels.%d", channels), goldenCase{channels: channels, bits: 16, rate: 48000, frames: 512, declared: declare(512)})
	}

	const frames = 9001
	base := goldenCase{channels: 2, bits: 16, rate: 48000, frames: frames, declared: declare(frames)}
	with := func(change func(*goldenCase)) goldenCase {
		c := base
		change(&c)
		return c
	}
	for name, c := range map[string]goldenCase{
		"known-count":           base,
		"single-write":          with(func(c *goldenCase) { c.chunk = frames }),
		"small-writes":          with(func(c *goldenCase) { c.chunk = 7 }),
		"unknown-count":         with(func(c *goldenCase) { c.declared = nil }),
		"forward":               with(func(c *goldenCase) { c.forward = true }),
		"forward-unknown-count": with(func(c *goldenCase) { c.forward, c.declared = true, nil }),
		"offset-output":         with(func(c *goldenCase) { c.prefix = 37 }),
		"zero-frames":           with(func(c *goldenCase) { c.frames, c.declared = 0, declare(0) }),
		"zero-frames-unknown":   with(func(c *goldenCase) { c.frames, c.declared = 0, nil }),
		"one-frame":             with(func(c *goldenCase) { c.frames, c.declared = 1, declare(1) }),
		"too-few-frames":        with(func(c *goldenCase) { c.frames = frames - 1 }),
		"too-many-frames":       with(func(c *goldenCase) { c.declared = declare(frames - 1) }),
		"negative-count":        with(func(c *goldenCase) { c.declared = declare(-1) }),
		"abort":                 with(func(c *goldenCase) { c.abort = true }),
		"strict-empty":          base,
	} {
		check("case."+name, c)
	}
	t.Logf("%d encoder records match", checked)

	// The files the records decode: the PCM digest, frame count and format
	// that the legacy decoder recorded for them.
	for _, name := range []string{"known-count", "offset-output", "zero-frames", "one-frame"} {
		c := map[string]goldenCase{
			"known-count":   base,
			"offset-output": with(func(c *goldenCase) { c.prefix = 37 }),
			"zero-frames":   with(func(c *goldenCase) { c.frames, c.declared = 0, declare(0) }),
			"one-frame":     with(func(c *goldenCase) { c.frames, c.declared = 1, declare(1) }),
		}[name]
		_, file := c.run(t)
		checkGoldenDecode(t, record, "case."+name+".decoded", "case."+name+".decoded.pcm", file[c.prefix:], name != "zero-frames")
	}
	surround := goldenCase{channels: 6, bits: 16, rate: 48000, frames: frames, declared: declare(frames)}
	_, file := surround.run(t)
	checkGoldenDecode(t, record, "surround.decoded", "surround.decoded.pcm", file, true)
}

// checkGoldenDecode compares a decoded file with the legacy record. The
// legacy decoder reports no length for a STREAMINFO without one, where the
// new reader counts the frames, so that line is skipped for such files.
func checkGoldenDecode(t *testing.T, record map[string]string, prefix, pcmPrefix string, file []byte, hasLength bool) {
	t.Helper()
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	f := r.PCMFormat()
	var labels []string
	for _, c := range f.Layout {
		labels = append(labels, string(c))
	}
	format := fmt.Sprintf("rate=%d channels=%d layout=%s encoding=signed%d", f.RateHz, len(f.Layout), strings.Join(labels, ","), f.Encoding.Bits)
	if want := record[prefix+".format"]; format != want {
		t.Errorf("%s format = %s, want %s", prefix, format, want)
	}
	if hasLength {
		n, _ := r.(audio.FrameCounter).FrameCount()
		if want := fmt.Sprint(n); record[prefix+".frame-count"] != want {
			t.Errorf("%s frame count = %s, want %s", prefix, want, record[prefix+".frame-count"])
		}
	}
	pcm := drain[int32](t, r, 1021)
	var data []byte
	for i := range pcm.Frames() {
		for _, plane := range pcm {
			// The record packs the native int32 samples.
			data = binary.LittleEndian.AppendUint32(data, uint32(plane[i]))
		}
	}
	if got, want := fmt.Sprint(pcm.Frames()), record[pcmPrefix+".frames"]; got != want {
		t.Errorf("%s frames = %s, want %s", prefix, got, want)
	}
	if got, want := digest(data), record[pcmPrefix+".sha256"]; got != want {
		t.Errorf("%s pcm digest = %s, want %s", prefix, got, want)
	}
}

func TestGoldenFixtureRecord(t *testing.T) {
	record := readGolden(t, "fixtures/testdata__mono-levels-16000.flac.txt")
	file, err := os.ReadFile("../../../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(len(file)), record["fixture.bytes"]; got != want {
		t.Fatalf("fixture is %s bytes, record %s", got, want)
	}
	if digest(file) != record["fixture.sha256"] {
		t.Fatal("fixture digest differs from the record")
	}
	checkGoldenDecode(t, record, "open", "decode", file, true)
	if want := "rate=16000 channels=1 layout=M encoding=signed16"; record["open.format"] != want {
		t.Fatalf("record format = %s", record["open.format"])
	}
}
