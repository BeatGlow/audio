package gus

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// Sizes of the records of a patch file.
const (
	headerSize     = 129
	instHeaderSize = 63
	layerSize      = 47
	waveSize       = 96
)

// Wave mode bits.
const (
	mode16Bit     = 1 << 0
	modeUnsigned  = 1 << 1
	modeLoop      = 1 << 2
	modeBidi      = 1 << 3
	modeBackward  = 1 << 4
	modeSustain   = 1 << 5
	modeEnvelope  = 1 << 6
	modeClampedRl = 1 << 7
)

const (
	// defaultMaxBytes bounds the decoded samples of one patch. A General
	// MIDI patch is a few MB of wave data; the limit keeps a hostile size
	// field from asking for gigabytes.
	defaultMaxBytes = 64 << 20
	// defaultRate replaces a sample rate of 0.
	defaultRate = 44100
	// dBPerStep is the size of one envelope offset step.
	dBPerStep = 20 * 0.30102999566398120 / 16
	// updateRate is the rate of the envelope updates the rates assume.
	updateRate = 44100
	// minRelease is the release of an envelope whose levels do not fall.
	minRelease = 0.005
	// flatRelease is the release of a voice without an envelope.
	flatRelease = 0.02
	// lfoUnit divides the rate and sweep bytes: rate/38 Hz, sweep/38 s.
	lfoUnit = 38.0
)

// Info describes a loaded patch beyond what the regions hold.
type Info struct {
	Version     int    // 100 or 110, from the header.
	Description string // header comment.

	Instruments, Layers int // counts of the headers; only the first of each is used.
	Waves               int // wave headers read.

	// Dropped waves.
	SkippedEmpty int // no data.
	// Unreachable counts waves that play on no key because earlier waves
	// of the layer take every key in their range.
	Unreachable int

	Truncated      int // 1 when the data of the last wave was cut short.
	InvalidRoot    int // waves with a root frequency of 0.
	InvalidLoops   int // waves with the loop bit and an unusable loop.
	Bidirectional  int // bidirectional loops, played forward.
	Backward       int // backward waves, played forward.
	ClampedRelease int // waves with the clamped release bit, not applied.
	DataBytes      int // bytes of wave data read.
	DecodedBytes   int // bytes of the float32 samples, 4 per frame.
}

// LoadOptions limits what a patch may allocate.
type LoadOptions struct {
	// MaxBytes caps the decoded samples of the patch, 4 bytes per frame.
	// Zero means 64 MiB.
	MaxBytes int
}

// Patch is a loaded GF1 patch: the first layer of the first instrument.
type Patch struct {
	Name    string // instrument name.
	Samples []synth.SampleData
	// Regions has one region for each run of keys a wave plays on, with
	// Sample indexing Samples. They cover keys 0 to 127 when the patch
	// has any wave.
	Regions []synth.Region
	Info    Info

	waves []wave
	owner [128]int // index into waves for each key.
	runs  []run
}

// run is a range of keys that one wave plays on.
type run struct {
	wave   int
	lo, hi uint8
}

// wave is the converted header of one wave sample.
type wave struct {
	name                  string
	sample                int // index into Patch.Samples.
	lowHz, highHz         float64
	lowKey, highKey       float64 // fractional key numbers.
	frames                int
	rootKey               uint8
	tune                  float64
	pivot                 float64 // cents added to tune unless the key is pinned to the root.
	scale                 float64
	pan                   float64
	loop                  bool
	loopStart, loopEnd    int
	envelope              bool
	vol                   synth.DAHDSR
	peakDB                float64
	tremolo, vibrato      synth.LFO
	tremoloDB, vibratoCts float64
}

// LoadPatch reads a patch file.
func LoadPatch(r io.Reader) (*Patch, error) {
	return LoadPatchWithOptions(r, LoadOptions{})
}

// LoadPatchWithOptions reads a patch file within the limits of opts.
func LoadPatchWithOptions(r io.Reader, opts LoadOptions) (*Patch, error) {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultMaxBytes
	}
	p := &Patch{}
	var hdr [headerSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, ioErr(err, "header")
	}
	switch string(hdr[:11]) {
	case "GF1PATCH110":
		p.Info.Version = 110
	case "GF1PATCH100":
		p.Info.Version = 100
	default:
		return nil, errf("not a GF1 patch")
	}
	if string(hdr[12:21]) != "ID#000002" {
		return nil, errf("not a GF1 patch: bad ID")
	}
	p.Info.Description = cstring(hdr[22:82])
	p.Info.Instruments = int(hdr[82])

	var ih [instHeaderSize]byte
	if _, err := io.ReadFull(r, ih[:]); err != nil {
		return nil, ioErr(err, "instrument header")
	}
	p.Name = cstring(ih[2:18])
	p.Info.Layers = int(ih[22])
	if p.Info.Instruments == 0 || p.Info.Layers == 0 {
		return nil, errf("patch has no instrument or layer")
	}
	var lh [layerSize]byte
	if _, err := io.ReadFull(r, lh[:]); err != nil {
		return nil, ioErr(err, "layer header")
	}
	n := int(lh[6])
	if n == 0 {
		return nil, errf("layer has no wave samples")
	}

	budget := opts.MaxBytes
	for i := range n {
		var wh [waveSize]byte
		if _, err := io.ReadFull(r, wh[:]); err != nil {
			return nil, ioErr(err, "wave header")
		}
		p.Info.Waves++
		size := int(binary.LittleEndian.Uint32(wh[8:]))
		bps := 1
		if wh[55]&mode16Bit != 0 {
			bps = 2
		}
		// The budget is in decoded bytes: 4 for every frame.
		if size/bps*4 > budget {
			return nil, errf("wave data of %d bytes decodes past the limit of %d bytes", size, budget)
		}
		var buf bytes.Buffer
		got, err := io.CopyN(&buf, r, int64(size))
		if err != nil {
			if i != n-1 || (!errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF)) {
				return nil, ioErr(err, "wave data")
			}
			p.Info.Truncated = 1
		}
		budget -= int(got) / bps * 4
		p.Info.DataBytes += int(got)
		p.Info.DecodedBytes += int(got) / bps * 4
		p.addWave(&wh, buf.Bytes())
	}
	if len(p.waves) == 0 {
		return nil, errf("patch has no wave data")
	}
	p.assign()
	return p, nil
}

func cstring(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return strings.TrimRight(string(b), " ")
}

// addWave converts one wave sample.
func (p *Patch) addWave(h *[waveSize]byte, raw []byte) {
	le := binary.LittleEndian
	modes := h[55]
	bps := 1
	if modes&mode16Bit != 0 {
		bps = 2
	}
	frames := len(raw) / bps
	if frames == 0 {
		p.Info.SkippedEmpty++
		return
	}
	data := make([]float32, frames)
	switch {
	case bps == 1 && modes&modeUnsigned == 0:
		for i := range data {
			data[i] = float32(int8(raw[i])) / 128
		}
	case bps == 1:
		for i := range data {
			data[i] = float32(int(raw[i])-128) / 128
		}
	case modes&modeUnsigned == 0:
		for i := range data {
			data[i] = float32(int16(le.Uint16(raw[2*i:]))) / 32768
		}
	default:
		for i := range data {
			data[i] = float32(int(le.Uint16(raw[2*i:]))-32768) / 32768
		}
	}
	rate := int(le.Uint16(h[20:]))
	if rate == 0 {
		rate = defaultRate
	}
	w := wave{
		name:   cstring(h[:7]),
		sample: len(p.Samples),
		frames: frames,
		lowHz:  float64(le.Uint32(h[22:])) / 1000,
		highHz: float64(le.Uint32(h[26:])) / 1000,
		pan:    (math.Min(float64(h[36]), 15) - 7.5) / 7.5,
		scale:  float64(le.Uint16(h[58:])) / 1024 * 100,
	}
	if w.highHz < w.lowHz {
		w.lowHz, w.highHz = w.highHz, w.lowHz
	}
	w.lowKey, w.highKey = fracKey(w.lowHz), fracKey(w.highHz)

	rootHz := float64(le.Uint32(h[30:])) / 1000
	rootKey := 60.0
	if rootHz > 0 {
		rootKey = fracKey(rootHz)
	} else {
		p.Info.InvalidRoot++
	}
	rk := math.Min(math.Max(math.Round(rootKey), 0), 127)
	w.rootKey = uint8(rk)
	w.tune = (rk - rootKey) * 100
	if sf := int(int16(le.Uint16(h[56:]))); sf >= 0 && sf <= 127 && w.scale != 100 {
		// The pitch is unscaled at the scale key: move the pivot there.
		w.pivot = (float64(sf) - rk) * (100 - w.scale)
	}

	if modes&modeLoop != 0 {
		fr := h[7]
		start := loopFrame(le.Uint32(h[12:]), fr&15, bps)
		end := loopFrame(le.Uint32(h[16:]), fr>>4, bps)
		end = min(end, frames)
		if start >= 0 && start < end {
			w.loop, w.loopStart, w.loopEnd = true, start, end
		} else {
			p.Info.InvalidLoops++
		}
	}
	if modes&modeBidi != 0 {
		p.Info.Bidirectional++
	}
	if modes&modeBackward != 0 {
		p.Info.Backward++
	}
	if modes&modeClampedRl != 0 {
		p.Info.ClampedRelease++
	}

	w.envelope = modes&modeEnvelope != 0
	w.vol, w.peakDB = convertEnvelope(h[37:43], h[43:49], modes&modeSustain != 0, w.envelope)

	w.tremolo, w.tremoloDB = convertLFO(h[49], h[50], h[51], func(d float64) float64 {
		return 20 * math.Log10(1+d/256)
	})
	w.vibrato, w.vibratoCts = convertLFO(h[52], h[53], h[54], func(d float64) float64 {
		return d / 255 * 100
	})

	p.Samples = append(p.Samples, synth.SampleData{Name: w.name, Data: data, RateHz: rate})
	p.waves = append(p.waves, w)
}

// loopFrame converts a loop position in bytes with a fraction in sixteenths
// of a frame to a frame, rounding to the nearest.
func loopFrame(bytes uint32, frac uint8, bps int) int {
	f := int(bytes / uint32(bps))
	if frac >= 8 {
		f++
	}
	return f
}

// fracKey is the fractional key number of a frequency in Hz.
func fracKey(hz float64) float64 { return 69 + 12*math.Log2(hz/440) }

func keyHz(k int) float64 { return 440 * math.Pow(2, float64(k-69)/12) }

// convertLFO converts the sweep, rate and depth bytes of a vibrato or tremolo.
func convertLFO(sweep, rate, depth byte, amount func(float64) float64) (synth.LFO, float64) {
	if rate == 0 || depth == 0 {
		return synth.LFO{}, 0
	}
	return synth.LFO{Delay: float64(sweep) / lfoUnit, Frequency: float64(rate) / lfoUnit}, amount(float64(depth))
}

// stepsPerSecond is the speed of an envelope rate byte in offset steps.
func stepsPerSecond(rate byte) float64 {
	n := float64(rate & 63)
	if n == 0 {
		n = 1
	}
	return n * updateRate / (16 * math.Pow(8, float64(rate>>6)))
}

func segmentTime(from, to float64, rate byte) float64 {
	return math.Abs(to-from) / stepsPerSecond(rate)
}

// convertEnvelope maps the six GF1 envelope points to the engine envelope
// and the attenuation of its peak in dB.
func convertEnvelope(rates, offs []byte, sustain, on bool) (synth.DAHDSR, float64) {
	if !on {
		return synth.DAHDSR{Release: flatRelease}, 0
	}
	level := func(i int) float64 { return float64(offs[i]) }
	last := 2 // the point where the held or decaying part ends.
	if !sustain {
		last = 5
	}
	// Walk the path from silence through the points up to last, noting
	// when the highest level is first reached.
	peak := 0.0
	for i := 0; i <= last; i++ {
		peak = math.Max(peak, level(i))
	}
	var attack, decay float64
	prev, reached := 0.0, false
	for i := 0; i <= last; i++ {
		t := segmentTime(prev, level(i), rates[i])
		if reached {
			decay += t
		} else {
			attack += t
			if level(i) == peak {
				reached = true
			}
		}
		prev = level(i)
	}
	env := synth.DAHDSR{Attack: attack}
	fall := (peak - level(last)) * dBPerStep
	if fall > 0 {
		env.Sustain = math.Min(fall, 100)
		env.Decay = decay * 100 / fall
	}
	// The release walks from point 3 down through points 4 to 6.
	prev = level(2)
	var rel float64
	for i := 3; i < 6; i++ {
		rel += segmentTime(prev, level(i), rates[i])
		prev = level(i)
	}
	drop := (level(2) - level(5)) * dBPerStep
	if drop > 0 {
		env.Release = math.Max(rel*100/drop, minRelease)
	} else {
		env.Release = minRelease
	}
	return env, (255 - peak) * dBPerStep
}

// assign picks the wave of every key and builds the regions.
func (p *Patch) assign() {
	if len(p.waves) == 0 {
		return
	}
	reached := make([]bool, len(p.waves))
	for k := range 128 {
		hz := keyHz(k)
		best, dist := 0, math.Inf(1)
		for i := range p.waves {
			w := &p.waves[i]
			if hz >= w.lowHz-0.001 && hz <= w.highHz+0.001 {
				best = i
				break
			}
			d := math.Max(w.lowKey-float64(k), float64(k)-w.highKey)
			if d < dist {
				best, dist = i, d
			}
		}
		p.owner[k] = best
		reached[best] = true
	}
	for i := range reached {
		if !reached[i] {
			p.Info.Unreachable++
		}
	}
	for k := 0; k < 128; {
		j := k
		for j+1 < 128 && p.owner[j+1] == p.owner[k] {
			j++
		}
		p.runs = append(p.runs, run{p.owner[k], uint8(k), uint8(j)})
		p.Regions = append(p.Regions, p.region(p.owner[k], uint8(k), uint8(j), regionOptions{}))
		k = j + 1
	}
}

// regionOptions are the per instrument settings of a configuration file.
type regionOptions struct {
	attenuation float64 // dB, at least 0.
	pan         *float64
	stripLoop   bool
	stripEnv    bool
	stripTail   bool
	fixedKey    int // the key played, when hasFixedKey.
	hasFixedKey bool
	recorded    bool // the fixed key is the root key: play the recording as it is.
}

// region builds the region of wave wi for keys lo to hi.
func (p *Patch) region(wi int, lo, hi uint8, o regionOptions) synth.Region {
	w := &p.waves[wi]
	r := synth.Region{
		KeyLo: lo, KeyHi: hi, VelHi: 127,
		Sample:  w.sample,
		RootKey: w.rootKey, Tune: w.tune + w.pivot, ScaleTuning: w.scale,
		FixedKey: -1, FixedVelocity: -1,
		End:         w.frames,
		Attenuation: o.attenuation,
		Pan:         w.pan,
	}
	if o.pan != nil {
		r.Pan = *o.pan
	}
	if o.hasFixedKey {
		r.FixedKey = o.fixedKey
		if o.recorded {
			// Pinned to the recorded pitch: no pivot shift.
			r.Tune = w.tune
		}
	}
	if w.loop && !o.stripLoop {
		r.Loop, r.LoopStart, r.LoopEnd = synth.RegionLoopContinuous, w.loopStart, w.loopEnd
		if o.stripTail {
			r.End = w.loopEnd
		}
	}
	if w.envelope && !o.stripEnv {
		r.VolumeEnvelope = w.vol
		r.Attenuation += w.peakDB
	} else {
		r.VolumeEnvelope = synth.DAHDSR{Release: flatRelease}
	}
	r.ModulationLFO, r.ModLFOToVolume = w.tremolo, w.tremoloDB
	r.VibratoLFO, r.VibLFOToPitch = w.vibrato, w.vibratoCts
	return r
}
