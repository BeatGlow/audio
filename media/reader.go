package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

// Reader reads typed, planar PCM and metadata from one cursor. Serialize
// calls. The caller owns the input and keeps it open while reading.
//
// ReadFrames and NextBlock advance the same cursor. NextBlock returns the
// next nonempty block, or a terminal error, and its planes are borrowed
// until the next read, seek or close. Readers over a demuxer whose input is
// random access and that supports seeking also implement audio.FrameSeeker.
// Readers that know their length also implement audio.FrameCounter and
// audio.DurationSource.
type Reader[T audio.Sample] interface {
	audio.Source[T]

	// NextBlock returns the next nonempty block, or a terminal error.
	NextBlock() (audio.Buffer[T], error)

	// Metadata reports the latest snapshot at the position already
	// delivered.
	Metadata() tag.Metadata

	// SourceEncoding reports the encoding the decoder or renderer produces
	// at the position already delivered, before conversion to T. A
	// rendered module that implements [FloatModule] reports 32-bit float.
	SourceEncoding() audio.Encoding

	// TakeMetadataUpdates drains pending snapshots in presentation order.
	// Frame offsets use the output sample rate. If the queue fills, older
	// updates are discarded. A successful seek replaces the queue.
	TakeMetadataUpdates() []tag.Update

	// Close releases decoder and demuxer resources. It leaves the input
	// open.
	Close() error
}

// maxUpdates is the size of the visible metadata update queue.
const maxUpdates = 64

// NewReader identifies r at its current position, opens the matching
// container and decoder, and converts samples to T. Import the format
// packages you need before opening.
//
// Probing order, once per open from one registry snapshot: input containers
// match the handle, then container probes run, then sequencer probes. A
// seekable input gives the demuxer random access. The reader checks ctx
// before each read and seek of the input, keeping its io.Seeker and
// io.ReaderAt. A nil ctx returns audio.ErrNilContext.
//
// Canceling ctx stops the reader at its next read or seek of the input. A
// read that is already blocked in r returns only when r returns, so for an
// input that can stall, such as a network file system, pass r bound to the
// same context, for example fs.NewReader(ctx, f) from
// github.com/BeatGlow/fs. An input that implements io.Seeker and
// io.ReaderAt keeps random access through such a wrapper.
//
// The caller owns r. Closing the reader leaves it open.
func NewReader[T audio.Sample](ctx context.Context, r io.Reader, o ...ReaderOption) (Reader[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := newReaderConfig(o)
	if err != nil {
		return nil, err
	}
	op, err := open(ctx, r, cfg)
	if err != nil {
		return nil, err
	}
	if op.sequencer != nil {
		reader, err := newSequencerReader[T](ctx, op, cfg)
		// A module behind a leading tag has a demuxer for the tag only.
		return reader, errors.Join(err, op.close())
	}
	reader, err := newPacketReader[T](ctx, op, cfg)
	if err != nil {
		return nil, errors.Join(err, op.close())
	}
	return reader, nil
}

// outputEncoding picks the encoding for T. Integer samples of the same kind
// keep the native valid bits when they fit.
func outputEncoding[T audio.Sample](native audio.Encoding) audio.Encoding {
	t := reflect.TypeFor[T]()
	var kind audio.Kind
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32:
		kind = audio.SignedPCM
	case reflect.Uint8, reflect.Uint16, reflect.Uint32:
		kind = audio.UnsignedPCM
	case reflect.Float32, reflect.Float64:
		kind = audio.FloatPCM
	default:
		return audio.Encoding{}
	}
	if kind == native.Kind && kind != audio.FloatPCM {
		return audio.Encoding{Kind: kind, Bits: min(native.Bits, t.Bits())}
	}
	return audio.Encoding{Kind: kind, Bits: t.Bits()}
}

// validateNative checks a decoder's format as native blocks carry it.
func validateNative(f audio.Format) error {
	switch f.Encoding.Kind {
	case audio.SignedPCM:
		return audio.ValidateFormat[int32](f)
	case audio.UnsignedPCM:
		return audio.ValidateFormat[uint32](f)
	case audio.FloatPCM:
		if f.Encoding.Bits == 32 {
			return audio.ValidateFormat[float32](f)
		}
		return audio.ValidateFormat[float64](f)
	}
	return fmt.Errorf("%w: unsupported decoder encoding %+v", audio.ErrFormat, f.Encoding)
}

// scale computes x*num/den in 128-bit arithmetic, rounding to nearest when
// round is set and toward zero otherwise. It saturates on overflow.
func scale(x int64, num, den int, round bool) int64 {
	if x == 0 || num <= 0 || den <= 0 {
		return 0
	}
	mode := audio.RoundDown
	if round {
		mode = audio.RoundNearest
	}
	q, ok := audio.Rescale(x, uint64(num), uint64(den), mode)
	if !ok {
		if x < 0 {
			return math.MinInt64 + 1
		}
		return math.MaxInt64
	}
	return q
}

// convertFrame rescales a frame count between rates, rounding up. It
// reports false on overflow or a negative frame.
func convertFrame(frame int64, inputRate, outputRate int) (int64, bool) {
	if frame < 0 {
		return 0, false
	}
	return audio.Rescale(frame, uint64(outputRate), uint64(inputRate), audio.RoundUp)
}

// queuedUpdate is a metadata change waiting for its presentation frame.
type queuedUpdate struct {
	frame int64
	exact bool
	apply func() // Changes the reader's metadata layers.
}

// packetReader drives a Demuxer and a PacketDecoder.
type packetReader[T audio.Sample] struct {
	ctx    context.Context
	op     *opened
	dem    Demuxer
	cfg    readerConfig
	follow bool // Continue into new streams, as chained files add.

	seeker  PacketSeeker
	counter StreamLengther
	sources []MetadataSource

	// The selected stream.
	sel      int
	stream   Stream
	dec      PacketDecoder
	preRoll  PreRoller
	known    int                     // Streams seen so far.
	emitFn   func(audio.Block) error // r.emit, bound once. A method value allocates.
	switchTo int                     // A new stream to open before the held packet, or -1.
	held     *Packet

	// Formats. rate is the decoder's rate, the unit of frame positions;
	// timeBase is the stream's tick rate.
	native   audio.Encoding
	enc      audio.Encoding
	format   audio.Format
	rate     int
	timeBase int

	// Positions are in frames of the decoder's rate. decPos is the decoded
	// position of the next frame the decoder emits and dropUntil the first
	// decoded position that is presented.
	needStart bool
	decPos    int64
	dropUntil int64
	preSkip   int64 // PreSkip in frames.
	left      int64 // Presented frames still allowed, or -1.
	produced  int64 // Presented frames queued for the caller.
	delivered int64 // Presented frames the caller has taken.
	packets   int
	terminal  error
	closed    bool

	acc  audio.Buffer[T] // Converted output of one Decode call.
	accN int
	// concealed counts the packets in a row hidden by WithConcealCorrupt.
	concealed int
	tail      audio.Buffer[T] // Reused plane headers into acc.

	// lent is the decoder's own block when it is the only output of a Decode
	// call and already has the output type. It stays valid until the next
	// call on the decoder, so the reader presents it without a copy.
	lent  audio.Buffer[T]
	blk   audio.Buffer[T] // Plane headers of the retained part of acc.
	view  audio.Buffer[T]
	nblk  int
	taken int // Frames of blk the caller has taken.

	base, inband, icyMeta, metadata tag.Metadata
	queue                           []queuedUpdate
	updates                         []tag.Update
	icy                             *tagdata.ICYReader
	icyStation                      string
	icyTitle                        string
	icySeen                         bool
}

func newPacketReader[T audio.Sample](ctx context.Context, op *opened, cfg readerConfig) (Reader[T], error) {
	r := &packetReader[T]{
		ctx:      ctx,
		op:       op,
		dem:      op.demux,
		cfg:      cfg,
		follow:   !cfg.streamSelected,
		sel:      -1,
		switchTo: -1,
		left:     -1,
		icy:      op.in.icy,
	}
	r.emitFn = r.emit
	streams := r.dem.Streams()
	r.known = len(streams)
	index := -1
	if cfg.streamSelected {
		if cfg.stream >= len(streams) {
			return nil, fmt.Errorf("%w: stream %d of %d", ErrUnsupported, cfg.stream, len(streams))
		}
		index = cfg.stream
	} else {
		for i, s := range streams {
			if _, ok := op.snap.decodeCodec(s.Codec); ok {
				index = i
				break
			}
		}
		if index < 0 {
			return nil, fmt.Errorf("%w: no decodable stream in %s", ErrUnsupported, op.name)
		}
	}
	if err := r.setStream(index); err != nil {
		return nil, err
	}
	r.seeker, _ = capability[PacketSeeker](r.dem)
	r.counter, _ = capability[StreamLengther](r.dem)
	r.sources = capabilities[MetadataSource](r.dem)
	if r.icy != nil {
		r.icyMeta = icyMetadata(cfg.icyStation, "")
		r.icyStation = cfg.icyStation
	}
	r.base = tag.WithFallback(r.stream.Metadata, fileMetadata(r.dem))
	r.recompose()

	var seek func(int64) error
	if r.seeker != nil {
		seek = r.seekFrame
	}
	var count func() (int64, bool)
	if r.stream.Frames >= 0 || r.counter != nil {
		count = r.frameCount
	}
	core := withCapabilities[T](r, seek, count, r.rate)
	if cfg.sampleRate == 0 || cfg.sampleRate == r.rate {
		return core, nil
	}
	return resampleReader[T](ctx, core, r, cfg.sampleRate, seek != nil, count)
}

// resampleReader presents a packet reader at another rate.
func resampleReader[T audio.Sample](ctx context.Context, core Reader[T], r *packetReader[T], hz int, seekable bool, count func() (int64, bool)) (Reader[T], error) {
	resampled, err := audio.ResampleSource(audio.Source[T](core), hz)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedSampleRate, err)
	}
	inRate := r.rate
	s := &sourceReader[T]{
		ctx:     ctx,
		src:     resampled,
		format:  r.format.Clone(),
		meta:    r.Metadata,
		take:    r.TakeMetadataUpdates,
		native:  r.SourceEncoding,
		inRate:  inRate,
		outRate: hz,
		closeFn: r.Close,
	}
	s.format.RateHz = hz
	var counted func() (int64, bool)
	if count != nil {
		counted = func() (int64, bool) {
			n, ok := count()
			if !ok {
				return 0, false
			}
			return convertFrame(n, inRate, hz)
		}
	}
	var seek func(int64) error
	if seeker, ok := resampled.(audio.FrameSeeker); ok && seekable {
		seek = s.seekHook(seeker.SeekFrame, counted)
	}
	return withCapabilities[T](s, seek, counted, hz), nil
}

// withCapabilities exposes the optional interfaces a reader supports.
func withCapabilities[T audio.Sample](r Reader[T], seek func(int64) error, count func() (int64, bool), rate int) Reader[T] {
	switch {
	case seek != nil && count != nil:
		c := frameCounter{count, rate}
		return struct {
			Reader[T]
			audio.FrameSeeker
			audio.FrameCounter
			audio.DurationSource
		}{r, frameSeeker(seek), c, c}
	case seek != nil:
		return struct {
			Reader[T]
			audio.FrameSeeker
		}{r, frameSeeker(seek)}
	case count != nil:
		c := frameCounter{count, rate}
		return struct {
			Reader[T]
			audio.FrameCounter
			audio.DurationSource
		}{r, c, c}
	default:
		return r
	}
}

type frameSeeker func(int64) error

func (f frameSeeker) SeekFrame(frame int64) error { return f(frame) }

type frameCounter struct {
	count func() (int64, bool)
	rate  int
}

func (c frameCounter) FrameCount() (int64, bool) { return c.count() }

func (c frameCounter) Duration() (time.Duration, bool) {
	frames, ok := c.count()
	if !ok {
		return 0, false
	}
	return audio.TimeAtFrame(frames, c.rate)
}

// ticksToFrames converts ticks of the stream's TimeBase to frames at the
// decoder's rate.
func (r *packetReader[T]) ticksToFrames(ticks int64) int64 {
	if r.timeBase == r.rate {
		return ticks
	}
	return scale(ticks, r.rate, r.timeBase, true)
}

// lengthFrames converts a length in ticks to frames, rounding up so that the
// last partial frame counts, as the length of a resampled stream does.
func (r *packetReader[T]) lengthFrames(ticks int64) int64 {
	if r.timeBase == r.rate {
		return ticks
	}
	if n, ok := convertFrame(ticks, r.timeBase, r.rate); ok {
		return n
	}
	return r.ticksToFrames(ticks)
}

// framesToTicks converts frames to ticks, rounding down so a seek never
// lands after its target.
func (r *packetReader[T]) framesToTicks(frames int64) int64 {
	if r.timeBase == r.rate {
		return frames
	}
	return scale(frames, r.timeBase, r.rate, false)
}

// setStream opens a decoder for stream i and makes it the selected one.
func (r *packetReader[T]) setStream(i int) error {
	s := r.dem.Streams()[i]
	codec, ok := r.op.snap.decodeCodec(s.Codec)
	if !ok {
		name := string(s.Codec)
		if name == "" {
			name = s.NativeID
		}
		return fmt.Errorf("%w: no decoder for %q", ErrUnsupported, name)
	}
	var dec PacketDecoder
	var err error
	if rd, ok := codec.(RateDecoder); ok && r.cfg.sampleRate > 0 {
		dec, err = rd.NewDecoderAt(r.ctx, s, r.cfg.sampleRate)
	} else {
		dec, err = codec.NewDecoder(r.ctx, s)
	}
	if err != nil {
		return err
	}
	native := dec.PCMFormat()
	if err := validateNative(native); err != nil {
		return errors.Join(err, dec.Close())
	}
	if r.dec == nil {
		r.native = native.Encoding
		r.enc = outputEncoding[T](native.Encoding)
		r.format = native.Clone()
		r.format.Encoding = r.enc
		if err := audio.ValidateFormat[T](r.format); err != nil {
			return errors.Join(err, dec.Close())
		}
		r.rate = native.RateHz
		r.acc = make(audio.Buffer[T], len(native.Layout))
		r.tail = make(audio.Buffer[T], len(native.Layout))
		r.blk = make(audio.Buffer[T], len(native.Layout))
		r.view = make(audio.Buffer[T], len(native.Layout))
	} else if native.RateHz != r.rate || !slices.Equal(native.Layout, r.format.Layout) {
		return errors.Join(fmt.Errorf("%w: stream %d changes the rate or channel layout", audio.ErrFormat, i), dec.Close())
	}
	if r.dec != nil {
		if err := r.dec.Close(); err != nil {
			return errors.Join(err, dec.Close())
		}
	}
	r.native = native.Encoding
	r.sel, r.stream, r.dec = i, s, dec
	r.preRoll, _ = dec.(PreRoller)
	r.timeBase = s.TimeBase
	if r.timeBase <= 0 {
		r.timeBase = r.rate
	}
	r.needStart = true
	r.preSkip = r.ticksToFrames(max(s.PreSkip, 0))
	r.dropUntil = r.preSkip
	r.left = -1
	if s.Frames >= 0 && !s.FramesEstimated {
		r.left = r.lengthFrames(s.Frames)
	}
	return nil
}

func (r *packetReader[T]) PCMFormat() audio.Format { return r.format.Clone() }

func (r *packetReader[T]) Metadata() tag.Metadata { return r.metadata }

func (r *packetReader[T]) SourceEncoding() audio.Encoding { return r.native }

func (r *packetReader[T]) TakeMetadataUpdates() []tag.Update {
	updates := r.updates
	r.updates = nil
	return updates
}

func (r *packetReader[T]) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	r.acc, r.tail, r.lent, r.blk, r.view, r.nblk, r.taken = nil, nil, nil, nil, nil, 0, 0
	return errors.Join(r.dec.Close(), r.dem.Close())
}

func (r *packetReader[T]) recompose() {
	r.metadata = tag.WithFallback(r.icyMeta, tag.WithFallback(r.inband, r.base))
}

// frameCount reports the presented length in frames.
func (r *packetReader[T]) frameCount() (int64, bool) {
	if r.stream.FramesEstimated && r.counter != nil && !r.cfg.noFullScan {
		// Prefer the exact length to the estimate.
		if ticks, ok := r.counter.StreamLength(r.sel); ok && ticks >= 0 {
			return r.lengthFrames(ticks), true
		}
	}
	if r.stream.Frames >= 0 {
		return r.lengthFrames(r.stream.Frames), true
	}
	if r.counter != nil {
		if ticks, ok := r.counter.StreamLength(r.sel); ok && ticks >= 0 {
			return r.lengthFrames(ticks), true
		}
	}
	return 0, false
}

func (r *packetReader[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != len(r.format.Layout) {
		return 0, fmt.Errorf("%w: reader requires one output plane per channel", audio.ErrFormat)
	}
	frames := dst.Frames()
	written := 0
	for written < frames {
		if err := r.fill(); err != nil {
			return written, err
		}
		n := min(frames-written, r.nblk-r.taken)
		for ch := range dst {
			copy(dst[ch][written:written+n], r.blk[ch][r.taken:r.taken+n])
		}
		written += n
		r.advance(n)
	}
	return written, nil
}

func (r *packetReader[T]) NextBlock() (audio.Buffer[T], error) {
	if err := r.fill(); err != nil {
		return nil, err
	}
	n := r.nblk - r.taken
	for ch := range r.view {
		r.view[ch] = r.blk[ch][r.taken:r.nblk:r.nblk]
	}
	r.advance(n)
	return r.view, nil
}

// advance consumes n frames of the current block and publishes the metadata
// updates the new position reaches.
func (r *packetReader[T]) advance(n int) {
	r.delivered += int64(n)
	r.taken += n
	if r.taken == r.nblk {
		r.nblk, r.taken = 0, 0
	}
	count := 0
	for _, q := range r.queue {
		if q.frame > r.delivered {
			break
		}
		count++
		q.apply()
		r.recompose()
		if len(r.updates) == maxUpdates {
			r.updates = r.updates[:0]
		}
		r.updates = append(r.updates, tag.Update{Frame: q.frame, Exact: q.exact, Metadata: r.metadata})
	}
	r.queue = slices.Delete(r.queue, 0, count)
}

// fill makes sure a retained block is ready, or returns why there is none.
func (r *packetReader[T]) fill() error {
	if r.closed {
		return io.ErrClosedPipe
	}
	// A cancelled context stops delivery of frames that are already decoded.
	if err := r.ctx.Err(); err != nil {
		return err
	}
	for r.nblk == 0 {
		if r.terminal != nil {
			return r.terminal
		}
		if err := r.step(); err != nil {
			if cancelled := r.ctx.Err(); cancelled != nil {
				return cancelled
			}
			r.terminal = err
			return err
		}
	}
	return nil
}

// step reads one packet, or finishes the stream, and may retain a block.
func (r *packetReader[T]) step() error {
	if r.left == 0 {
		r.terminal = io.EOF
		return nil
	}
	p, err := r.nextPacket()
	if errors.Is(err, io.EOF) {
		return r.finish()
	}
	if err != nil {
		return err
	}
	if r.switchTo >= 0 {
		return r.switchStream()
	}
	return r.decode(p)
}

// nextPacket reads packets until one belongs to the selected stream. When a
// chained file adds a stream whose packet arrives, it holds the packet and
// asks step to switch first.
func (r *packetReader[T]) nextPacket() (Packet, error) {
	for {
		if r.held != nil {
			p := *r.held
			r.held = nil
			return p, nil
		}
		if err := r.ctx.Err(); err != nil {
			return Packet{}, err
		}
		p, err := r.dem.ReadPacket()
		if err != nil {
			return Packet{}, err
		}
		r.packets++
		if r.cfg.packetLimit > 0 && r.packets > r.cfg.packetLimit {
			return Packet{}, fmt.Errorf("%w: %d packets", ErrPacketLimit, r.cfg.packetLimit)
		}
		r.collectUpdates()
		r.noteICY(p)
		streams := r.dem.Streams()
		oldKnown := r.known
		r.known = max(r.known, len(streams))
		if p.Stream == r.sel {
			return p, nil
		}
		if r.follow && p.Stream >= oldKnown && p.Stream < len(streams) {
			if _, ok := r.op.snap.decodeCodec(streams[p.Stream].Codec); ok {
				held := p
				r.held, r.switchTo = &held, p.Stream
				return p, nil
			}
		}
	}
}

// collectUpdates queues in-band changes the demuxers report. They apply at
// the position of the next packet, because a demuxer does not know the
// output rate.
func (r *packetReader[T]) collectUpdates() {
	for _, source := range r.sources {
		for _, u := range source.TakeMetadataUpdates() {
			meta := u.Metadata
			r.queue = append(r.queue, queuedUpdate{
				frame: r.produced,
				exact: u.Exact,
				apply: func() { r.inband = meta },
			})
		}
	}
}

// noteICY queues the titles whose position the packet has passed.
func (r *packetReader[T]) noteICY(p Packet) {
	if p.Offset < 0 {
		return
	}
	r.queueICY(p.Offset)
}

// queueICY queues the titles at or before the byte boundary.
func (r *packetReader[T]) queueICY(boundary int64) {
	if r.icy == nil {
		return
	}
	for {
		title, ok := r.icy.NextTitle(boundary)
		if !ok {
			return
		}
		if r.icySeen && title == r.icyTitle {
			continue
		}
		r.icySeen, r.icyTitle = true, title
		station := r.icyStation
		r.queue = append(r.queue, queuedUpdate{
			frame: r.produced,
			apply: func() { r.icyMeta = icyMetadata(station, title) },
		})
	}
}

func icyMetadata(station, title string) tag.Metadata {
	var fields []tag.SourceTag
	if station != "" {
		fields = append(fields, tag.SourceTag{
			Namespace: "icy",
			Name:      "icy-name",
			Values:    []string{station},
			Scope:     tag.ScopeStream,
			Key:       tag.Station,
		})
	}
	if title != "" {
		fields = append(fields, tag.SourceTag{
			Namespace: "icy",
			Name:      "StreamTitle",
			Values:    []string{title},
			Scope:     tag.ScopeStream,
			Key:       tag.NowPlaying,
		})
	}
	return tag.NewMetadata(fields, nil)
}

// switchStream flushes the old stream and opens the held packet's stream.
func (r *packetReader[T]) switchStream() error {
	next := r.switchTo
	r.switchTo = -1
	if err := r.flush(); err != nil {
		return err
	}
	if err := r.setStream(next); err != nil {
		return err
	}
	stream := r.stream
	r.queue = append(r.queue, queuedUpdate{
		frame: r.produced,
		apply: func() {
			r.inband = tag.Metadata{}
			r.base = tag.WithFallback(stream.Metadata, fileMetadata(r.dem))
		},
	})
	return nil
}

// finish ends the stream at the demuxer's end of input.
func (r *packetReader[T]) finish() error {
	if err := r.flush(); err != nil {
		return err
	}
	// Titles inside the last packet have no later packet to carry them, so
	// they take effect at the end of the stream.
	r.queueICY(math.MaxInt64)
	if r.nblk == 0 {
		r.advance(0)
	}
	r.terminal = io.EOF
	if r.left > 0 {
		r.terminal = fmt.Errorf("media: stream ended %d frames short: %w", r.left, io.ErrUnexpectedEOF)
	}
	return nil
}

// emit converts a decoded block into the end of acc. A first block that
// already has the output type is lent instead of copied; a second block in the
// same call copies it into acc first.
func (r *packetReader[T]) emit(b audio.Block) error {
	n := b.Frames()
	if n == 0 {
		return nil
	}
	if b.Channels() != len(r.acc) {
		return fmt.Errorf("%w: decoder block has %d channels, want %d", audio.ErrFormat, b.Channels(), len(r.acc))
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.accN == 0 && r.lent == nil && r.native == r.enc {
		if same, ok := b.(audio.Buffer[T]); ok {
			r.lent = same
			return nil
		}
	}
	if r.lent != nil {
		lent := r.lent
		r.lent = nil
		if err := r.append(lent); err != nil {
			return err
		}
	}
	return r.append(b)
}

// append converts b into acc after the frames already there.
func (r *packetReader[T]) append(b audio.Block) error {
	n := b.Frames()
	need := r.accN + n
	for ch := range r.acc {
		if len(r.acc[ch]) < need {
			grown := make([]T, max(need, 2*len(r.acc[ch])))
			copy(grown, r.acc[ch][:r.accN])
			r.acc[ch] = grown
		}
		r.tail[ch] = r.acc[ch][r.accN:need]
	}
	out, err := audio.ConvertBlock(r.tail, b, r.native, r.enc)
	if err != nil {
		return err
	}
	if len(out) != len(r.tail) || out.Frames() != n {
		return fmt.Errorf("%w: converted block has the wrong shape", audio.ErrFormat)
	}
	if &out[0][0] != &r.tail[0][0] {
		// The block already had the output type and ConvertBlock lent it.
		for ch := range r.tail {
			copy(r.tail[ch], out[ch])
		}
	}
	r.accN = need
	return nil
}

// output is the converted output of the last Decode or Flush call.
func (r *packetReader[T]) output() (audio.Buffer[T], int64) {
	if r.lent != nil {
		return r.lent, int64(r.lent.Frames())
	}
	return r.acc, int64(r.accN)
}

// decode runs one packet through the decoder and retains the part of its
// output that is presented.
func (r *packetReader[T]) decode(p Packet) error {
	r.accN, r.lent = 0, nil
	if r.needStart {
		r.needStart = false
		r.decPos = 0
		if p.PTS != NoTime {
			r.decPos = r.ticksToFrames(p.PTS)
		}
	}
	if err := r.dec.Decode(p, r.emitFn); err != nil {
		if !r.cfg.conceal || !errors.Is(err, ErrCorrupt) || r.concealed >= maxConcealed {
			return err
		}
		r.concealed++
		if r.cfg.onConceal != nil {
			r.cfg.onConceal(err)
		}
		r.silence(p)
	} else {
		r.concealed = 0
	}
	src, n := r.output()
	from := min(r.ticksToFrames(max(p.TrimStart, 0)), n)
	to := n - min(r.ticksToFrames(max(p.TrimEnd, 0)), n)
	if p.PTS == NoTime && p.End != NoTime {
		// Without a packet time, the decoded end bounds the output.
		if excess := r.decPos + n - r.ticksToFrames(p.End); excess > 0 {
			to = min(to, n-excess)
		}
	}
	from = max(from, min(r.dropUntil-r.decPos, n))
	r.decPos += n
	r.retain(src, from, to)
	return nil
}

// maxConcealed is the most packets in a row WithConcealCorrupt hides. A
// damaged MP3 frame also takes the bit reservoir of the next two or three.
const maxConcealed = 16

// silence replaces the output of a packet that failed to decode with silence
// for its duration. Without a duration, the packet produces nothing.
func (r *packetReader[T]) silence(p Packet) {
	r.accN, r.lent = 0, nil
	if p.Duration == NoTime || p.Duration <= 0 {
		return
	}
	n := int(r.ticksToFrames(p.Duration))
	var zero T
	if r.enc.Kind == audio.UnsignedPCM {
		zero = T(uint32(1) << (r.enc.Bits - 1))
	}
	for ch := range r.acc {
		if len(r.acc[ch]) < n {
			r.acc[ch] = make([]T, n)
		}
		for i := range r.acc[ch][:n] {
			r.acc[ch][i] = zero
		}
	}
	r.accN = n
}

// flush drains the decoder's held-back output at the end of a stream.
func (r *packetReader[T]) flush() error {
	r.accN, r.lent = 0, nil
	if err := r.dec.Flush(r.emitFn); err != nil {
		return err
	}
	src, n := r.output()
	from := max(min(r.dropUntil-r.decPos, n), 0)
	r.decPos += n
	r.retain(src, from, n)
	return nil
}

// retain makes src[from:to] the current block, within the stream's length.
func (r *packetReader[T]) retain(src audio.Buffer[T], from, to int64) {
	if r.left >= 0 {
		to = min(to, from+r.left)
	}
	if to <= from {
		return
	}
	if r.left >= 0 {
		r.left -= to - from
	}
	for ch := range r.blk {
		r.blk[ch] = src[ch][from:to:to]
	}
	r.nblk, r.taken = int(to-from), 0
	r.produced += to - from
}

// seekFrame positions the reader at a presented frame.
func (r *packetReader[T]) seekFrame(frame int64) error {
	if r.closed {
		return io.ErrClosedPipe
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if frame < 0 {
		return fmt.Errorf("media: invalid seek frame %d", frame)
	}
	count, known := r.frameCount()
	if known && frame > count {
		return fmt.Errorf("media: invalid seek frame %d beyond %d", frame, count)
	}
	var terminal error
	if known && frame == count {
		terminal = io.EOF
	} else {
		target := frame + r.preSkip
		ticks := r.framesToTicks(target)
		if r.preRoll != nil {
			ticks -= r.preRoll.PreRoll()
		}
		landed, err := r.seeker.SeekPacket(r.sel, max(ticks, 0))
		switch {
		case err != nil && !known && errors.Is(err, io.EOF):
			// Without a known length, a target past the end lands at the
			// end, and the next read reports it.
			terminal = io.EOF
		case err != nil:
			return err
		default:
			if landed == NoTime {
				return fmt.Errorf("media: %w: seek landed without a time", ErrUnsupported)
			}
			if err := r.dec.Reset(); err != nil {
				return err
			}
			r.decPos = r.ticksToFrames(landed)
			if r.decPos > target {
				return fmt.Errorf("media: seek landed %d frames after its target", r.decPos-target)
			}
			r.dropUntil, r.needStart = target, false
		}
	}
	r.terminal, r.held, r.switchTo = terminal, nil, -1
	r.accN, r.lent, r.nblk, r.taken = 0, nil, 0, 0
	r.produced, r.delivered, r.queue = frame, frame, nil
	r.left = -1
	if r.stream.Frames >= 0 && !r.stream.FramesEstimated {
		r.left = max(r.lengthFrames(r.stream.Frames)-frame, 0)
	}
	for _, source := range r.sources {
		_ = source.TakeMetadataUpdates()
	}
	r.inband = tag.Metadata{}
	r.base = tag.WithFallback(r.stream.Metadata, fileMetadata(r.dem))
	r.recompose()
	r.updates = []tag.Update{{Frame: frame, Exact: true, Metadata: r.metadata}}
	return nil
}

// sourceReader adapts a PCM source, such as a rendered module or a
// resampled reader, to Reader.
type sourceReader[T audio.Sample] struct {
	ctx     context.Context
	src     audio.Source[T]
	format  audio.Format
	meta    func() tag.Metadata
	take    func() []tag.Update // Optional.
	closeFn func() error        // Optional.
	native  func() audio.Encoding

	// Frame offsets of take, converted when the rates differ.
	inRate, outRate int

	buf, view audio.Buffer[T]
	err       error // A terminal error held back until the block is read.
	queued    []tag.Update
	closed    bool
}

func (s *sourceReader[T]) PCMFormat() audio.Format { return s.format.Clone() }

func (s *sourceReader[T]) Metadata() tag.Metadata { return s.meta() }

func (s *sourceReader[T]) SourceEncoding() audio.Encoding { return s.native() }

func (s *sourceReader[T]) TakeMetadataUpdates() []tag.Update {
	updates := s.queued
	s.queued = nil
	if s.take == nil {
		return updates
	}
	for _, u := range s.take() {
		if s.inRate != s.outRate {
			frame, ok := convertFrame(u.Frame, s.inRate, s.outRate)
			if !ok {
				continue
			}
			u.Frame = frame
		}
		updates = append(updates, u)
	}
	return updates
}

func (s *sourceReader[T]) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	var err error
	if s.closeFn != nil {
		err = s.closeFn()
	}
	if closer, ok := any(s.src).(io.Closer); ok && s.closeFn == nil {
		err = errors.Join(err, closer.Close())
	}
	return err
}

func (s *sourceReader[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.err != nil {
		return 0, s.err
	}
	if source, ok := s.src.(audio.ContextSource[T]); ok {
		return source.ReadFramesContext(s.ctx, dst)
	}
	return s.src.ReadFrames(dst)
}

func (s *sourceReader[T]) NextBlock() (audio.Buffer[T], error) {
	const frames = 1024
	if s.buf == nil {
		s.buf = audio.NewBuffer[T](len(s.format.Layout), frames)
		s.view = make(audio.Buffer[T], len(s.format.Layout))
	}
	n, err := s.ReadFrames(s.buf)
	if n == 0 {
		if err == nil {
			err = io.ErrNoProgress
		}
		return nil, err
	}
	s.err = err
	for ch := range s.buf {
		s.view[ch] = s.buf[ch][:n:n]
	}
	return s.view, nil
}

// seekHook wraps a source's seek so the reader forgets held-back state and
// replaces its metadata updates with one at the new position.
func (s *sourceReader[T]) seekHook(seek func(int64) error, count func() (int64, bool)) func(int64) error {
	return func(frame int64) error {
		if s.closed {
			return io.ErrClosedPipe
		}
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if count != nil {
			if n, known := count(); known && frame > n {
				return fmt.Errorf("media: invalid seek frame %d beyond %d", frame, n)
			}
		}
		if err := seek(frame); err != nil {
			return err
		}
		s.err = nil
		if s.take != nil {
			_ = s.take()
		}
		s.queued = []tag.Update{{Frame: frame, Exact: true, Metadata: s.meta()}}
		return nil
	}
}

// newSequencerReader renders a tracker module. The requested rate goes to the
// renderer, and the reader resamples only if the renderer answers at another.
func newSequencerReader[T audio.Sample](ctx context.Context, op *opened, cfg readerConfig) (Reader[T], error) {
	module, err := op.sequencer.Load(ctx, op.trackR, op.load)
	if err != nil {
		return nil, err
	}
	var rendered interface{ PCMFormat() audio.Format } // For capabilities.
	var src audio.Source[T]
	if fm, ok := module.(FloatModule); ok {
		src, rendered, err = renderModule[T](fm.NewFloatSource(ctx, cfg.sampleRate, cfg.output))
	} else {
		src, rendered, err = renderModule[T](module.NewSource(ctx, cfg.sampleRate))
	}
	if err != nil {
		return nil, err
	}
	native := rendered.PCMFormat()
	rate := native.RateHz
	if cfg.sampleRate != 0 && cfg.sampleRate != rate {
		src, err = audio.ResampleSource(src, cfg.sampleRate)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedSampleRate, err)
		}
		rate = cfg.sampleRate
	}
	meta := tag.WithFallback(module.Metadata(), op.lead)
	s := &sourceReader[T]{
		ctx:    ctx,
		src:    src,
		format: src.PCMFormat(),
		meta:   func() tag.Metadata { return meta },
		native: func() audio.Encoding { return native.Encoding },
	}
	var count func() (int64, bool)
	if counter, ok := any(rendered).(audio.FrameCounter); ok {
		count = func() (int64, bool) {
			n, known := counter.FrameCount()
			if !known || rate == native.RateHz {
				return n, known
			}
			return convertFrame(n, native.RateHz, rate)
		}
	}
	var seek func(int64) error
	if seeker, ok := src.(audio.FrameSeeker); ok {
		seek = s.seekHook(seeker.SeekFrame, count)
	}
	return withCapabilities[T](s, seek, count, rate), nil
}

// renderModule converts a rendered module source to T at the depth T holds.
// It also returns the rendered source, for its capabilities.
func renderModule[T, From audio.Sample](rendered audio.Source[From], err error) (audio.Source[T], audio.Source[From], error) {
	if err != nil {
		return nil, nil, err
	}
	src, err := audio.ConvertSource[T, From](rendered, outputEncoding[T](rendered.PCMFormat().Encoding))
	if err != nil {
		return nil, nil, err
	}
	return src, rendered, nil
}

// dsdSource reads the packed bytes of a DSD stream.
type dsdSource struct {
	dem     Demuxer
	stream  int
	format  DSDFormat
	expand  DSDExpander // Nil when packets are already canonical.
	info    Stream
	buf     []byte
	pending []byte
	left    int64 // Bytes left to deliver, or -1.
	pos     int64 // Bytes delivered.
	err     error
}

// dsdSeeker adds byte seeking when the demuxer can seek packets.
type dsdSeeker struct {
	*dsdSource
	seeker PacketSeeker
}

// NewDSDSource reads a one-bit stream as packed bytes in the DSDSource
// layout: one byte per channel in layout order, earliest bit first. Native
// DSD needs no decoder. A stream of the codec "dsd" is read as stored; a
// stream whose registered codec implements DSDExpander, such as "dst", is
// expanded packet by packet; any other codec fails with ErrUnsupported. The
// source owns d and closes it on Close. If the
// demuxer can seek packets, the source also implements io.Seeker over its
// bytes, in whole channel groups.
func NewDSDSource(d Demuxer, stream int) (DSDSource, error) {
	streams := d.Streams()
	if stream < 0 || stream >= len(streams) {
		return nil, fmt.Errorf("%w: stream %d of %d", ErrUnsupported, stream, len(streams))
	}
	format := streams[stream].DSD
	if format == nil || len(format.Layout) == 0 || format.RateHz <= 0 {
		return nil, fmt.Errorf("%w: stream %d is not a DSD stream", ErrUnsupported, stream)
	}
	s := &dsdSource{dem: d, stream: stream, format: *format, left: -1}
	if codec := streams[stream].Codec; codec != "dsd" {
		registered, _ := LookupCodec(codec)
		expander, ok := registered.(DSDExpander)
		if !ok {
			return nil, fmt.Errorf("%w: stream %d holds %q, not DSD", ErrUnsupported, stream, codec)
		}
		s.expand, s.info = expander, streams[stream]
	}
	s.format.Layout = slices.Clone(format.Layout)
	if format.SampleCount > 0 {
		s.left = s.totalBytes()
	}
	if seeker, ok := capability[PacketSeeker](d); ok {
		return &dsdSeeker{s, seeker}, nil
	}
	return s, nil
}

func (s *dsdSource) channels() int64 { return int64(len(s.format.Layout)) }

func (s *dsdSource) totalBytes() int64 {
	return (s.format.SampleCount + 7) / 8 * s.channels()
}

func (s *dsdSource) DSDFormat() DSDFormat {
	f := s.format
	f.Layout = slices.Clone(f.Layout)
	return f
}

func (s *dsdSource) Close() error { return s.dem.Close() }

func (s *dsdSource) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if s.left == 0 {
		return 0, io.EOF
	}
	for len(s.pending) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		pkt, err := s.dem.ReadPacket()
		if err != nil {
			s.err = err
			continue
		}
		if pkt.Stream != s.stream {
			continue
		}
		s.pending = pkt.Data
		if s.expand != nil {
			var xerr error
			if s.buf, xerr = s.expand.ExpandDSD(s.buf[:0], s.info, pkt); xerr != nil {
				s.err = xerr
				continue
			}
			s.pending = s.buf
		}
	}
	n := copy(p, s.pending)
	if s.left >= 0 && int64(n) > s.left {
		n = int(s.left)
	}
	s.pending = s.pending[n:]
	s.pos += int64(n)
	if s.left >= 0 {
		s.left -= int64(n)
	}
	return n, nil
}

func (s *dsdSeeker) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += s.pos
	case io.SeekEnd:
		if s.format.SampleCount <= 0 {
			return 0, fmt.Errorf("%w: DSD length unknown", ErrSeekRequired)
		}
		offset += s.totalBytes()
	default:
		return 0, fmt.Errorf("media: invalid whence %d", whence)
	}
	channels := s.channels()
	if offset < 0 || offset%channels != 0 {
		return 0, fmt.Errorf("media: invalid DSD seek offset %d", offset)
	}
	total := int64(-1)
	if s.format.SampleCount > 0 {
		total = s.totalBytes()
		if offset > total {
			return 0, fmt.Errorf("media: DSD seek offset %d beyond %d", offset, total)
		}
	}
	s.pending, s.err = nil, nil
	if total >= 0 && offset == total {
		s.left, s.pos = 0, offset
		return offset, nil
	}
	landed, err := s.seeker.SeekPacket(s.stream, offset/channels*8)
	if err != nil {
		return 0, err
	}
	if landed == NoTime || landed < 0 || landed > offset/channels*8 {
		return 0, fmt.Errorf("%w: DSD seek landed at %d", ErrUnsupported, landed)
	}
	s.pos = landed / 8 * channels
	if total >= 0 {
		s.left = total - s.pos
	}
	// Discard the bytes between the landed packet and the target.
	if skip := offset - s.pos; skip > 0 {
		if _, err := io.CopyN(io.Discard, s.dsdSource, skip); err != nil {
			return 0, err
		}
	}
	return offset, nil
}
