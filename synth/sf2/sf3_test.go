package sf2

import (
	"bytes"
	"context"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/vorbis"
	"github.com/BeatGlow/audio/media/container/ogg"
)

// encodeOgg encodes sine waves, one per channel frequency, as an Ogg Vorbis
// stream with the repo's encoder.
func encodeOgg(t testing.TB, rate, frames int, freqs ...float64) []byte {
	t.Helper()
	layout := audio.MonoLayout
	if len(freqs) == 2 {
		layout = audio.StereoLayout
	}
	format := audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	var out bytes.Buffer
	w, err := media.NewWriter[float32](context.Background(), &out, ogg.Container{}, vorbis.Codec{Quality: 5}, format)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	src := make(audio.Buffer[float32], len(freqs))
	for c, f := range freqs {
		src[c] = make([]float32, frames)
		for i := range src[c] {
			src[c][i] = float32(0.5 * math.Sin(2*math.Pi*f*float64(i)/float64(rate)))
		}
	}
	if n, err := w.WriteFrames(src); err != nil || n != frames {
		t.Fatalf("write frames: %d, %v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return out.Bytes()
}

// frequency estimates the frequency of a sine wave from its positive-going
// zero crossings.
func frequency(d []float32, rate int) float64 {
	first, last, n := -1, 0, 0
	for i := 1; i < len(d); i++ {
		if d[i-1] < 0 && d[i] >= 0 {
			if first < 0 {
				first = i
			}
			last = i
			n++
		}
	}
	if n < 2 {
		return 0
	}
	return float64(n-1) * float64(rate) / float64(last-first)
}

func sf3Bank(samples ...tSample) tBank {
	bk := simpleBank(nil)
	bk.version = [2]uint16{3, 1}
	bk.samples = samples
	return bk
}

func TestSF3Pitch(t *testing.T) {
	const rate = 22050
	a := tSample{name: "a", ogg: encodeOgg(t, rate, 6000, 440), rate: rate, pitch: 69, loopStart: 100, loopEnd: 5000}
	b := tSample{name: "b", ogg: encodeOgg(t, rate, 6000, 1000), rate: rate, pitch: 83, loopStart: 200, loopEnd: 5500}
	bk := sf3Bank(a, b)
	bk.insts[0].zones = [][]tGen{{g(genSampleModes, 1), rng(genKeyRange, 0, 59), sample(0)}, {g(genSampleModes, 1), rng(genKeyRange, 60, 127), sample(1)}}
	wt, info := mustLoad(t, bk)
	if info.VersionMajor != 3 || info.Samples != 2 || info.Regions != 2 {
		t.Fatalf("info %+v", info)
	}
	for i, want := range []float64{440, 1000} {
		s := wt.Samples[i]
		if s.RateHz != rate {
			t.Errorf("sample %d rate %d, want %d", i, s.RateHz, rate)
		}
		if n := len(s.Data); n < 6000 || n > 6000+2048 {
			t.Errorf("sample %d has %d frames, want about 6000", i, n)
		}
		if got := frequency(s.Data, rate); math.Abs(got-want) > want*0.01 {
			t.Errorf("sample %d frequency %.1f Hz, want %.0f", i, got, want)
		}
	}
	// The second stream starts at a nonzero byte offset in smpl, and loop
	// points still count decoded frames from the start of the stream.
	r0, r1 := wt.Presets[0].Regions[0], wt.Presets[0].Regions[1]
	if r0.LoopStart != 100 || r0.LoopEnd != 5000 || r1.LoopStart != 200 || r1.LoopEnd != 5500 {
		t.Errorf("loops %d-%d and %d-%d", r0.LoopStart, r0.LoopEnd, r1.LoopStart, r1.LoopEnd)
	}
	if r0.Loop != 1 || r1.Loop != 1 {
		t.Errorf("loop modes %v %v", r0.Loop, r1.Loop)
	}
	if r1.Start != 0 || r1.End != len(wt.Samples[1].Data) {
		t.Errorf("playback range %d-%d of %d frames", r1.Start, r1.End, len(wt.Samples[1].Data))
	}
	if r1.RootKey != 83 {
		t.Errorf("root key %d", r1.RootKey)
	}
}

func TestSF3Offsets(t *testing.T) {
	const rate = 22050
	a := tSample{name: "a", ogg: encodeOgg(t, rate, 3000, 300), rate: rate, pitch: 60, loopStart: 10, loopEnd: 2000}
	bk := sf3Bank(a)
	bk.insts[0].zones = [][]tGen{{g(genSampleModes, 1), g(genStartAddrsOffset, 50), g(genStartloopAddrsOffset, 5), sample(0)}}
	wt, _ := mustLoad(t, bk)
	r := wt.Presets[0].Regions[0]
	if r.Start != 50 || r.LoopStart != 15 || r.LoopEnd != 2000 {
		t.Errorf("start %d loop %d-%d", r.Start, r.LoopStart, r.LoopEnd)
	}
}

func TestSF3StereoStreamTakesFirstChannel(t *testing.T) {
	const rate = 22050
	s := tSample{name: "st", ogg: encodeOgg(t, rate, 6000, 500, 1500), rate: rate, pitch: 60}
	wt, _ := mustLoad(t, sf3Bank(s))
	if got := frequency(wt.Samples[0].Data, rate); math.Abs(got-500) > 5 {
		t.Errorf("frequency %.1f Hz, want the left channel at 500", got)
	}
}

func TestSF3RateFromHeaderOrStream(t *testing.T) {
	ogg := encodeOgg(t, 22050, 2000, 440)
	wt, _ := mustLoad(t, sf3Bank(
		tSample{name: "header", ogg: ogg, rate: 44100, pitch: 60},
		tSample{name: "none", ogg: ogg, rate: 0, pitch: 60},
	))
	if wt.Samples[0].RateHz != 44100 || wt.Samples[1].RateHz != 22050 {
		t.Errorf("rates %d and %d, want 44100 and 22050", wt.Samples[0].RateHz, wt.Samples[1].RateHz)
	}
}

func TestSF3MixedAndVersion2(t *testing.T) {
	ogg := encodeOgg(t, 22050, 2000, 440)
	for _, ver := range [][2]uint16{{3, 1}, {2, 4}} {
		bk := sf3Bank(rampSample("pcm", 64), tSample{name: "c", ogg: ogg, rate: 22050, pitch: 60}, rampSample("pcm2", 32))
		bk.version = ver
		wt, _ := mustLoad(t, bk)
		if len(wt.Samples) != 3 || len(wt.Samples[0].Data) != 64 || len(wt.Samples[2].Data) != 32 || len(wt.Samples[1].Data) < 2000 {
			t.Errorf("version %v: sample lengths %d %d %d", ver, len(wt.Samples[0].Data), len(wt.Samples[1].Data), len(wt.Samples[2].Data))
		}
		if d := wt.Samples[0].Data; d[0] != float32(-3000)/32768 || d[63] != float32(63*100-3000)/32768 {
			t.Errorf("version %v: uncompressed sample changed: %v %v", ver, d[0], d[63])
		}
	}
}

// Headers with the same byte range share one decoded buffer.
func TestSF3SharedRange(t *testing.T) {
	s := tSample{name: "a", ogg: encodeOgg(t, 22050, 2000, 440), rate: 22050, pitch: 60}
	bk := sf3Bank(s, s)
	raw := bk.bytes()
	i := bytes.Index(raw, []byte("shdr")) + 8
	copy(raw[i+shdrSize+20:i+shdrSize+28], raw[i+20:i+28]) // start and end of the second header.
	wt, _, err := LoadWithOptions(bytes.NewReader(raw), LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a, b := wt.Samples[0].Data, wt.Samples[1].Data
	if len(a) < 2000 || &a[0] != &b[0] {
		t.Errorf("%d and %d frames, shared %v", len(a), len(b), len(a) > 0 && len(b) > 0 && &a[0] == &b[0])
	}
}

func TestSF3Corrupt(t *testing.T) {
	good := encodeOgg(t, 22050, 4000, 440)
	flip := func(off int) []byte {
		b := bytes.Clone(good)
		b[off] ^= 0xff
		return b
	}
	noise := make([]byte, 600)
	for i := range noise {
		noise[i] = byte(i*31 + 7)
	}
	cases := map[string][]byte{
		"truncated":    good[:len(good)/2],
		"header":       flip(10),
		"first page":   flip(30),
		"middle":       flip(len(good) / 2),
		"garbage":      noise,
		"not Ogg":      []byte("RIFFWAVEfmt "),
		"magic only":   []byte("OggS"),
		"short header": good[:40],
	}
	// A bad stream leaves its sample empty and the rest of the bank loads,
	// as FluidSynth skips such a sample.
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			bk := sf3Bank(tSample{name: "bad", ogg: data, rate: 22050, pitch: 60}, tSample{name: "good", ogg: good, rate: 22050, pitch: 60})
			bk.insts[0].zones = [][]tGen{{rng(genKeyRange, 0, 59), sample(0)}, {rng(genKeyRange, 60, 127), sample(1)}}
			wt, info, err := LoadWithOptions(bytes.NewReader(bk.bytes()), LoadOptions{})
			if err != nil {
				t.Fatalf("err = %v, want the bank without the bad sample", err)
			}
			if len(wt.Samples[1].Data) < 4000 {
				t.Errorf("good sample has %d frames", len(wt.Samples[1].Data))
			}
			// A flipped byte can leave a stream the decoder accepts, as
			// Vorbis has no checksum beyond the Ogg page CRC.
			if name == "truncated" || name == "garbage" || name == "not Ogg" || name == "magic only" || name == "short header" {
				if len(wt.Samples[0].Data) != 0 || info.SkippedEmpty != 1 {
					t.Errorf("bad sample has %d frames, skipped %d", len(wt.Samples[0].Data), info.SkippedEmpty)
				}
			}
		})
	}
}

func TestSF3OutOfRangeBytes(t *testing.T) {
	bk := sf3Bank(tSample{name: "c", ogg: encodeOgg(t, 22050, 2000, 440), rate: 22050, pitch: 60})
	raw := bk.bytes()
	// Point the sample past the end of smpl: it is empty and its zones are
	// skipped, as for an uncompressed sample.
	i := bytes.Index(raw, []byte("shdr"))
	le32put := func(off int, v uint32) {
		raw[i+8+off], raw[i+9+off], raw[i+10+off], raw[i+11+off] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	le32put(20, 1<<30)
	le32put(24, 1<<30+10)
	wt, info, err := LoadWithOptions(bytes.NewReader(raw), LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(wt.Samples[0].Data) != 0 || info.SkippedEmpty != 1 {
		t.Errorf("frames %d, skipped %d", len(wt.Samples[0].Data), info.SkippedEmpty)
	}
}
