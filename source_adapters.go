package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
)

type encodingSource[To, From Sample] struct {
	input  sourceRead[From]
	format Format
	pcm    pcmConversion
}

// ConvertSource presents source in encoding, keeping its sample rate and
// layout. Matching encodings and sample types return the validated source
// directly. The caller owns source and must read or seek it through the
// adapter while it is in use.
//
// Conversion centers unsigned PCM at its midpoint and scales integer PCM
// according to its valid bit depth. Integer output rounds to nearest, with
// ties away from zero, saturates to the valid range, and represents NaN as
// silence. Floating-point output is unclipped and keeps nonfinite values.
func ConvertSource[To, From Sample](source Source[From], encoding Encoding) (Source[To], error) {
	if source == nil {
		return nil, errors.New("audio: PCM conversion requires a source")
	}
	format := source.PCMFormat().Clone()
	if err := ValidateFormat[From](format); err != nil {
		return nil, err
	}
	input := format.Encoding
	format.Encoding = encoding
	if err := ValidateFormat[To](format); err != nil {
		return nil, err
	}
	if source, ok := any(source).(Source[To]); ok && input == encoding {
		return source, nil
	}

	adapter := &encodingSource[To, From]{
		input:  newSourceRead(source, len(format.Layout)),
		format: format,
		pcm:    newPCMConversion(input, encoding),
	}
	seeker, _ := source.(FrameSeeker)
	return preserveSourceCapabilities(adapter, source, seeker), nil
}

func (s *encodingSource[To, From]) PCMFormat() Format { return s.format.Clone() }

func (s *encodingSource[To, From]) ReadFrames(dst Buffer[To]) (int, error) {
	return s.readFrames(dst, s.input.source.ReadFrames)
}

func (s *encodingSource[To, From]) readFramesContext(ctx context.Context, dst Buffer[To]) (int, error) {
	return s.readFrames(dst, func(buffer Buffer[From]) (int, error) {
		return readSource(ctx, s.input.source, buffer)
	})
}

func (s *encodingSource[To, From]) readFrames(dst Buffer[To], readFrames func(Buffer[From]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: PCM conversion buffer has wrong channel count", ErrFormat)
	}
	n, err := s.input.read(dst.Frames(), readFrames)
	if n > 0 {
		for ch, plane := range dst {
			copyPCM[To, From](plane[:n], s.input.planes[ch][:n], s.pcm)
		}
	}
	return n, err
}

type pcmConversion struct {
	input, output             Encoding
	inputCenter               float64
	scale                     float64
	outputScale, outputCenter float64
}

func newPCMConversion(input, output Encoding) pcmConversion {
	inputCenter, inputScale := pcmLevel(input)
	outputCenter, outputScale := pcmLevel(output)
	return pcmConversion{
		input:        input,
		output:       output,
		inputCenter:  inputCenter,
		scale:        outputScale / inputScale,
		outputScale:  outputScale,
		outputCenter: outputCenter,
	}
}

func (c pcmConversion) scaleSample(value float64) float64 {
	return (value - c.inputCenter) * c.scale
}

// Stored is normally From. Native decoder blocks store unsigned codes in
// int32 planes, so their converter uses From=uint32 and Stored=int32.
func copyPCM[To, From, Stored Sample](dst []To, src []Stored, c pcmConversion) {
	switch {
	case c.input == c.output:
		if same, ok := any(src).([]To); ok {
			copy(dst, same)
			return
		}
		for i, sample := range src {
			dst[i] = To(From(sample))
		}
	case c.output.Kind == FloatPCM && c.input.Kind == FloatPCM:
		for i, sample := range src {
			dst[i] = To(sample)
		}
	case c.output.Kind == FloatPCM && c.input.Kind == SignedPCM:
		for i, sample := range src {
			dst[i] = To(float64(From(sample)) * c.scale)
		}
	case c.output.Kind == FloatPCM:
		for i, sample := range src {
			dst[i] = To(c.scaleSample(float64(From(sample))))
		}
	case c.input.Kind == FloatPCM:
		for i, sample := range src {
			dst[i] = To(roundPCM(float64(sample)*c.scale, c.outputScale, c.outputCenter))
		}
	default:
		for i, sample := range src {
			value := c.scaleSample(float64(From(sample)))
			dst[i] = To(roundPCM(value, c.outputScale, c.outputCenter))
		}
	}
}

// RoundPCM maps a normalized sample, nominally -1 to 1, to its integer PCM
// code for encoding. It scales value by 2^(Bits-1), rounds to nearest with
// ties away from zero, saturates to the code range and adds the midpoint
// offset of unsigned PCM. NaN maps to silence: 0 for signed PCM and the
// midpoint 2^(Bits-1) for unsigned PCM. The result is a whole number that
// converts exactly to a [Sample] type of at least Bits bits.
//
// A [FloatPCM] encoding uses a scale of 1 and no offset, so the result is
// -1 for values of -0.5 or less and 0 otherwise. Floating-point samples need
// no rounding; pass them through instead of calling RoundPCM.
func RoundPCM(value float64, encoding Encoding) float64 {
	return NewPCMRounder(encoding).Round(value)
}

// PCMRounder applies [RoundPCM] for one encoding. It holds the level and
// offset that RoundPCM derives from the encoding on every call, so a sample
// loop builds it once. The zero value is not usable; call [NewPCMRounder].
type PCMRounder struct {
	scale, center float64
}

// NewPCMRounder returns the rounder for encoding. A [FloatPCM] encoding gets
// the level 1 and no offset, as in RoundPCM.
func NewPCMRounder(encoding Encoding) PCMRounder {
	center, scale := pcmLevel(encoding)
	return PCMRounder{scale: scale, center: center}
}

// Round returns RoundPCM(value, encoding) for the rounder's encoding.
func (r PCMRounder) Round(value float64) float64 {
	return roundPCM(value*r.scale, r.scale, r.center)
}

func pcmLevel(encoding Encoding) (center, scale float64) {
	// The exponent bits give 2^(Bits-1) without a branch, which keeps
	// RoundPCM inlinable. Float PCM uses Bits 1.
	bits := encoding.Bits
	if encoding.Kind == FloatPCM {
		bits = 1
	}
	scale = math.Float64frombits(uint64(1022+bits) << 52)
	if encoding.Kind == UnsignedPCM {
		center = scale
	}
	return center, scale
}

// roundPCM rounds a scaled sample to its integer code, saturates it and
// encodes NaN as silence. Exact ties round half away from zero (tag C: the
// user's choice of 2026-12-08; reference converters split between away from
// zero, half up and floor, and no standard settles it).
func roundPCM(value, scale, center float64) float64 {
	if math.IsNaN(value) {
		return center
	}
	return min(max(math.Round(value), -scale), scale-1) + center
}

type channelSource[T Sample] struct {
	input  sourceRead[T]
	format Format
	matrix [][]channelTerm
	acc    []float64 // Sums for rows of more than four terms.
	// direct holds, for each input channel, the output row it is read into
	// without a copy, or -1. routed marks those rows.
	direct        []int
	routed        []bool
	center, scale float64
}

type channelTerm struct {
	channel int
	gain    float64
}

// MapChannels presents source with the requested output layout and the same
// rate and encoding. Matrix rows correspond to output planes and columns to
// input planes, in their respective layout orders. Each output sample is the
// sum of its connected input samples multiplied by their gains. A zero gain
// disconnects that input, including any nonfinite samples it carries.
//
// Gains must be finite. Integer inputs are centered about their silence code;
// results round to nearest with ties away from zero, saturate, and encode NaN
// as silence. Floating-point mixes follow IEEE arithmetic without clipping.
//
// The caller owns source and must read or seek it through the adapter while
// it is in use. An identity map returns the validated source directly.
// Other maps retain their own copy of the layout and gains.
func MapChannels[T Sample](source Source[T], output Layout, matrix [][]float64) (Source[T], error) {
	if source == nil {
		return nil, errors.New("audio: PCM channel mapping requires a source")
	}
	format := source.PCMFormat()
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	inputChannels := len(format.Layout)
	identity := slices.Equal(format.Layout, output)
	format.Layout = output
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if len(matrix) != len(output) {
		return nil, fmt.Errorf("%w: channel matrix needs %d rows", ErrFormat, len(output))
	}
	terms := make([][]channelTerm, len(matrix))
	for row, gains := range matrix {
		if len(gains) != inputChannels {
			return nil, fmt.Errorf("%w: channel matrix row %d needs %d gains", ErrFormat, row, inputChannels)
		}
		for col, gain := range gains {
			if math.IsNaN(gain) || math.IsInf(gain, 0) {
				return nil, fmt.Errorf("%w: channel matrix gain [%d][%d] must be finite", ErrFormat, row, col)
			}
			if gain != 0 {
				terms[row] = append(terms[row], channelTerm{
					channel: col,
					gain:    gain,
				})
			}
		}
		identity = identity && len(terms[row]) == 1 && terms[row][0] == (channelTerm{
			row,
			1,
		})
	}
	if identity {
		return source, nil
	}

	center, scale := pcmLevel(format.Encoding)
	adapter := &channelSource[T]{
		input:  newSourceRead(source, inputChannels),
		format: format.Clone(),
		matrix: terms,
		center: center,
		scale:  scale,
	}
	for _, row := range terms {
		if len(row) > 4 {
			adapter.acc = make([]float64, adapter.input.stride)
			break
		}
	}
	adapter.direct, adapter.routed = directRoutes(terms, inputChannels)
	seeker, _ := source.(FrameSeeker)
	return preserveSourceCapabilities(adapter, source, seeker), nil
}

// directRoutes finds the input channels that only feed one output row at
// gain 1 and nothing else. The source reads those channels straight into
// that row of the destination buffer.
func directRoutes(terms [][]channelTerm, inputChannels int) (direct []int, routed []bool) {
	uses := make([]int, inputChannels)
	for _, row := range terms {
		for _, term := range row {
			uses[term.channel]++
		}
	}
	direct = make([]int, inputChannels)
	for ch := range direct {
		direct[ch] = -1
	}
	routed = make([]bool, len(terms))
	for row, rowTerms := range terms {
		if len(rowTerms) == 1 && rowTerms[0].gain == 1 && uses[rowTerms[0].channel] == 1 {
			direct[rowTerms[0].channel] = row
			routed[row] = true
		}
	}
	return direct, routed
}

func (s *channelSource[T]) PCMFormat() Format { return s.format.Clone() }

func (s *channelSource[T]) ReadFrames(dst Buffer[T]) (int, error) {
	return s.readFrames(dst, s.input.source.ReadFrames)
}

func (s *channelSource[T]) readFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	return s.readFrames(dst, func(buffer Buffer[T]) (int, error) {
		return readSource(ctx, s.input.source, buffer)
	})
}

func (s *channelSource[T]) readFrames(dst Buffer[T], readFrames func(Buffer[T]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: PCM channel mapping buffer has wrong channel count", ErrFormat)
	}
	if dst.Frames() == 0 {
		return 0, nil
	}
	frames := s.input.slice(dst.Frames())
	for ch, row := range s.direct {
		if row >= 0 {
			s.input.planes[ch] = dst[row][:frames:frames]
		}
	}
	n, err := s.input.readPlanes(frames, readFrames)
	if n > 0 {
		for row, plane := range dst {
			if !s.routed[row] {
				s.mix(plane[:n], s.matrix[row])
			}
		}
	}
	return n, err
}

// mix writes the sum of terms into dst. Vector kernels handle float32 and
// signed int32 rows in blocks of eight samples where the CPU has them. Rows
// of up to four terms run in one pass with the input planes held in locals;
// longer rows accumulate in acc.
// Every path rounds each product to float64 and adds them in term order from
// zero, which keeps the compiler from fusing multiply and add. The samples
// are the same on every architecture and for every row length.
func (s *channelSource[T]) mix(dst []T, terms []channelTerm) {
	switch {
	case len(terms) == 0 && s.center == 0:
		clear(dst)
	case len(terms) == 0:
		silence := T(s.center)
		for i := range dst {
			dst[i] = silence
		}
	case len(terms) == 1 && terms[0].gain == 1:
		copy(dst, s.input.planes[terms[0].channel])
	case s.format.Encoding.Kind == FloatPCM:
		done := mixFloatVector(dst, &s.input, terms)
		mixFloat(dst[done:], s.input.planes, terms, s.acc, done)
	case s.center == 0:
		done := mixSignedVector(dst, &s.input, terms, s.scale)
		mixSigned(dst[done:], s.input.planes, terms, s.acc, done, s.scale)
	default:
		mixInteger(dst, s.input.planes, terms, s.acc, 0, s.center, s.scale)
	}
}

func mixFloat[T Sample](dst []T, planes Buffer[T], terms []channelTerm, acc []float64, off int) {
	n := len(dst)
	switch len(terms) {
	case 1:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			dst[i] = T(sum)
		}
	case 2:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			dst[i] = T(sum)
		}
	case 3:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			sum += float64(float64(c[i]) * gc)
			dst[i] = T(sum)
		}
	case 4:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		d, gd := planes[terms[3].channel][off:off+n], terms[3].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			sum += float64(float64(c[i]) * gc)
			sum += float64(float64(d[i]) * gd)
			dst[i] = T(sum)
		}
	default:
		// Sum the first four terms in one pass, add the middle terms, and
		// add the last term while writing the samples.
		acc = acc[:n]
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		d, gd := planes[terms[3].channel][off:off+n], terms[3].gain
		for i := range acc {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			sum += float64(float64(c[i]) * gc)
			sum += float64(float64(d[i]) * gd)
			acc[i] = sum
		}
		last := len(terms) - 1
		for _, term := range terms[4:last] {
			p, g := planes[term.channel][off:off+n], term.gain
			for i := range acc {
				acc[i] += float64(float64(p[i]) * g)
			}
		}
		z, gz := planes[terms[last].channel][off:off+n], terms[last].gain
		for i := range dst {
			sum := acc[i]
			sum += float64(float64(z[i]) * gz)
			dst[i] = T(sum)
		}
	}
}

func mixInteger[T Sample](dst []T, planes Buffer[T], terms []channelTerm, acc []float64, off int, center, scale float64) {
	offset := int64(center)
	n := len(dst)
	switch len(terms) {
	case 1:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		for i := range dst {
			var sum float64
			sum += float64((float64(a[i]) - center) * ga)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	case 2:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		for i := range dst {
			var sum float64
			sum += float64((float64(a[i]) - center) * ga)
			sum += float64((float64(b[i]) - center) * gb)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	case 3:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		for i := range dst {
			var sum float64
			sum += float64((float64(a[i]) - center) * ga)
			sum += float64((float64(b[i]) - center) * gb)
			sum += float64((float64(c[i]) - center) * gc)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	case 4:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		d, gd := planes[terms[3].channel][off:off+n], terms[3].gain
		for i := range dst {
			var sum float64
			sum += float64((float64(a[i]) - center) * ga)
			sum += float64((float64(b[i]) - center) * gb)
			sum += float64((float64(c[i]) - center) * gc)
			sum += float64((float64(d[i]) - center) * gd)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	default:
		// Sum the first four terms in one pass, add the middle terms, and
		// add the last term while writing the samples.
		acc = acc[:n]
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		d, gd := planes[terms[3].channel][off:off+n], terms[3].gain
		for i := range acc {
			var sum float64
			sum += float64((float64(a[i]) - center) * ga)
			sum += float64((float64(b[i]) - center) * gb)
			sum += float64((float64(c[i]) - center) * gc)
			sum += float64((float64(d[i]) - center) * gd)
			acc[i] = sum
		}
		last := len(terms) - 1
		for _, term := range terms[4:last] {
			p, g := planes[term.channel][off:off+n], term.gain
			for i := range acc {
				acc[i] += float64((float64(p[i]) - center) * g)
			}
		}
		z, gz := planes[terms[last].channel][off:off+n], terms[last].gain
		for i := range dst {
			sum := acc[i]
			sum += float64((float64(z[i]) - center) * gz)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	}
}

// mixSigned is mixInteger for a zero center, without the subtraction.
func mixSigned[T Sample](dst []T, planes Buffer[T], terms []channelTerm, acc []float64, off int, scale float64) {
	const center = 0
	offset := int64(center)
	n := len(dst)
	switch len(terms) {
	case 1:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	case 2:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	case 3:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			sum += float64(float64(c[i]) * gc)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	case 4:
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		d, gd := planes[terms[3].channel][off:off+n], terms[3].gain
		for i := range dst {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			sum += float64(float64(c[i]) * gc)
			sum += float64(float64(d[i]) * gd)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	default:
		// Sum the first four terms in one pass, add the middle terms, and
		// add the last term while writing the samples.
		acc = acc[:n]
		a, ga := planes[terms[0].channel][off:off+n], terms[0].gain
		b, gb := planes[terms[1].channel][off:off+n], terms[1].gain
		c, gc := planes[terms[2].channel][off:off+n], terms[2].gain
		d, gd := planes[terms[3].channel][off:off+n], terms[3].gain
		for i := range acc {
			var sum float64
			sum += float64(float64(a[i]) * ga)
			sum += float64(float64(b[i]) * gb)
			sum += float64(float64(c[i]) * gc)
			sum += float64(float64(d[i]) * gd)
			acc[i] = sum
		}
		last := len(terms) - 1
		for _, term := range terms[4:last] {
			p, g := planes[term.channel][off:off+n], term.gain
			for i := range acc {
				acc[i] += float64(float64(p[i]) * g)
			}
		}
		z, gz := planes[terms[last].channel][off:off+n], terms[last].gain
		for i := range dst {
			sum := acc[i]
			sum += float64(float64(z[i]) * gz)
			dst[i] = T(clampPCM(sum, scale) + offset)
		}
	}
}

type sourceRead[T Sample] struct {
	source Source[T]
	planes Buffer[T]
	data   []T
	stride int
}

func newSourceRead[T Sample](source Source[T], channels int) sourceRead[T] {
	const blockFrames = 1024
	const blockSamples = 8192
	frames := max(1, min(blockFrames, blockSamples/channels))
	return sourceRead[T]{
		source: source,
		planes: make(Buffer[T], channels),
		data:   make([]T, channels*frames),
		stride: frames,
	}
}

func (r *sourceRead[T]) read(frames int, readFrames func(Buffer[T]) (int, error)) (int, error) {
	if frames == 0 {
		return 0, nil
	}
	return r.readPlanes(r.slice(frames), readFrames)
}

// slice points the planes at the first frames of the block, up to its
// stride, and returns that frame count.
func (r *sourceRead[T]) slice(frames int) int {
	frames = min(frames, r.stride)
	for ch := range r.planes {
		start := ch * r.stride
		r.planes[ch] = r.data[start : start+frames : start+frames]
	}
	return frames
}

// readPlanes reads up to frames frames into the planes.
func (r *sourceRead[T]) readPlanes(frames int, readFrames func(Buffer[T]) (int, error)) (int, error) {
	n, err := readFrames(r.planes)
	if n < 0 || n > frames {
		return 0, errors.New("audio: invalid PCM source frame count")
	}
	return n, err
}

func readSource[T Sample](ctx context.Context, source Source[T], dst Buffer[T]) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if source, ok := source.(ContextSource[T]); ok {
		return source.ReadFramesContext(ctx, dst)
	}
	return source.ReadFrames(dst)
}

type sourceAdapter[T Sample] interface {
	Source[T]
	readFramesContext(context.Context, Buffer[T]) (int, error)
}

type contextAdapter[T Sample] struct {
	sourceAdapter[T]
}

func (s contextAdapter[T]) ReadFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, ErrNilContext
	}
	return s.readFramesContext(ctx, dst)
}

func preserveSourceCapabilities[T, U Sample](adapted sourceAdapter[T], upstream Source[U], seeker FrameSeeker) Source[T] {
	duration, reports := upstream.(DurationSource)
	seeks := seeker != nil
	if _, contextual := upstream.(ContextSource[U]); contextual {
		contextual := contextAdapter[T]{adapted}
		switch {
		case seeks && reports:
			return struct {
				ContextSource[T]
				FrameSeeker
				DurationSource
			}{
				contextual,
				seeker,
				duration,
			}
		case seeks:
			return struct {
				ContextSource[T]
				FrameSeeker
			}{
				contextual,
				seeker,
			}
		case reports:
			return struct {
				ContextSource[T]
				DurationSource
			}{
				contextual,
				duration,
			}
		default:
			return contextual
		}
	}
	switch {
	case seeks && reports:
		return struct {
			Source[T]
			FrameSeeker
			DurationSource
		}{
			adapted,
			seeker,
			duration,
		}
	case seeks:
		return struct {
			Source[T]
			FrameSeeker
		}{
			adapted,
			seeker,
		}
	case reports:
		return struct {
			Source[T]
			DurationSource
		}{
			adapted,
			duration,
		}
	default:
		return adapted
	}
}

// ConvertBlock converts the planes of a decoded block to T and returns them
// in dst, reusing dst's planes when their capacity allows. A nil dst is fine.
// The result has one plane per channel of src and as many frames as the
// shortest plane.
//
// from is the block's native encoding. Blocks of int32 hold signed codes, or
// unsigned codes when from is unsigned. Float blocks must match from's width.
// Conversion follows [ConvertSource]. When from equals to and src is already
// a Buffer[T], the result is src itself and dst is left alone, so the caller
// must treat it as borrowed.
func ConvertBlock[T Sample](dst Buffer[T], src Block, from, to Encoding) (Buffer[T], error) {
	if src == nil {
		return nil, fmt.Errorf("%w: missing block", ErrFormat)
	}
	if err := validateEncoding[T](to); err != nil {
		return nil, err
	}
	if from == to {
		if same, ok := src.(Buffer[T]); ok {
			return same, nil
		}
	}
	conversion := newPCMConversion(from, to)
	switch block := src.(type) {
	case Buffer[float32]:
		if from != (Encoding{Kind: FloatPCM, Bits: 32}) {
			return nil, fmt.Errorf("%w: float32 block with encoding %+v", ErrFormat, from)
		}
		return convertPlanes[T, float32](dst, block, conversion), nil
	case Buffer[float64]:
		if from != (Encoding{Kind: FloatPCM, Bits: 64}) {
			return nil, fmt.Errorf("%w: float64 block with encoding %+v", ErrFormat, from)
		}
		return convertPlanes[T, float64](dst, block, conversion), nil
	case Buffer[int32]:
		switch from.Kind {
		case SignedPCM:
			if err := validateEncoding[int32](from); err != nil {
				return nil, err
			}
			return convertPlanes[T, int32](dst, block, conversion), nil
		case UnsignedPCM:
			if err := validateEncoding[uint32](from); err != nil {
				return nil, err
			}
			return convertPlanes[T, uint32](dst, block, conversion), nil
		}
		return nil, fmt.Errorf("%w: integer block with encoding %+v", ErrFormat, from)
	default:
		return nil, fmt.Errorf("%w: unsupported block type %T", ErrFormat, src)
	}
}

// convertPlanes converts src, whose planes store Stored and carry values of
// type From, into dst.
func convertPlanes[T, From, Stored Sample](dst Buffer[T], src Buffer[Stored], c pcmConversion) Buffer[T] {
	frames := src.Frames()
	if cap(dst) >= len(src) {
		dst = dst[:len(src)]
	} else {
		grown := make(Buffer[T], len(src))
		copy(grown, dst[:cap(dst)])
		dst = grown
	}
	for ch := range dst {
		if cap(dst[ch]) < frames {
			dst[ch] = make([]T, frames)
		}
		dst[ch] = dst[ch][:frames]
		copyPCM[T, From](dst[ch], src[ch][:frames], c)
	}
	return dst
}
