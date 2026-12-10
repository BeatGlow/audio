package ape_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	apecore "github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/ape"
)

const fixtureDir = "../../../testdata/ape/"

func fixtures(t testing.TB) map[string][]byte {
	t.Helper()
	files, err := filepath.Glob(fixtureDir + "*.b64")
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	out := map[string][]byte{}
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		data, err := base64.StdEncoding.DecodeString(string(text))
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(filepath.Base(f), ".b64")] = data
	}
	return out
}

// packets cuts a file into the packets a container delivers.
func packets(t testing.TB, data []byte) (media.Stream, []media.Packet) {
	t.Helper()
	file := io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data)))
	frames, err := apecore.NewFrames(file, file.Size())
	if err != nil {
		t.Fatal(err)
	}
	h := frames.Header()
	s := media.Stream{Codec: ape.ID, Config: data[:h.ConfigSize()], TimeBase: h.Rate,
		Format: audio.Format{Layout: apecore.PlaybackLayout(h, file)}}
	var out []media.Packet
	for i := range frames.Len() {
		buf, info, err := frames.AppendFrame([]byte{0}, i)
		if err != nil {
			t.Fatal(err)
		}
		buf[0] = byte(info.Bit)
		out = append(out, media.Packet{Data: buf, PTS: i * h.FrameBlocks, Duration: info.Blocks, Sync: true})
	}
	return s, out
}

func decodeAll(t testing.TB, d media.PacketDecoder, ps []media.Packet) []audio.Block {
	t.Helper()
	var out []audio.Block
	for _, p := range ps {
		var got audio.Block
		if err := d.Decode(p, func(b audio.Block) error {
			got = cloneBlock(b)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		out = append(out, got)
	}
	return out
}

func cloneBlock(b audio.Block) audio.Block {
	switch v := b.(type) {
	case audio.Buffer[int32]:
		out := make(audio.Buffer[int32], len(v))
		for ch := range v {
			out[ch] = slices.Clone(v[ch])
		}
		return out
	case audio.Buffer[float32]:
		out := make(audio.Buffer[float32], len(v))
		for ch := range v {
			out[ch] = slices.Clone(v[ch])
		}
		return out
	}
	panic("unexpected block")
}

func sameBits(a, b audio.Block) bool {
	switch x := a.(type) {
	case audio.Buffer[int32]:
		y, ok := b.(audio.Buffer[int32])
		if !ok || len(x) != len(y) {
			return false
		}
		for ch := range x {
			if !slices.Equal(x[ch], y[ch]) {
				return false
			}
		}
		return true
	case audio.Buffer[float32]:
		y, ok := b.(audio.Buffer[float32])
		if !ok || len(x) != len(y) {
			return false
		}
		for ch := range x {
			for i := range x[ch] {
				if math.Float32bits(x[ch][i]) != math.Float32bits(y[ch][i]) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// TestDecodeOrderDoesNotMatter decodes every fixture's frames, in order, then
// in reverse after a Reset, and compares the blocks. Every frame is a sync
// point, so the order does not matter.
func TestDecodeOrderDoesNotMatter(t *testing.T) {
	total := 0
	for name, data := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			s, ps := packets(t, data)
			d, err := ape.Codec{}.NewDecoder(t.Context(), s)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			if _, ok := d.(media.PreRoller); ok {
				t.Error("a frame needs no pre-roll")
			}
			want := decodeAll(t, d, ps)
			for i := range want {
				want[i] = cloneBlock(want[i])
				total++
			}
			if err := d.Reset(); err != nil {
				t.Fatal(err)
			}
			for i := len(ps) - 1; i >= 0; i-- {
				again := decodeAll(t, d, ps[i:i+1])
				if !sameBits(again[0], want[i]) {
					t.Fatalf("frame %d differs when decoded alone", i)
				}
			}
			if err := d.Flush(func(audio.Block) error { t.Error("flush emitted"); return nil }); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Logf("%d frames compared", total)
}

func TestConfig(t *testing.T) {
	data := fixtures(t)["normal16-seek"]
	s, ps := packets(t, data)
	good := s.Config
	if h, err := ape.ParseConfig(good); err != nil || h.Rate != 44100 || h.Channels != 2 {
		t.Fatalf("ParseConfig = %+v, %v", h, err)
	}
	mutate := func(f func([]byte) []byte) []byte { return f(slices.Clone(good)) }
	for name, cfg := range map[string][]byte{
		"empty":        nil,
		"short":        good[:len(good)-1],
		"long":         append(slices.Clone(good), 0),
		"magic":        mutate(func(b []byte) []byte { b[0] = 'X'; return b }),
		"version":      mutate(func(b []byte) []byte { b[4], b[5] = 0xff, 0xff; return b }),
		"descriptor":   good[:52],
		"descriptor+1": good[:53],
	} {
		if _, err := (ape.Codec{}).NewDecoder(t.Context(), media.Stream{Config: cfg}); err == nil {
			t.Errorf("%s: config accepted", name)
		}
	}
	_, err := (ape.Codec{}).NewDecoder(t.Context(), media.Stream{Config: mutate(func(b []byte) []byte { b[4], b[5] = 0xff, 0xff; return b })})
	if !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("unsupported version: %v", err)
	}
	if _, err := (ape.Codec{}).NewDecoder(nil, s); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	s.Format.Layout = audio.Layout{audio.FrontCenter}
	if _, err := (ape.Codec{}).NewDecoder(t.Context(), s); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("layout of the wrong size: %v", err)
	}
	// No layout falls back to the default for the channel count.
	s.Format.Layout = nil
	d, err := (ape.Codec{}).NewDecoder(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.PCMFormat().Layout; !slices.Equal(got, audio.LayoutFromMask(2, 0)) {
		t.Errorf("default layout %v", got)
	}
	_ = ps
}

func TestInvalidPackets(t *testing.T) {
	s, ps := packets(t, fixtures(t)["normal16-seek"])
	d, err := ape.Codec{}.NewDecoder(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	p := ps[0]
	bad := map[string]media.Packet{
		"empty":         {},
		"no words":      {Data: []byte{0}, Duration: 10},
		"partial word":  {Data: p.Data[:len(p.Data)-1], Duration: p.Duration},
		"no duration":   {Data: p.Data},
		"huge duration": {Data: p.Data, Duration: 1 << 40},
		"bit position":  {Data: append([]byte{200}, p.Data[1:]...), Duration: p.Duration},
		"cut frame":     {Data: p.Data[:5], Duration: p.Duration},
	}
	for name, pk := range bad {
		if err := d.Decode(pk, func(audio.Block) error { return nil }); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	// A bad packet leaves the decoder usable.
	if err := d.Decode(p, func(audio.Block) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// A cancelled context stops decoding.
	ctx, cancel := cancelable(t)
	d2, _ := ape.Codec{}.NewDecoder(ctx, s)
	cancel()
	if err := d2.Decode(p, func(audio.Block) error { return nil }); !errors.Is(err, ctx.Err()) {
		t.Errorf("canceled: %v", err)
	}
}

func cancelable(t testing.TB) (context.Context, context.CancelFunc) {
	return context.WithCancel(t.Context())
}
