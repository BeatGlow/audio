// Package flac decodes native FLAC streams for file analysis.
package flac

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/tagdata"
)

const (
	readSize      = 4 << 10
	metadataLimit = 64 << 20
	frameLimit    = 8 << 20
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
		remaining: metadataLimit,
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
	var block [4]byte
	for last := header.LastMetadata; !last; last = block[0]&0x80 != 0 {
		if _, err := io.ReadFull(buffered, block[:]); err != nil {
			return nil, err
		}
		length := int(binary.BigEndian.Uint32(block[:]) & 0xffffff)
		if length > source.remaining+buffered.Buffered() {
			return nil, errors.New("FLAC metadata limit exceeded")
		}
		kind := block[0] & 0x7f
		if (kind == vorbisCommentType || wantPictures) && length <= streamTagLimit(kind) {
			data := make([]byte, length)
			if _, err := io.ReadFull(buffered, data); err != nil {
				return nil, err
			}
			source := bytes.NewReader(data)
			// Optional tag errors cannot invalidate the following FLAC frames.
			_ = readTagBlock(tags, source, 0, int64(length), kind)
			continue
		}
		if _, err := buffered.Discard(length); err != nil {
			if errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}

	source.remaining = frameLimit
	layout, order := channelLayoutFromTags(header.Channels, *tags)
	return &Decoder{
		source:  source,
		reader:  NewReaderSize(buffered, readSize+8), // Room for one read and a partial word.
		info:    header.StreamInfo,
		layout:  layout,
		order:   order,
		samples: header.TotalSamples,
	}, nil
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
