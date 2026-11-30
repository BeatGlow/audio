package codec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/flac"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	maxMetadataUpdates = 64
	maxStreamID3Bytes  = 16 << 20
	maxStreamID3Scan   = (1 << 28) + 2*mp3.ID3HeaderSize
	maxLeadingID3Tags  = 8
)

// metadataOptions controls file and stream opening with metadata.
type metadataOptions struct {
	// ICYInterval is the number of audio bytes between ICY records. Zero
	// means the input carries ordinary audio bytes.
	ICYInterval int

	// ICYStationName is the optional station name supplied by the transport.
	ICYStationName      string
	sampleRate          int
	registered          func(string) bool
	matroskaPacketLimit int
}

// nativeMetadataDecoder pulls PCM and reports metadata on the caller's goroutine.
type nativeMetadataDecoder interface {
	nativeBlockDecoder
	NextBlock() (any, error)
	// Metadata returns the most recent snapshot, including leading file tags.
	Metadata() tag.Metadata
	// TakeMetadataUpdates drains pending updates in presentation order.
	// A caller that falls behind receives a coalesced snapshot.
	TakeMetadataUpdates() []tag.Update
}

// openWithMetadata opens a PCM decoder with optional tag inspection.
// A seekable source starts at its current position. The caller owns the input.
func openWithMetadata(ctx context.Context, r io.Reader, opts metadataOptions, fallback fallback) (nativeMetadataDecoder, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if r == nil {
		return nil, "", audio.ErrUnsupportedFormat
	}
	if opts.ICYInterval < 0 {
		return nil, "", errors.New("negative ICY metadata interval")
	}
	if opts.ICYInterval == 0 {
		if source, ok := r.(io.ReadSeeker); ok {
			if start, err := source.Seek(0, io.SeekCurrent); err == nil {
				return openMetadataFile(ctx, source, start, fallback, opts)
			}
		}
	}
	return openMetadataStream(ctx, r, opts, fallback)
}

func openMetadataFile(ctx context.Context, source io.ReadSeeker, start int64, fallback fallback, opts metadataOptions) (nativeMetadataDecoder, string, error) {
	end, err := source.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, "", err
	}
	if _, err := source.Seek(start, io.SeekStart); err != nil {
		return nil, "", err
	}
	if start < 0 || start > end {
		return nil, "", io.ErrUnexpectedEOF
	}
	reader, ok := source.(io.ReaderAt)
	if !ok {
		reader = &lockedMetadataReaderAt{source: source}
	}
	input := io.NewSectionReader(reader, start, end-start)
	decoder, format, err := openWithFallback(ctx, input, fallback, opts)
	if err != nil {
		return nil, format, err
	}
	var selectedTrack uint64
	if d, ok := decoder.(*matroskaPacketPCM); ok {
		selectedTrack = d.packets.track.id
	}
	// Playback keeps any fields collected before a malformed optional tag.
	var metadata tagdata.Result
	if source, ok := decoder.(interface{ MetadataTags() tagdata.Result }); ok {
		metadata = source.MetadataTags()
	} else {
		metadata, _, _ = readMetadata(ctx, input, input.Size(), selectedTrack)
	}
	if err := ctx.Err(); err != nil {
		return nil, format, errors.Join(err, decoder.Close())
	}
	return metadataCapabilities(&metadataDecoder{
		nativeBlockDecoder: decoder,
		metadata:           metadata,
	}), format, nil
}

type lockedMetadataReaderAt struct {
	mu     sync.Mutex
	source io.ReadSeeker
}

func (r *lockedMetadataReaderAt) ReadAt(dst []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	position, err := r.source.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if _, err := r.source.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(r.source, dst)
	_, seekErr := r.source.Seek(position, io.SeekStart)
	return n, errors.Join(err, seekErr)
}

type countedAudio struct {
	source *bufio.Reader
	offset int64
}

func (r *countedAudio) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	r.offset += int64(n)
	return n, err
}

func openMetadataStream(ctx context.Context, source io.Reader, opts metadataOptions, fallback fallback) (nativeMetadataDecoder, string, error) {
	var icy *icyReader
	if interval := opts.ICYInterval; interval > 0 {
		icy = &icyReader{
			ctx:       ctx,
			source:    source,
			interval:  interval,
			remaining: interval,
		}
		source = icy
	}
	stream := bufio.NewReaderSize(probeReader{
		ctx:    ctx,
		reader: source,
	}, maxMP3Probe)
	input := &countedAudio{source: stream}
	leading, err := readLeadingID3(stream, input)
	if err != nil {
		return nil, "", err
	}
	initialOffset := input.offset
	header, err := stream.Peek(len(asfHeaderGUID))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, "", err
	}
	if len(header) < 4 {
		return nil, "", io.ErrUnexpectedEOF
	}
	opened, err := openMetadataStreamAudio(ctx, input, header, initialOffset != 0, fallback, opts)
	if err != nil {
		return nil, opened.format, err
	}
	// MP3 primes a block without including it in its buffered byte count.
	// Other decoders report the bytes still pending in their first block.
	if _, primed := opened.decoder.(*mp3.StreamDecoder); !primed {
		initialOffset = input.offset - int64(opened.buffered())
	}
	opened.tags.Texts = append(leading.Texts, opened.tags.Texts...)
	opened.tags.Pictures = append(leading.Pictures, opened.tags.Pictures...)
	if opts.ICYStationName != "" {
		opened.tags.Texts = append(opened.tags.Texts, tagdata.Text{
			Key: tag.Station,
			SourceTag: tagdata.SourceTag{
				Namespace: icyNamespace,
				Name:      icyStationName,
				Values:    []string{opts.ICYStationName},
				Scope:     tagdata.Stream,
			},
		})
	}
	return metadataCapabilities(&metadataDecoder{
		nativeBlockDecoder: opened.decoder,
		metadata:           opened.tags,
		icy:                icy,
		audio:              input,
		buffered:           opened.buffered,
		consumed:           initialOffset,
	}), opened.format, nil
}

type streamAudio struct {
	decoder  nativeBlockDecoder
	buffered func() int
	tags     tagdata.Result
	format   string
}

func openMetadataStreamAudio(ctx context.Context, input *countedAudio, header []byte, tagged bool, fallback fallback, opts metadataOptions) (streamAudio, error) {
	switch {
	case string(header[:4]) == "wvpk":
		const format = "WavPack DSD"
		if opts.registered != nil && !opts.registered(CodecDSD) {
			return streamAudio{}, audio.ErrUnsupportedFormat
		}
		source, err := openWavPackDSD(ctx, input)
		if err != nil {
			return streamAudio{format: format}, err
		}
		decoder, err := openDSDPCM(ctx, source, opts.sampleRate)
		return streamAudio{decoder: decoder, buffered: func() int { return 0 }, format: format}, err
	case string(header[:4]) == "DSD ", string(header[:4]) == "FRM8":
		kind, err := dsdStreamKind(input.source, header)
		if err != nil {
			return streamAudio{}, err
		}
		if opts.registered != nil && !opts.registered(CodecDSD) {
			return streamAudio{}, audio.ErrUnsupportedFormat
		}
		format := (audioFileHeader{kind: kind}).formatName()
		decoder, err := openDSDStream(ctx, input, kind, opts.sampleRate)
		if err != nil {
			return streamAudio{format: format}, err
		}
		return streamAudio{decoder: decoder, buffered: func() int { return 0 }, format: format}, nil
	case string(header[:4]) == apeMagic:
		return streamAudio{format: CodecAPE}, audio.ErrSeekRequired
	case string(header[:4]) == flac.Signature:
		decoder, tags, err := flac.OpenWithTags(ctx, input)
		if err != nil {
			return streamAudio{format: CodecFLAC}, err
		}
		return streamAudio{decoder: decoder, buffered: decoder.BufferedInput, tags: tags, format: CodecFLAC}, nil
	case string(header[:4]) == oggSignature:
		return openOggAudio(ctx, input, opts.registered)
	case wave.Sniff(header):
		decoder, tags, err := wave.OpenWithTags(ctx, input)
		if err != nil {
			return streamAudio{format: "WAVE"}, err
		}
		return streamAudio{decoder: waveBlocks(decoder), buffered: decoder.BufferedInput, tags: tags, format: "WAVE"}, nil
	case string(header[:4]) == aiffFORM:
		if len(header) >= 12 && (string(header[8:12]) == "AIFF" || string(header[8:12]) == "AIFC") {
			return streamAudio{format: string(header[8:12])}, audio.ErrSeekRequired
		}
		return streamAudio{format: "FORM"}, audio.ErrSeekRequired
	case string(header) == asfHeaderGUID:
		return streamAudio{format: wmaASFFormat}, audio.ErrSeekRequired
	case string(header[:4]) == matroskaEBMLSignature:
		return streamAudio{format: "Matroska"}, audio.ErrSeekRequired
	case mp4.Sniff(header):
		return streamAudio{format: "MP4"}, audio.ErrSeekRequired
	}

	dolby, err := peekDolbyStream(input.source, header)
	if err != nil {
		return streamAudio{}, err
	}
	if dolby.kind != audioFileUnknown {
		format := dolby.formatName()
		if !registeredFile(opts.registered, dolby) {
			return streamAudio{format: format}, audio.ErrUnsupportedFormat
		}
		decoder, err := openDolbyStream(ctx, input, dolby)
		if err != nil {
			return streamAudio{format: format}, err
		}
		return streamAudio{decoder: decoder, buffered: decoder.Buffered, format: format}, nil
	}
	if rate, _ := adtsFrame(header); rate != 0 {
		const format = "ADTS/AAC"
		if opts.registered != nil && !opts.registered("AAC") {
			return streamAudio{format: format}, audio.ErrUnsupportedFormat
		}
		decoder, err := openADTS(ctx, input)
		if err != nil {
			return streamAudio{format: format}, err
		}
		return streamAudio{decoder: decoder, buffered: decoder.adtsBuffer.Buffered, format: format}, nil
	}
	if opts.registered != nil && !opts.registered("MP3") {
		return streamAudio{}, audio.ErrUnsupportedFormat
	}
	var frameStart int64
	var rate int
	if tagged {
		frameStart, rate, err = mp3.ProbeAfterID3(mp3Probe{input.source}, maxMP3Probe, 0)
	} else {
		rate, err = mp3.Probe(mp3Probe{input.source}, maxMP3Probe, 0)
	}
	if err != nil || rate == 0 {
		if fallback != nil && errors.Is(probeError(ctx, err), audio.ErrUnsupportedFormat) {
			decoder, err := fallback(ctx, input)
			var tags tagdata.Result
			if source, ok := decoder.(interface{ MetadataTags() tagdata.Result }); ok {
				tags = source.MetadataTags()
			}
			return streamAudio{decoder: decoder, buffered: func() int { return 0 }, tags: tags}, err
		}
		return streamAudio{}, probeError(ctx, err)
	}
	if frameStart != 0 {
		if _, err := io.CopyN(io.Discard, input, frameStart); err != nil {
			return streamAudio{format: CodecMP3}, err
		}
	}
	decoder, err := mp3.Open(ctx, input)
	if err != nil {
		return streamAudio{format: CodecMP3}, err
	}
	return streamAudio{decoder: decoder, buffered: decoder.BufferedInput, format: CodecMP3}, nil
}

const (
	aiffFORM              = "FORM"
	matroskaEBMLSignature = "\x1a\x45\xdf\xa3"
)

func readLeadingID3(stream *bufio.Reader, input *countedAudio) (tagdata.Result, error) {
	var result tagdata.Result
	for range maxLeadingID3Tags {
		prefix, err := stream.Peek(len(mp3.ID3Signature))
		if err != nil {
			return result, err
		}
		if string(prefix) != mp3.ID3Signature {
			return result, nil
		}
		header, err := stream.Peek(mp3.ID3HeaderSize)
		if err != nil {
			return result, err
		}
		size, ok := mp3.LeadingID3v2Size(header)
		if !ok || size > maxStreamID3Scan-input.offset {
			return result, audio.ErrUnsupportedFormat
		}
		if size <= maxStreamID3Bytes-input.offset {
			payload := make([]byte, int(size))
			if _, err := io.ReadFull(input, payload); err != nil {
				return result, err
			}
			fields, _ := mp3.ReadTags(bytes.NewReader(payload), size)
			result.Texts = append(result.Texts, fields.Texts...)
			result.Pictures = append(result.Pictures, fields.Pictures...)
			continue
		}
		if _, err := io.CopyN(io.Discard, input, size); err != nil {
			return result, err
		}
	}
	return result, nil
}

type metadataDecoder struct {
	nativeBlockDecoder
	metadata tagdata.Result
	updates  []tag.Update
	icy      *icyReader
	audio    *countedAudio
	buffered func() int
	consumed int64
	frames   int64
	icySeen  bool
}

func (d *metadataDecoder) Metadata() tag.Metadata { return metadataSnapshot(d.metadata) }

func (d *metadataDecoder) TakeMetadataUpdates() []tag.Update {
	updates := d.updates
	d.updates = nil
	return updates
}

func (d *metadataDecoder) NextBlock() (any, error) {
	block, err := readNativeBlock(d.nativeBlockDecoder)
	if d.icy != nil {
		boundary := d.consumed
		d.consumed = d.audio.offset - int64(d.buffered())
		if err == io.EOF {
			boundary = d.consumed
		}
		d.publishICY(boundary)
	}
	d.frames += int64(blockFrames(block))
	return block, err
}

func (d *metadataDecoder) publishICY(boundary int64) {
	for len(d.icy.pending) > 0 && d.icy.pending[0].offset <= boundary {
		title := d.icy.pending[0].title
		d.icy.pending = d.icy.pending[1:]
		if d.icySeen && title == d.Metadata().First(tag.NowPlaying) {
			continue
		}
		d.icySeen = true
		texts := slices.DeleteFunc(slices.Clone(d.metadata.Texts), func(field tagdata.Text) bool {
			return field.Key == tag.NowPlaying && field.Namespace == icyNamespace
		})
		texts = append(texts, tagdata.Text{
			Key: tag.NowPlaying,
			SourceTag: tagdata.SourceTag{
				Namespace: icyNamespace,
				Name:      icyStreamTitle,
				Values:    []string{title},
				Scope:     tagdata.Stream,
			},
		})
		d.metadata.Texts = texts
		d.addUpdate(tag.Update{
			Frame:    d.frames,
			Metadata: d.Metadata(),
		})
	}
}

func (d *metadataDecoder) addUpdate(update tag.Update) {
	if len(d.updates) == maxMetadataUpdates {
		d.updates = d.updates[:0]
	}
	d.updates = append(d.updates, update)
}

type metadataSeeker struct {
	decoder *metadataDecoder
	source  audio.FrameSeeker
}

func (s metadataSeeker) SeekFrame(frame int64) error {
	if err := s.source.SeekFrame(frame); err != nil {
		return err
	}
	s.decoder.frames = frame
	s.decoder.updates = nil
	s.decoder.addUpdate(tag.Update{
		Frame:    frame,
		Exact:    true,
		Metadata: s.decoder.Metadata(),
	})
	return nil
}

func metadataCapabilities(decoder *metadataDecoder) nativeMetadataDecoder {
	seeker, seekable := decoder.nativeBlockDecoder.(audio.FrameSeeker)
	counter, counted := decoder.nativeBlockDecoder.(audio.FrameCounter)
	switch {
	case seekable && counted:
		return struct {
			nativeMetadataDecoder
			audio.FrameSeeker
			audio.FrameCounter
		}{
			decoder,
			metadataSeeker{
				decoder,
				seeker,
			},
			counter,
		}
	case seekable:
		return struct {
			nativeMetadataDecoder
			audio.FrameSeeker
		}{
			decoder,
			metadataSeeker{
				decoder,
				seeker,
			},
		}
	case counted:
		return struct {
			nativeMetadataDecoder
			audio.FrameCounter
		}{
			decoder,
			counter,
		}
	default:
		return decoder
	}
}

const (
	icyStreamTitle = "StreamTitle"
	icyStationName = "icy-name"
	icyNamespace   = "icy"

	icyMetadataUnit   = 16
	icyMaxMetadata    = 255 * icyMetadataUnit
	maxPendingICYTags = 128
)

type icyTag struct {
	offset int64
	title  string
}

// icyReader forwards audio bytes and holds metadata at their original logical
// byte positions until the decoder consumes that portion of the stream.
type icyReader struct {
	ctx       context.Context
	source    io.Reader
	interval  int
	remaining int
	offset    int64
	pending   []icyTag
	scratch   [icyMaxMetadata]byte
	err       error
}

func (r *icyReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.err != nil {
		return 0, r.err
	}
	if r.remaining == 0 {
		if err := r.readMetadata(); err != nil {
			r.err = err
			return 0, err
		}
		r.remaining = r.interval
	}
	n, err := r.source.Read(p[:min(len(p), r.remaining)])
	r.remaining -= n
	r.offset += int64(n)
	return n, err
}

func (r *icyReader) readMetadata() error {
	var length [1]byte
	if _, err := io.ReadFull(r.source, length[:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("read ICY metadata length: %w", err)
	}
	if length[0] == 0 {
		return nil
	}
	data := r.scratch[:int(length[0])*icyMetadataUnit]
	if _, err := io.ReadFull(r.source, data); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("read ICY metadata payload: %w", err)
	}
	title, found := parseICYTitle(bytes.TrimRight(data, "\x00"))
	if !found {
		return nil
	}
	update := icyTag{
		offset: r.offset,
		title:  title,
	}
	if len(r.pending) == maxPendingICYTags {
		r.pending[len(r.pending)-1] = update
	} else {
		r.pending = append(r.pending, update)
	}
	return nil
}

func parseICYTitle(data []byte) (string, bool) {
	for len(data) != 0 {
		key, value, found := bytes.Cut(data, []byte{'='})
		if !found || len(value) == 0 || value[0] != '\'' {
			return "", false
		}
		text, rest, found := bytes.Cut(value[1:], []byte("';"))
		if !found {
			return "", false
		}
		if bytes.EqualFold(bytes.TrimSpace(key), []byte(icyStreamTitle)) {
			return strings.ToValidUTF8(string(text), "\uFFFD"), true
		}
		data = rest
	}
	return "", false
}
