package mp3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"

	core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "mp3"

// ErrCorruptStream means a frame could not be decoded.
var ErrCorruptStream = core.ErrCorruptStream

// preRollFrames is the number of frames before a seek target that the
// decoder needs. The bit reservoir holds at most 511 bytes, which the
// smallest frames fill in nine frames, and one more frame primes the
// transform overlap.
const preRollFrames = 12

// defaultBitrate is the bitrate of a zero Codec, in kilobits per second.
const defaultBitrate = 192

// Codec decodes MPEG-1, MPEG-2 and MPEG-2.5 Layer III and encodes MPEG-1
// Layer III at a constant bitrate. The zero value is registered.
type Codec struct {
	// BitrateKbps is a listed MPEG-1 Layer III bitrate. Zero selects 192.
	BitrateKbps int
}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

func errorf(format string, args ...any) error { return fmt.Errorf("mp3: "+format, args...) }

// samplesPerFrame returns the samples per channel of a frame at the rate.
func samplesPerFrame(rate int) int {
	if rate < 32_000 {
		return 576
	}
	return 1152
}

// NewDecoder implements media.DecodeCodec. The stream's Format gives the
// rate and layout of its frames. The decoder may start anywhere in a
// bitstream, as when joining a live stream: until a frame decodes, a frame
// whose main data begins in bytes it has not seen plays as silence, and its
// own main data fills the bit reservoir for the frames that follow. After a
// Reset it starts the same way. Once a frame has decoded, a missing
// reservoir is reported as [ErrCorruptStream].
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	f := s.Format
	if f.RateHz <= 0 || len(f.Layout) < 1 || len(f.Layout) > 2 {
		return nil, errorf("%w: the stream needs a rate and a mono or stereo layout", audio.ErrFormat)
	}
	format := f.Clone()
	format.Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	return &decoder{
		ctx:      ctx,
		format:   format,
		channels: len(format.Layout),
		rate:     format.RateHz,
		view:     make(audio.Buffer[float32], len(format.Layout)),
		warm:     true,
	}, nil
}

const (
	maxSamples  = 1152
	maxChannels = 2
)

type decoder struct {
	ctx      context.Context
	core     core.LayerIIIPCMDecoder
	format   audio.Format
	channels int
	rate     int
	frames   int  // Frames decoded since the last Reset.
	warm     bool // From the start or a Reset until a frame decodes.

	native [maxSamples * maxChannels]float32
	planes [maxChannels][maxSamples]float32
	view   audio.Buffer[float32]
}

var (
	_ media.PacketDecoder = (*decoder)(nil)
	_ media.PreRoller     = (*decoder)(nil)
)

// PCMFormat implements media.PacketDecoder.
func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// PreRoll implements media.PreRoller.
func (d *decoder) PreRoll() int64 { return int64(preRollFrames * samplesPerFrame(d.rate)) }

// Flush implements media.PacketDecoder. The decoder holds nothing back.
func (d *decoder) Flush(func(audio.Block) error) error { return nil }

// Reset implements media.PacketDecoder. It drops the bit reservoir and the
// transform and filter history.
func (d *decoder) Reset() error {
	d.core.Reset()
	d.frames, d.warm = 0, true
	return nil
}

// Close implements media.PacketDecoder.
func (d *decoder) Close() error { return nil }

// Decode implements media.PacketDecoder. The packet is one frame.
func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	data := p.Data
	if len(data) < core.HeaderSize {
		return errorf("%w: packet of %d bytes", ErrCorruptStream, len(data))
	}
	unpadded := 0
	if core.IsFreeFormat(data) {
		unpadded = len(data) - int(data[2]>>1&1)
	}
	info, _, err := core.Parse(data, unpadded)
	if err != nil {
		return errorf("%w", err)
	}
	if info.SampleRate != d.rate || info.Channels != d.channels {
		return errorf("%w: frame %d changes the rate or channel count", ErrCorruptStream, d.frames+1)
	}
	got, err := d.core.DecodeFrameSized(data, d.native[:], unpadded)
	n := info.Samples
	switch {
	case err == nil:
		d.warm = false
		d.frames++
		d.deinterleave(got.Samples)
	case d.warm && errors.Is(err, core.ErrLayerIIIReservoir):
		// Decoding started inside the reservoir, after a seek or when
		// joining a live stream. Keep the frame's data for the frames that
		// follow and let it play as silence; after a seek the reader
		// discards it. The 511-byte history fills within a few frames, after
		// which a frame cannot miss its reservoir.
		if err := d.core.Prime(data, unpadded); err != nil {
			return errorf("%w: %w", ErrCorruptStream, err)
		}
		for ch := range d.channels {
			clear(d.planes[ch][:n])
		}
	default:
		// Keep the frame's main data in the reservoir, where the frames
		// that follow expect it, so that a caller that skips this frame
		// decodes them correctly. A frame that does not parse adds nothing.
		_ = d.core.Prime(data, unpadded)
		return errorf("%w: frame %d: %w", ErrCorruptStream, d.frames+1, err)
	}
	for ch := range d.channels {
		d.view[ch] = d.planes[ch][:n:n]
	}
	return emit(d.view)
}

func (d *decoder) deinterleave(samples int) {
	if d.channels == 1 {
		copy(d.planes[0][:samples], d.native[:samples])
		return
	}
	left, right := d.planes[0][:samples], d.planes[1][:samples]
	src := d.native[:2*samples]
	for i := range left {
		left[i] = src[2*i]
		right[i] = src[2*i+1]
	}
}

// maxPCMFrames is the longest input the encoder accepts.
const maxPCMFrames = int64(core.MaxFrames-1) * core.EncodeFrameSamples

// NewEncoder implements media.EncodeCodec. The input must be Float32 PCM in
// the standard mono or stereo layout.
func (c Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if pcm.Encoding.Kind != audio.FloatPCM || pcm.Encoding.Bits != 32 {
		return nil, errorf("%w: MP3 encoder requires Float32 PCM", audio.ErrFormat)
	}
	if !slices.Equal(pcm.Layout, audio.MonoLayout) && !slices.Equal(pcm.Layout, audio.StereoLayout) {
		return nil, errorf("%w: unsupported MP3 speaker layout %v", audio.ErrFormat, pcm.Layout)
	}
	bitrate := c.BitrateKbps
	if bitrate == 0 {
		bitrate = defaultBitrate
	}
	if o.FramesKnown && (o.Frames < 1 || o.Frames > maxPCMFrames) {
		return nil, errorf("%w: MP3 supports 1 through %d input frames", media.ErrFrameCount, maxPCMFrames)
	}
	e := &encoder{format: pcm.Clone(), declared: media.NoTime}
	if o.FramesKnown {
		e.declared = o.Frames
	}
	raw, err := core.NewMPEG1PCMEncoder(e, pcm.RateHz, len(pcm.Layout), bitrate)
	if err != nil {
		return nil, err
	}
	// The first slot of the frame cadence belongs to the Info tag.
	if err := raw.SkipFrame(); err != nil {
		return nil, err
	}
	e.raw = raw
	return e, nil
}

type encoder struct {
	raw      *core.MPEG1PCMEncoder
	format   audio.Format
	declared int64
	accepted int64
	packets  int64
	done     bool
	emit     func(media.Packet) error
}

var _ media.PacketEncoder = (*encoder)(nil)

// Stream implements media.PacketEncoder. After Flush its Frames is the
// number of input frames the encoder took.
func (e *encoder) Stream() media.Stream {
	frames := e.declared
	if e.done {
		frames = e.accepted
	}
	return media.Stream{
		Codec:    ID,
		Format:   e.format.Clone(),
		TimeBase: e.format.RateHz,
		PreSkip:  core.EncoderDelay + core.LAMEDecoderDelay,
		Frames:   frames,
	}
}

// Close implements media.PacketEncoder.
func (e *encoder) Close() error { return nil }

// Write receives each finished frame from the raw encoder.
func (e *encoder) Write(frame []byte) (int, error) {
	err := e.emit(media.Packet{
		Data:     frame,
		PTS:      e.packets * core.EncodeFrameSamples,
		Duration: core.EncodeFrameSamples,
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	})
	if err != nil {
		return 0, err
	}
	e.packets++
	return len(frame), nil
}

// Encode implements media.PacketEncoder.
func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	if e.done {
		return errorf("encoder is finished: %w", io.ErrClosedPipe)
	}
	src, ok := pcm.(audio.Buffer[float32])
	if !ok {
		return errorf("%w: cannot encode a %T block", audio.ErrFormat, pcm)
	}
	if int64(src.Frames()) > maxPCMFrames-e.accepted {
		return errorf("%w: MP3 exceeds %d input frames", media.ErrFrameCount, maxPCMFrames)
	}
	e.emit = emit
	n, err := e.raw.WriteFrames(src)
	e.accepted += int64(n)
	return err
}

// Flush implements media.PacketEncoder. It pads the last frame and writes
// one more to drain the filterbank.
func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.done {
		return nil
	}
	if e.accepted == 0 {
		return errorf("%w: MP3 requires at least one input frame", media.ErrFrameCount)
	}
	e.emit = emit
	if err := e.raw.Finish(); err != nil {
		return err
	}
	e.done = true
	return nil
}
