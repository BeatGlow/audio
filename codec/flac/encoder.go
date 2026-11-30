package flac

import (
	"bufio"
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
	"github.com/mewkiz/flac/frame"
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
	switch container {
	case containerOgg:
		e.ogg = newOggOutput(w)
		output = &e.ogg.packet
	case containerMatroska:
		if _, ok := audio.TimeAtFrame(samples, rate); !ok {
			return nil, audio.ErrEncodeFrameCount
		}
		e.matroska = &matroskaOutput{rate: rate}
		output = &e.matroska.packet
	}
	e.output.buffer = bufio.NewWriterSize(output, 32<<10)
	if seeker, ok := w.(io.WriteSeeker); ok && container == containerNative {
		// Pipes expose Seek through os.File but require forward-only output.
		if origin, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			if origin < 0 || origin > math.MaxInt64-streamInfoOffset-streamInfoSize {
				return nil, fmt.Errorf("%w: invalid FLAC stream offset %d", audio.ErrEncodeSeekRequired, origin)
			}
			e.seeker, e.origin, e.checksum = seeker, origin, md5.New()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	metadata, strict := config.Metadata(), config.StrictMetadata()
	if container == containerMatroska {
		// Keep the FLAC channel mapping comments in CodecPrivate. Other
		// metadata belongs to the Matroska track.
		metadata, strict = tag.Metadata{}, false
	}
	blocks, err := encodeMetadata(ctx, metadata, strict, layoutComments, container == containerOgg)
	if err != nil {
		return nil, err
	}

	info := &meta.StreamInfo{
		BlockSizeMin:  blockSize,
		BlockSizeMax:  blockSize,
		SampleRate:    uint32(rate),
		NChannels:     uint8(channels),
		BitsPerSample: uint8(bits),
		NSamples:      uint64(samples),
	}
	e.codec, err = mewkiz.NewEncoder(&e.output, info, blocks...)
	if err != nil {
		return nil, err
	}
	if err := e.output.buffer.Flush(); err != nil {
		return nil, err
	}
	if e.ogg != nil {
		if err := e.ogg.writeHeaders(blocks); err != nil {
			return nil, err
		}
	}
	if e.matroska != nil {
		if err := e.matroska.writeHeaders(w, config, channels, bits); err != nil {
			return nil, err
		}
	}
	e.codec.Blocks = nil // The tag and picture data have been written.
	frameRate := uint32(rate)
	if rate > 65535 && (rate > 655350 || rate%10 != 0) {
		frameRate = 0 // Use the full 20-bit rate in STREAMINFO.
	}
	e.frame = frame.Frame{
		Header: frame.Header{
			HasFixedBlockSize: true,
			SampleRate:        frameRate,
			Channels:          frame.Channels(channels - 1),
			BitsPerSample:     uint8(bits),
		},
		Subframes: make([]*frame.Subframe, channels),
	}
	planes := make(audio.Buffer[int32], channels)
	e.pcm = audio.BufferPlanes(planes, make([]int32, channels*blockSize), blockSize, blockSize)
	for ch, label := range fileLayout {
		e.inputPlane[ch] = slices.Index(pcm.Layout, label)
		e.frame.Subframes[ch] = new(frame.Subframe)
	}
	return e, nil
}

type streamWriter struct {
	buffer *bufio.Writer
	size   int
}

func (w *streamWriter) Write(p []byte) (int, error) {
	n, err := w.buffer.Write(p)
	w.size += n
	return n, err
}

type encoder struct {
	output             streamWriter
	ogg                *oggOutput
	matroska           *matroskaOutput
	seeker             io.WriteSeeker
	origin             int64
	codec              *mewkiz.Encoder
	checksum           hash.Hash
	frame              frame.Frame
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
	e.output.size = 0
	var err error
	switch e.frame.BitsPerSample {
	case 8, 12, 16, 20, 24:
		err = e.writeMewkizBlock()
	default:
		err = e.writeNativeBlock()
	}
	if err != nil {
		return err
	}
	if err := e.output.buffer.Flush(); err != nil {
		return err
	}
	if e.ogg != nil {
		if err := e.ogg.writeFrame(e.samples); err != nil {
			return err
		}
	}
	if e.matroska != nil {
		if err := e.matroska.writeFrame(e.samples-uint64(e.pending), e.samples); err != nil {
			return err
		}
	}
	if e.checksum != nil {
		e.hashPCMBlock()
	}
	size := uint32(e.output.size)
	if e.minFrame == 0 || size < e.minFrame {
		e.minFrame = size
	}
	e.maxFrame = max(e.maxFrame, size)
	e.pending = 0
	return nil
}

func (e *encoder) writeMewkizBlock() error {
	e.frame.BlockSize = uint16(e.pending)
	for ch, sub := range e.frame.Subframes {
		*sub = frame.Subframe{
			SubHeader: frame.SubHeader{Pred: frame.PredVerbatim},
			NSamples:  e.pending,
			Samples:   e.pcm[ch][:e.pending],
		}
	}
	return e.codec.WriteFrame(&e.frame)
}

func (e *encoder) writeNativeBlock() error {
	info := e.codec.Info
	data, err := e.nativeFrames.AppendFrame(e.encodedFrame[:0], e.pcm, e.pending,
		int(info.SampleRate), int(info.BitsPerSample), e.frameNumber)
	if err != nil {
		return err
	}
	e.encodedFrame = data
	if _, err := e.output.Write(data); err != nil {
		return err
	}
	e.frameNumber++
	return nil
}

func (e *encoder) hashPCMBlock() {
	// The checksum interleaves signed little-endian samples, extended to
	// the next whole byte even when the bitstream uses a narrower depth.
	width := (int(e.frame.BitsPerSample) + 7) / 8
	var samples [4 * 8]byte
	var code [4]byte
	for i := range e.pending {
		for ch, plane := range e.pcm {
			binary.LittleEndian.PutUint32(code[:], uint32(plane[i]))
			copy(samples[ch*width:], code[:width])
		}
		_, _ = e.checksum.Write(samples[:width*len(e.pcm)])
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
	info := e.codec.Info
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
