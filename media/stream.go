package media

import (
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// CodecID names a codec independently of any container, such as "flac",
// "opus", "aac", "dsd" or "pcm-s16le".
type CodecID string

// NoTime marks a time the container cannot know without decoding.
const NoTime int64 = math.MinInt64

// Stream describes one elementary stream. Times are ticks of TimeBase.
type Stream struct {
	Codec    CodecID // Empty when no mapping identifies the stream.
	NativeID string  // The container's codec name, such as A_OPUS or mp4a.
	Config   []byte  // Codec setup in the codec's canonical layout.

	// Format is provisional. The decoder's PCMFormat is authoritative.
	Format audio.Format
	DSD    *DSDFormat // Set for one-bit streams.

	TimeBase int   // Ticks per second.
	PreSkip  int64 // Ticks to drop at the start. Presented time is PTS - PreSkip.
	Frames   int64 // Presented length in ticks, or NoTime.
	Metadata tag.Metadata

	// FramesEstimated reports that Frames is an estimate, such as the
	// length of a constant bitrate MP3 file without a frame count, worked
	// out from its byte size and bitrate.
	FramesEstimated bool

	// Sampler is the playback data a file stores for a sampler, such as
	// a WAVE smpl chunk or AIFF INST and MARK chunks, or nil.
	Sampler *SamplerInfo
}

// OutputGain returns the output gain of an Opus stream, RFC 7845 section 5.1,
// in dB: the Q7.8 value of the OpusHead in Config divided by 256. ok is false
// for other streams and for an invalid header. Config holds the OpusHead for
// Opus in Ogg, in MP4 (translated from the dOps box) and in Matroska or
// WebM (the CodecPrivate).
//
// The decoder already applies this gain, so the value is information only
// and must not be applied again. An R128 tag gain, see [tag.Metadata], applies
// on top of it. The header is read here and not with internal/xiph, which
// imports this package.
func (s Stream) OutputGain() (db float64, ok bool) {
	h := s.Config
	if s.Codec != "" && s.Codec != "opus" || len(h) < 19 || string(h[:8]) != "OpusHead" || h[8]&0xf0 != 0 {
		return 0, false
	}
	return float64(int16(uint16(h[16])|uint16(h[17])<<8)) / 256, true
}

// SamplerInfo is the playback data a sampled sound stores for a sampler.
type SamplerInfo struct {
	// UnityNote is the MIDI note at which the sound plays at its recorded
	// pitch, 0 to 127, or -1 when the file stores none.
	UnityNote int

	// Loops are in file order. A sampler plays the first by default.
	Loops []Loop
}

// Loop is a span of a sampled sound that a sampler repeats. Start and End
// are ticks of the stream's TimeBase, counted like presented time. End is
// exclusive.
type Loop struct {
	Start, End int64
	Mode       LoopMode
}

// LoopMode is the direction a loop plays in.
type LoopMode uint8

const (
	LoopForward     LoopMode = iota // From Start to End, then again from Start.
	LoopAlternating                 // Forward, then backward, and so on.
	LoopBackward                    // From End to Start, then again from End.
)

// String returns forward, alternating or backward.
func (m LoopMode) String() string {
	switch m {
	case LoopForward:
		return "forward"
	case LoopAlternating:
		return "alternating"
	case LoopBackward:
		return "backward"
	}
	return "unknown"
}

// Packet is one encoded access unit. Times are ticks of the stream's
// TimeBase.
type Packet struct {
	Stream int
	Data   []byte // Borrowed until the next ReadPacket, SeekPacket or Close.

	PTS, Duration int64 // Or NoTime.
	End           int64 // Decoded end, such as an Ogg granule, or NoTime.

	// TrimStart and TrimEnd drop ticks from this packet's output. A trim
	// never exceeds the packet's duration.
	TrimStart, TrimEnd int64

	Sync   bool  // Decoding can start here.
	Offset int64 // Byte offset of the packet in the input, or -1.

	// Checked reports that the demuxer verified the packet's checksum,
	// such as the CRC-16 of a FLAC frame, so the decoder may skip it.
	Checked bool
}

// Input is what a demuxer reads. At and Size are set when the input allows
// random access.
type Input struct {
	io.Reader
	At   io.ReaderAt // Nil for forward-only input.
	Size int64       // -1 for forward-only input.
}

// RandomAccess reports whether the input can be read at any offset.
func (in Input) RandomAccess() bool { return in.At != nil && in.Size >= 0 }
