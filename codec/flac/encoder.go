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
)

const (
	blockSize        = 4096
	maxSamples       = 1<<36 - 1
	streamInfoOffset = 8 // FLAC marker and STREAMINFO block header.
	streamInfoSize   = 34
)

// Native encodes native FLAC with signed 8-, 12-, 16-, 20-, 24-, or 32-bit PCM.
// It accepts mono and layouts using WAVE speaker positions, and writes planes
// in FLAC channel order. It supports Vorbis comments and pictures.
// Seekable output gets the final frame sizes, sample count, and PCM checksum.
// Forward-only output includes the sample count when supplied at open.
type Native struct{}

var _ audio.EncoderSpec = Native{}
var _ audio.EncodeStream[int32] = (*encoder)(nil)

// OpenEncoder implements audio.EncoderSpec.
func (Native) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	bits := pcm.Encoding.Bits
	if pcm.Encoding.Kind != audio.SignedPCM || !slices.Contains([]int{8, 12, 16, 20, 24, 32}, bits) {
		return nil, fmt.Errorf("%w: FLAC encoder requires signed 8-, 12-, 16-, 20-, 24-, or 32-bit PCM", audio.ErrFormat)
	}
	channels := len(pcm.Layout)
	if channels < 1 || channels > 8 {
		return nil, fmt.Errorf("%w: FLAC encoder requires 1 to 8 channels", audio.ErrFormat)
	}
	fileLayout := audio.LayoutFromMask(channels, 0)
	if !slices.Equal(pcm.Layout, fileLayout) {
		mask, ok := audio.MaskFromLayout(pcm.Layout)
		if !ok {
			return nil, fmt.Errorf("%w: FLAC cannot represent PCM layout %v", audio.ErrFormat, pcm.Layout)
		}
		fileLayout = audio.LayoutFromMask(channels, mask)
	}
	rate := pcm.RateHz
	if rate < 1 || rate >= 1<<20 {
		return nil, fmt.Errorf("%w: FLAC sample rate %d is out of range", audio.ErrFormat, rate)
	}
	samples, _ := config.FrameCount()
	if samples > maxSamples {
		return nil, fmt.Errorf("%w: FLAC sample count exceeds 36 bits", audio.ErrEncodeFrameCount)
	}

	e := &encoder{output: streamWriter{buffer: bufio.NewWriterSize(w, 32<<10)}}
	if seeker, ok := w.(io.WriteSeeker); ok {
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
	blocks, err := encodeMetadata(ctx, config.Metadata(), config.StrictMetadata(), fileLayout)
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
	seeker             io.WriteSeeker
	origin             int64
	codec              *mewkiz.Encoder
	checksum           hash.Hash
	frame              frame.Frame
	pcm                audio.Buffer[int32]
	inputPlane         [8]int
	encoded32          []byte
	number32           uint32
	pending            int
	samples            uint64
	minFrame, maxFrame uint32
}

func (e *encoder) WriteFrames(src audio.Buffer[int32]) (int, error) {
	if uint64(src.Frames()) > maxSamples-e.samples {
		return 0, fmt.Errorf("%w: FLAC sample count exceeds 36 bits", audio.ErrEncodeFrameCount)
	}
	written := 0
	for written < src.Frames() {
		count := min(src.Frames()-written, blockSize-e.pending)
		for ch, plane := range e.pcm {
			input := src[e.inputPlane[ch]]
			copy(plane[e.pending:], input[written:written+count])
		}
		e.pending += count
		if e.pending == blockSize {
			if err := e.writeBlock(); err != nil {
				return written, err
			}
		}
		written += count
		e.samples += uint64(count)
	}
	return written, nil
}

func (e *encoder) Finish() error {
	if e.pending != 0 {
		if err := e.writeBlock(); err != nil {
			return err
		}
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
	if e.frame.BitsPerSample == 32 {
		if err := e.writeBlock32(); err != nil {
			return err
		}
	} else if err := e.writeMewkizBlock(); err != nil {
		return err
	}
	if err := e.output.buffer.Flush(); err != nil {
		return err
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
	if err := e.codec.WriteFrame(&e.frame); err != nil {
		return err
	}
	if e.checksum != nil {
		e.frame.Hash(e.checksum)
	}
	return nil
}

func (e *encoder) writeBlock32() error {
	e.encoded32 = flacformat.AppendFrame32(e.encoded32[:0], e.pcm, e.pending, int(e.codec.Info.SampleRate), e.number32)
	if _, err := e.output.Write(e.encoded32); err != nil {
		return err
	}
	e.number32++
	if e.checksum != nil {
		var sample [4 * 8]byte
		for i := range e.pending {
			for ch, plane := range e.pcm {
				binary.LittleEndian.PutUint32(sample[4*ch:], uint32(plane[i]))
			}
			_, _ = e.checksum.Write(sample[:4*len(e.pcm)])
		}
	}
	return nil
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
