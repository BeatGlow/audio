package mp3

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/mp3/header"
	"github.com/BeatGlow/audio/tag/id3/encode"
)

const (
	// The filterbank delays the coded signal by 528 samples. Decoders using
	// the LAME tag convention add the synthesis delay (529) when trimming.
	mpeg1EncoderDelay = 528
	mpeg1MaxPCMFrames = int64(maxFrames-1) * mpeg1EncodeFrameSamples
)

type mpeg1FileEncoder struct {
	pcm         *MPEG1PCMEncoder
	destination io.Writer
	seeker      io.WriteSeeker
	infoOffset  int64
	id3         []byte
	info        []byte
	accepted    int64
	wroteInfo   bool
}

// NewMPEG1FileEncoder wraps raw CBR encoding with ID3 and an Info frame that
// makes the unpadded sample count available to decoders.
func NewMPEG1FileEncoder(
	ctx context.Context, w io.Writer, bitrateKbps int, config audio.EncodeConfig,
) (audio.EncodeStream[float32], error) {
	frames, known := config.FrameCount()
	if known && (frames < 1 || frames > mpeg1MaxPCMFrames) {
		return nil, fmt.Errorf("%w: MP3 supports 1 through %d input frames", audio.ErrEncodeFrameCount, mpeg1MaxPCMFrames)
	}
	e := &mpeg1FileEncoder{destination: w}
	pcm := config.PCMFormat()
	raw, err := NewMPEG1PCMEncoder(e, pcm.RateHz, len(pcm.Layout), bitrateKbps)
	if err != nil {
		return nil, err
	}
	e.pcm = raw
	if !known {
		if err := e.requireSeekable(); err != nil {
			return nil, err
		}
	}
	e.id3, err = encode.Build(ctx, config)
	if err != nil {
		return nil, err
	}
	// Use a silent frame at the same bitrate and advance the CBR slot
	// accumulator so the Info and audio frames together follow its cadence.
	e.info, err = e.pcm.spectrum.AppendFrame(nil, &[2][2]MPEG1LongSpectrum{})
	if err != nil {
		return nil, err
	}
	clear(e.info[header.HeaderSize:])
	if e.seeker != nil {
		if e.infoOffset > math.MaxInt64-int64(len(e.id3)+len(e.info)) {
			return nil, fmt.Errorf("%w: MP3 stream position exceeds 63 bits", audio.ErrEncodeSeekRequired)
		}
		e.infoOffset += int64(len(e.id3))
	}
	e.fillInfo(frames)
	return e, nil
}

func (e *mpeg1FileEncoder) requireSeekable() error {
	seeker, ok := e.destination.(io.WriteSeeker)
	if !ok {
		return fmt.Errorf("%w: MP3 with an unknown input frame count", audio.ErrEncodeSeekRequired)
	}
	origin, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return fmt.Errorf("%w: MP3 with an unknown input frame count: %w", audio.ErrEncodeSeekRequired, err)
	}
	if origin < 0 {
		return fmt.Errorf("%w: invalid MP3 stream offset %d", audio.ErrEncodeSeekRequired, origin)
	}
	e.seeker, e.infoOffset = seeker, origin
	return nil
}

func (e *mpeg1FileEncoder) WriteFrames(src audio.Buffer[float32]) (int, error) {
	if int64(src.Frames()) > mpeg1MaxPCMFrames-e.accepted {
		return 0, fmt.Errorf("%w: MP3 exceeds %d input frames", audio.ErrEncodeFrameCount, mpeg1MaxPCMFrames)
	}
	written, err := e.pcm.WriteFrames(src)
	e.accepted += int64(written)
	return written, err
}

func (e *mpeg1FileEncoder) Finish() error {
	if e.accepted == 0 {
		return fmt.Errorf("%w: MP3 requires at least one input frame", audio.ErrEncodeFrameCount)
	}
	if err := e.pcm.Finish(); err != nil {
		return err
	}
	if e.seeker == nil {
		return nil
	}
	end, err := e.seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	e.fillInfo(e.accepted)
	err = e.patchInfo()
	return errors.Join(err, seekMPEG1Output(e.seeker, end))
}

func (e *mpeg1FileEncoder) patchInfo() error {
	if err := seekMPEG1Output(e.seeker, e.infoOffset); err != nil {
		return err
	}
	if err := writeMPEG1Bytes(e.seeker, e.info); err != nil {
		return err
	}
	// An append-only file can seek successfully while its writes still
	// go to the end. Ensure the overwrite advanced from the Info offset.
	position, err := e.seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if want := e.infoOffset + int64(len(e.info)); position != want {
		return fmt.Errorf("%w: MP3 Info write ended at %d, want %d", audio.ErrEncodeSeekRequired, position, want)
	}
	return nil
}

func (e *mpeg1FileEncoder) Release() error {
	e.pcm, e.destination, e.seeker = nil, nil, nil
	e.id3, e.info = nil, nil
	return nil
}

// Write is the destination of the raw encoder. Delay writing the prefix
// until the first audio frame so validation and an empty stream write nothing.
func (e *mpeg1FileEncoder) Write(frame []byte) (int, error) {
	if !e.wroteInfo {
		if len(e.id3) > 0 {
			if err := writeMPEG1Bytes(e.destination, e.id3); err != nil {
				return 0, err
			}
		}
		if err := writeMPEG1Bytes(e.destination, e.info); err != nil {
			return 0, err
		}
		e.wroteInfo = true
		e.id3 = nil
	}
	return e.destination.Write(frame)
}

func (e *mpeg1FileEncoder) fillInfo(inputFrames int64) {
	spectrum := e.pcm.spectrum
	info := e.info[header.HeaderSize+sideInfoSize(spectrum.sampleRate, spectrum.channels):]
	copy(info, "Info")
	const hasFramesAndBytes = 3
	binary.BigEndian.PutUint32(info[4:], hasFramesAndBytes)

	var audioFrames, streamBytes, padding int64
	if inputFrames > 0 {
		// Finish rounds the input up to a whole frame and emits one more
		// frame to drain the filterbank. The Info frame counts only as bytes.
		audioFrames = (inputFrames-1)/mpeg1EncodeFrameSamples + 2
		totalFrames := audioFrames + 1
		streamBytes = totalFrames*int64(spectrum.frameBytes) +
			totalFrames*int64(spectrum.remainder)/int64(spectrum.sampleRate)
		padding = audioFrames*mpeg1EncodeFrameSamples - inputFrames - mpeg1EncoderDelay
	}
	binary.BigEndian.PutUint32(info[8:], uint32(audioFrames))
	binary.BigEndian.PutUint32(info[12:], uint32(streamBytes))

	tag := info[16:]
	// Readers use the LAME prefix to identify the gapless tag layout.
	copy(tag, "LAME-BG01")
	tag[9] = 1 // Info tag revision 0, CBR method.
	tag[21] = mpeg1EncoderDelay >> 4
	tag[22] = (mpeg1EncoderDelay&15)<<4 | byte(padding>>8)
	tag[23] = byte(padding)
	binary.BigEndian.PutUint32(tag[28:], uint32(streamBytes))
	crcEnd := len(e.info) - len(tag) + 34
	binary.BigEndian.PutUint16(e.info[crcEnd:], mpeg1InfoCRC(e.info[:crcEnd]))
}

func mpeg1InfoCRC(data []byte) uint16 {
	var crc uint16
	for _, value := range data {
		crc ^= uint16(value)
		for range 8 {
			// Reflected CRC-16/ARC, initial value zero.
			feedback := crc & 1
			crc = crc>>1 ^ feedback*0xa001
		}
	}
	return crc
}

func seekMPEG1Output(w io.Seeker, offset int64) error {
	got, err := w.Seek(offset, io.SeekStart)
	if err != nil {
		return err
	}
	if got != offset {
		return fmt.Errorf("MP3 seek landed at %d instead of %d", got, offset)
	}
	return nil
}

func writeMPEG1Bytes(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
