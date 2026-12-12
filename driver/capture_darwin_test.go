//go:build darwin && !ios

package driver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

func TestOpenCapture_DefaultInputReportsFormatAndReads(t *testing.T) {
	inputs, err := ListCaptureInputs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) == 0 {
		t.Skip("no CoreAudio input device")
	}
	c, err := OpenCapture[int16](t.Context(), inputs[0].ID, audio.Format{
		RateHz:   48000,
		Layout:   audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	})
	if err != nil {
		t.Skipf("cannot open %q: %v", inputs[0].Name, err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if f := c.PCMFormat(); f.RateHz != 48000 || len(f.Layout) != 1 {
		t.Fatalf("format = %+v", f)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := c.ReadFramesContext(ctx, audio.NewBuffer[int16](1, 480)); errors.Is(err, context.DeadlineExceeded) {
		t.Skip("input delivered no audio in 3 s; microphone permission is probably denied")
	} else if err != nil {
		t.Fatal(err)
	}
}
