package codec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	aacstream "github.com/BeatGlow/audio/codec/aac/bitstream"
	apestream "github.com/BeatGlow/audio/codec/ape/bitstream"
	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	mp3stream "github.com/BeatGlow/audio/codec/mp3/bitstream"
	"github.com/BeatGlow/audio/codec/ogg"
	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"
	"github.com/BeatGlow/audio/codec/wma/asf"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/flac"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	maxStreamID3Bytes = 16 << 20
	maxStreamID3Scan  = (1 << 28) + 2*mp3.ID3HeaderSize
	maxLeadingID3Tags = 8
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
	reader := tagdata.ReaderAt(source)
	input := io.NewSectionReader(reader, start, end-start)
	decoder, format, err := openWithFallback(ctx, input, fallback, opts)
	if err != nil {
		return nil, format, err
	}
	var selectedTrack uint64
	if d, ok := decoder.(*matroskastream.TrackDecoder); ok {
		selectedTrack = d.TrackNumber()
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
		PlaybackMetadata:   tagdata.NewPlaybackMetadata(metadata, "", nil, nil, nil, 0),
	}), format, nil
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
	icy, offset := tagdata.ICYContinuation(ctx)
	if interval := opts.ICYInterval; icy == nil && interval > 0 {
		icy = tagdata.NewICYReader(ctx, source, interval)
		source = icy
	}
	stream := bufio.NewReaderSize(probeReader{
		ctx:    ctx,
		reader: source,
	}, maxMP3Probe)
	input := &countedAudio{source: stream, offset: offset}
	leading, err := readLeadingID3(stream, input)
	if err != nil {
		return nil, "", err
	}
	initialOffset := input.offset
	header, err := stream.Peek(len(asf.Signature))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, "", err
	}
	if len(header) < 4 {
		return nil, "", io.ErrUnexpectedEOF
	}
	opened, err := openMetadataStreamAudio(ctx, input, header, initialOffset != offset, fallback, opts)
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
	return metadataCapabilities(&metadataDecoder{
		nativeBlockDecoder: opened.decoder,
		PlaybackMetadata: tagdata.NewPlaybackMetadata(opened.tags, opts.ICYStationName, icy,
			func() int64 { return input.offset }, opened.buffered, initialOffset),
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
	case apestream.MatchPrefix(header):
		return streamAudio{format: apestream.Identifier}, audio.ErrSeekRequired
	case string(header[:4]) == flac.Signature:
		decoder, tags, err := flac.OpenWithTags(ctx, input)
		if err != nil {
			return streamAudio{format: flacstream.Identifier}, err
		}
		return streamAudio{decoder: decoder, buffered: decoder.BufferedInput, tags: tags, format: flacstream.Identifier}, nil
	case string(header[:4]) == ogg.Signature:
		decoder, name, err := oggdecode.Open(ctx, input, opts.registered)
		if err != nil {
			return streamAudio{format: name}, err
		}
		return streamAudio{decoder: decoder, tags: decoder.MetadataTags(), buffered: decoder.BufferedInput, format: name}, nil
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
	case string(header) == asf.Signature:
		return streamAudio{format: asf.FormatName}, audio.ErrSeekRequired
	case string(header[:4]) == matroskastream.Signature:
		return streamAudio{format: matroskastream.Format}, audio.ErrSeekRequired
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
		return streamAudio{decoder: decoder, buffered: decoder.BufferedInput, format: format}, nil
	}
	if rate, _ := adtsFrame(header); rate != 0 {
		const format = "ADTS/AAC"
		if opts.registered != nil && !opts.registered(adts.Identifier) {
			return streamAudio{format: format}, audio.ErrUnsupportedFormat
		}
		decoder, err := aacstream.OpenADTS(ctx, input)
		if err != nil {
			return streamAudio{format: format}, err
		}
		return streamAudio{decoder: decoder, buffered: decoder.BufferedInput, format: format}, nil
	}
	if opts.registered != nil && !opts.registered(mp3stream.Identifier) {
		return streamAudio{}, audio.ErrUnsupportedFormat
	}
	var frameStart int64
	var rate int
	if tagged {
		frameStart, rate, err = mp3.ProbeAfterID3(tagdata.PeekReaderAt{Reader: input.source}, maxMP3Probe, 0)
	} else {
		rate, err = mp3.Probe(tagdata.PeekReaderAt{Reader: input.source}, maxMP3Probe, 0)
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
			return streamAudio{format: mp3stream.Identifier}, err
		}
	}
	decoder, err := mp3.Open(ctx, input)
	if err != nil {
		return streamAudio{format: mp3stream.Identifier}, err
	}
	return streamAudio{decoder: decoder, buffered: decoder.BufferedInput, format: mp3stream.Identifier}, nil
}

const aiffFORM = "FORM"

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
	*tagdata.PlaybackMetadata
}

func (d *metadataDecoder) TakeMetadataUpdates() []tag.Update { return d.TakeUpdates() }

func (d *metadataDecoder) NextBlock() (any, error) {
	block, err := readNativeBlock(d.nativeBlockDecoder)
	d.AfterRead(block, err)
	return block, err
}

type metadataSeeker struct {
	decoder *metadataDecoder
	source  audio.FrameSeeker
}

func (s metadataSeeker) SeekFrame(frame int64) error {
	if err := s.source.SeekFrame(frame); err != nil {
		return err
	}
	s.decoder.AfterSeek(frame)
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
