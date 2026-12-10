package dsd_test

import (
	"context"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/dsd"
)

// TestEmptyDSTFrameIsSilence checks that a missing frame decodes as DSD
// silence, which the filter turns into near-zero PCM.
func TestEmptyDSTFrameIsSilence(t *testing.T) {
	s := media.Stream{
		Codec: dsd.DSTID, TimeBase: 2822400, Frames: 37632 * 4,
		DSD: &media.DSDFormat{RateHz: 2822400, Layout: audio.StereoLayout, SampleCount: 37632 * 4},
	}
	dec, err := dsd.DST{}.NewDecoder(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	frames := 0
	var peak float64
	for i := range 4 {
		p := media.Packet{PTS: int64(i) * 37632, Duration: 37632, Sync: true}
		if err := dec.Decode(p, func(b audio.Block) error {
			buf := b.(audio.Buffer[float64])
			frames += buf.Frames()
			for _, plane := range buf {
				for _, v := range plane {
					peak = max(peak, v, -v)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if frames == 0 || peak > 0.01 {
		t.Fatalf("frames %d, peak %v", frames, peak)
	}
}
