package dsd

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp"
	"github.com/BeatGlow/audio/media"
)

// DSFLayout returns the channel layout of a DSF channel type, or nil.
func DSFLayout(kind uint32) audio.Layout { return dsfLayout(kind) }

// DFFLayout returns the channel layout of the DSDIFF channel identifiers.
func DFFLayout(ids []string) audio.Layout { return dffLayout(ids) }

// Filter converts packed DSD pushed to it into PCM. Its input is the
// media.DSDSource layout: channel-interleaved bytes, earliest bit in the most
// significant bit. It keeps its filter state between calls, so the input can
// be cut into packets anywhere on a byte boundary.
type Filter struct {
	format   media.DSDFormat
	pcm      audio.Format
	channels int
	inRate   int // One-bit rate.
	family   int // PCM rate of the decimator output.
	frames   int64

	byteCount uint64 // Packed bytes per channel in the stream, or zero if unknown.
	bytePos   uint64 // Packed bytes per channel consumed so far.

	fir        []dsdFIR
	decimator  dsdDecimator
	resampler  *dsp.PlanarResampler
	translated audio.Buffer[float64]
	filtered   audio.Buffer[float64]
	resampled  audio.Buffer[float64]
	view       audio.Buffer[float64]

	// zeroBytes is a run of silent input that follows a seek. It rebuilds the
	// filter's phase when the packets resume later than the filter needs.
	zeroBytes int64
	skipBytes int64 // Input to drop after a seek.
	firBytes  int64 // Input that only primes the byte filter after a seek.

	// The segments of the current Write. The first is lent from the
	// filter's own buffers until the next one overwrites them.
	lent    audio.Buffer[float64]
	lentBox audio.Block // lent, boxed once: the planes change in place.
	accView audio.Buffer[float64]
	accBox  audio.Block
	hasLent bool
	acc     audio.Buffer[float64]
	nacc    int
	segs    int
}

// NewFilter prepares a filter for a stream of the given format, producing
// PCM at pcmRate, or the family rate of 88.2 or 96 kHz when pcmRate is zero.
// The format's SampleCount, when positive, gives the stream length and the
// last byte's unused bits are replaced by silence.
func NewFilter(format media.DSDFormat, pcmRate int) (*Filter, error) {
	if _, err := dsdByteSize(format); err != nil {
		return nil, err
	}
	family := 88200
	if format.RateHz%48000 == 0 {
		family = 96000
	}
	if pcmRate == 0 {
		pcmRate = family
	}
	if pcmRate > dsdMaxPCMRate || pcmRate < 0 {
		return nil, fmt.Errorf("%w: DSD PCM output at %d Hz", audio.ErrUnsupportedSampleRate, pcmRate)
	}
	channels := len(format.Layout)
	const passband = 30000
	decimator, err := newDSDDecimator(format.RateHz/8, family, passband, channels)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedSampleRate, err)
	}
	f := &Filter{
		format: format, channels: channels, inRate: format.RateHz, family: family,
		decimator:  decimator,
		fir:        make([]dsdFIR, channels),
		translated: newDSDPlanes(channels, DSFBlockBytes),
		filtered:   newDSDPlanes(channels, DSFBlockBytes/4+1),
		view:       make(audio.Buffer[float64], channels),
		acc:        make(audio.Buffer[float64], channels),
		pcm: audio.Format{
			RateHz: pcmRate, Layout: append(audio.Layout(nil), format.Layout...),
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
		},
	}
	f.format.Layout = append(audio.Layout(nil), format.Layout...)
	f.lent = make(audio.Buffer[float64], channels)
	f.lentBox = f.lent
	f.accView = make(audio.Buffer[float64], channels)
	f.accBox = f.accView
	if format.SampleCount > 0 {
		f.byteCount = CeilDiv(uint64(format.SampleCount), 8)
		inputRate, outputRate := uint64(format.RateHz), uint64(pcmRate)
		samples := uint64(format.SampleCount)
		f.frames = int64(samples/inputRate*outputRate + CeilDiv(samples%inputRate*outputRate, inputRate))
	}
	if pcmRate != family {
		// At lower output rates, keep the same fraction of Nyquist as the
		// general PCM resampler, including 20 kHz at 44.1 kHz.
		f.resampler, err = dsp.NewPlanarResampler(family, pcmRate, min(passband, pcmRate*200/441), channels)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedSampleRate, err)
		}
		f.resampled = newDSDPlanes(channels, DSFBlockBytes/4)
	}
	f.Reset()
	return f, nil
}

// PCMFormat describes the output: 64-bit float planes in the stream's layout.
func (f *Filter) PCMFormat() audio.Format { return f.pcm.Clone() }

// PreRoll is the number of one-bit samples before a position that the filter
// needs to produce exact output there.
func (f *Filter) PreRoll() int64 {
	bytes := int64(dsdFIRPreroll) + decimatorTaps(f.inRate/8, f.family, 30000) + 64
	if f.resampler != nil {
		step := int64(f.inRate/8)/int64(f.family) + 1
		bytes += step * resamplerTaps(f.family, f.pcm.RateHz, min(30000, f.pcm.RateHz*200/441))
	}
	// Whole blocks, so a seek that lands on a block start has enough.
	return (bytes*8 + DSFBlockBytes*8 - 1) / (DSFBlockBytes * 8) * DSFBlockBytes * 8
}

func decimatorTaps(inputHz, outputHz, passband int) int64 {
	if inputHz == outputHz {
		return 1
	}
	nyquist := float64(outputHz) / 2
	width := math.Ceil(6 * float64(inputHz) / (nyquist - float64(passband)))
	return int64(width) | 1 + 1
}

func resamplerTaps(inputHz, outputHz, passband int) int64 {
	nyquist := float64(min(inputHz, outputHz)) / 2
	width := math.Ceil(6 * float64(inputHz) / (nyquist - float64(passband)))
	return int64(width) | 1 + 1
}

// Reset returns the filter to the start of the stream.
func (f *Filter) Reset() {
	for i := range f.fir {
		f.fir[i].reset(false)
	}
	f.bytePos = 0
	f.zeroBytes, f.skipBytes, f.firBytes = 0, 0, 0
	noop := func(int64) error { return nil }
	if f.resampler != nil {
		_ = f.resampler.SeekFrame(0, noop)
	}
	_ = f.decimator.SeekFrame(0, noop)
}

// SeekTo prepares the filter for input that resumes at a byte of the stream,
// so that its first output is PCM frame frame. Output frames within the
// filter's length of that point are not exact, and a caller starting
// [Filter.PreRoll] samples before the frame it wants gets exact output.
func (f *Filter) SeekTo(frame, firstByte int64) error {
	if frame < 0 || firstByte < 0 {
		return fmt.Errorf("DSD seek to frame %d byte %d", frame, firstByte)
	}
	if frame == 0 && firstByte == 0 {
		f.Reset()
		return nil
	}
	var start int64
	locate := func(frame int64) error {
		return f.decimator.SeekFrame(frame, func(input int64) error { start = input; return nil })
	}
	var err error
	if f.resampler != nil {
		err = f.resampler.SeekFrame(frame, locate)
	} else {
		err = locate(frame)
	}
	if err != nil {
		return err
	}
	for i := range f.fir {
		f.fir[i].reset(false)
	}
	f.bytePos = uint64(firstByte)
	f.zeroBytes, f.skipBytes, f.firBytes = 0, 0, 0
	switch begin := max(start-dsdFIRPreroll, 0); {
	case begin >= firstByte:
		f.skipBytes = begin - firstByte
		f.firBytes = start - begin
	case start >= firstByte:
		f.firBytes = start - firstByte
	default:
		f.zeroBytes = firstByte - start
	}
	return nil
}

// Write filters packed bytes and emits the PCM they complete, as an
// audio.Buffer[float64] that stays valid until the next call.
func (f *Filter) Write(packed []byte, emit func(audio.Block) error) error {
	if len(packed)%f.channels != 0 {
		return fmt.Errorf("%w: DSD packet is not a whole number of channel groups", audio.ErrFormat)
	}
	f.hasLent, f.nacc, f.segs = false, 0, 0
	if f.zeroBytes > 0 {
		zero := f.zeroBytes
		f.zeroBytes = 0
		if err := f.feedZero(zero); err != nil {
			return err
		}
	}
	for len(packed) > 0 {
		count := min(DSFBlockBytes, len(packed)/f.channels)
		chunk := packed[:count*f.channels]
		packed = packed[len(chunk):]
		if f.skipBytes > 0 {
			skip := int(min(f.skipBytes, int64(count)))
			f.skipBytes -= int64(skip)
			f.bytePos += uint64(skip)
			chunk, count = chunk[skip*f.channels:], count-skip
			if count == 0 {
				continue
			}
		}
		if err := f.chunk(chunk, count); err != nil {
			return err
		}
	}
	if f.segs == 0 {
		return nil
	}
	if f.hasLent {
		return emit(f.lentBox)
	}
	for ch := range f.accView {
		f.accView[ch] = f.acc[ch][:f.nacc:f.nacc]
	}
	return emit(f.accBox)
}

// feedZero passes silent input through the decimator.
func (f *Filter) feedZero(n int64) error {
	for n > 0 {
		count := int(min(n, DSFBlockBytes))
		n -= int64(count)
		for ch := range f.view {
			plane := f.translated[ch][:count]
			clear(plane)
			f.view[ch] = plane
		}
		if err := f.decimate(); err != nil {
			return err
		}
	}
	return nil
}

func (f *Filter) chunk(chunk []byte, count int) error {
	skip := 0
	if f.firBytes > 0 {
		skip = int(min(f.firBytes, int64(count)))
		f.firBytes -= int64(skip)
	}
	last := f.byteCount != 0 && f.bytePos+uint64(count) == f.byteCount
	partial := uint64(f.format.SampleCount) % 8
	for ch := range f.fir {
		dst := f.translated[ch][:count]
		body := count
		if last && partial != 0 {
			body--
		}
		f.fir[ch].translate(dst[:body], chunk[ch:], f.channels, false)
		if body < count {
			// The unused low bits of the last byte read as silence.
			mask := byte(0xff << (8 - partial))
			masked := [1]byte{chunk[(count-1)*f.channels+ch]&mask | dsdSilence&^mask}
			f.fir[ch].translate(dst[body:], masked[:], 1, false)
		}
		f.view[ch] = dst[skip:]
	}
	f.bytePos += uint64(count)
	if skip == count {
		return nil
	}
	return f.decimate()
}

// decimate runs f.view through the decimator and the optional resampler.
func (f *Filter) decimate() error {
	f.stash()
	written, _, err := f.decimator.Process(f.filtered, f.view)
	if err != nil {
		return err
	}
	if written == 0 {
		return nil
	}
	if f.resampler == nil {
		f.add(f.filtered, written)
		return nil
	}
	for ch := range f.view {
		f.view[ch] = f.filtered[ch][:written]
	}
	for {
		f.stash()
		n, consumed, err := f.resampler.Process(f.resampled, f.view)
		if err != nil {
			return err
		}
		for ch := range f.view {
			f.view[ch] = f.view[ch][consumed:]
		}
		if n > 0 {
			f.add(f.resampled, n)
		}
		if n < len(f.resampled[0]) || n == 0 {
			return nil
		}
	}
}

// add records n frames of src as the next segment of the current Write.
func (f *Filter) add(src audio.Buffer[float64], n int) {
	f.segs++
	if f.segs == 1 {
		f.lent = f.lentView(src, n)
		f.hasLent = true
		return
	}
	f.append(src, n)
}

func (f *Filter) lentView(src audio.Buffer[float64], n int) audio.Buffer[float64] {
	for ch := range f.lent {
		f.lent[ch] = src[ch][:n:n]
	}
	return f.lent
}

func (f *Filter) append(src audio.Buffer[float64], n int) {
	for ch := range f.acc {
		f.acc[ch] = append(f.acc[ch][:f.nacc], src[ch][:n]...)
	}
	f.nacc += n
}

// stash copies the lent segment before its storage is overwritten.
func (f *Filter) stash() {
	if !f.hasLent {
		return
	}
	f.hasLent = false
	f.nacc = 0
	f.append(f.lent, len(f.lent[0]))
}

// dsdByteSize returns the packed size of a DSD stream in bytes.
func dsdByteSize(format media.DSDFormat) (int64, error) {
	channels := len(format.Layout)
	if format.RateHz <= 0 || uint64(format.RateHz) > math.MaxUint32 ||
		!SupportedRate(uint32(format.RateHz)) || format.SampleCount < 0 ||
		channels < 1 || channels > MaxChannels {
		return 0, fmt.Errorf("%w: invalid DSD format", audio.ErrFormat)
	}
	if err := audio.ValidateFormat[float64](audio.Format{
		RateHz: format.RateHz, Layout: format.Layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
	}); err != nil {
		return 0, err
	}
	size := CeilDiv(uint64(format.SampleCount), 8)
	if size > uint64(math.MaxInt64)/uint64(channels) {
		return 0, fmt.Errorf("%w: packed DSD size overflows", audio.ErrFormat)
	}
	return int64(size) * int64(channels), nil
}
