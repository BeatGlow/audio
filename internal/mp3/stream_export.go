package mp3

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/internal/tagdata"
)

// ErrFrameLimit means decoding reached the compressed frame limit.
var ErrFrameLimit = errors.New("MP3 stream exceeds the compressed frame limit")

// These exports let the media MP3 container and codec reuse the parsing and
// kernels of this package. They add no behavior.

const (
	maxFrameBytes      = 2880
	resyncWindow       = 16 << 10
	resyncBudget       = 128 << 10
	maxFrames          = 1 << 20
	maxLeadingTags     = 8 // Bounds leading tag traversal even when the reader cannot seek.
	maxLeadingTagBytes = (1 << 28) + 2*tagdata.ID3HeaderSize
	lameDecoderDelay   = 529
)

// Limits shared by the media MP3 container and codec.
const (
	MaxFrameBytes      = maxFrameBytes      // The largest Layer III frame.
	ResyncBudget       = resyncBudget       // The most padding skipped between frames.
	ResyncWindow       = resyncWindow       // The read-ahead the frame reader needs.
	MaxFrames          = maxFrames          // The most frames one stream may hold.
	MaxLeadingTags     = maxLeadingTags     // The most metadata blocks skipped between frames.
	MaxLeadingTagBytes = maxLeadingTagBytes // The most metadata bytes skipped between frames.
	LAMEDecoderDelay   = lameDecoderDelay   // Synthesis delay added to the LAME encoder delay.
	EncoderDelay       = mpeg1EncoderDelay  // Delay of the MPEG-1 encoder, before the decoder's own.
	EncodeFrameSamples = mpeg1EncodeFrameSamples
)

// TrailerPrefixSize reports the next metadata block or padding run at a
// confirmed audio boundary, or zero when the bytes are not one.
func TrailerPrefixSize(input []byte) int { return trailerPrefixSize(input) }

// ParseXing reads an Xing or Info tag in a frame. It returns the audio frame
// count it holds and where its LAME extension begins.
func ParseXing(frame []byte, sampleRate, channels int) (frames uint32, lameOffset int, ok bool) {
	return parseXing(frame, sampleRate, channels)
}

// XingTag holds the fields of an Xing or Info tag. Each Has field reports
// that the tag stores the field.
type XingTag struct {
	Frames    uint32 // Audio frames.
	HasFrames bool
	Bytes     uint32 // Size of the stream counted from the tag frame.
	HasBytes  bool
	// TOC entry i is the byte position of i percent of the duration, as a
	// fraction of Bytes over 256.
	TOC        [100]byte
	HasTOC     bool
	LAMEOffset int // Where the LAME extension begins in the frame.
}

// ParseXingTag reads an Xing or Info tag in a frame.
func ParseXingTag(frame []byte, sampleRate, channels int) (XingTag, bool) {
	tag, ok := parseXingTag(frame, sampleRate, channels)
	return XingTag(tag), ok
}

// ParseLAME reads the encoder delay and padding of the LAME extension at
// offset, in samples.
func ParseLAME(frame []byte, offset int) (delay, padding int, ok bool) {
	return parseLAME(frame, offset)
}

// ParseVBRI reads the frame count of a VBRI tag.
func ParseVBRI(frame []byte) (frames uint32, ok bool) { return parseVBRI(frame) }

// VBRITag holds the fields of a VBRI tag.
type VBRITag struct {
	Bytes  uint32 // Size of the stream counted from the tag frame.
	Frames uint32
}

// ParseVBRITag reads the byte and frame counts of a VBRI tag.
func ParseVBRITag(frame []byte) (VBRITag, bool) {
	tag, ok := parseVBRITag(frame)
	return VBRITag(tag), ok
}

// SideInfoSize returns the side information bytes of a frame with the given
// sample rate and channel count, where an Xing tag starts after them.
func SideInfoSize(sampleRate, channels int) int { return sideInfoSize(sampleRate, channels) }

// InfoCRC is the CRC the MPEG-1 encoder stores at the end of its Info tag.
func InfoCRC(data []byte) uint16 { return mpeg1InfoCRC(data) }

// Prime takes in the frame's main data without decoding it, so that later
// frames can find their bit reservoir. A frame whose own reservoir is missing
// is not an error. Use it after Reset to warm up a seek.
func (d *LayerIIIPCMDecoder) Prime(input []byte, unpaddedBytes int) error {
	_, err := d.parser.ParseSized(input, unpaddedBytes)
	if err != nil && !errors.Is(err, ErrLayerIIIReservoir) {
		return fmt.Errorf("prime: %w", err)
	}
	return nil
}

// SkipFrame advances the CBR slot cadence by one silent frame without
// writing it, as when the frame is reserved for an Info tag.
func (e *MPEG1PCMEncoder) SkipFrame() error {
	_, err := e.spectrum.AppendFrame(nil, &[2][2]MPEG1LongSpectrum{})
	return err
}

// The filterbank delays the coded signal by 528 samples. Decoders using the
// LAME tag convention add the synthesis delay (529) when trimming.
const mpeg1EncoderDelay = 528

// mpeg1InfoCRC is the reflected CRC-16/ARC with initial value zero that the
// LAME tag uses.
func mpeg1InfoCRC(data []byte) uint16 {
	var crc uint16
	for _, value := range data {
		crc ^= uint16(value)
		for range 8 {
			feedback := crc & 1
			crc = crc>>1 ^ feedback*0xa001
		}
	}
	return crc
}
