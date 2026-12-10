package wavpack

import (
	"context"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

const maxGroupSamples = 16 << 20

// PCMInfo describes a PCM stream.
type PCMInfo struct {
	Rate     int
	Layout   audio.Layout
	Encoding audio.Encoding

	// Total is the declared length in frames, or -1.
	Total int64

	// Origin is the sample index of the first frame. It is zero for a whole
	// file.
	Origin int64

	// Hybrid reports that the stream is lossy and a correction stream
	// restores it.
	Hybrid bool

	rateCode uint32
}

// Format returns the PCM format of the stream.
func (i PCMInfo) Format() audio.Format {
	return audio.Format{RateHz: i.Rate, Layout: slices.Clone(i.Layout), Encoding: i.Encoding}
}

// streamHead holds what the first blocks say about the stream.
type streamHead struct {
	first      wavPackHeader
	rate       []byte
	channels   []byte
	identities []byte
}

// readStreamHead reads blocks up to and including the first one that holds
// audio.
func readStreamHead(main io.Reader) (streamHead, wavPackBlock, error) {
	var head streamHead
	for {
		block, err := readWavPackBlock(main)
		if err != nil {
			return head, wavPackBlock{}, err
		}
		if block.flags&wvDSD != 0 {
			return head, wavPackBlock{}, media.ErrUnsupported
		}
		if data := block.meta[wvCustomRate]; data != nil {
			head.rate = data
		}
		if data := block.meta[wvChannels]; data != nil {
			head.channels = data
		}
		if data := block.meta[wvIdentities]; data != nil {
			head.identities = data
		}
		if block.frames != 0 {
			if block.flags&wvStart == 0 {
				return head, wavPackBlock{}, wavPackInvalid("missing initial channel block")
			}
			if len(block.meta[wvResidual]) == 0 {
				return head, wavPackBlock{}, wavPackInvalid("missing main audio bitstream")
			}
			head.first = block.wavPackHeader
			return head, block, nil
		}
	}
}

func (h streamHead) info() (PCMInfo, error) {
	first := h.first
	if first.validBits() < 1 {
		return PCMInfo{}, wavPackInvalid("invalid PCM bit depth")
	}
	var rate int
	if h.rate != nil {
		if rate = wavPackRate(h.rate); rate == 0 {
			return PCMInfo{}, wavPackInvalid("invalid sample rate metadata")
		}
	}
	info := PCMInfo{Total: -1, Hybrid: first.flags&wvHybrid != 0, rateCode: first.flags >> 23 & 15}
	if rate == 0 {
		rate = wavPackRates[info.rateCode]
	}
	if rate == 0 {
		return PCMInfo{}, wavPackInvalid("missing sample rate")
	}
	info.Rate = rate
	if h.channels == nil {
		if first.flags&wvEnd == 0 {
			return PCMInfo{}, wavPackInvalid("missing multichannel layout")
		}
		info.Layout = audio.LayoutFromMask(first.outputChannels(), 0)
	} else {
		channels, mask, err := wavPackChannelInfo(h.channels)
		if err != nil {
			return PCMInfo{}, err
		}
		if info.Layout, err = wavPackLayout(channels, mask, h.identities); err != nil {
			return PCMInfo{}, err
		}
	}
	info.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: first.validBits()}
	if first.flags&wvFloat != 0 {
		info.Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	}
	info.Origin = first.first
	if info.Origin == 0 && first.total >= 0 {
		if first.total < int64(first.frames) {
			return PCMInfo{}, wavPackInvalid("sample count is smaller than the first block")
		}
		info.Total = first.total
	}
	return info, nil
}

// config serializes the head: the first audio block's header, then its
// channel, sample rate and channel identity records in block metadata form.
func (h streamHead) config(raw []byte) []byte {
	out := slices.Clone(raw[:HeaderSize])
	for _, record := range [...]struct {
		id   byte
		data []byte
	}{{wvChannels, h.channels}, {wvCustomRate, h.rate}, {wvIdentities, h.identities}} {
		if record.data == nil {
			continue
		}
		padded := len(record.data) + len(record.data)&1
		id := record.id
		if len(record.data)&1 != 0 {
			id |= 0x40
		}
		if padded > 510 {
			out = append(out, id|0x80, byte(padded&511/2), byte(padded>>9), byte(padded>>17))
		} else {
			out = append(out, id, byte(padded/2))
		}
		out = append(out, record.data...)
		if len(record.data)&1 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// ParseConfig reads the stream description a GroupReader gives as its
// configuration.
func ParseConfig(config []byte) (PCMInfo, error) {
	if len(config) < HeaderSize {
		return PCMInfo{}, io.ErrUnexpectedEOF
	}
	first, err := parseWavPackHeader(config[:HeaderSize])
	if err != nil {
		return PCMInfo{}, err
	}
	if first.flags&wvDSD != 0 {
		return PCMInfo{}, media.ErrUnsupported
	}
	head := streamHead{first: first}
	for rest := config[HeaderSize:]; len(rest) > 0; {
		id, padded, length, err := wavPackMetaHeader(rest)
		if err != nil {
			return PCMInfo{}, err
		}
		size := 2
		if rest[0]&0x80 != 0 {
			size = 4
		}
		if padded > len(rest)-size {
			return PCMInfo{}, io.ErrUnexpectedEOF
		}
		data := rest[size : size+length]
		switch id {
		case wvChannels:
			head.channels = data
		case wvCustomRate:
			head.rate = data
		case wvIdentities:
			head.identities = data
		default:
			return PCMInfo{}, wavPackInvalid("unexpected configuration record")
		}
		rest = rest[size+padded:]
	}
	return head.info()
}

// isCorrection reports whether a block is a correction block: it holds no
// main residual bitstream.
func isCorrection(block wavPackBlock) bool {
	return block.meta[wvResidual] == nil
}

// Group is the blocks of one span of frames, one per channel pair. When a
// correction stream is present, each hybrid block is followed by its
// correction block.
type Group struct {
	Start  int64  // First frame of the span, from the start of the stream.
	Frames int    // Frames in the span.
	Data   []byte // Valid until the next call to the reader.
}

// GroupReader splits a WavPack stream into groups.
type GroupReader struct {
	main, correction io.Reader
	mainStart        int64
	correctionStart  int64
	info             PCMInfo
	config           []byte
	primed           bool // buf holds the first block, header primedHeader.
	primedHeader     wavPackHeader
	next             int64
	buf              []byte
	seekable         bool
}

// NewGroupReader reads the head of a stream. When main implements
// io.Seeker, SeekFrame works from the position main had.
func NewGroupReader(main io.Reader) (*GroupReader, error) {
	g := &GroupReader{main: main}
	if seeker, ok := main.(io.Seeker); ok {
		var err error
		g.mainStart, err = seeker.Seek(0, io.SeekCurrent)
		g.seekable = err == nil
	}
	head, first, err := readStreamHead(main)
	if err != nil {
		return nil, err
	}
	if g.info, err = head.info(); err != nil {
		return nil, err
	}
	g.config = head.config(first.raw)
	g.buf, g.primed, g.primedHeader = first.raw, true, first.wavPackHeader
	return g, nil
}

// SetCorrection adds the correction stream of a hybrid stream, positioned at
// its start, before the first call to Next. SeekFrame then needs it to
// implement io.Seeker as well.
func (g *GroupReader) SetCorrection(correction io.Reader) {
	g.correction = correction
	seeker, ok := correction.(io.Seeker)
	if !ok {
		g.seekable = false
		return
	}
	var err error
	g.correctionStart, err = seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		g.seekable = false
	}
}

// Info describes the stream.
func (g *GroupReader) Info() PCMInfo { return g.info }

// Config is the stream description for ParseConfig.
func (g *GroupReader) Config() []byte { return g.config }

// Seekable reports whether SeekFrame works.
func (g *GroupReader) Seekable() bool { return g.seekable }

// Next reads the next group. It returns io.EOF after the last one.
func (g *GroupReader) Next() (Group, error) {
	if g.info.Total >= 0 && g.next == g.info.Total {
		return Group{}, io.EOF
	}
	// Blocks are read straight into the group buffer; Decode parses and
	// checks them.
	var h wavPackHeader
	if g.primed {
		h, g.primed = g.primedHeader, false
	} else {
		for {
			var err error
			g.buf = g.buf[:0]
			if g.buf, h, err = appendWavPackBlock(g.main, g.buf); err != nil {
				if err == io.EOF && g.info.Total >= 0 {
					err = io.ErrUnexpectedEOF
				}
				return Group{}, err
			}
			if h.frames != 0 {
				break
			}
		}
	}
	frames := h.frames
	if h.first != g.next+g.info.Origin || h.flags&wvStart == 0 ||
		g.info.Total >= 0 && g.next+int64(frames) > g.info.Total {
		return Group{}, wavPackInvalid("invalid frame span")
	}
	for n := 0; ; n++ {
		if n >= len(g.info.Layout) {
			return Group{}, wavPackInvalid("missing final channel flag")
		}
		if g.correction != nil && h.flags&wvHybrid != 0 {
			at := len(g.buf)
			var sidecar wavPackHeader
			var err error
			if g.buf, sidecar, err = appendWavPackBlock(g.correction, g.buf); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return Group{}, fmt.Errorf("WavPack correction: %w", err)
			}
			residual, err := wavPackHasResidual(g.buf[at:])
			if err != nil {
				return Group{}, err
			}
			if err := matchCorrectionHeaders(h, sidecar, !residual); err != nil {
				return Group{}, err
			}
		}
		if h.flags&wvEnd != 0 {
			break
		}
		var err error
		if g.buf, h, err = appendWavPackBlock(g.main, g.buf); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return Group{}, err
		}
	}
	group := Group{Start: g.next, Frames: frames, Data: g.buf}
	g.next += int64(frames)
	return group, nil
}

func matchCorrection(main, correction wavPackBlock) error {
	return matchCorrectionHeaders(main.wavPackHeader, correction.wavPackHeader, isCorrection(correction))
}

func matchCorrectionHeaders(main, correction wavPackHeader, isCorrection bool) error {
	if !isCorrection || correction.first != main.first || correction.frames != main.frames ||
		correction.flags != main.flags || correction.version != main.version {
		return wavPackInvalid("correction block does not match main block")
	}
	return nil
}

// SeekFrame positions the reader at the start of the group that holds the
// frame and returns that start. It needs seekable streams, and a frame
// inside the stream.
func (g *GroupReader) SeekFrame(frame int64) (int64, error) {
	if !g.seekable {
		return 0, fmt.Errorf("%w: WavPack input cannot seek", media.ErrUnsupported)
	}
	if frame < 0 || g.info.Total >= 0 && frame >= g.info.Total {
		return 0, fmt.Errorf("%w: WavPack frame %d is out of range", audio.ErrFormat, frame)
	}
	if _, err := g.main.(io.Seeker).Seek(g.mainStart, io.SeekStart); err != nil {
		return 0, err
	}
	if g.correction != nil {
		if _, err := g.correction.(io.Seeker).Seek(g.correctionStart, io.SeekStart); err != nil {
			return 0, err
		}
	}
	g.primed, g.next = false, 0
	for {
		mainAt, err := g.main.(io.Seeker).Seek(0, io.SeekCurrent)
		if err != nil {
			return 0, err
		}
		var correctionAt int64
		if g.correction != nil {
			if correctionAt, err = g.correction.(io.Seeker).Seek(0, io.SeekCurrent); err != nil {
				return 0, err
			}
		}
		frames, err := g.skipGroup()
		if err != nil {
			if err == io.EOF {
				err = fmt.Errorf("%w: WavPack frame %d is beyond the stream", audio.ErrFormat, frame)
			}
			return 0, err
		}
		if frame < g.next+int64(frames) {
			if _, err := g.main.(io.Seeker).Seek(mainAt, io.SeekStart); err != nil {
				return 0, err
			}
			if g.correction != nil {
				if _, err := g.correction.(io.Seeker).Seek(correctionAt, io.SeekStart); err != nil {
					return 0, err
				}
			}
			return g.next, nil
		}
		g.next += int64(frames)
	}
}

// skipGroup passes over one group, checking only its framing.
func (g *GroupReader) skipGroup() (int, error) {
	var first wavPackHeader
	for {
		h, err := skipWavPackBlock(g.main)
		if err != nil {
			return 0, err
		}
		if h.flags&wvDSD != 0 {
			return 0, media.ErrUnsupported
		}
		if h.frames != 0 {
			first = h
			break
		}
	}
	if first.first != g.next+g.info.Origin || first.flags&wvStart == 0 {
		return 0, wavPackInvalid("invalid frame span")
	}
	for n, h := 0, first; ; n++ {
		if n >= len(g.info.Layout) {
			return 0, wavPackInvalid("missing final channel flag")
		}
		if g.correction != nil && h.flags&wvHybrid != 0 {
			if _, err := skipWavPackBlock(g.correction); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return 0, fmt.Errorf("WavPack correction: %w", err)
			}
		}
		if h.flags&wvEnd != 0 {
			return first.frames, nil
		}
		var err error
		if h, err = skipWavPackBlock(g.main); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
	}
}

// PCMDecoder decodes groups into PCM.
type PCMDecoder struct {
	info     PCMInfo
	integers []int32
	floats   []float32
	planesI  [][]int32
	planesF  [][]float32
}

// NewPCMDecoder returns a decoder for the stream a configuration describes.
func NewPCMDecoder(config []byte) (*PCMDecoder, PCMInfo, error) {
	info, err := ParseConfig(config)
	if err != nil {
		return nil, PCMInfo{}, err
	}
	d := &PCMDecoder{info: info}
	channels := len(info.Layout)
	d.planesI = make([][]int32, channels)
	d.planesF = make([][]float32, channels)
	return d, info, nil
}

// Decode decodes the group that starts at frame start. The result is valid
// until the next call. Without a correction block, a hybrid block decodes
// to its lossy samples.
func (d *PCMDecoder) Decode(ctx context.Context, data []byte, start int64) (audio.Block, error) {
	channels := len(d.info.Layout)
	floating := d.info.Encoding.Kind == audio.FloatPCM
	var lookahead wavPackBlock
	held := false
	next := func() (wavPackBlock, error) {
		if held {
			held = false
			return lookahead, nil
		}
		if len(data) < HeaderSize {
			return wavPackBlock{}, io.ErrUnexpectedEOF
		}
		h, err := parseWavPackHeader(data[:HeaderSize])
		if err != nil {
			return wavPackBlock{}, err
		}
		if h.size > len(data) {
			return wavPackBlock{}, io.ErrUnexpectedEOF
		}
		block, err := parseWavPackBlock(h, data[:h.size:h.size])
		data = data[h.size:]
		return block, err
	}
	first, err := next()
	if err != nil {
		return nil, err
	}
	if first.first != start+d.info.Origin || first.flags&wvStart == 0 || first.frames == 0 ||
		first.frames > maxGroupSamples/channels {
		return nil, wavPackInvalid("invalid frame span")
	}
	frames := first.frames
	var integers audio.Buffer[int32]
	var floats audio.Buffer[float32]
	if floating {
		d.floats = slices.Grow(d.floats[:0], frames*channels)[:frames*channels]
		floats = audio.BufferPlanes(d.planesF, d.floats, frames, frames)
	} else {
		d.integers = slices.Grow(d.integers[:0], frames*channels)[:frames*channels]
		integers = audio.BufferPlanes(d.planesI, d.integers, frames, frames)
	}
	block := first
	for channel := 0; ; {
		width := block.outputChannels()
		rate := wavPackRate(block.meta[wvCustomRate])
		if block.first != first.first || block.frames != first.frames || channel+width > channels ||
			channel != 0 && block.flags&wvStart != 0 || block.flags&wvDSD != 0 ||
			block.flags&(wvMono|wvFalseStereo) == wvMono|wvFalseStereo ||
			block.flags>>23&15 != d.info.rateCode || rate != 0 && rate != d.info.Rate ||
			(block.flags&wvFloat != 0) != floating || !floating && block.validBits() != d.info.Encoding.Bits ||
			isCorrection(block) {
			return nil, wavPackInvalid("inconsistent channel block")
		}
		var correction wavPackBlock
		if len(data) != 0 && block.flags&wvHybrid != 0 {
			following, err := next()
			if err != nil {
				return nil, err
			}
			if isCorrection(following) {
				if err := matchCorrection(block, following); err != nil {
					return nil, err
				}
				correction = following
			} else {
				lookahead, held = following, true
			}
		}
		output := wavPackOutput{integer: integers, floating: floats, channel: channel}
		if err := decodeWavPackBlock(ctx, block, correction, output); err != nil {
			return nil, fmt.Errorf("frame %d channel %d: %w", start, channel+1, err)
		}
		channel += width
		if block.flags&wvEnd != 0 {
			if channel != channels {
				return nil, wavPackInvalid("missing channel blocks")
			}
			break
		}
		if channel == channels {
			return nil, wavPackInvalid("missing final channel flag")
		}
		if block, err = next(); err != nil {
			return nil, err
		}
	}
	if len(data) != 0 || held {
		return nil, wavPackInvalid("bytes after the last channel block")
	}
	if floating {
		return floats, nil
	}
	return integers, nil
}

func wavPackChannelInfo(data []byte) (int, uint32, error) {
	if len(data) == 0 || len(data) > 7 {
		return 0, 0, wavPackInvalid("invalid channel information")
	}
	channels, streams, mask := wavPackChannelFields(data)
	if streams != 0 && (channels < streams || channels > streams*2) {
		return 0, 0, wavPackInvalid("invalid channel stream count")
	}
	if channels < 1 || bits.OnesCount32(mask) > channels {
		return 0, 0, wavPackInvalid("invalid channel mask")
	}
	return channels, mask, nil
}

func wavPackLayout(count int, mask uint32, identities []byte) (audio.Layout, error) {
	named := bits.OnesCount32(mask)
	if len(identities) > count-named || slices.Contains(identities, 0) {
		return nil, wavPackInvalid("invalid channel identity list")
	}
	layout := audio.LayoutFromMask(named, mask)
	for i := named; i < count; i++ {
		var channel audio.Channel
		if i-named < len(identities) && identities[i-named] != 255 {
			channel = audio.Channel(fmt.Sprintf("wavpack-channel-%d", identities[i-named]))
		}
		if channel == "" || slices.Contains(layout, channel) {
			channel = audio.Channel(fmt.Sprintf("channel-%d", i+1))
		}
		layout = append(layout, channel)
	}
	return layout, nil
}

type wavPackOutput struct {
	integer  audio.Buffer[int32]
	floating audio.Buffer[float32]
	channel  int
}

func decodeWavPackBlock(ctx context.Context, main, sidecar wavPackBlock, output wavPackOutput) error {
	width := main.codedChannels()
	corrected := sidecar.frames != 0
	shape := corrected && main.flags&wvNoiseShaping != 0
	shaping := wavPackShaping{modern: main.flags&wvModernShaping != 0}
	history := main.meta[wvHistory]
	if main.version == 0x402 && main.flags&wvHybrid != 0 {
		if len(history) < width*2 {
			return wavPackInvalid("missing legacy noise shaping history")
		}
		for ch := range width {
			shaping.previous[ch] = wavPackSignedLog(history[2*ch:])
		}
		history = history[width*2:]
	}
	if shape {
		if err := shaping.init(sidecar.meta[wvShaping], width); err != nil {
			return err
		}
	}
	// The format has at most 16 terms, so their predictor state fits on the stack.
	var passStorage [16]wavPackPass
	passes, err := wavPackPasses(passStorage[:], main.meta[wvTerms], main.meta[wvWeights], history, width)
	if err != nil {
		return err
	}
	entropy := wavPackEntropy{
		main:       wavPackBits{bytes: main.meta[wvResidual]},
		correction: wavPackBits{bytes: sidecar.meta[wvCorrection]},
		flags:      main.flags,
		width:      width,
	}
	if len(entropy.main.bytes) == 0 || len(entropy.main.bytes)%2 != 0 ||
		entropy.correction.bytes != nil && (len(entropy.correction.bytes) == 0 || len(entropy.correction.bytes)%2 != 0) {
		return wavPackInvalid("invalid residual bitstream")
	}
	if err := entropy.init(main.meta[wvMedians], main.meta[wvProfile]); err != nil {
		return err
	}
	floating := main.flags&wvFloat != 0
	info := main.meta[wvIntegerInfo]
	if floating {
		info = main.meta[wvFloatInfo]
	}
	extra, modern := main.meta[wvExtra], false
	for _, block := range [2]wavPackBlock{main, sidecar} {
		if block.meta[wvNewExtra] != nil {
			extra, modern = block.meta[wvNewExtra], true
		}
		if block.meta[wvExtra] != nil {
			extra, modern = block.meta[wvExtra], false
		}
	}
	samples := wavPackSamples{flags: main.flags, lossy: main.flags&wvHybrid != 0 && !corrected}
	if err := samples.init(info, extra, modern); err != nil {
		return err
	}
	crc, expected := uint32(math.MaxUint32), main.checksum
	if corrected {
		expected = sidecar.checksum
	}
	cross := corrected && main.flags&wvCross != 0 && width == 2
	joint := main.flags&wvJoint != 0 && width == 2
	for frame := range main.frames {
		if frame&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var value, exact, adjustment [2]int32
		for ch := range width {
			value[ch], adjustment[ch] = entropy.residual(ch)
			exact[ch] = value[ch] + adjustment[ch]
		}
		if entropy.main.bad || entropy.correction.bad {
			return wavPackInvalid("truncated or invalid residual bitstream")
		}
		for i := range passes {
			passes[i].apply(&value, &exact, width, frame, cross)
		}
		if !cross {
			for ch := range width {
				exact[ch] = value[ch] + adjustment[ch]
			}
		}
		if joint {
			value, exact = wavPackStereo(value), wavPackStereo(exact)
		}
		for ch := range width {
			sample := exact[ch]
			if shape {
				sample = shaping.undo(ch, value[ch], sample)
			}
			crc = 3*crc + uint32(sample)
			at := output.channel + ch
			if floating {
				output.floating[at][frame] = samples.floating(sample)
			} else {
				output.integer[at][frame] = samples.integer(sample)
			}
		}
	}
	if crc != expected || !samples.valid() {
		return wavPackInvalid("decoded PCM checksum mismatch")
	}
	if main.flags&wvFalseStereo != 0 {
		ch := output.channel
		if floating {
			copy(output.floating[ch+1], output.floating[ch])
		} else {
			copy(output.integer[ch+1], output.integer[ch])
		}
	}
	return nil
}
