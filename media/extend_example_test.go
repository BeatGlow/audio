package media_test

// These examples build a small format, "toy", from the four extension points
// of the media package. docs/extending.md walks through them. The toy file is
//
//	"TOY1", rate (uint32), channels (uint8), frames (uint32, or all ones when
//	unknown), title length (uint8), title, then packets of length (uint16)
//	and that many bytes of interleaved signed 8-bit samples.
//
// A real package registers in init, so that importing it is enough. The
// examples register through a sync.OnceFunc because a test binary runs them
// in one process.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/tag"
)

const (
	toyName     = "toy"
	toyMagic    = "TOY1"
	toyNativeID = "S8"
	toyCodecID  = media.CodecID("toy-s8")
	toyUnknown  = 0xffffffff
)

var toyEncoding = audio.Encoding{Kind: audio.SignedPCM, Bits: 8}

var registerToy = sync.OnceFunc(func() {
	media.RegisterContainer(toyContainer{})
	media.RegisterCodec(toyCodec{})
	media.RegisterMapping(toyMapping{})
})

var registerToySequencer = sync.OnceFunc(func() { media.RegisterSequencer(toySequencer{}) })

// The container.

type toyContainer struct{}

var (
	_ media.DemuxContainer = toyContainer{}
	_ media.MuxContainer   = toyContainer{}
)

func (toyContainer) Name() string         { return toyName }
func (toyContainer) Extensions() []string { return []string{".toy"} }

// Accepts reports the codecs the muxer can hold.
func (toyContainer) Accepts(id media.CodecID) bool { return id == toyCodecID }

// Probe validates the signature. It returns false, not an error, for another
// format, and io.ErrUnexpectedEOF for a file cut inside the signature.
func (toyContainer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [len(toyMagic)]byte
	if n, err := r.ReadAt(head[:], 0); n < len(head) {
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		if media.CutShort(r, size, toyMagic) {
			return false, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	return string(head[:]) == toyMagic, nil
}

func (toyContainer) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if o.TrackSelected {
		return nil, media.ErrTrackSelectionUnsupported
	}
	// A real demuxer reads on demand. The toy keeps the file in memory.
	data, err := io.ReadAll(in.Reader)
	if err != nil {
		return nil, err
	}
	if len(data) < 14 || string(data[:4]) != toyMagic {
		return nil, fmt.Errorf("toy: %w", io.ErrUnexpectedEOF)
	}
	rate := int(binary.LittleEndian.Uint32(data[4:]))
	channels := int(data[8])
	frames := int64(binary.LittleEndian.Uint32(data[9:]))
	titleEnd := 14 + int(data[13])
	if titleEnd > len(data) || channels < 1 || channels > 2 || rate <= 0 {
		return nil, fmt.Errorf("toy: %w: bad header", media.ErrUnsupported)
	}

	// The mapping turns the container's own naming into a Stream.
	layout := audio.MonoLayout
	if channels == 2 {
		layout = audio.StereoLayout
	}
	stream, match := media.Identify(toyName, media.NativeStream{
		ID:     toyNativeID,
		Format: audio.Format{RateHz: rate, Layout: layout, Encoding: toyEncoding},
	})
	if match != media.Matched {
		return nil, fmt.Errorf("toy: %w: no mapping for %q", media.ErrUnsupported, toyNativeID)
	}
	stream.Frames = media.NoTime
	if frames != toyUnknown {
		stream.Frames = frames
	}

	d := &toyDemuxer{streams: []media.Stream{stream}, frames: stream.Frames}
	if o.Metadata != media.MetadataNone && titleEnd > 14 {
		d.meta = tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{string(data[14:titleEnd])}}}, nil)
	}
	var pts int64
	for rest := data[titleEnd:]; len(rest) > 0; {
		if len(rest) < 2 || len(rest) < 2+int(binary.LittleEndian.Uint16(rest)) {
			return nil, fmt.Errorf("toy: %w", io.ErrUnexpectedEOF)
		}
		n := int(binary.LittleEndian.Uint16(rest))
		d.packets = append(d.packets, media.Packet{
			Data: rest[2 : 2+n], PTS: pts, Duration: int64(n / channels),
			End: media.NoTime, Sync: true, Offset: -1,
		})
		pts += int64(n / channels)
		rest = rest[2+n:]
	}
	return d, nil
}

// The demuxer. Streams, ReadPacket and Close are required. PacketSeeker,
// StreamLengther and MetadataSource are optional capabilities.

type toyDemuxer struct {
	streams []media.Stream
	packets []media.Packet
	next    int
	frames  int64
	meta    tag.Metadata
}

var (
	_ media.Demuxer        = (*toyDemuxer)(nil)
	_ media.PacketSeeker   = (*toyDemuxer)(nil)
	_ media.StreamLengther = (*toyDemuxer)(nil)
	_ media.MetadataSource = (*toyDemuxer)(nil)
)

func (d *toyDemuxer) Streams() []media.Stream { return d.streams }

func (d *toyDemuxer) ReadPacket() (media.Packet, error) {
	if d.next >= len(d.packets) {
		return media.Packet{}, io.EOF
	}
	d.next++
	return d.packets[d.next-1], nil
}

func (d *toyDemuxer) Close() error { return nil } // The input stays open.

// SeekPacket positions the next ReadPacket at the last sync packet at or
// before pts and returns its time.
func (d *toyDemuxer) SeekPacket(_ int, pts int64) (int64, error) {
	i := 0
	for i+1 < len(d.packets) && d.packets[i+1].PTS <= pts {
		i++
	}
	d.next = i
	if len(d.packets) == 0 {
		return 0, nil
	}
	return d.packets[i].PTS, nil
}

func (d *toyDemuxer) StreamLength(int) (int64, bool) { return d.frames, d.frames != media.NoTime }

func (d *toyDemuxer) Metadata() tag.Metadata { return d.meta }

func (d *toyDemuxer) TakeMetadataUpdates() []tag.Update { return nil }

// The muxer.

func (toyContainer) NewMuxer(_ context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	if o.Strict && len(o.Metadata.Artwork()) > 0 {
		return nil, fmt.Errorf("toy: %w: artwork", media.ErrUnsupportedOption)
	}
	return &toyMuxer{w: w, opts: o}, nil
}

type toyMuxer struct {
	w     io.Writer
	opts  media.MuxOptions
	added bool
}

var _ media.Muxer = (*toyMuxer)(nil)

// AddStream writes the header, which needs the stream's rate and layout.
func (m *toyMuxer) AddStream(s media.Stream) (int, error) {
	native, _, err := toyMapping{}.Describe(s)
	if err != nil {
		return 0, err
	}
	if m.added {
		return 0, fmt.Errorf("toy: %w: one stream only", media.ErrUnsupported)
	}
	frames := uint32(toyUnknown)
	if m.opts.FramesKnown {
		frames = uint32(m.opts.Frames)
	}
	title := m.opts.Metadata.Title()
	if len(title) > 255 {
		title = title[:255]
	}
	header := append([]byte(toyMagic), make([]byte, 10)...)
	binary.LittleEndian.PutUint32(header[4:], uint32(native.Format.RateHz))
	header[8] = byte(len(native.Format.Layout))
	binary.LittleEndian.PutUint32(header[9:], frames)
	header[13] = byte(len(title))
	header = append(header, title...)
	if _, err := m.w.Write(header); err != nil {
		return 0, err
	}
	m.added = true
	return 0, nil
}

// WritePacket writes the packet before it returns, so the data need not be
// copied.
func (m *toyMuxer) WritePacket(p media.Packet) error {
	var length [2]byte
	binary.LittleEndian.PutUint16(length[:], uint16(len(p.Data)))
	if _, err := m.w.Write(length[:]); err != nil {
		return err
	}
	_, err := m.w.Write(p.Data)
	return err
}

// Finish receives the encoder's final stream. The toy checks the length it
// declared in the header.
func (m *toyMuxer) Finish(final []media.Stream) error {
	if m.opts.FramesKnown && final[0].Frames != m.opts.Frames {
		return fmt.Errorf("toy: %w: header declares %d frames, stream has %d",
			media.ErrFrameCount, m.opts.Frames, final[0].Frames)
	}
	return nil
}

// Abort releases the muxer. The toy holds nothing.
func (m *toyMuxer) Abort() error { return nil }

// The mapping.

type toyMapping struct{}

var _ media.Mapping = toyMapping{}

func (toyMapping) Container() string    { return toyName }
func (toyMapping) Codec() media.CodecID { return toyCodecID }

// Identify recognizes the container's name for the codec.
func (toyMapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != toyNativeID {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec: toyCodecID, NativeID: n.ID, Format: n.Format,
		TimeBase: n.Format.RateHz, Frames: media.NoTime,
	}, media.Matched
}

// Describe gives the container's form of a stream and the order in which the
// container stores the planes. A nil order keeps the layout order.
func (toyMapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != toyCodecID || len(s.Format.Layout) == 0 || len(s.Format.Layout) > 2 {
		return media.NativeStream{}, nil, fmt.Errorf("toy: %w: codec %q with %d channels",
			media.ErrUnsupported, s.Codec, len(s.Format.Layout))
	}
	return media.NativeStream{ID: toyNativeID, Format: s.Format}, nil, nil
}

// The codec.

type toyCodec struct{}

var (
	_ media.DecodeCodec = toyCodec{}
	_ media.EncodeCodec = toyCodec{}
	_ media.RateDecoder = toyCodec{}
)

func (toyCodec) ID() media.CodecID { return toyCodecID }

func (toyCodec) NewDecoder(_ context.Context, s media.Stream) (media.PacketDecoder, error) {
	if s.Format.Encoding != toyEncoding || len(s.Format.Layout) == 0 {
		return nil, fmt.Errorf("toy: %w: %+v", audio.ErrFormat, s.Format)
	}
	return &toyDecoder{format: s.Format.Clone(), out: make(audio.Buffer[int32], len(s.Format.Layout))}, nil
}

// NewDecoderAt is for a codec that makes PCM at a chosen rate better than a
// general resampler. The toy only accepts its own rate.
func (c toyCodec) NewDecoderAt(ctx context.Context, s media.Stream, rateHz int) (media.PacketDecoder, error) {
	if rateHz != s.Format.RateHz {
		return nil, fmt.Errorf("toy: %w: %d Hz", audio.ErrUnsupportedSampleRate, rateHz)
	}
	return c.NewDecoder(ctx, s)
}

func (toyCodec) NewEncoder(_ context.Context, pcm audio.Format, _ media.EncodeOptions) (media.PacketEncoder, error) {
	if pcm.Encoding != toyEncoding || len(pcm.Layout) == 0 || len(pcm.Layout) > 2 {
		return nil, fmt.Errorf("toy: %w: %+v", audio.ErrFormat, pcm)
	}
	return &toyEncoder{format: pcm.Clone(), frames: media.NoTime}, nil
}

type toyDecoder struct {
	format audio.Format
	out    audio.Buffer[int32]
}

var _ media.PacketDecoder = (*toyDecoder)(nil)

func (d *toyDecoder) PCMFormat() audio.Format { return d.format.Clone() }

// Decode emits the packet as one block. The block stays valid until the next
// call, so the decoder reuses its planes.
func (d *toyDecoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	channels := len(d.out)
	if len(p.Data)%channels != 0 {
		return fmt.Errorf("toy: %w: %d bytes for %d channels", audio.ErrFormat, len(p.Data), channels)
	}
	frames := len(p.Data) / channels
	for ch := range d.out {
		d.out[ch] = slices.Grow(d.out[ch][:0], frames)[:frames]
	}
	for i, b := range p.Data {
		d.out[i%channels][i/channels] = int32(int8(b))
	}
	return emit(d.out)
}

func (d *toyDecoder) Flush(func(audio.Block) error) error { return nil } // Nothing is held back.
func (d *toyDecoder) Reset() error                        { return nil } // No state to clear after a seek.
func (d *toyDecoder) Close() error                        { return nil }

// toyHistoryDecoder stands for a decoder with history, which needs samples
// before a seek target. It reports how many ticks to start early.
type toyHistoryDecoder struct{ toyDecoder }

func (toyHistoryDecoder) PreRoll() int64 { return 480 }

var _ media.PreRoller = toyHistoryDecoder{}

type toyEncoder struct {
	format audio.Format
	frames int64 // NoTime until Flush, then the number of input frames.
	total  int64
	data   []byte
}

var _ media.PacketEncoder = (*toyEncoder)(nil)

// Stream describes the output. After Flush it carries the final length.
func (e *toyEncoder) Stream() media.Stream {
	return media.Stream{
		Codec: toyCodecID, Format: e.format.Clone(),
		TimeBase: e.format.RateHz, Frames: e.frames,
	}
}

// Encode receives audio.Buffer[int32] for signed PCM. The packet data is valid
// only during the emit call, so the encoder reuses its buffer.
func (e *toyEncoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	buf, ok := pcm.(audio.Buffer[int32])
	if !ok {
		return fmt.Errorf("toy: %w: block is %T", audio.ErrFormat, pcm)
	}
	channels := len(buf)
	perPacket := 65535 / channels
	for from := 0; from < buf.Frames(); from += perPacket {
		to := min(from+perPacket, buf.Frames())
		e.data = e.data[:0]
		for i := from; i < to; i++ {
			for ch := range channels {
				e.data = append(e.data, byte(int8(buf[ch][i])))
			}
		}
		err := emit(media.Packet{
			Data: e.data, PTS: e.total, Duration: int64(to - from),
			End: media.NoTime, Sync: true, Offset: -1,
		})
		if err != nil {
			return err
		}
		e.total += int64(to - from)
	}
	return nil
}

// Flush emits what the encoder holds back. The toy holds nothing, but it
// records the final length for Stream.
func (e *toyEncoder) Flush(func(media.Packet) error) error {
	e.frames = e.total
	return nil
}

func (e *toyEncoder) Close() error { return nil }

// Optional capabilities of the container and the codec. Each is a separate
// interface, found by type assertion.

// ConfigRewriter: the muxer writes each stream's final Config back at Finish.
type toyRewritingContainer struct{ toyContainer }

func (toyRewritingContainer) RewritesConfig() bool { return true }

var _ media.ConfigRewriter = toyRewritingContainer{}

// ForwardDescriber: describe the streams from the start of a forward-only
// input, for a container whose demuxer needs random access.
type toyForwardContainer struct{ toyContainer }

func (c toyForwardContainer) DescribeForward(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	return c.NewDemuxer(ctx, in, o)
}

var _ media.ForwardDescriber = toyForwardContainer{}

// DSDExpander: turn the packets of a one-bit codec into canonical DSD bytes.
type toyOneBitCodec struct{}

func (toyOneBitCodec) ID() media.CodecID { return "toy-dsd" }

func (toyOneBitCodec) ExpandDSD(dst []byte, _ media.Stream, p media.Packet) ([]byte, error) {
	if len(p.Data) == 0 {
		return append(dst, 0x69), nil // An empty packet is DSD silence.
	}
	return append(dst, p.Data...), nil
}

var _ media.DSDExpander = toyOneBitCodec{}

// ExampleRegisterContainer registers the toy container with its codec and
// mapping, writes a file through media.NewWriter and reads it back through
// media.NewReader.
func ExampleRegisterContainer() {
	registerToy()
	ctx := context.Background()

	pcm := audio.Format{RateHz: 8000, Layout: audio.StereoLayout, Encoding: toyEncoding}
	var file bytes.Buffer
	w, err := media.NewWriter[int32](ctx, &file, toyContainer{}, toyCodec{}, pcm,
		media.WithFrameCount(4),
		media.WithMetadata(tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Demo"}}}, nil)),
	)
	if err != nil {
		panic(err)
	}
	if _, err := w.WriteFrames(audio.Buffer[int32]{{1, 2, 3, 4}, {-1, -2, -3, -4}}); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}

	r, err := media.NewReader[int32](ctx, bytes.NewReader(file.Bytes()))
	if err != nil {
		panic(err)
	}
	defer func() { _ = r.Close() }()
	fmt.Println(r.Metadata().Title(), r.PCMFormat().RateHz)

	// The demuxer can seek packets, so the reader can seek frames.
	if err := r.(audio.FrameSeeker).SeekFrame(2); err != nil {
		panic(err)
	}
	dst := audio.Buffer[int32]{make([]int32, 4), make([]int32, 4)}
	n, err := r.ReadFrames(dst)
	if err != nil && err != io.EOF {
		panic(err)
	}
	fmt.Println(n, dst[0][:n], dst[1][:n])

	// Output:
	// Demo 8000
	// 2 [3 4] [-3 -4]
}

// ExampleRegisterCodec looks the toy codec up and runs its encoder and
// decoder without a container.
func ExampleRegisterCodec() {
	registerToy()
	ctx := context.Background()
	registered, ok := media.LookupCodec(toyCodecID)
	if !ok {
		panic("toy codec is not registered")
	}

	pcm := audio.Format{RateHz: 8000, Layout: audio.StereoLayout, Encoding: toyEncoding}
	enc, err := registered.(media.EncodeCodec).NewEncoder(ctx, pcm, media.EncodeOptions{})
	if err != nil {
		panic(err)
	}
	defer func() { _ = enc.Close() }()

	// Packet data is valid only during emit, so keep a copy.
	var packets []media.Packet
	keep := func(p media.Packet) error {
		p.Data = slices.Clone(p.Data)
		packets = append(packets, p)
		return nil
	}
	if err := enc.Encode(audio.Buffer[int32]{{1, -2, 3}, {4, 5, -6}}, keep); err != nil {
		panic(err)
	}
	if err := enc.Flush(keep); err != nil {
		panic(err)
	}
	stream := enc.Stream()
	fmt.Printf("%v %v %v\n", len(packets), packets[0].Data, stream.Frames)

	dec, err := registered.(media.DecodeCodec).NewDecoder(ctx, stream)
	if err != nil {
		panic(err)
	}
	defer func() { _ = dec.Close() }()
	err = dec.Decode(packets[0], func(b audio.Block) error {
		fmt.Println(b.(audio.Buffer[int32]))
		return nil
	})
	if err != nil {
		panic(err)
	}

	// Output:
	// 1 [1 4 254 5 3 250] 3
	// [[1 -2 3] [4 5 -6]]
}

// ExampleRegisterMapping asks the registered mappings of a container to
// identify a native stream and describe a Stream in return.
func ExampleRegisterMapping() {
	registerToy()
	pcm := audio.Format{RateHz: 8000, Layout: audio.StereoLayout, Encoding: toyEncoding}

	stream, match := media.Identify(toyName, media.NativeStream{ID: toyNativeID, Format: pcm})
	fmt.Println(stream.Codec, match == media.Matched)

	_, match = media.Identify(toyName, media.NativeStream{ID: "other", Format: pcm})
	fmt.Println(match == media.NoMatch)

	mapping := media.Mappings(toyName)[0]
	native, planes, err := mapping.Describe(stream)
	if err != nil {
		panic(err)
	}
	fmt.Println(native.ID, planes == nil)

	// Output:
	// toy-s8 true
	// true
	// S8 true
}

// toySequencer loads modules that start with "TMOD" and hold a title.

type toySequencer struct{}

var _ media.Sequencer = toySequencer{}

func (toySequencer) Name() string         { return "toymod" }
func (toySequencer) Extensions() []string { return []string{".tmod"} }

func (toySequencer) Probe(_ context.Context, r io.ReaderAt, _ int64) (bool, error) {
	var head [4]byte
	if n, err := r.ReadAt(head[:], 0); n < len(head) {
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		return false, nil
	}
	return string(head[:]) == "TMOD", nil
}

func (toySequencer) Load(_ context.Context, r io.Reader, o media.LoadOptions) (media.Module, error) {
	if o.TrackSelected {
		return nil, media.ErrTrackSelectionUnsupported
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if len(data) < 4 {
		return nil, fmt.Errorf("toymod: %w", io.ErrUnexpectedEOF)
	}
	return toyModule{title: string(data[4:])}, nil
}

type toyModule struct{ title string }

var _ media.Module = toyModule{}

func (m toyModule) Metadata() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{m.title}}}, nil)
}

// NewSource renders stereo signed 16-bit PCM in int32. A zero rate means
// 48 kHz. The toy plays four frames and stops.
func (toyModule) NewSource(_ context.Context, rateHz int) (audio.Source[int32], error) {
	if rateHz == 0 {
		rateHz = 48000
	}
	format := audio.Format{RateHz: rateHz, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	return &toySource{format: format, left: 4}, nil
}

type toySource struct {
	format audio.Format
	pos    int32
	left   int
}

func (s *toySource) PCMFormat() audio.Format { return s.format.Clone() }

func (s *toySource) ReadFrames(dst audio.Buffer[int32]) (int, error) {
	n := min(dst.Frames(), s.left)
	for i := range n {
		dst[0][i], dst[1][i] = (s.pos+int32(i))*1000, -(s.pos+int32(i))*1000
	}
	s.pos += int32(n)
	s.left -= n
	if s.left == 0 {
		return n, io.EOF
	}
	return n, nil
}

// ExampleRegisterSequencer registers a sequencer and plays a module through
// media.NewReader.
func ExampleRegisterSequencer() {
	registerToySequencer()

	r, err := media.NewReader[int32](context.Background(), bytes.NewReader([]byte("TMODSong")))
	if err != nil {
		panic(err)
	}
	defer func() { _ = r.Close() }()
	dst := audio.Buffer[int32]{make([]int32, 8), make([]int32, 8)}
	n, err := r.ReadFrames(dst)
	if err != nil && err != io.EOF {
		panic(err)
	}
	fmt.Println(r.Metadata().Title(), r.PCMFormat().RateHz, n, dst[0][:n])

	// Output: Song 48000 4 [0 1000 2000 3000]
}
