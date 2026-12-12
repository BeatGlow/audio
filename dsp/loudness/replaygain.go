package loudness

import (
	"context"
	"errors"
	"math"
	"reflect"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// ReplayGainReferenceLUFS is the ReplayGain 2.0 reference loudness. A gain
// tag holds the dB that bring a recording to this level.
const ReplayGainReferenceLUFS = -18.0

// GainMode selects the level of ReplayGain to apply.
type GainMode int

const (
	TrackMode GainMode = iota // Use the track gain.
	AlbumMode                 // Use the album gain.
)

// ReplayGainReference turns tagged ReplayGain into the reference for
// [Normalize]. It uses the level that mode selects and falls back to the
// other level when the selected one has no gain. The result has
// IntegratedLUFS = -18 - DB, so that a target of -18 LUFS yields the tagged
// gain. TruePeakDBTP is 20 log10(Peak) of the same level. A missing peak, or
// one that is not positive, is reported as 0 dBTP: the recording may be at
// full scale, so a positive gain cannot raise its peaks. ok is false when
// neither level has a gain.
func ReplayGainReference(rg tag.ReplayGain, mode GainMode) (Measurement, bool) {
	g, peak, ok := selectGain(rg, mode)
	if !ok {
		return Measurement{}, false
	}
	dbtp := 0.0
	if peak != 1 {
		dbtp = 20 * math.Log10(peak)
	}
	return Measurement{
		IntegratedLUFS: ReplayGainReferenceLUFS - g.DB,
		TruePeakDBTP:   dbtp,
		HasIntegrated:  true,
	}, true
}

// selectGain picks the level and returns its linear peak, 1.0 when unknown.
func selectGain(rg tag.ReplayGain, mode GainMode) (g tag.Gain, peak float64, ok bool) {
	first, second := rg.Track, rg.Album
	if mode == AlbumMode {
		first, second = second, first
	}
	g = first
	if !usableGain(g) {
		g = second
		if !usableGain(g) {
			return tag.Gain{}, 1, false
		}
	}
	peak = 1
	if g.HasPeak && g.Peak > 0 && finite(g.Peak) {
		peak = g.Peak
	}
	return g, peak, true
}

func usableGain(g tag.Gain) bool { return g.HasDB && finite(g.DB) }

// ReplayGainTarget returns the target for [Normalize] that applies a
// ReplayGain reference with a pre-amplification in dB: -18 LUFS plus the
// preamp, with a true-peak ceiling of 0 dBTP.
func ReplayGainTarget(preampDB float64) Target {
	return Target{LUFS: ReplayGainReferenceLUFS + preampDB, PeakCeilingDBTP: 0}
}

// ReplayGain applies the ReplayGain of md to src as one fixed gain, with
// preampDB added and the peaks kept at or below full scale.
//
// The gain comes from the tags of md at the level mode selects, see
// [ReplayGainReference]. When md has no gain, the source is measured with
// [Measure] and brought to -18 LUFS plus the preamp, if it implements
// [audio.FrameSeeker]. The source must be at its first frame: it is read to
// the end and then seeked back to frame zero. A source that cannot seek gets
// only min(preampDB, 0) dB, as an unmeasured source cannot be boosted safely.
//
// For floating-point PCM the gain is lowered by a hair when rounding would
// let the peak reach more than 1.0. Integer PCM saturates as [Normalize]
// does. The result also applies [Normalize]'s seeking and context behaviour.
func ReplayGain[T audio.Sample](
	ctx context.Context,
	src audio.Source[T],
	md tag.Metadata,
	mode GainMode,
	preampDB float64,
) (audio.Source[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if src == nil {
		return nil, errors.New("loudness: replay gain requires a source")
	}
	if !finite(preampDB) {
		return nil, errors.New("loudness: replay gain preamp must be finite")
	}
	target := ReplayGainTarget(preampDB)
	format := src.PCMFormat()

	ref, tagged := ReplayGainReference(md.ReplayGain(), mode)
	peak, margin := 1.0, 0.0
	if tagged {
		_, peak, _ = selectGain(md.ReplayGain(), mode)
	} else if seeker, ok := src.(audio.FrameSeeker); ok {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		measured, err := Measure(ctx, src)
		if err != nil {
			return nil, err
		}
		if err := seeker.SeekFrame(0); err != nil {
			return nil, err
		}
		ref = measured
		// The peak went through a logarithm; leave room for its rounding.
		margin = 1e-9
		if finite(ref.TruePeakDBTP) {
			peak = math.Pow(10, ref.TruePeakDBTP/20)
		}
	} else {
		ref = Measurement{
			IntegratedLUFS: target.LUFS - min(preampDB, 0),
			HasIntegrated:  true,
		}
	}
	ref, err := guardPeak[T](format, ref, target, peak, margin)
	if err != nil {
		return nil, err
	}
	return Normalize(src, ref, target)
}

// guardPeak lowers the gain by the smallest margin, doubling from the given
// one, for which a sample of the given linear peak stays at or below 1.0
// after scaling in floating-point PCM.
func guardPeak[T audio.Sample](
	format audio.Format,
	ref Measurement,
	target Target,
	peak, margin float64,
) (Measurement, error) {
	kind := reflect.TypeFor[T]().Kind()
	if kind != reflect.Float32 && kind != reflect.Float64 {
		return ref, nil
	}
	for range 40 {
		adjusted := ref
		adjusted.IntegratedLUFS += margin
		if finite(adjusted.TruePeakDBTP) {
			adjusted.TruePeakDBTP += margin
		}
		gain, err := newGain[T](format, adjusted, target)
		if err != nil {
			return Measurement{}, err
		}
		if scaledPeakFits(kind, gain.factor, peak) {
			return adjusted, nil
		}
		margin = max(2*margin, 1e-9)
	}
	return Measurement{}, errors.New("loudness: cannot keep replay gain peaks within full scale")
}

// scaledPeakFits repeats the arithmetic of applyGain on the peak.
func scaledPeakFits(kind reflect.Kind, factor, peak float64) bool {
	if kind == reflect.Float64 {
		return peak*factor <= 1
	}
	p := float32(peak)
	if float64(p) < peak {
		p = math.Nextafter32(p, float32(math.Inf(1)))
	}
	f := float32(factor)
	if math.IsInf(float64(f), 0) || f == 0 && factor != 0 {
		return float32(float64(p)*factor) <= 1
	}
	return p*f <= 1
}
