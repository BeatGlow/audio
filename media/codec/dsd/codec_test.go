package dsd_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/dsd"
)

func floatFormat(rate int) audio.Format {
	return audio.Format{RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
}

func sine(frames, rate int, hz, amp float64) audio.Buffer[float32] {
	b := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
	for i := range frames {
		v := float32(amp * math.Sin(2*math.Pi*hz*float64(i)/float64(rate)))
		b[0][i], b[1][i] = v, v
	}
	return b
}

// Encoding PCM to DSD64 and decoding it again must give back a tone of the
// same loudness at the decoder's 88.2 kHz rate. If the modulator or the
// decimation filter breaks, DSD export and playback are silent or distorted.
func TestEncodeDecodeRoundTripKeepsToneLevel(t *testing.T) {
	const rate, frames, amp = 44100, 44100, 0.5
	ctx := context.Background()
	enc, err := dsd.Codec{Multiple: dsd.DSD64}.NewEncoder(ctx, floatFormat(rate), media.EncodeOptions{Frames: frames, FramesKnown: true})
	if err != nil {
		t.Fatal(err)
	}
	var packets []media.Packet
	collect := func(p media.Packet) error {
		p.Data = bytes.Clone(p.Data)
		packets = append(packets, p)
		return nil
	}
	if err := enc.Encode(sine(frames, rate, 1000, amp), collect); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(collect); err != nil {
		t.Fatal(err)
	}
	stream := enc.Stream()
	if stream.DSD == nil || stream.DSD.RateHz != 2822400 || stream.DSD.SampleCount != frames*64 {
		t.Fatalf("stream = %+v", stream.DSD)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	dec, err := dsd.Codec{}.NewDecoder(ctx, stream)
	if err != nil {
		t.Fatal(err)
	}
	if got := dec.PCMFormat().RateHz; got != 88200 {
		t.Fatalf("decoder rate = %d, want 88200", got)
	}
	var sum float64
	var n int
	var decoded int
	emit := func(b audio.Block) error {
		buf := b.(audio.Buffer[float64])
		decoded += buf.Frames()
		for _, v := range buf[0] {
			if decoded > 20000 { // skip filter warm-up
				sum += v * v
				n++
			}
		}
		return nil
	}
	for _, p := range packets {
		if err := dec.Decode(p, emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := dec.Flush(emit); err != nil {
		t.Fatal(err)
	}
	if err := dec.Close(); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("decoder produced no frames past warm-up")
	}
	rms, want := math.Sqrt(sum/float64(n)), amp/math.Sqrt2
	if math.Abs(rms-want) > 0.05*want {
		t.Fatalf("decoded RMS %.4f, want %.4f within 5%%", rms, want)
	}
}

// Invalid encoder requests must fail with the documented sentinel errors
// instead of producing a stream that no player can read.
func TestNewEncoderRejects(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name  string
		ctx   context.Context
		codec dsd.Codec
		pcm   audio.Format
		opts  media.EncodeOptions
		want  error
	}{
		{"nil context", nil, dsd.Codec{Multiple: 64}, floatFormat(44100), media.EncodeOptions{}, audio.ErrNilContext},
		{"canceled context", canceled, dsd.Codec{Multiple: 64}, floatFormat(44100), media.EncodeOptions{}, context.Canceled},
		{"zero rate has no encoder", context.Background(), dsd.Codec{}, floatFormat(44100), media.EncodeOptions{}, media.ErrUnsupported},
		{"rate off the 44.1/48 families", context.Background(), dsd.Codec{Multiple: 64}, floatFormat(44101), media.EncodeOptions{}, audio.ErrFormat},
		{"no channels", context.Background(), dsd.Codec{Multiple: 64}, audio.Format{RateHz: 44100, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}, media.EncodeOptions{}, audio.ErrFormat},
		{"negative frame count", context.Background(), dsd.Codec{Multiple: 64}, floatFormat(44100), media.EncodeOptions{Frames: -1, FramesKnown: true}, media.ErrFrameCount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.codec.NewEncoder(tt.ctx, tt.pcm, tt.opts); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

// A declared frame count is a promise to the container header: receiving
// fewer frames at Flush, or more at Encode, must be reported, and a finished
// encoder refuses more audio.
func TestEncoderEnforcesFrameCountAndLifecycle(t *testing.T) {
	ctx := context.Background()
	discard := func(media.Packet) error { return nil }
	enc, err := dsd.Codec{Multiple: 64}.NewEncoder(ctx, floatFormat(44100), media.EncodeOptions{Frames: 100, FramesKnown: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(sine(101, 44100, 1000, 0.1), discard); !errors.Is(err, media.ErrFrameCount) {
		t.Errorf("too many frames: err = %v", err)
	}
	if err := enc.Encode(sine(40, 44100, 1000, 0.1), discard); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(discard); !errors.Is(err, media.ErrFrameCount) {
		t.Errorf("short input: Flush err = %v", err)
	}

	enc, err = dsd.Codec{Multiple: 64}.NewEncoder(ctx, floatFormat(44100), media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(audio.Buffer[float32]{make([]float32, 4)}, discard); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("mono block for stereo encoder: err = %v", err)
	}
	if err := enc.Encode(audio.Buffer[int16]{make([]int16, 4), make([]int16, 4)}, discard); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("unsupported block type: err = %v", err)
	}
	if err := enc.Flush(discard); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(sine(4, 44100, 1000, 0.1), discard); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("encode after Flush: err = %v", err)
	}
}

// Decoders only accept DSD streams with an empty config. Anything else must
// be reported as a format error so the caller can pick another codec.
func TestNewDecoderRejects(t *testing.T) {
	good := media.Stream{DSD: &media.DSDFormat{RateHz: 2822400, Layout: audio.StereoLayout}}
	withConfig := good
	withConfig.Config = []byte{1}
	tests := []struct {
		name   string
		ctx    context.Context
		stream media.Stream
		want   error
	}{
		{"nil context", nil, good, audio.ErrNilContext},
		{"not DSD", context.Background(), media.Stream{}, audio.ErrFormat},
		{"config present", context.Background(), withConfig, audio.ErrFormat},
	}
	for _, tt := range tests {
		for name, codec := range map[string]media.DecodeCodec{"dsd": dsd.Codec{}, "dst": dsd.DST{}} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				if _, err := codec.NewDecoder(tt.ctx, tt.stream); !errors.Is(err, tt.want) {
					t.Fatalf("err = %v, want %v", err, tt.want)
				}
			})
		}
	}
}

// A missing DST frame must expand to the DSD silence byte 0x69 on every
// channel for 1/75 second, so native DSD output stays quiet across a gap.
func TestDSTExpandDSDEmptyFrameIsSilenceBytes(t *testing.T) {
	s := media.Stream{DSD: &media.DSDFormat{RateHz: 2822400, Layout: audio.StereoLayout}}
	out, err := dsd.DST{}.ExpandDSD(nil, s, media.Packet{})
	if err != nil {
		t.Fatal(err)
	}
	if want := 2822400 / 75 / 8 * 2; len(out) != want {
		t.Fatalf("len = %d, want %d", len(out), want)
	}
	for i, b := range out {
		if b != 0x69 {
			t.Fatalf("byte %d = %#x, want 0x69", i, b)
		}
	}
	if _, err := (dsd.DST{}).ExpandDSD(nil, media.Stream{}, media.Packet{}); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("non-DSD stream: err = %v", err)
	}
}
