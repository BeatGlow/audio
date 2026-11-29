package codec_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	_ "github.com/BeatGlow/audio/codec/all"
	_ "github.com/BeatGlow/audio/tracker/all"

	"github.com/BeatGlow/audio"
)

func TestOpenRendersTrackerModulesAtTheRequestedRate(t *testing.T) {
	const demo = "../internal/test/tracker/module-replay/testdata/"
	for _, path := range []string{
		demo + "ode-to-joy.mod", demo + "ode-to-joy.xm", demo + "ode-to-joy.it",
		demo + "ode-to-joy.s3m", "testdata/arpeggio-224.stm", "testdata/timing.mtm",
		"testdata/short-patterns.mtm",
	} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, rate := range []int{44100, 48000} {
				var options []audio.DecodeOption
				var input io.Reader = bytes.NewReader(data)
				if rate == 44100 {
					input = struct{ io.Reader }{input}
					options = append(options, audio.WithSampleRate(rate))
				}
				d, err := audio.NewDecoderContext[int32](t.Context(), input, nil, options...)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = d.Close() })
				format := d.PCMFormat()
				if format.RateHz != rate || !slices.Equal(format.Layout, audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				}) ||
					format.Encoding != (audio.Encoding{
						Kind: audio.SignedPCM,
						Bits: 16,
					}) {
					t.Fatalf("unexpected PCM format at %d Hz: %+v", rate, format)
				}
				if d.Metadata().Title() == "" {
					t.Fatal("missing tracker title")
				}
				var audible bool
				for frame := 0; frame < rate/2; {
					b, err := d.NextBlock()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil || b.Frames() == 0 {
						t.Fatalf("tracker returned %d frames, %v", b.Frames(), err)
					}
					for _, plane := range b {
						for _, sample := range plane {
							audible = audible || sample != 0
						}
					}
					frame += b.Frames()
				}
				if !audible {
					t.Fatal("tracker opening is silent")
				}
			}
		})
	}
}

func TestOpenHonorsTheBackingSampleRateAndStopsTrackerOrderLoops(t *testing.T) {
	mp3, err := os.ReadFile("../testdata/mp3-left-44100.mp3")
	if err != nil {
		t.Fatal(err)
	}
	d, err := audio.NewDecoderContext[float32](
		t.Context(),
		bytes.NewReader(mp3),
		nil,
		audio.WithSampleRate(44100),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if d, err := audio.NewDecoderContext[float32](
		t.Context(),
		bytes.NewReader(mp3),
		nil,
		audio.WithSampleRate(48000),
	); d != nil || !errors.Is(err, audio.ErrUnsupportedSampleRate) {
		t.Fatalf("mismatched MP3 rate returned %v, %v", d, err)
	}

	module, err := os.ReadFile("../internal/test/tracker/module-replay/testdata/ode-to-joy.mod")
	if err != nil {
		t.Fatal(err)
	}
	if d, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewReader(module), nil, audio.WithSampleRate(1)); d != nil || err == nil {
		t.Fatalf("unrenderable tracker rate returned %v, %v", d, err)
	}
	const firstRowLastChannelEffect = 1084 + 3*4 + 2
	module[firstRowLastChannelEffect] = module[firstRowLastChannelEffect]&0xf0 | 0x0b // B00 jumps to the first order.
	module[firstRowLastChannelEffect+1] = 0
	moduleDecoder, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewReader(module), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = moduleDecoder.Close() })
	first, err := moduleDecoder.NextBlock()
	if err != nil {
		t.Fatal(err)
	}
	opening := slices.Clone(first[0])
	frames := first.Frames()
	for {
		b, err := moduleDecoder.NextBlock()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || b.Frames() == 0 {
			t.Fatalf("order loop returned %d frames, %v", b.Frames(), err)
		}
		frames += b.Frames()
		if frames > 48000 {
			t.Fatal("decoder kept playing past the order loop")
		}
	}
	if err := moduleDecoder.(audio.FrameSeeker).SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	restarted, err := moduleDecoder.NextBlock()
	if err != nil || !slices.Equal(opening, restarted[0]) {
		t.Fatalf("seeking to zero changed the opening PCM: %v", err)
	}
}
