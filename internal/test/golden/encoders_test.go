package golden_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

const (
	signalFrames = 9001
	// dsdFrames keeps the oversampled DSD profiles fast. It still spans
	// several DSF blocks.
	dsdFrames    = 2049
	matrixFrames = 1024
	writeChunk   = 1000
)

// memoryWriter is a seekable in-memory destination.
type memoryWriter struct {
	data []byte
	pos  int
}

func (w *memoryWriter) Write(p []byte) (int, error) {
	if end := w.pos + len(p); end > len(w.data) {
		w.data = append(w.data, make([]byte, end-len(w.data))...)
	}
	w.pos += copy(w.data[w.pos:], p)
	return len(p), nil
}

func (w *memoryWriter) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += int64(w.pos)
	case io.SeekEnd:
		offset += int64(len(w.data))
	}
	if offset < 0 {
		return 0, errors.New("golden: negative offset")
	}
	w.pos = int(offset)
	return offset, nil
}

type encodeCase struct {
	format   pcmFormat
	frames   int
	declared *int64
	metadata *metadata
	strict   bool
	forward  bool
	prefix   int // Bytes already in the destination.
	chunk    int
	abort    bool
}

type encodeResult struct {
	output                      []byte
	open, write, finish, repeat string
	written                     int
	prefix                      int
}

func (r encodeResult) String() string {
	if r.open != "ok" {
		return fmt.Sprintf("open=%s bytes=%d", r.open, len(r.output))
	}
	output, ogg := normalizeOgg(r.output, r.prefix)
	if ogg != "" {
		ogg = " ogg-normalized " + ogg
	}
	return fmt.Sprintf("open=ok written=%d write=%s finish=%s again=%s bytes=%d sha256=%s%s",
		r.written, r.write, r.finish, r.repeat, len(r.output), digest(output), ogg)
}

func encode(profile string, c encodeCase) encodeResult {
	dst := &memoryWriter{}
	if c.prefix > 0 {
		_, _ = dst.Write(bytes.Repeat([]byte{0xa5}, c.prefix))
	}
	var w io.Writer = dst
	var forward bytes.Buffer
	if c.forward {
		w = struct{ io.Writer }{&forward}
	}
	output := func() []byte {
		if c.forward {
			return forward.Bytes()
		}
		return dst.data
	}
	e, err := api.newEncoder(context.Background(), profile, w, c.format, encodeOptions{
		frames: c.declared, metadata: c.metadata, strict: c.strict,
	})
	if err != nil {
		return encodeResult{open: api.errorClasses(err), output: output()}
	}
	result := encodeResult{open: "ok", write: "ok", prefix: c.prefix}
	planes := signal(c.format.channels, c.frames)
	chunk := c.chunk
	if chunk == 0 {
		chunk = writeChunk
	}
	for result.written < c.frames {
		count := min(chunk, c.frames-result.written)
		view := make([][]int32, len(planes))
		for ch := range view {
			view[ch] = planes[ch][result.written : result.written+count]
		}
		n, err := e.write(view)
		result.written += n
		if err != nil || n == 0 {
			result.write = api.errorClasses(err)
			break
		}
	}
	if c.abort {
		result.finish = api.errorClasses(e.abort())
		result.repeat = api.errorClasses(e.close())
	} else {
		result.finish = api.errorClasses(e.close())
		result.repeat = api.errorClasses(e.close())
	}
	result.output = output()
	return result
}

var encodings = []struct {
	name string
	kind string
	bits int
}{
	{"s16", "signed", 16},
	{"s24", "signed", 24},
	{"f32", "float", 32},
	{"f64", "float", 64},
	{"s32", "signed", 32},
	{"s20", "signed", 20},
	{"s8", "signed", 8},
	{"u8", "unsigned", 8},
}

func count(n int) *int64 {
	v := int64(n)
	return &v
}

func TestEncoders(t *testing.T) {
	skipUnderRace(t)
	profiles := api.encoders()
	t.Logf("%d encoder profiles", len(profiles))
	t.Run("list", func(t *testing.T) {
		// Registration order follows package initialization, so compare a
		// sorted list.
		sorted := slices.Clone(profiles)
		slices.SortFunc(sorted, func(a, b encoderProfile) int { return strings.Compare(a.name, b.name) })
		r := newRecord()
		for _, p := range sorted {
			r.set(p.name, "extensions="+strings.Join(p.extensions, ","))
		}
		check(t, "encoders/profiles", r)
	})
	t.Run("all", func(t *testing.T) {
		for _, p := range profiles {
			t.Run(p.name, func(t *testing.T) {
				t.Parallel()
				r := newRecord()
				recordProfile(t, r, p.name)
				check(t, "encoders/"+p.name, r)
			})
		}
	})
	if !t.Failed() && !filtered() {
		checkStrayRecords(t, "encoders")
	}
}

func recordProfile(t *testing.T, r *record, profile string) {
	t.Helper()
	frames := signalFrames
	if strings.HasPrefix(profile, "dsd") {
		frames = dsdFrames
	}
	// The matrix pins which inputs open and what each one produces.
	var primary, surround *pcmFormat
	for _, e := range encodings {
		for _, channels := range []int{2, 1, 6} {
			for _, rate := range []int{48000, 44100} {
				format := pcmFormat{rate: rate, channels: channels, kind: e.kind, bits: e.bits}
				result := encode(profile, encodeCase{format: format, frames: matrixFrames, declared: count(matrixFrames)})
				r.set(fmt.Sprintf("matrix.%s.%dch.%d", e.name, channels, rate), result)
				if result.open == "ok" && result.finish == "ok" {
					if channels == 2 && primary == nil {
						primary = &format
					}
					if channels == 6 && surround == nil {
						surround = &format
					}
				}
			}
		}
	}
	if primary == nil {
		t.Fatalf("no stereo input works for %s", profile)
	}
	for _, rate := range []int{8000, 22050, 32000, 88200, 96000, 176400, 192000, 384000} {
		format := *primary
		format.rate = rate
		r.set(fmt.Sprintf("rate.%d", rate), encode(profile, encodeCase{format: format, frames: 512, declared: count(512)}))
	}
	for _, channels := range []int{3, 4, 8} {
		format := *primary
		format.channels = channels
		r.set(fmt.Sprintf("channels.%d", channels), encode(profile, encodeCase{format: format, frames: 512, declared: count(512)}))
	}

	r.set("primary", formatInput(*primary))
	base := encodeCase{format: *primary, frames: frames, declared: count(frames)}
	with := func(change func(*encodeCase)) encodeCase {
		c := base
		change(&c)
		return c
	}
	reference := encode(profile, base)
	cases := []struct {
		name string
		c    encodeCase
	}{
		{"known-count", base},
		{"single-write", with(func(c *encodeCase) { c.chunk = frames })},
		{"small-writes", with(func(c *encodeCase) { c.chunk = 7 })},
		{"unknown-count", with(func(c *encodeCase) { c.declared = nil })},
		{"forward", with(func(c *encodeCase) { c.forward = true })},
		{"forward-unknown-count", with(func(c *encodeCase) { c.forward, c.declared = true, nil })},
		{"offset-output", with(func(c *encodeCase) { c.prefix = 37 })},
		{"zero-frames", with(func(c *encodeCase) { c.frames, c.declared = 0, count(0) })},
		{"zero-frames-unknown", with(func(c *encodeCase) { c.frames, c.declared = 0, nil })},
		{"one-frame", with(func(c *encodeCase) { c.frames, c.declared = 1, count(1) })},
		{"too-few-frames", with(func(c *encodeCase) { c.frames = frames - 1 })},
		{"too-many-frames", with(func(c *encodeCase) { c.declared = count(frames - 1) })},
		{"negative-count", with(func(c *encodeCase) { c.declared = count(-1) })},
		{"abort", with(func(c *encodeCase) { c.abort = true })},
		{"strict-empty", with(func(c *encodeCase) { c.strict = true })},
		{"metadata", with(func(c *encodeCase) { m := sampleMetadata(); c.metadata = &m })},
		{"metadata-strict", with(func(c *encodeCase) { m := sampleMetadata(); c.metadata, c.strict = &m, true })},
		{"title", with(func(c *encodeCase) { m := titleMetadata(); c.metadata = &m })},
		{"title-strict", with(func(c *encodeCase) { m := titleMetadata(); c.metadata, c.strict = &m, true })},
	}
	decoded := map[string]bool{
		"known-count": true, "unknown-count": true, "forward": true, "offset-output": true,
		"zero-frames": true, "one-frame": true, "metadata": true, "metadata-strict": true, "title": true,
	}
	for _, entry := range cases {
		result := reference
		if entry.name != "known-count" {
			result = encode(profile, entry.c)
		}
		r.set("case."+entry.name, result)
		if !decoded[entry.name] || result.open != "ok" || result.finish != "ok" {
			continue
		}
		output := result.output[min(entry.c.prefix, len(result.output)):]
		recordOutput(t, r, "case."+entry.name+".decoded", output, entry.name)
	}
	if surround != nil {
		result := encode(profile, encodeCase{format: *surround, frames: frames, declared: count(frames)})
		recordOutput(t, r, "surround.decoded", result.output, "known-count")
	}

	ctx := context.Background()
	_, err := api.newEncoder(ctx, profile, &memoryWriter{}, *primary, encodeOptions{nilContext: true})
	r.set("error.nil-context", api.errorClasses(err))
	_, err = api.newEncoder(ctx, profile, nil, *primary, encodeOptions{})
	r.set("error.nil-writer", api.errorClasses(err))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	sink := &memoryWriter{}
	_, err = api.newEncoder(canceled, profile, sink, *primary, encodeOptions{})
	r.set("error.canceled", fmt.Sprintf("%s bytes=%d", api.errorClasses(err), len(sink.data)))
	live, stop := context.WithCancel(ctx)
	defer stop()
	e, err := api.newEncoder(live, profile, &memoryWriter{}, *primary, encodeOptions{})
	if err != nil {
		t.Fatalf("open %s: %v", profile, err)
	}
	stop()
	n, err := e.write(signal(primary.channels, 64))
	r.set("error.canceled-write", fmt.Sprintf("frames=%d error=%s", n, api.errorClasses(err)))
	r.set("error.canceled-close", api.errorClasses(e.close()))
}

func formatInput(f pcmFormat) string {
	return fmt.Sprintf("rate=%d channels=%d encoding=%s%d", f.rate, f.channels, f.kind, f.bits)
}

// recordOutput decodes encoder output with the registered decoders.
func recordOutput(t *testing.T, r *record, prefix string, output []byte, name string) {
	t.Helper()
	ctx := context.Background()
	in := source{data: output}
	s, err := api.open(ctx, in, openOptions{})
	if err != nil {
		r.set(prefix+".open.error", api.errorClasses(err))
		return
	}
	d := s.describe()
	recordDescription(r, prefix, d)
	recordMetadata(r, prefix+".metadata", s.metadata())
	p := drain(s)
	recordPCM(r, prefix+".pcm", p)
	_ = s.close()
	codec, rate := api.inspect(in)
	r.set(prefix+".inspect", fmt.Sprintf("codec=%q rate=%d", codec, rate))
	meta, err := api.readMetadata(ctx, output)
	r.set(prefix+".read-metadata.error", api.errorClasses(err))
	recordMetadata(r, prefix+".read-metadata", meta)
	if name == "known-count" {
		forward := in
		forward.forwardOnly = true
		recordForward(r, prefix+".forward", forward, p)
		recordSeeks(t, r, prefix+".seek", in, openOptions{}, d, p)
	}
}

// filtered reports whether -run limited the subtests, which would make the
// stray record check report records of skipped cases.
func filtered() bool {
	f := flag.Lookup("test.run")
	return f != nil && strings.Contains(f.Value.String(), "/")
}
