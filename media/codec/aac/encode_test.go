package aac_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/aac"
)

func f32(rate int, layout audio.Layout) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
}

func sine(channels, n, rate int) audio.Buffer[float32] {
	b := make(audio.Buffer[float32], channels)
	for ch := range b {
		b[ch] = make([]float32, n)
		for i := range b[ch] {
			b[ch][i] = float32(0.5 * math.Sin(2*math.Pi*float64(i)*(440+170*float64(ch))/float64(rate)))
		}
	}
	return b
}

// encode runs the whole input through an encoder in blocks of 500 frames.
func encode(t *testing.T, c aac.Codec, format audio.Format, pcm audio.Buffer[float32], o media.EncodeOptions) ([]media.Packet, media.Stream) {
	t.Helper()
	e, err := c.NewEncoder(t.Context(), format, o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close() }()
	var packets []media.Packet
	emit := func(p media.Packet) error {
		p.Data = bytes.Clone(p.Data)
		packets = append(packets, p)
		return nil
	}
	for start := 0; start < pcm.Frames(); start += 500 {
		end := min(start+500, pcm.Frames())
		part := make(audio.Buffer[float32], len(pcm))
		for ch := range part {
			part[ch] = pcm[ch][start:end]
		}
		if err := e.Encode(part, emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return packets, e.Stream()
}

func TestEncoderPacketsAndStream(t *testing.T) {
	for _, frames := range []int{0, 1, 1024, 1500, 5000} {
		format := f32(44100, audio.StereoLayout)
		packets, s := encode(t, aac.Codec{}, format, sine(2, frames, 44100), media.EncodeOptions{})
		want := 0
		if frames > 0 {
			want = (frames+1023)/1024 + 1
		}
		if len(packets) != want {
			t.Fatalf("%d frames: %d packets, want %d", frames, len(packets), want)
		}
		for i, p := range packets {
			trim := int64(0)
			if i == len(packets)-1 && frames%1024 != 0 {
				trim = int64(1024 - frames%1024)
			}
			if p.PTS != int64(i)*1024 || p.Duration != 1024 || !p.Sync || p.TrimEnd != trim || p.TrimStart != 0 ||
				p.End != media.NoTime || p.Offset != -1 || len(p.Data) == 0 {
				t.Fatalf("%d frames: packet %d = %+v", frames, i, p)
			}
		}
		if s.Codec != aac.ID || !bytes.Equal(s.Config, []byte{0x12, 0x10}) || s.TimeBase != 44100 ||
			s.PreSkip != 1024 || s.Frames != int64(frames) || len(s.Format.Layout) != 2 {
			t.Fatalf("%d frames: stream %+v", frames, s)
		}
	}
	// Reversed planes decode in speaker order.
	rev := audio.Layout{audio.FrontRight, audio.FrontLeft}
	pcm := sine(2, 3000, 44100)
	a, _ := encode(t, aac.Codec{}, f32(44100, rev), audio.Buffer[float32]{pcm[1], pcm[0]}, media.EncodeOptions{})
	b, _ := encode(t, aac.Codec{}, f32(44100, audio.StereoLayout), pcm, media.EncodeOptions{})
	if len(a) != len(b) {
		t.Fatalf("%d and %d packets", len(a), len(b))
	}
	for i := range a {
		if !bytes.Equal(a[i].Data, b[i].Data) {
			t.Fatalf("packet %d differs between plane orders", i)
		}
	}
}

// TestEncoderRoundTrip decodes the packets and checks the signal.
func TestEncoderRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		layout audio.Layout
		rate   int
		frames int
		bit    int
	}{
		{audio.MonoLayout, 44100, 9000, 0},
		{audio.StereoLayout, 48000, 7777, 128},
		{audio.StereoLayout, 22050, 4100, 64},
	} {
		pcm := sine(len(tc.layout), tc.frames, tc.rate)
		packets, s := encode(t, aac.Codec{BitrateKbps: tc.bit}, f32(tc.rate, tc.layout), pcm, media.EncodeOptions{})
		d, err := aac.Codec{}.NewDecoder(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		got := make([][]float64, len(tc.layout))
		for _, p := range packets {
			if err := d.Decode(media.Packet{Data: p.Data}, func(b audio.Block) error {
				for ch, plane := range b.(audio.Buffer[float32]) {
					for _, v := range plane {
						got[ch] = append(got[ch], float64(v))
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		_ = d.Close()
		for ch, signal := range got {
			var energy, noise float64
			for i, want := range pcm[ch] {
				delta := signal[int(s.PreSkip)+i] - float64(want)
				noise += delta * delta
				energy += float64(want) * float64(want)
			}
			if snr := 10 * math.Log10(energy/noise); !(snr >= 25) {
				t.Errorf("%v %d Hz channel %d: SNR %.1f dB", tc.layout, tc.rate, ch, snr)
			}
		}
	}
}

func TestEncoderValidation(t *testing.T) {
	ctx := t.Context()
	for name, tc := range map[string]struct {
		format audio.Format
		codec  aac.Codec
		opts   media.EncodeOptions
		want   error
	}{
		"int input":  {audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}, aac.Codec{}, media.EncodeOptions{}, audio.ErrFormat},
		"3 channels": {f32(44100, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}), aac.Codec{}, media.EncodeOptions{}, audio.ErrFormat},
		"odd rate":   {f32(44101, audio.StereoLayout), aac.Codec{}, media.EncodeOptions{}, audio.ErrFormat},
		"bitrate":    {f32(44100, audio.StereoLayout), aac.Codec{BitrateKbps: 8}, media.EncodeOptions{}, media.ErrUnsupportedOption},
		"too long":   {f32(44100, audio.StereoLayout), aac.Codec{}, media.EncodeOptions{Frames: 1 << 40, FramesKnown: true}, media.ErrFrameCount},
	} {
		if _, err := tc.codec.NewEncoder(ctx, tc.format, tc.opts); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if _, err := (aac.Codec{}).NewEncoder(nil, f32(44100, audio.MonoLayout), media.EncodeOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: %v", err)
	}
	e, err := aac.Codec{}.NewEncoder(ctx, f32(44100, audio.MonoLayout), media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	nop := func(media.Packet) error { return nil }
	if err := e.Encode(audio.Buffer[int32]{make([]int32, 4)}, nop); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong block type: %v", err)
	}
	if err := e.Encode(sine(2, 4, 44100), nop); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong channel count: %v", err)
	}
	// NaN and out-of-range samples are replaced and clamped, as before.
	if err := e.Encode(audio.Buffer[float32]{{float32(math.NaN()), 5, -5}}, nop); err != nil {
		t.Errorf("NaN input: %v", err)
	}
	if err := e.Flush(nop); err != nil {
		t.Fatal(err)
	}
	if err := e.Encode(sine(1, 4, 44100), nop); err == nil {
		t.Error("encode after flush")
	}
}
