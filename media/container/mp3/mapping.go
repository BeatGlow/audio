package mp3

import (
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func errorf(format string, args ...any) error { return fmt.Errorf("mp3: "+format, args...) }

// nativeID is the container's name for its one codec.
const nativeID = "mp3"

// mapping maps the frames of an MP3 file to the codec mp3.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecMP3 }

// Identify reads the stream's format from the native description, whose ID
// is "mp3".
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != nativeID || n.Format.RateHz <= 0 || len(n.Format.Layout) == 0 {
		return media.Stream{}, media.NoMatch
	}
	f := n.Format.Clone()
	f.Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	return media.Stream{
		Codec:    CodecMP3,
		NativeID: nativeID,
		Format:   f,
		TimeBase: f.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe returns the native description of the stream. The frames keep the
// layout order.
func (mapping) Describe(s media.Stream) (media.NativeStream, []int, error) {
	if s.Codec != CodecMP3 {
		return media.NativeStream{}, nil, errorf("%w: codec %q", media.ErrUnsupported, s.Codec)
	}
	return media.NativeStream{ID: nativeID, Format: s.Format.Clone()}, nil, nil
}
