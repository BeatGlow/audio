package flac

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"slices"

	mewkiz "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	flacformat "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/tag"
)

const (
	blockSize        = 4096
	maxSamples       = 1<<36 - 1
	streamInfoOffset = 8 // FLAC marker and STREAMINFO block header.
	streamInfoSize   = 34
	checksumBatch    = 128
)

// Native encodes native FLAC with signed PCM at any integer depth from 8 through 32.
// It accepts mono, WAVE speaker positions, and caller-defined discrete
// channels. It supports Vorbis comments and pictures.
// Seekable output gets the final frame sizes, sample count, and PCM checksum.
// Forward-only output includes the sample count when supplied at open.
type Native struct{}

var _ audio.EncoderSpec = Native{}
var _ audio.EncodeStream[int32] = (*encoder)(nil)

// OpenEncoder implements audio.EncoderSpec.
func (Native) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openEncoder(ctx, w, config, containerNative)
}

type encodingContainer uint8

const (
	containerNative encodingContainer = iota
	containerOgg
	containerMatroska
)

func openEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig, container encodingContainer) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	bits := pcm.Encoding.Bits
	if pcm.Encoding.Kind != audio.SignedPCM || bits < 8 || bits > 32 {
		return nil, fmt.Errorf("%w: FLAC encoder requires signed PCM with 8 to 32 bits per sample", audio.ErrFormat)
	}
	channels := len(pcm.Layout)
	fileLayout, mask, err := flacformat.FileChannelLayout(pcm.Layout)
	if err != nil {
		return nil, err
	}
	layoutComments, err := newChannelComments(pcm.Layout, fileLayout, mask)
	if err != nil {
		return nil, err
	}
	rate := pcm.RateHz
	if rate < 1 || rate >= 1<<20 {
		return nil, fmt.Errorf("%w: FLAC sample rate %d is out of range", audio.ErrFormat, rate)
	}
	samples, _ := config.FrameCount()
	if samples > maxSamples {
		return nil, fmt.Errorf("%w: FLAC sample count exceeds 36 bits", audio.ErrEncodeFrameCount)
	}

	if container == containerMatroska {
		if _, ok := audio.TimeAtFrame(samples, rate); !ok {
			return nil, fmt.Errorf("%w: Matroska FLAC duration exceeds the timestamp range", audio.ErrEncodeFrameCount)
		}
	}
	e := &encoder{}
	output := w
	var private *bytes.Buffer
	switch container {
	case containerOgg:
		e.ogg = newOggOutput(w)
		output = &e.ogg.packet
	case containerMatroska:
		e.matroska = &matroskaOutput{rate: rate}
		private = new(bytes.Buffer)
		output = private
	}
	buffer := bufio.NewWriterSize(output, 32<<10)
	if seeker, ok := w.(io.WriteSeeker); ok && container == containerNative {
		// Pipes expose Seek through os.File but require forward-only output.
		if origin, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			if origin < 0 || origin > math.MaxInt64-streamInfoOffset-streamInfoSize {
				return nil, fmt.Errorf("%w: invalid FLAC stream offset %d", audio.ErrEncodeSeekRequired, origin)
			}
			e.seeker, e.origin, e.checksum = seeker, origin, md5.New()
			e.checksumBytes = make([]byte, checksumBatch*((bits+7)/8)*channels+3)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	metadata, strict := config.Metadata(), config.StrictMetadata()
	if container == containerMatroska {
		// Store FLAC channel mapping in CodecPrivate and other metadata on the track.
		metadata, strict = tag.Metadata{}, false
	}
	blocks, err := encodeMetadata(ctx, metadata, strict, layoutComments, container == containerOgg)
	if err != nil {
		return nil, err
	}

	e.info = meta.StreamInfo{
		BlockSizeMin:  blockSize,
		BlockSizeMax:  blockSize,
		SampleRate:    uint32(rate),
		NChannels:     uint8(channels),
		BitsPerSample: uint8(bits),
		NSamples:      uint64(samples),
	}
	if _, err := mewkiz.NewEncoder(buffer, &e.info, blocks...); err != nil {
		return nil, err
	}
	if err := buffer.Flush(); err != nil {
		return nil, err
	}
	switch container {
	case containerOgg:
		if err := e.ogg.writeHeaders(blocks); err != nil {
			return nil, err
		}
	case containerMatroska:
		if err := e.matroska.writeHeaders(w, config, channels, bits, private.Bytes()); err != nil {
			return nil, err
		}
	case containerNative:
		e.output = buffer
	}
	planes := make(audio.Buffer[int32], channels)
	e.pcm = audio.BufferPlanes(planes, make([]int32, channels*blockSize), blockSize, blockSize)
	for ch, label := range fileLayout {
		e.inputPlane[ch] = slices.Index(pcm.Layout, label)
	}
	return e, nil
}

type encoder struct {
	output             *bufio.Writer
	ogg                *oggOutput
	matroska           *matroskaOutput
	seeker             io.WriteSeeker
	origin             int64
	info               meta.StreamInfo
	checksum           hash.Hash
	checksumBytes      []byte
	pcm                audio.Buffer[int32]
	inputPlane         [8]int
	nativeFrames       flacformat.FrameEncoder
	encodedFrame       []byte
	frameNumber        uint32
	pending            int
	samples            uint64
	minFrame, maxFrame uint32
}

func (e *encoder) WriteFrames(src audio.Buffer[int32]) (int, error) {
	if uint64(src.Frames()) > maxSamples-e.samples {
		return 0, fmt.Errorf("%w: FLAC sample count exceeds 36 bits", audio.ErrEncodeFrameCount)
	}
	if e.matroska != nil {
		if _, ok := audio.TimeAtFrame(int64(e.samples)+int64(src.Frames()), e.matroska.rate); !ok {
			return 0, audio.ErrEncodeFrameCount
		}
	}
	written := 0
	for written < src.Frames() {
		count := min(src.Frames()-written, blockSize-e.pending)
		for ch, plane := range e.pcm {
			input := src[e.inputPlane[ch]]
			copy(plane[e.pending:], input[written:written+count])
		}
		e.pending += count
		e.samples += uint64(count)
		if e.pending == blockSize {
			if err := e.writeBlock(); err != nil {
				return written, err
			}
		}
		written += count
	}
	return written, nil
}

func (e *encoder) Finish() error {
	if e.pending != 0 {
		if err := e.writeBlock(); err != nil {
			return err
		}
	}
	if e.ogg != nil {
		return e.ogg.finish(e.samples)
	}
	if e.matroska != nil {
		return e.matroska.writer.Finish()
	}
	if e.seeker == nil {
		return nil
	}
	return e.patchStreamInfo()
}

func (e *encoder) Release() error {
	*e = encoder{}
	return nil
}

func (e *encoder) writeBlock() error {
	data := e.nativeFrames.AppendFrame(e.encodedFrame[:0], e.pcm, e.pending,
		int(e.info.SampleRate), int(e.info.BitsPerSample), e.frameNumber)
	e.encodedFrame = data
	switch {
	case e.ogg != nil:
		if err := e.ogg.writeFrame(data, e.samples); err != nil {
			return err
		}
	case e.matroska != nil:
		if err := e.matroska.writeFrame(data, e.samples-uint64(e.pending), e.samples); err != nil {
			return err
		}
	default:
		if _, err := e.output.Write(data); err != nil {
			return err
		}
		if err := e.output.Flush(); err != nil {
			return err
		}
	}
	e.frameNumber++
	if e.checksum != nil {
		e.hashPCMBlock()
	}
	size := uint32(len(data))
	if e.minFrame == 0 || size < e.minFrame {
		e.minFrame = size
	}
	e.maxFrame = max(e.maxFrame, size)
	e.pending = 0
	return nil
}

func (e *encoder) hashPCMBlock() {
	// The checksum interleaves signed little-endian samples, extended to
	// the next whole byte even when the bitstream uses a narrower depth.
	width := (int(e.info.BitsPerSample) + 7) / 8
	for start := 0; start < e.pending; start += checksumBatch {
		end := min(start+checksumBatch, e.pending)
		offset := 0
		for i := start; i < end; i++ {
			for _, plane := range e.pcm {
				// Each store writes up to three bytes into the next sample.
				// The scratch has room for the final store's extra bytes.
				binary.LittleEndian.PutUint32(e.checksumBytes[offset:], uint32(plane[i]))
				offset += width
			}
		}
		_, _ = e.checksum.Write(e.checksumBytes[:offset])
	}
}

func (e *encoder) patchStreamInfo() error {
	end, err := e.seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	// Keep the original fixed block size and metadata header. The upstream
	// Close would include the short tail in the minimum and leave the frame
	// sizes unknown.
	var body [streamInfoSize - 4]byte
	binary.BigEndian.PutUint16(body[:2], uint16(e.minFrame>>8))
	body[2] = byte(e.minFrame)
	binary.BigEndian.PutUint16(body[3:5], uint16(e.maxFrame>>8))
	body[5] = byte(e.maxFrame)
	info := &e.info
	format := uint64(info.SampleRate)<<44 | uint64(info.NChannels-1)<<41 |
		uint64(info.BitsPerSample-1)<<36 | e.samples
	binary.BigEndian.PutUint64(body[6:14], format)
	copy(body[14:], e.checksum.Sum(nil))

	if err := seekOutput(e.seeker, e.origin+streamInfoOffset+4); err != nil {
		return err
	}
	n, err := e.seeker.Write(body[:])
	if err == nil && n != len(body) {
		err = io.ErrShortWrite
	}
	return errors.Join(err, seekOutput(e.seeker, end))
}

func seekOutput(w io.Seeker, offset int64) error {
	got, err := w.Seek(offset, io.SeekStart)
	if err == nil && got != offset {
		err = fmt.Errorf("seek to FLAC offset %d reached %d", offset, got)
	}
	return err
}
