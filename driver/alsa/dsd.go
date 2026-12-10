package alsa

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// DSDMode selects the hardware transport for a packed DSD stream.
type DSDMode uint8

const (
	DSDNative DSDMode = iota + 1
	DSDOverPCM
)

// PlayDSD sends the original DSD bits to a compatible ALSA hardware endpoint
// and drains the device. Specify an explicit hw: device and its supported
// mode. The requested rate and channel order must match exactly. The caller
// owns source. Native DSD and DoP bypass the mixer, volume and resampler.
func PlayDSD(ctx context.Context, device string, source media.DSDSource, mode DSDMode) error {
	if ctx == nil {
		return audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if source == nil || !strings.HasPrefix(device, "hw:") || len(device) == 3 || strings.ContainsRune(device, 0) {
		return fmt.Errorf("alsa: DSD playback needs a source and an explicit hw: device")
	}
	if mode != DSDNative && mode != DSDOverPCM {
		return fmt.Errorf("alsa: invalid DSD transport %d", mode)
	}
	format := source.DSDFormat()
	if format.RateHz < 16 || uint64(format.RateHz) > math.MaxUint32 ||
		format.RateHz%8 != 0 || format.SampleCount < 0 ||
		len(format.Layout) < 1 || len(format.Layout) > maxPlaybackChannels ||
		format.SampleCount/8 >= math.MaxInt64/int64(len(format.Layout)) {
		return fmt.Errorf("%w: invalid DSD playback geometry", audio.ErrFormat)
	}
	return playDSD(ctx, device, source, format, mode)
}
