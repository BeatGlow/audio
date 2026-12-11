package golden_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	mediadsd "github.com/BeatGlow/audio/media/codec/dsd"
	mediadts "github.com/BeatGlow/audio/media/codec/dts"
	"github.com/BeatGlow/audio/media/container/aac"
	"github.com/BeatGlow/audio/media/container/aiff"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/media/container/dsf"
	flacContainer "github.com/BeatGlow/audio/media/container/flac"
	"github.com/BeatGlow/audio/media/container/matroska"
	"github.com/BeatGlow/audio/media/container/mp3"
	"github.com/BeatGlow/audio/media/container/mp4"
	"github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/media/container/wave"
	_ "github.com/BeatGlow/audio/media/sequencer/all"
	"github.com/BeatGlow/audio/tag"
)

// api is the adapter between the golden cases and the media API.
var api subject = mediaAPI{}

type mediaAPI struct{}

// sentinels maps API-neutral names to the errors that carry them.
var sentinels = []struct {
	name string
	errs []error
}{
	{"unsupported-format", []error{media.ErrUnsupported}},
	{"no-audio", []error{media.ErrNoAudio}},
	{"seek-required", []error{media.ErrSeekRequired}},
	{"pcm-format", []error{audio.ErrFormat}},
	{"unsupported-sample-rate", []error{audio.ErrUnsupportedSampleRate}},
	{"invalid-track", []error{audio.ErrInvalidTrack}},
	{"track-selection-unsupported", []error{media.ErrTrackSelectionUnsupported}},
	{"packet-limit", []error{media.ErrPacketLimit}},
	{"encode-frame-count", []error{media.ErrFrameCount}},
	{"unsupported-encode-option", []error{media.ErrUnsupportedOption}},
	{"encoder-aborted", []error{media.ErrAborted}},
	{"nil-context", []error{audio.ErrNilContext}},
	{"eof", []error{io.EOF}},
	{"unexpected-eof", []error{io.ErrUnexpectedEOF}},
	{"closed-pipe", []error{io.ErrClosedPipe}},
	{"short-write", []error{io.ErrShortWrite}},
	{"no-progress", []error{io.ErrNoProgress}},
	{"canceled", []error{context.Canceled}},
	{"errors-unsupported", []error{errors.ErrUnsupported}},
}

func (mediaAPI) errorClasses(err error) string {
	if err == nil {
		return "ok"
	}
	var names []string
	for _, sentinel := range sentinels {
		for _, target := range sentinel.errs {
			if errors.Is(err, target) {
				names = append(names, sentinel.name)
				break
			}
		}
	}
	if len(names) == 0 {
		return "other"
	}
	return strings.Join(names, "+")
}

func (s source) reader() (io.Reader, func(), error) {
	var r io.Reader = bytes.NewReader(s.data)
	done := func() {}
	if s.file != "" {
		file, err := os.Open(s.file)
		if err != nil {
			return nil, nil, err
		}
		r, done = file, func() { _ = file.Close() }
	}
	if s.forwardOnly {
		r = struct{ io.Reader }{r}
	}
	return r, done, nil
}

func (mediaAPI) open(ctx context.Context, in source, options openOptions) (stream, error) {
	var readerOptions []media.ReaderOption
	if options.rate != nil {
		readerOptions = append(readerOptions, media.WithRateHz(*options.rate))
	}
	if options.track != nil {
		readerOptions = append(readerOptions, media.WithTrack(*options.track))
	}
	if options.icyInterval != nil {
		readerOptions = append(readerOptions, media.WithICY(*options.icyInterval, options.icyStation))
	}
	if options.packetLimit != nil {
		readerOptions = append(readerOptions, media.WithPacketLimit(*options.packetLimit))
	}
	if options.nilContext {
		ctx = nil
	}
	info := probeInput(ctx, in, options)
	switch options.samples {
	case float32Samples:
		return openTyped[float32](ctx, in, info, readerOptions)
	case int16Samples:
		return openTyped[int16](ctx, in, info, readerOptions)
	}
	native, err := nativeEncoding(ctx, info)
	if err != nil {
		// Report the error of the public constructor.
		s, openErr := openTyped[int32](ctx, in, info, readerOptions)
		if openErr == nil {
			_ = s.close()
			return nil, fmt.Errorf("golden: native encoding failed but the reader opened: %w", err)
		}
		return nil, openErr
	}
	switch {
	case native.Kind == audio.UnsignedPCM:
		return openTyped[uint32](ctx, in, info, readerOptions)
	case native.Kind == audio.SignedPCM:
		return openTyped[int32](ctx, in, info, readerOptions)
	case native.Bits == 32:
		return openTyped[float32](ctx, in, info, readerOptions)
	default:
		return openTyped[float64](ctx, in, info, readerOptions)
	}
}

// probeInput identifies the input with a separate handle, so that the open
// itself is unaffected. A failure leaves the zero value.
func probeInput(ctx context.Context, in source, options openOptions) media.Info {
	if ctx == nil {
		return media.Info{}
	}
	input, done, err := in.reader()
	if err != nil {
		return media.Info{}
	}
	defer done()
	if options.icyInterval != nil && *options.icyInterval > 0 {
		input = tagdata.NewICYReader(ctx, input, *options.icyInterval)
	}
	info, err := media.Probe(ctx, input)
	if err != nil {
		return media.Info{}
	}
	return info
}

// nativeEncoding returns the encoding of the first decodable stream before
// any conversion.
func nativeEncoding(ctx context.Context, info media.Info) (audio.Encoding, error) {
	if ctx == nil {
		return audio.Encoding{}, audio.ErrNilContext
	}
	for _, s := range info.Streams {
		if s.Codec == "" {
			if len(info.Streams) == 1 {
				// A tracker module renders signed 16-bit PCM.
				return s.Format.Encoding, nil
			}
			continue
		}
		codec, ok := media.LookupCodec(s.Codec)
		if !ok {
			continue
		}
		decoding, ok := codec.(media.DecodeCodec)
		if !ok {
			continue
		}
		decoder, err := decoding.NewDecoder(ctx, s)
		if err != nil {
			return audio.Encoding{}, err
		}
		encoding := decoder.PCMFormat().Encoding
		return encoding, decoder.Close()
	}
	return audio.Encoding{}, media.ErrUnsupported
}

func openTyped[T audio.Sample](ctx context.Context, in source, info media.Info, options []media.ReaderOption) (stream, error) {
	input, done, err := in.reader()
	if err != nil {
		return nil, err
	}
	reader, err := media.NewReader[T](ctx, input, options...)
	if err != nil {
		done()
		return nil, err
	}
	return &typedStream[T]{reader: reader, container: info.Container, done: done}, nil
}

type typedStream[T audio.Sample] struct {
	reader    media.Reader[T]
	container string
	done      func()
	buffer    audio.Buffer[T]
}

func (s *typedStream[T]) describe() description {
	d := description{format: fromFormat(s.reader.PCMFormat()), decoder: s.container}
	_, d.canSeek = s.reader.(audio.FrameSeeker)
	if counter, ok := s.reader.(audio.FrameCounter); ok {
		d.canCount = true
		d.frameCount, d.hasCount = counter.FrameCount()
	}
	if timed, ok := s.reader.(audio.DurationSource); ok {
		var duration time.Duration
		duration, d.hasDuration = timed.Duration()
		d.durationNS = duration.Nanoseconds()
	}
	return d
}

func (s *typedStream[T]) read(frames int) (block, error) {
	channels := len(s.reader.PCMFormat().Layout)
	if len(s.buffer) != channels || s.buffer.Frames() < frames {
		s.buffer = make(audio.Buffer[T], channels)
		for ch := range s.buffer {
			s.buffer[ch] = make([]T, frames)
		}
	}
	view := make(audio.Buffer[T], channels)
	for ch := range view {
		view[ch] = s.buffer[ch][:frames]
	}
	n, err := s.reader.ReadFrames(view)
	return packBlock(view, n), err
}

func (s *typedStream[T]) next() (block, error) {
	planes, err := s.reader.NextBlock()
	return packBlock(planes, planes.Frames()), err
}

func (s *typedStream[T]) seek(frame int64) error {
	seeker, ok := s.reader.(audio.FrameSeeker)
	if !ok {
		return errNoSeek
	}
	return seeker.SeekFrame(frame)
}

var errNoSeek = errors.New("golden: the stream cannot seek")

func (s *typedStream[T]) metadata() metadata { return fromMetadata(s.reader.Metadata()) }

func (s *typedStream[T]) updates() []update {
	var out []update
	for _, u := range s.reader.TakeMetadataUpdates() {
		out = append(out, update{frame: u.Frame, exact: u.Exact, metadata: fromMetadata(u.Metadata)})
	}
	return out
}

func (s *typedStream[T]) close() error {
	err := s.reader.Close()
	s.done()
	s.done = func() {}
	return err
}

func packBlock[T audio.Sample](planes audio.Buffer[T], frames int) block {
	out := block{frames: frames}
	if frames == 0 {
		return out
	}
	var zero T
	switch any(zero).(type) {
	case float32, float64:
		out.values = make([][]float64, len(planes))
		for ch, plane := range planes {
			out.values[ch] = make([]float64, frames)
			for i, v := range plane[:frames] {
				out.values[ch][i] = float64(v)
			}
		}
	}
	for i := range frames {
		for _, plane := range planes {
			switch v := any(plane[i]).(type) {
			case int16:
				out.data = binary.LittleEndian.AppendUint16(out.data, uint16(v))
			case int32:
				out.data = binary.LittleEndian.AppendUint32(out.data, uint32(v))
			case uint32:
				out.data = binary.LittleEndian.AppendUint32(out.data, v)
			case float32:
				out.data = binary.LittleEndian.AppendUint32(out.data, math.Float32bits(v))
			case float64:
				out.data = binary.LittleEndian.AppendUint64(out.data, math.Float64bits(v))
			default:
				panic(fmt.Sprintf("golden: unexpected sample type %T", v))
			}
		}
	}
	return out
}

func fromFormat(f audio.Format) pcmFormat {
	out := pcmFormat{rate: f.RateHz, bits: f.Encoding.Bits, channels: len(f.Layout)}
	for _, channel := range f.Layout {
		out.layout = append(out.layout, fmt.Sprint(channel))
	}
	switch f.Encoding.Kind {
	case audio.SignedPCM:
		out.kind = "signed"
	case audio.UnsignedPCM:
		out.kind = "unsigned"
	case audio.FloatPCM:
		out.kind = "float"
	default:
		out.kind = fmt.Sprintf("kind-%d", f.Encoding.Kind)
	}
	return out
}

var keyNames = map[tag.Key]string{
	tag.Unknown: "unknown", tag.Title: "title", tag.Artists: "artists",
	tag.Album: "album", tag.AlbumArtists: "album-artists",
	tag.NowPlaying: "now-playing", tag.Station: "station", tag.Genres: "genres",
	tag.Date: "date", tag.TrackNumber: "track-number", tag.DiscNumber: "disc-number",
	tag.TrackCount: "track-count", tag.DiscCount: "disc-count",
}

var scopeNames = map[tag.Scope]string{
	tag.ScopeFile: "file", tag.ScopeTrack: "track",
	tag.ScopeAlbum: "album", tag.ScopeStream: "stream",
}

var roleNames = map[tag.ArtworkRole]string{
	tag.ArtworkOther: "other", tag.ArtworkFront: "front", tag.ArtworkBack: "back",
}

func fromMetadata(m tag.Metadata) metadata {
	var out metadata
	for _, field := range m.SourceTags() {
		out.tags = append(out.tags, tagField{
			namespace: field.Namespace, name: field.Name, qualifier: field.Qualifier,
			values: field.Values, normalized: field.Normalized,
			hasNormalized: field.Normalized != nil,
			language:      field.Language, locale: field.Locale,
			scope: scopeNames[field.Scope], key: keyNames[field.Key],
		})
	}
	for _, image := range m.Artwork() {
		item := artwork{
			mime: image.MIMEType, role: roleNames[image.Role],
			description: image.Description, size: image.Size,
		}
		r, err := image.Open(context.Background())
		if err == nil {
			item.content, err = io.ReadAll(r)
			err = errors.Join(err, r.Close())
		}
		if err != nil {
			item.err = mediaAPI{}.errorClasses(err)
		}
		out.artwork = append(out.artwork, item)
	}
	for key := tag.Title; key <= tag.DiscCount; key++ {
		first, values := m.First(key), m.Values(key)
		if first != "" || len(values) != 0 {
			out.canonical = append(out.canonical, [2]string{keyNames[key], fmt.Sprintf("first=%q values=%q", first, values)})
		}
	}
	return out
}

func toMetadata(m metadata) tag.Metadata {
	var fields []tag.SourceTag
	for _, field := range m.tags {
		out := tag.SourceTag{
			Namespace: field.namespace, Name: field.name, Qualifier: field.qualifier,
			Values: field.values, Language: field.language,
		}
		for key, name := range keyNames {
			if name == field.key {
				out.Key = key
			}
		}
		for scope, name := range scopeNames {
			if name == field.scope {
				out.Scope = scope
			}
		}
		fields = append(fields, out)
	}
	var images []tag.Artwork
	for _, image := range m.artwork {
		var role tag.ArtworkRole
		for value, name := range roleNames {
			if name == image.role {
				role = value
			}
		}
		content := image.content
		images = append(images, tag.NewArtwork(image.mime, role, image.description, int64(len(content)),
			func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(content)), nil
			}))
	}
	return tag.NewMetadata(fields, images)
}

// inspect reports the codec ID and the rate of the first stream with a codec.
// A one-bit stream reports its one-bit rate.
func (mediaAPI) inspect(in source) (string, int) {
	input, done, err := in.reader()
	if err != nil {
		panic(err)
	}
	defer done()
	info, err := media.Probe(context.Background(), input)
	if err != nil {
		return "", 0
	}
	for _, s := range info.Streams {
		if s.Codec == "" {
			continue
		}
		if s.DSD != nil {
			return string(s.Codec), s.DSD.RateHz
		}
		return string(s.Codec), s.Format.RateHz
	}
	return "", 0
}

func (mediaAPI) readMetadata(ctx context.Context, data []byte) (metadata, error) {
	info, err := media.Probe(ctx, bytes.NewReader(data))
	// A reader reports the tags of its stream before those of the file.
	merged := info.Metadata
	for _, s := range info.Streams {
		if s.Codec != "" {
			merged = tag.WithFallback(s.Metadata, info.Metadata)
			break
		}
	}
	return fromMetadata(merged), err
}

// packetInput is the handle of an input that is already split into packets.
type packetInput struct {
	streams []media.Stream
	packets []media.Packet
}

func (*packetInput) Read([]byte) (int, error) { return 0, io.EOF }

// packetContainer opens a packetInput. It stands for a container around
// codec packets that have none of their own.
type packetContainer struct{}

func init() { media.RegisterContainer(packetContainer{}) }

func (packetContainer) Name() string         { return "golden-packets" }
func (packetContainer) Extensions() []string { return nil }

func (packetContainer) Probe(context.Context, io.ReaderAt, int64) (bool, error) { return false, nil }

func (packetContainer) MatchInput(r io.Reader) bool {
	_, ok := r.(*packetInput)
	return ok
}

func (packetContainer) NewDemuxer(_ context.Context, in media.Input, _ media.DemuxOptions) (media.Demuxer, error) {
	input, ok := in.Reader.(*packetInput)
	if !ok {
		return nil, media.ErrUnsupported
	}
	return &packetDemuxer{input: input}, nil
}

type packetDemuxer struct {
	input *packetInput
	next  int
}

func (d *packetDemuxer) Streams() []media.Stream { return d.input.streams }

func (d *packetDemuxer) ReadPacket() (media.Packet, error) {
	if d.next == len(d.input.packets) {
		return media.Packet{}, io.EOF
	}
	p := d.input.packets[d.next]
	d.next++
	return p, nil
}

func (d *packetDemuxer) Close() error { return nil }

func (mediaAPI) openPackets(ctx context.Context, in packetStream) (stream, error) {
	var handle *packetInput
	switch in.codec {
	case "alac":
		if len(in.config) < 24 {
			return nil, io.ErrUnexpectedEOF
		}
		const framesPerPacket = 4096
		rate := int(binary.BigEndian.Uint32(in.config[20:]))
		handle = &packetInput{streams: []media.Stream{{
			Codec: "alac", NativeID: "alac", Config: in.config, TimeBase: rate, Frames: in.frames,
		}}}
		for i, data := range in.packets {
			handle.packets = append(handle.packets, media.Packet{
				Data: data, PTS: int64(i) * framesPerPacket, Duration: framesPerPacket,
				End: media.NoTime, Sync: true, Offset: -1,
			})
		}
	case "opus":
		const rate = 48000
		handle = &packetInput{streams: []media.Stream{{
			Codec: "opus", NativeID: "Opus", Config: in.config, TimeBase: rate, Frames: media.NoTime,
		}}}
		for _, data := range in.packets {
			handle.packets = append(handle.packets, noTimes(data))
		}
	case "dts":
		var err error
		if handle, err = dtsPackets(in.data); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("golden: unknown packet codec %q", in.codec)
	}
	info := media.Info{Container: packetContainer{}.Name(), Streams: handle.streams}
	native, err := nativeEncoding(ctx, info)
	if err != nil {
		return nil, err
	}
	switch {
	case native.Kind == audio.UnsignedPCM:
		return openPacketReader[uint32](ctx, handle, info)
	case native.Kind == audio.SignedPCM:
		return openPacketReader[int32](ctx, handle, info)
	case native.Bits == 32:
		return openPacketReader[float32](ctx, handle, info)
	}
	return openPacketReader[float64](ctx, handle, info)
}

// noTimes is a packet that carries no times, so that the decoder's output
// length decides.
func noTimes(data []byte) media.Packet {
	return media.Packet{Data: data, PTS: media.NoTime, Duration: media.NoTime, End: media.NoTime, Sync: true, Offset: -1}
}

func openPacketReader[T audio.Sample](ctx context.Context, handle *packetInput, info media.Info) (stream, error) {
	reader, err := media.NewReader[T](ctx, handle)
	if err != nil {
		return nil, err
	}
	return &typedStream[T]{reader: reader, container: info.Container, done: func() {}}, nil
}

// dtsPackets splits an elementary DTS stream into access units.
func dtsPackets(data []byte) (*packetInput, error) {
	var packets []media.Packet
	for rest := data; len(rest) != 0; {
		size, _, err := dts.UnitSize(rest, true)
		if err != nil {
			return nil, err
		}
		if size <= 0 || size > len(rest) {
			return nil, io.ErrUnexpectedEOF
		}
		packets = append(packets, noTimes(rest[:size]))
		rest = rest[size:]
	}
	if len(packets) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	format, err := mediadts.FormatOf(packets[0].Data)
	if err != nil {
		return nil, err
	}
	return &packetInput{
		streams: []media.Stream{{Codec: "dts", NativeID: "dts", Format: format, TimeBase: format.RateHz, Frames: media.NoTime}},
		packets: packets,
	}, nil
}

// profile is one output format of the writer cases. The names are the record
// names: each one stands for a container, a codec and its settings.
type profile struct {
	name      string
	container media.MuxContainer
	// codec picks the codec for the PCM input, or reports why none fits.
	codec func(pcmFormat) (media.CodecID, error)
}

// fixedCodec is a profile that stores one codec.
func fixedCodec(id media.CodecID) func(pcmFormat) (media.CodecID, error) {
	return func(pcmFormat) (media.CodecID, error) { return id, nil }
}

// waveCodec stores the narrowest codec that holds the input.
func waveCodec(c wave.Container) func(pcmFormat) (media.CodecID, error) {
	return func(f pcmFormat) (media.CodecID, error) {
		return c.CodecFor(audio.Encoding{Kind: kindOf(f.kind), Bits: f.bits})
	}
}

func kindOf(name string) audio.Kind {
	switch name {
	case "signed":
		return audio.SignedPCM
	case "unsigned":
		return audio.UnsignedPCM
	}
	return audio.FloatPCM
}

// pcmCodec picks the PCM codec that stores the input, in the byte order. The
// widths are the storage widths of signed integers. A kind that the
// container cannot hold fails with audio.ErrFormat.
func pcmCodec(big, unsigned, float bool, widths ...int) func(pcmFormat) (media.CodecID, error) {
	order := "le"
	if big {
		order = "be"
	}
	return func(f pcmFormat) (media.CodecID, error) {
		switch {
		case f.kind == "unsigned" && unsigned:
			return "pcm-u8", nil
		case f.kind == "float" && float:
			return media.CodecID(fmt.Sprintf("pcm-f%d%s", f.bits, order)), nil
		case f.kind == "signed":
			for _, width := range widths {
				switch {
				case width == 8:
					if f.bits <= 8 {
						return "pcm-s8", nil
					}
				case f.bits <= width:
					return media.CodecID(fmt.Sprintf("pcm-s%d%s", width, order)), nil
				}
			}
		}
		return "", fmt.Errorf("%w: no codec for %s %d bits", audio.ErrFormat, f.kind, f.bits)
	}
}

func profiles() []profile {
	waveAuto := wave.Container{}
	return []profile{
		{"wav", waveAuto, waveCodec(waveAuto)},
		{"riff", wave.Container{Signature: wave.RIFF}, waveCodec(wave.Container{Signature: wave.RIFF})},
		{"rf64", wave.Container{Signature: wave.RF64}, waveCodec(wave.Container{Signature: wave.RF64})},
		{"bw64", wave.Container{Signature: wave.BW64}, waveCodec(wave.Container{Signature: wave.BW64})},
		{"wav-float32", waveAuto, fixedCodec("pcm-f32le")},
		{"wav-float64", waveAuto, fixedCodec("pcm-f64le")},
		{"wav-alaw", waveAuto, fixedCodec("alaw")},
		{"wav-mulaw", waveAuto, fixedCodec("mulaw")},
		{"aiff", aiff.Container{}, pcmCodec(true, false, false, 8, 16, 24, 32)},
		{"aifc", aiff.AIFC, pcmCodec(true, false, true, 8, 16, 24, 32)},
		{"aifc-twos", aiff.AIFCTwos, fixedCodec("pcm-s16be")},
		{"aifc-sowt", aiff.AIFC, fixedCodec("pcm-s16le")},
		{"aifc-float32", aiff.AIFC, fixedCodec("pcm-f32be")},
		{"aifc-float64", aiff.AIFC, fixedCodec("pcm-f64be")},
		{"aifc-alaw", aiff.AIFC, fixedCodec("alaw")},
		{"aifc-mulaw", aiff.AIFC, fixedCodec("mulaw")},
		{"aifc-ima4", aiff.AIFC, fixedCodec("ima4")},
		{"alac", mp4.Container{}, fixedCodec("alac")},
		{"aac-mp4", mp4.Container{}, fixedCodec("aac")},
		{"aac-adts", aac.Container{}, fixedCodec("aac")},
		{"flac", flacContainer.Container{}, fixedCodec("flac")},
		{"ogg-flac", ogg.Container{}, fixedCodec("flac")},
		{"opus", ogg.Container{}, fixedCodec("opus")},
		{"vorbis", ogg.Container{}, fixedCodec("vorbis")},
		{"mp3", mp3.Container{}, fixedCodec("mp3")},
		{"matroska-pcm", matroska.Container{}, pcmCodec(false, true, true, 16, 24, 32)},
		{"matroska-pcm-be", matroska.Container{}, pcmCodec(true, true, false, 16, 24, 32)},
		{"matroska-float32", matroska.Container{}, fixedCodec("pcm-f32le")},
		{"matroska-float64", matroska.Container{}, fixedCodec("pcm-f64le")},
		{"matroska-flac", matroska.Container{}, fixedCodec("flac")},
		{"matroska-aac", matroska.Container{}, fixedCodec("aac")},
		{"matroska-opus", matroska.Container{}, fixedCodec("opus")},
		{"matroska-vorbis", matroska.Container{}, fixedCodec("vorbis")},
		{"webm-opus", matroska.WebM{}, fixedCodec("opus")},
		{"webm-vorbis", matroska.WebM{}, fixedCodec("vorbis")},
	}
}

// dsdRates are the DSD multiples the one-bit profiles encode.
var dsdRates = []int{64, 128, 256, 512, 1024}

func (mediaAPI) encoders() []encoderProfile {
	var out []encoderProfile
	for _, p := range profiles() {
		out = append(out, encoderProfile{name: p.name, extensions: p.container.Extensions()})
	}
	for _, rate := range dsdRates {
		out = append(out, encoderProfile{name: fmt.Sprintf("dsd%d", rate), extensions: dsf.Container{}.Extensions()})
	}
	return out
}

// lookupProfile returns the container and codec of a record name for an
// input format.
func lookupProfile(name string, format pcmFormat) (media.MuxContainer, media.EncodeCodec, error) {
	var rate int
	if _, err := fmt.Sscanf(name, "dsd%d", &rate); err == nil && slices.Contains(dsdRates, rate) {
		return dsf.Container{}, mediadsd.Codec{Multiple: rate}, nil
	}
	index := slices.IndexFunc(profiles(), func(p profile) bool { return p.name == name })
	if index < 0 {
		return nil, nil, fmt.Errorf("golden: unknown encoder profile %q", name)
	}
	p := profiles()[index]
	id, err := p.codec(format)
	if err != nil {
		return nil, nil, err
	}
	c, ok := media.LookupCodec(id)
	if !ok {
		return nil, nil, fmt.Errorf("%w: codec %s is not registered", media.ErrUnsupported, id)
	}
	codec, ok := c.(media.EncodeCodec)
	if !ok {
		return nil, nil, fmt.Errorf("%w: codec %s does not encode", media.ErrUnsupported, id)
	}
	return p.container, codec, nil
}

func (mediaAPI) newEncoder(
	ctx context.Context, profile string, dst io.Writer, format pcmFormat, options encodeOptions,
) (encoder, error) {
	var writerOptions []media.WriterOption
	if options.frames != nil {
		writerOptions = append(writerOptions, media.WithFrameCount(*options.frames))
	}
	if options.metadata != nil {
		writerOptions = append(writerOptions, media.WithMetadata(toMetadata(*options.metadata)))
	}
	if options.strict {
		writerOptions = append(writerOptions, media.WithStrictMetadata())
	}
	if options.nilContext {
		ctx = nil
	}
	container, codec, err := lookupProfile(profile, format)
	if err != nil {
		return nil, err
	}
	pcm := audio.Format{
		RateHz:   format.rate,
		Layout:   standardLayout(format.channels),
		Encoding: audio.Encoding{Bits: format.bits},
	}
	switch format.kind {
	case "signed":
		pcm.Encoding.Kind = audio.SignedPCM
		return newTypedEncoder[int32](ctx, dst, container, codec, pcm, writerOptions)
	case "unsigned":
		pcm.Encoding.Kind = audio.UnsignedPCM
		return newTypedEncoder[uint32](ctx, dst, container, codec, pcm, writerOptions)
	default:
		pcm.Encoding.Kind = audio.FloatPCM
		if format.bits == 64 {
			return newTypedEncoder[float64](ctx, dst, container, codec, pcm, writerOptions)
		}
		return newTypedEncoder[float32](ctx, dst, container, codec, pcm, writerOptions)
	}
}

func standardLayout(channels int) audio.Layout {
	switch channels {
	case 1:
		return audio.MonoLayout
	case 2:
		return audio.StereoLayout
	default:
		return audio.LayoutFromMask(channels, 0)
	}
}

func newTypedEncoder[T audio.Sample](
	ctx context.Context, dst io.Writer, container media.MuxContainer, codec media.EncodeCodec,
	pcm audio.Format, options []media.WriterOption,
) (encoder, error) {
	w, err := media.NewWriter[T](ctx, dst, container, codec, pcm, options...)
	if err != nil {
		return nil, err
	}
	return &typedEncoder[T]{encoder: w, encoding: pcm.Encoding}, nil
}

type typedEncoder[T audio.Sample] struct {
	encoder  *media.Writer[T]
	encoding audio.Encoding
}

// write converts with shifts and power of two divisions, which are exact on
// every architecture.
func (e *typedEncoder[T]) write(planes [][]int32) (int, error) {
	out := make(audio.Buffer[T], len(planes))
	for ch, plane := range planes {
		out[ch] = make([]T, len(plane))
		for i, v := range plane {
			switch e.encoding.Kind {
			case audio.SignedPCM:
				out[ch][i] = T(v >> (32 - e.encoding.Bits))
			case audio.UnsignedPCM:
				out[ch][i] = T((uint32(v) ^ 1<<31) >> (32 - e.encoding.Bits))
			default:
				out[ch][i] = T(float64(v) / (1 << 31))
			}
		}
	}
	return e.encoder.WriteFrames(out)
}

func (e *typedEncoder[T]) close() error { return e.encoder.Close() }
func (e *typedEncoder[T]) abort() error { return e.encoder.Abort() }
