package flac

import (
	"context"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"hash"
	"slices"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
)

const (
	blockSize     = 4096
	maxSamples    = 1<<36 - 1
	checksumBatch = 128
)

// NewEncoder implements media.EncodeCodec.
func (Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	bits := pcm.Encoding.Bits
	if pcm.Encoding.Kind != audio.SignedPCM || bits < 8 || bits > 32 {
		return nil, fmt.Errorf("%w: FLAC encoder requires signed PCM with 8 to 32 bits per sample", audio.ErrFormat)
	}
	channels := len(pcm.Layout)
	fileLayout, _, err := core.FileChannelLayout(pcm.Layout)
	if err != nil {
		return nil, err
	}
	rate := pcm.RateHz
	if rate < 1 || rate >= 1<<20 {
		return nil, fmt.Errorf("%w: FLAC sample rate %d is out of range", audio.ErrFormat, rate)
	}
	e := &encoder{
		format:   pcm.Clone(),
		info:     core.StreamInfo{SampleRate: rate, Channels: channels, BitDepth: bits},
		declared: -1,
	}
	if o.FramesKnown {
		if o.Frames < 0 || o.Frames > maxSamples {
			return nil, fmt.Errorf("%w: FLAC sample count exceeds 36 bits", media.ErrFrameCount)
		}
		e.declared = o.Frames
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.FinalConfig {
		// Only a rewrite of STREAMINFO can store the checksum.
		e.md5 = md5.New()
	}
	e.sumBytes = make([]byte, checksumBatch*((bits+7)/8)*channels+3)
	e.pcm = audio.NewBuffer[int32](channels, blockSize)
	for ch, label := range fileLayout {
		e.inputPlane[ch] = slices.Index(pcm.Layout, label)
	}
	return e, nil
}

type encoder struct {
	format     audio.Format
	info       core.StreamInfo
	declared   int64
	md5        hash.Hash
	sumBytes   []byte
	pcm        audio.Buffer[int32]
	inputPlane [8]int
	frames     core.FrameEncoder
	frame      []byte
	number     uint32
	pending    int
	samples    uint64
	minFrame   uint32
	maxFrame   uint32
	flushed    bool
}

// Stream implements media.PacketEncoder.
func (e *encoder) Stream() media.Stream {
	config := make([]byte, ConfigSize)
	binary.BigEndian.PutUint16(config[0:2], blockSize)
	binary.BigEndian.PutUint16(config[2:4], blockSize)
	samples, frames := uint64(max(e.declared, 0)), e.declared
	var minFrame, maxFrame uint32
	if e.flushed {
		samples, frames = e.samples, int64(e.samples)
		minFrame, maxFrame = e.minFrame, e.maxFrame
		if e.md5 != nil {
			copy(config[18:], e.md5.Sum(nil))
		}
	}
	if frames < 0 {
		frames = media.NoTime
	}
	putTail(config[4:18], e.info, samples, minFrame, maxFrame)
	return media.Stream{
		Codec:    ID,
		NativeID: "flac",
		Config:   config,
		Format:   e.format.Clone(),
		TimeBase: e.info.SampleRate,
		Frames:   frames,
	}
}

// putTail writes the STREAMINFO fields after the block sizes and before the
// checksum: the frame sizes, then the rate, channels, depth and length.
func putTail(body []byte, info core.StreamInfo, samples uint64, minFrame, maxFrame uint32) {
	body[0], body[1], body[2] = byte(minFrame>>16), byte(minFrame>>8), byte(minFrame)
	body[3], body[4], body[5] = byte(maxFrame>>16), byte(maxFrame>>8), byte(maxFrame)
	format := uint64(info.SampleRate)<<44 | uint64(info.Channels-1)<<41 | uint64(info.BitDepth-1)<<36 | samples
	binary.BigEndian.PutUint64(body[6:14], format)
}

// Encode implements media.PacketEncoder. It takes audio.Buffer[int32].
func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	src, ok := pcm.(audio.Buffer[int32])
	if !ok {
		return fmt.Errorf("%w: FLAC encoder takes audio.Buffer[int32], got %T", audio.ErrFormat, pcm)
	}
	if e.flushed {
		return fmt.Errorf("flac: encoder already flushed")
	}
	if src.Channels() != e.info.Channels {
		return fmt.Errorf("%w: FLAC encoder takes %d channels, got %d", audio.ErrFormat, e.info.Channels, src.Channels())
	}
	if uint64(src.Frames()) > maxSamples-e.samples {
		return fmt.Errorf("%w: FLAC sample count exceeds 36 bits", media.ErrFrameCount)
	}
	for written := 0; written < src.Frames(); {
		count := min(src.Frames()-written, blockSize-e.pending)
		for ch, plane := range e.pcm {
			copy(plane[e.pending:], src[e.inputPlane[ch]][written:written+count])
		}
		e.pending += count
		written += count
		if e.pending == blockSize {
			if err := e.writeBlock(emit); err != nil {
				return err
			}
		}
	}
	return nil
}

// Flush implements media.PacketEncoder. It writes the last short block.
func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.flushed {
		return nil
	}
	if e.pending != 0 {
		if err := e.writeBlock(emit); err != nil {
			return err
		}
	}
	e.flushed = true
	return nil
}

func (e *encoder) Close() error { return nil }

func (e *encoder) writeBlock(emit func(media.Packet) error) error {
	e.frame = e.frames.AppendFrame(e.frame[:0], e.pcm, e.pending, e.info.SampleRate, e.info.BitDepth, e.number)
	start := e.samples
	e.samples += uint64(e.pending)
	err := emit(media.Packet{
		Data:     e.frame,
		PTS:      int64(start),
		Duration: int64(e.pending),
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	})
	if err != nil {
		return err
	}
	e.number++
	if e.md5 != nil {
		e.hashBlock()
	}
	size := uint32(len(e.frame))
	if e.minFrame == 0 || size < e.minFrame {
		e.minFrame = size
	}
	e.maxFrame = max(e.maxFrame, size)
	e.pending = 0
	return nil
}

// hashBlock folds the block into the PCM checksum. The checksum interleaves
// signed little-endian samples, extended to the next whole byte even when the
// bitstream uses a narrower depth.
func (e *encoder) hashBlock() {
	width := (e.info.BitDepth + 7) / 8
	for start := 0; start < e.pending; start += checksumBatch {
		end := min(start+checksumBatch, e.pending)
		offset := 0
		for i := start; i < end; i++ {
			for _, plane := range e.pcm {
				// Each store writes up to three bytes into the next sample.
				// The scratch has room for the final store's extra bytes.
				binary.LittleEndian.PutUint32(e.sumBytes[offset:], uint32(plane[i]))
				offset += width
			}
		}
		_, _ = e.md5.Write(e.sumBytes[:offset])
	}
}
