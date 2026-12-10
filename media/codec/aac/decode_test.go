package aac_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/aac"
)

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// track is the configuration and access units of an MP4 file's AAC track.
type track struct {
	asc     []byte
	packets [][]byte
	rate    int
}

func readTrack(t testing.TB, data []byte) track {
	t.Helper()
	r, err := m4a.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := track{asc: r.Info().ASC, rate: r.Info().SampleRate}
	var buf [1 << 13]byte
	for {
		n, err := r.ReadFrameInto(buf[:])
		if err == io.EOF {
			return tr
		}
		if err != nil {
			t.Fatal(err)
		}
		tr.packets = append(tr.packets, append([]byte(nil), buf[:n]...))
	}
}

// decodeAll runs every packet through a new decoder and returns the planes.
func decodeAll[T audio.Sample](t testing.TB, asc []byte, packets [][]byte) (audio.Format, [][]T) {
	t.Helper()
	d, err := aac.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: aac.ID, Config: asc})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	format := d.PCMFormat()
	out := make([][]T, len(format.Layout))
	emit := func(b audio.Block) error {
		buf, ok := b.(audio.Buffer[T])
		if !ok {
			t.Fatalf("block of type %T", b)
		}
		for ch := range out {
			out[ch] = append(out[ch], buf[ch]...)
		}
		return nil
	}
	for i, p := range packets {
		if err := d.Decode(media.Packet{Data: p, PTS: int64(i) * 1024}, emit); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if err := d.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return format, out
}

// TestImplicitSignalling replaces the explicit SBR and PS signalling of the
// HE-AAC v2 fixtures with none and decodes them through ResolveConfig.
func TestImplicitSignalling(t *testing.T) {
	explicit := []byte{0x13, 0x88, 0x56, 0xe5, 0xa5, 0x48, 0x80}
	implicit := []byte{0x13, 0x88, 0, 0, 0, 0, 0}
	for _, name := range []string{"mp4-aac-he-v2-edited.m4a", "mp4-aac-he-v2-fragmented.mp4"} {
		data := readFile(t, name)
		if bytes.Count(data, explicit) != 1 {
			t.Fatalf("%s: expected one explicit AudioSpecificConfig", name)
		}
		data = bytes.Replace(data, explicit, implicit, 1)
		tr := readTrack(t, data)
		if !bytes.HasPrefix(tr.asc, implicit[:2]) {
			t.Fatalf("%s: config % x", name, tr.asc)
		}

		// Without help the stream decodes as AAC-LC and stops at the SBR payload.
		d, err := aac.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: aac.ID, Config: tr.asc})
		if err != nil {
			t.Fatal(err)
		}
		var failure error
		for _, p := range tr.packets {
			if failure = d.Decode(media.Packet{Data: p}, func(audio.Block) error { return nil }); failure != nil {
				break
			}
		}
		if !errors.Is(failure, errors.ErrUnsupported) {
			t.Fatalf("%s: unresolved implicit SBR decoded with %v", name, failure)
		}

		resolved, err := aac.ResolveConfig(tr.asc, tr.packets)
		if err != nil || bytes.Equal(resolved, tr.asc) {
			t.Fatalf("%s: ResolveConfig = % x, %v", name, resolved, err)
		}
		format, got := decodeAll[float32](t, resolved, tr.packets)
		if len(format.Layout) != 2 || len(got[0]) == 0 {
			t.Fatalf("%s: resolved decode gave format %+v and %d frames", name, format, len(got[0]))
		}

		// Resolving again changes nothing, and a plain LC stream is untouched.
		again, err := aac.ResolveConfig(resolved, tr.packets)
		if err != nil || !bytes.Equal(again, resolved) {
			t.Fatalf("%s: second ResolveConfig = % x, %v", name, again, err)
		}
	}
	lc := readTrack(t, readFile(t, "aac-lc-stereo-44100.m4a"))
	same, err := aac.ResolveConfig(lc.asc, lc.packets)
	if err != nil || !bytes.Equal(same, lc.asc) {
		t.Fatalf("LC config changed: % x, %v", same, err)
	}
}

func TestPreRollAndReset(t *testing.T) {
	for _, tc := range []struct {
		file    string
		preRoll int64
	}{
		{"aac-48000-progressive.m4a", 3072},
		{"mp4-aac-he-v1-stereo.m4a", 16384},
	} {
		tr := readTrack(t, readFile(t, tc.file))
		d, err := aac.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: aac.ID, Config: tr.asc})
		if err != nil {
			t.Fatal(err)
		}
		pr, ok := d.(media.PreRoller)
		if !ok || pr.PreRoll() != tc.preRoll {
			t.Fatalf("%s: pre-roll %v, want %d", tc.file, ok, tc.preRoll)
		}
		run := func(from int) [][]float64 {
			var out [][]float64
			for _, p := range tr.packets[from:min(from+6, len(tr.packets))] {
				if err := d.Decode(media.Packet{Data: p}, func(b audio.Block) error {
					var flat []float64
					switch v := b.(type) {
					case audio.Buffer[float32]:
						for _, plane := range v {
							for _, s := range plane {
								flat = append(flat, float64(s))
							}
						}
					case audio.Buffer[int32]:
						for _, plane := range v {
							for _, s := range plane {
								flat = append(flat, float64(s))
							}
						}
					}
					out = append(out, flat)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			return out
		}
		first := run(0)
		if err := d.Reset(); err != nil {
			t.Fatal(err)
		}
		second := run(0)
		if len(first) == 0 || len(first) != len(second) {
			t.Fatalf("%s: %d and %d blocks", tc.file, len(first), len(second))
		}
		for i := range first {
			for j := range first[i] {
				if first[i][j] != second[i][j] {
					t.Fatalf("%s: block %d differs after Reset", tc.file, i)
				}
			}
		}
		_ = d.Close()
	}
}

func TestDecoderErrors(t *testing.T) {
	good := []byte{0x12, 0x10}
	for name, asc := range map[string][]byte{
		"empty":            nil,
		"truncated":        {0x12},
		"main profile":     {0x0a, 0x10},
		"960 frames":       {0x12, 0x14},
		"reserved rate":    {0x17, 0x90},
		"program, no PCE":  {0x12, 0x00},
		"seven channels":   {0x12, 0x38},
		"core coder dep":   {0x12, 0x12},
		"extension flag 3": {0x12, 0x15},
	} {
		d, err := aac.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: aac.ID, Config: asc})
		if err == nil {
			_ = d.Close()
			t.Errorf("%s: opened", name)
		}
	}
	if _, err := (aac.Codec{}).NewDecoder(nil, media.Stream{Config: good}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d, err := aac.Codec{}.NewDecoder(ctx, media.Stream{Config: good})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := d.Decode(media.Packet{Data: []byte{0xe0}}, func(audio.Block) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	d, _ = aac.Codec{}.NewDecoder(t.Context(), media.Stream{Config: good})
	if err := d.Decode(media.Packet{Data: []byte{0xff, 0xff, 0xff}}, func(audio.Block) error { return nil }); err == nil {
		t.Error("corrupt packet decoded")
	}
}

func TestRegistered(t *testing.T) {
	c, ok := media.LookupCodec(aac.ID)
	if !ok {
		t.Fatal("not registered")
	}
	if _, ok := c.(media.DecodeCodec); !ok {
		t.Fatal("no decoder")
	}
	if _, ok := c.(media.EncodeCodec); !ok {
		t.Fatal("no encoder")
	}
}
