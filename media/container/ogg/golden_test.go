package ogg_test

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/tag"
)

// The golden records under internal/test/golden hold what the encoders
// wrote. These tests rebuild their inputs, write with the media API
// and compare the line a record holds: the byte count, the digest of the
// output with serials and checksums normalized, and the page counts.

type goldenCase struct {
	rate, channels, bits int
	frames               int
	declared             bool
	forward              bool
	meta                 *tag.Metadata
}

func goldenTitle() *tag.Metadata {
	m := tag.NewMetadata([]tag.SourceTag{{
		Namespace: "vorbis", Name: "TITLE", Values: []string{"Golden title"}, Scope: tag.ScopeTrack, Key: tag.Title,
	}}, nil)
	return &m
}

func (c goldenCase) line(t *testing.T, id media.CodecID) (string, error) {
	t.Helper()
	var out bytes.Buffer
	var w io.Writer = &memFile{}
	mem := w.(*memFile)
	if c.forward {
		w = struct{ io.Writer }{&out}
	}
	var opts []media.WriterOption
	if c.declared {
		opts = append(opts, media.WithFrameCount(int64(c.frames)))
	}
	if c.meta != nil {
		opts = append(opts, media.WithMetadata(*c.meta))
	}
	layout := layoutOf(c.channels)
	var err error
	if id == ogg.CodecFLAC {
		f := audio.Format{RateHz: c.rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: c.bits}}
		err = newWrite(t.Context(), w, id, f, intSignal(c.channels, c.frames, c.bits), 1000, opts...)
	} else {
		f := audio.Format{RateHz: c.rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
		err = newWrite(t.Context(), w, id, f, floatSignal(c.channels, c.frames), 1000, opts...)
	}
	if err != nil {
		return "", err
	}
	data := mem.buf
	if c.forward {
		data = out.Bytes()
	}
	norm, stat := normalizeOgg(data)
	return fmt.Sprintf("open=ok written=%d write=ok finish=ok again=ok bytes=%d sha256=%s ogg-normalized %s",
		c.frames, len(data), digest(norm), stat), nil
}

func TestGoldenEncoderRecords(t *testing.T) {
	profiles := []struct {
		file  string
		id    media.CodecID
		bits  []int
		float bool
	}{
		{"ogg-flac", ogg.CodecFLAC, []int{16, 24, 32}, false},
		{"opus", ogg.CodecOpus, []int{32}, true},
		{"vorbis", ogg.CodecVorbis, []int{32}, true},
	}
	for _, p := range profiles {
		t.Run(p.file, func(t *testing.T) {
			if p.float && p.id == ogg.CodecOpus && !floatGoldenApplies() {
				t.Skip("the float output of Opus differs per architecture and build; the golden records of other builds cover it")
			}
			record := readGolden(t, "encoders/"+p.file+".txt")
			checked := 0
			check := func(key string, c goldenCase) {
				t.Helper()
				want, ok := record[key]
				if !ok {
					t.Fatalf("no record %q", key)
				}
				got, err := c.line(t, p.id)
				if !strings.HasPrefix(want, "open=ok") {
					if err == nil {
						t.Errorf("%s: record %q, but the write worked", key, want)
					}
					checked++
					return
				}
				if err != nil {
					t.Errorf("%s: %v, record %q", key, err, want)
					return
				}
				if got != want {
					t.Errorf("%s:\n got  %s\n want %s", key, got, want)
				}
				checked++
			}
			for _, bits := range p.bits {
				name := map[int]string{16: "s16", 24: "s24", 32: "s32"}[bits]
				if p.float {
					name = "f32"
				}
				for _, ch := range []int{2, 1, 6} {
					for _, rate := range []int{48000, 44100} {
						check(fmt.Sprintf("matrix.%s.%dch.%d", name, ch, rate),
							goldenCase{rate: rate, channels: ch, bits: bits, frames: 1024, declared: true})
					}
				}
			}
			bits := p.bits[0]
			for _, rate := range []int{8000, 22050, 32000, 88200, 96000, 176400, 192000, 384000} {
				check(fmt.Sprintf("rate.%d", rate), goldenCase{rate: rate, channels: 2, bits: bits, frames: 512, declared: true})
			}
			for _, ch := range []int{3, 4, 8} {
				check(fmt.Sprintf("channels.%d", ch), goldenCase{rate: 48000, channels: ch, bits: bits, frames: 512, declared: true})
			}
			base := goldenCase{rate: 48000, channels: 2, bits: bits, frames: 9001, declared: true}
			with := func(f func(*goldenCase)) goldenCase { c := base; f(&c); return c }
			for name, c := range map[string]goldenCase{
				"known-count":           base,
				"unknown-count":         with(func(c *goldenCase) { c.declared = false }),
				"forward":               with(func(c *goldenCase) { c.forward = true }),
				"forward-unknown-count": with(func(c *goldenCase) { c.forward, c.declared = true, false }),
				"zero-frames":           with(func(c *goldenCase) { c.frames = 0 }),
				"zero-frames-unknown":   with(func(c *goldenCase) { c.frames, c.declared = 0, false }),
				"one-frame":             with(func(c *goldenCase) { c.frames = 1 }),
				"title":                 with(func(c *goldenCase) { c.meta = goldenTitle() }),
				"strict-empty":          base,
			} {
				check("case."+name, c)
			}
			t.Logf("%d encoder records match", checked)
		})
	}
}

// floatGoldenApplies reports whether the base golden records, made on arm64
// with the default build, hold for float Opus output here. Other
// architectures and builds have variant records in internal/test/golden,
// which depend on CPU features, so float Opus is skipped there.
func floatGoldenApplies() bool {
	return runtime.GOARCH == "arm64" && !pureGo && !raceBuild
}

// TestGoldenFixtureRecords checks the PCM digests recorded for
// the fixtures.
func TestGoldenFixtureRecords(t *testing.T) {
	for _, name := range []string{"flac-stereo-24.oga", "opus-stereo.opus", "vorbis-stereo.ogg", "vorbis-51.ogg"} {
		t.Run(name, func(t *testing.T) {
			record := readGolden(t, "fixtures/testdata__"+name+".txt")
			file := readFixture(t, name)
			if got, want := fmt.Sprint(len(file)), record["fixture.bytes"]; got != want {
				t.Fatalf("fixture has %s bytes, record %s", got, want)
			}
			if digest(file) != record["fixture.sha256"] {
				t.Fatal("fixture digest differs from the record")
			}
			if strings.HasPrefix(name, "opus") {
				checkRecordPCM[float32](t, record, file)
			} else {
				checkRecordPCM[int32](t, record, file)
			}
		})
	}
}

func checkRecordPCM[T audio.Sample](t *testing.T, record map[string]string, file []byte) {
	t.Helper()
	r, err := media.NewReader[T](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	f := r.PCMFormat()
	var labels []string
	for _, c := range f.Layout {
		labels = append(labels, string(c))
	}
	kind := "signed"
	if f.Encoding.Kind == audio.FloatPCM {
		kind = "float"
	}
	format := fmt.Sprintf("rate=%d channels=%d layout=%s encoding=%s%d", f.RateHz, len(f.Layout), strings.Join(labels, ","), kind, f.Encoding.Bits)
	if want := record["open.format"]; format != want {
		t.Errorf("format = %s, want %s", format, want)
	}
	pcm := drain[T](t, r, 1021)
	if got, want := fmt.Sprint(pcm.Frames()), record["decode.frames"]; got != want {
		t.Errorf("frames = %s, want %s", got, want)
	}
	// The record packs interleaved samples in little-endian order.
	var data []byte
	for i := range pcm.Frames() {
		for _, plane := range pcm {
			switch v := any(plane[i]).(type) {
			case int32:
				data = append(data, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
			case float32:
				u := math.Float32bits(v)
				data = append(data, byte(u), byte(u>>8), byte(u>>16), byte(u>>24))
			}
		}
	}
	if _, float := any(*new(T)).(float32); float && !floatGoldenApplies() {
		return
	}
	if got, want := digest(data), record["decode.sha256"]; got != want {
		t.Errorf("pcm digest = %s, want %s", got, want)
	}
}
