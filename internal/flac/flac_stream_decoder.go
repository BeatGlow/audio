package flac

import (
	"bufio"
	"context"
	"errors"
	"io"
	"slices"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/tagdata"
)

const (
	readSize   = 4 << 10
	frameLimit = 8 << 20
)

// Decoder decodes native FLAC into signed PCM samples at the stream's bit depth.
// A decoder is for a single pass and must be used by one goroutine at a time.
type Decoder struct {
	source  *input
	reader  *Reader
	info    StreamInfo
	layout  audio.Layout
	order   []int
	planes  [8][]int32
	samples uint64
	decoded uint64
	frame   Frame
}

// Open reads STREAMINFO and the channel layout. The caller owns r and must
// keep it open until decoding finishes.
func Open(ctx context.Context, r io.Reader) (*Decoder, error) {
	return open(ctx, r, nil)
}

// OpenWithTags opens a forward-only FLAC stream and retains bounded leading
// text and artwork while consuming its metadata blocks.
func OpenWithTags(ctx context.Context, r io.Reader) (*Decoder, tagdata.Result, error) {
	var result tagdata.Result
	decoder, err := open(ctx, r, &result)
	return decoder, result, err
}

func open(ctx context.Context, r io.Reader, tags *tagdata.Result) (*Decoder, error) {
	source := &input{
		ctx:       ctx,
		reader:    r,
		remaining: MetadataByteLimit,
	}
	buffered := bufio.NewReaderSize(source, readSize)

	header, err := ReadStreamHeader(buffered)
	if err != nil {
		return nil, err
	}
	if header.SampleRate == 0 || header.BitDepth < 4 {
		return nil, ErrUnsupported
	}

	wantPictures := tags != nil
	if tags == nil {
		tags = new(tagdata.Result)
	}
	if err := readStreamTags(buffered, source, header.LastMetadata, wantPictures, tags); err != nil {
		return nil, err
	}

	source.remaining = frameLimit
	layout, order := ChannelLayoutFromTags(header.Channels, *tags)
	return &Decoder{
		source:  source,
		reader:  NewReaderSize(buffered, readSize+8), // Room for one read and a partial word.
		info:    header.StreamInfo,
		layout:  layout,
		order:   order,
		samples: header.TotalSamples,
	}, nil
}

func readStreamTags(r *bufio.Reader, source *input, last, pictures bool, tags *tagdata.Result) error {
	var raw [metadataHeaderSize]byte
	for count := 1; !last; count++ {
		if count == maxMetadataBlocks {
			return errMetadataLimit
		}
		if _, err := io.ReadFull(r, raw[:]); err != nil {
			return metadataEOF(err)
		}
		block, err := parseMetadataHeader(raw[:])
		if err != nil {
			return err
		}
		if block.kind == streamInfoBlock {
			return errors.New("duplicate FLAC STREAMINFO block")
		}
		if block.size > source.remaining+r.Buffered() {
			return errMetadataLimit
		}
		last = block.last
		keep := block.kind == vorbisCommentBlock && block.size <= maxCommentBytes ||
			block.kind == pictureBlock && pictures
		if !keep {
			if _, err := r.Discard(block.size); err != nil {
				return metadataEOF(err)
			}
			continue
		}
		body := make([]byte, block.size)
		if _, err := io.ReadFull(r, body); err != nil {
			return metadataEOF(err)
		}
		// Metadata content errors do not prevent sequential audio decoding.
		_ = readMemoryTags(body, block.kind, false, tags)
	}
	return nil
}

// Format reports the number of channels and the native sample depth.
func (d *Decoder) Format() (channels, bitsPerSample int) {
	return d.info.Channels, d.info.BitDepth
}

// PCMFormat reports the native sample rate, ordered channels and depth.
func (d *Decoder) PCMFormat() audio.Format {
	return audio.Format{
		RateHz: d.info.SampleRate,
		Layout: slices.Clone(d.layout),
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: d.info.BitDepth,
		},
	}
}

// FrameCount reports the STREAMINFO count when present.
func (d *Decoder) FrameCount() (int64, bool) { return int64(d.samples), d.samples != 0 }

// Close releases the decoder and leaves the input open.
func (d *Decoder) Close() error { return nil }

// BufferedInput reports compressed bytes read ahead of the last decoded frame.
func (d *Decoder) BufferedInput() int { return d.reader.BufferedInput() }

// NextBlock reads the next verified frame into borrowed channel planes.
func (d *Decoder) NextBlock() (audio.Buffer[int32], error) {
	if err := d.source.ctx.Err(); err != nil {
		return nil, err
	}
	err := Decode(d.reader, d.info, &d.frame)
	if ctxErr := d.source.ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if errors.Is(err, io.EOF) && d.samples != 0 && d.decoded != d.samples {
		return nil, io.ErrUnexpectedEOF
	}
	if err != nil {
		return nil, err
	}
	frame := &d.frame
	if len(frame.Channels) != d.info.Channels || frame.BitsPerSample != d.info.BitDepth || frame.SampleRate != d.info.SampleRate {
		return nil, errors.New("FLAC frame format disagrees with STREAMINFO")
	}
	d.decoded += uint64(frame.BlockSize)
	if d.samples != 0 && d.decoded > d.samples {
		return nil, io.ErrUnexpectedEOF
	}
	d.source.remaining = frameLimit
	if d.order == nil {
		return audio.Buffer[int32](frame.Channels), nil
	}
	for ch, filePlane := range d.order {
		d.planes[ch] = frame.Channels[filePlane]
	}
	return audio.Buffer[int32](d.planes[:len(d.order)]), nil
}

// Decode calls consume synchronously for each verified block. The signed
// channel slices are read-only and valid until consume returns.
func (d *Decoder) Decode(consume func(channels [][]int32)) error {
	for {
		block, err := d.NextBlock()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		consume(block)
	}
}

type input struct {
	ctx       context.Context
	reader    io.Reader
	remaining int
}

func (r *input) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.remaining <= 0 {
		return 0, errors.New("FLAC decode read limit exceeded")
	}
	n, err := r.reader.Read(p[:min(len(p), readSize, r.remaining)])
	r.remaining -= n
	return n, err
}
