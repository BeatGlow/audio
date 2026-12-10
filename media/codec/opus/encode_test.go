package opus_test

import (
	"bytes"
	"context"
	"errors"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/opus"
	"github.com/BeatGlow/audio/tag"
)

var float32PCM = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}

// signal returns deterministic planes: a different tone per channel with
// some noise, so every packet has content.
func signal(channels, frames, rate int) audio.Buffer[float32] {
	out := make(audio.Buffer[float32], channels)
	seed := uint32(12345)
	for ch := range out {
		out[ch] = make([]float32, frames)
		for i := range out[ch] {
			seed = seed*1664525 + 1013904223
			noise := float64(int32(seed)) / (1 << 31) * 0.05
			out[ch][i] = float32(0.4*math.Sin(2*math.Pi*float64(220*(ch+1))*float64(i)/float64(rate)) + noise)
		}
	}
	return out
}

func feed(t testing.TB, pcm audio.Buffer[float32], chunk int, write func(audio.Buffer[float32]) error) {
	t.Helper()
	frames := pcm.Frames()
	if chunk <= 0 {
		chunk = max(frames, 1)
	}
	for at := 0; at < frames; at += chunk {
		end := min(at+chunk, frames)
		block := make(audio.Buffer[float32], len(pcm))
		for ch := range pcm {
			block[ch] = pcm[ch][at:end]
		}
		if err := write(block); err != nil {
			t.Fatal(err)
		}
	}
}

type packet struct {
	media.Packet
	data []byte
}

func newEncode(t testing.TB, format audio.Format, pcm audio.Buffer[float32], chunk int, known bool) (media.Stream, media.Stream, []packet) {
	t.Helper()
	o := media.EncodeOptions{Frames: int64(pcm.Frames()), FramesKnown: known}
	e, err := opus.Codec{}.NewEncoder(t.Context(), format, o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close() }()
	before := e.Stream()
	var out []packet
	emit := func(p media.Packet) error {
		out = append(out, packet{Packet: p, data: bytes.Clone(p.Data)})
		return nil
	}
	feed(t, pcm, chunk, func(b audio.Buffer[float32]) error { return e.Encode(b, emit) })
	if err := e.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return before, e.Stream(), out
}

func TestEncodeStream(t *testing.T) {
	// Planes in an order other than the Opus order exercise the mapping.
	surround := audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackLeft, audio.BackRight}
	for _, tc := range []struct {
		name   string
		rate   int
		layout audio.Layout
		frames int
		chunk  int
	}{
		{"mono 48k empty", 48000, audio.MonoLayout, 0, 0},
		{"mono 48k one frame", 48000, audio.MonoLayout, 1, 0},
		{"mono 48k exact packet", 48000, audio.MonoLayout, 960, 0},
		{"mono 16k tail", 16000, audio.MonoLayout, 5000, 700},
		{"stereo 48k", 48000, audio.StereoLayout, 48000, 1000},
		{"stereo 24k whole", 24000, audio.StereoLayout, 12345, 0},
		{"stereo 8k", 8000, audio.StereoLayout, 4001, 333},
		{"stereo 12k reversed planes", 12000, audio.Layout{audio.FrontRight, audio.FrontLeft}, 7000, 1},
		{"5.1 48k", 48000, surround, 20000, 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := audio.Format{RateHz: tc.rate, Layout: tc.layout, Encoding: float32PCM}
			pcm := signal(len(tc.layout), tc.frames, tc.rate)
			for _, known := range []bool{true, false} {
				before, after, got := newEncode(t, format, pcm, tc.chunk, known)
				if !bytes.Equal(before.Config, after.Config) || !bytes.HasPrefix(after.Config, []byte("OpusHead")) {
					t.Fatalf("OpusHead differs:\n%x\n%x", before.Config, after.Config)
				}
				scale := int64(48000 / tc.rate)
				var presented, coded int64
				for i, p := range got {
					if p.PTS != coded || !p.Sync || p.Offset != -1 || p.Stream != 0 {
						t.Fatalf("packet %d: %+v", i, p.Packet)
					}
					if p.TrimEnd < 0 || p.TrimEnd > p.Duration || (i < len(got)-1 && p.TrimEnd != 0) {
						t.Fatalf("packet %d trim %d of %d", i, p.TrimEnd, p.Duration)
					}
					coded += p.Duration
					presented += p.Duration - p.TrimEnd
				}
				if before.Frames != media.NoTime || after.Frames != int64(tc.frames)*scale ||
					presented-after.PreSkip != after.Frames {
					t.Fatalf("frames %d then %d, presented %d - %d, want %d", before.Frames, after.Frames, presented, after.PreSkip, int64(tc.frames)*scale)
				}
				if after.PreSkip <= 0 || after.PreSkip != before.PreSkip || after.TimeBase != 48000 || after.Codec != opus.ID {
					t.Fatalf("stream %+v", after)
				}
				if f := after.Format; f.RateHz != 48000 || f.Encoding != float32PCM || len(f.Layout) != len(tc.layout) {
					t.Fatalf("format %+v", f)
				}
			}
		})
	}
}

// The packets decode to the input length once the trims apply.
func TestEncodedPacketsDecodeToTheInput(t *testing.T) {
	format := audio.Format{RateHz: 16000, Layout: audio.StereoLayout, Encoding: float32PCM}
	pcm := signal(2, 5001, 16000)
	_, stream, packets := newEncode(t, format, pcm, 1234, true)
	d, err := opus.Codec{}.NewDecoder(t.Context(), media.Stream{Config: stream.Config})
	if err != nil {
		t.Fatal(err)
	}
	var frames int64
	for _, p := range packets {
		p.Data = p.data
		if err := d.Decode(p.Packet, func(b audio.Block) error { frames += int64(b.Frames()); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if want := stream.Frames; frames-stream.PreSkip-packets[len(packets)-1].TrimEnd != want {
		t.Fatalf("decoded %d frames, presented %d, want %d", frames, frames-stream.PreSkip-packets[len(packets)-1].TrimEnd, want)
	}
}

func TestEncoderRejectsUnsupportedInput(t *testing.T) {
	ctx := t.Context()
	bad := map[string]audio.Format{
		"int16":        {RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
		"44.1 kHz":     {RateHz: 44100, Layout: audio.StereoLayout, Encoding: float32PCM},
		"nine planes":  {RateHz: 48000, Layout: audio.LayoutFromMask(9, 0), Encoding: float32PCM},
		"wrong speaks": {RateHz: 48000, Layout: audio.Layout{audio.FrontLeft, audio.BackRight}, Encoding: float32PCM},
	}
	for name, format := range bad {
		if _, err := (opus.Codec{}).NewEncoder(ctx, format, media.EncodeOptions{}); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: float32PCM}
	if _, err := (opus.Codec{}).NewEncoder(nil, good, media.EncodeOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := (opus.Codec{}).NewEncoder(cancelled, good, media.EncodeOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if _, err := (opus.Codec{}).NewEncoder(ctx, good, media.EncodeOptions{Frames: math.MaxInt64, FramesKnown: true}); !errors.Is(err, media.ErrFrameCount) {
		t.Errorf("frame count: %v", err)
	}
	e, _ := (opus.Codec{}).NewEncoder(ctx, good, media.EncodeOptions{Metadata: tag.Metadata{}})
	if err := e.Encode(audio.Buffer[int32]{{1}, {1}}, func(media.Packet) error { return nil }); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong block type: %v", err)
	}
	if err := e.Encode(audio.Buffer[float32]{{1}}, func(media.Packet) error { return nil }); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong plane count: %v", err)
	}
	sink := func(media.Packet) error { return nil }
	if err := e.Flush(sink); err != nil {
		t.Fatal(err)
	}
	if err := e.Flush(sink); err != nil {
		t.Errorf("second flush: %v", err)
	}
	if err := e.Encode(audio.Buffer[float32]{{1}, {1}}, sink); err == nil {
		t.Error("encode after flush")
	}
	boom := errors.New("boom")
	e, _ = (opus.Codec{}).NewEncoder(ctx, good, media.EncodeOptions{})
	if err := e.Encode(signal(2, 960, 48000), func(media.Packet) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("emit error: %v", err)
	}
}

func BenchmarkEncode(b *testing.B) {
	format := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: float32PCM}
	pcm := signal(2, 48000, 48000)
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			e, err := opus.Codec{}.NewEncoder(b.Context(), format, media.EncodeOptions{})
			if err != nil {
				b.Fatal(err)
			}
			sink := func(media.Packet) error { return nil }
			if err := e.Encode(pcm, sink); err != nil {
				b.Fatal(err)
			}
			if err := e.Flush(sink); err != nil {
				b.Fatal(err)
			}
		}
	})
}
