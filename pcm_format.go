package audio

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

type (
	// Channel identifies a speaker position or discrete channel.
	Channel = pcmformat.Channel
	// ChannelLayout gives the channel identities in plane order.
	ChannelLayout = pcmformat.ChannelLayout
	// PCMKind identifies integer or floating-point PCM.
	PCMKind = pcmformat.Kind
	// PCMEncoding describes right-justified integer PCM or floating-point PCM.
	PCMEncoding = pcmformat.Encoding
	// PCMFormat describes a stream's sample rate, ordered layout, and encoding.
	PCMFormat = pcmformat.Format
)

const (
	Mono        = pcmformat.Mono
	FrontLeft   = pcmformat.FrontLeft
	FrontRight  = pcmformat.FrontRight
	FrontCenter = pcmformat.FrontCenter
	LFE         = pcmformat.LFE
	SideLeft    = pcmformat.SideLeft
	SideRight   = pcmformat.SideRight
	BackLeft    = pcmformat.BackLeft
	BackRight   = pcmformat.BackRight
	BackCenter  = pcmformat.BackCenter

	SignedPCM   = pcmformat.SignedPCM
	UnsignedPCM = pcmformat.UnsignedPCM
	FloatPCM    = pcmformat.FloatPCM
)

// ErrPCMFormat indicates an invalid or incompatible PCM format.
var ErrPCMFormat = errors.New("invalid PCM format")

// ValidatePCMFormat checks the metadata and whether T can represent the samples.
func ValidatePCMFormat[T Sample](format PCMFormat) error {
	if format.RateHz <= 0 || len(format.Layout) == 0 {
		return fmt.Errorf("%w: a positive sample rate and at least one channel are required", ErrPCMFormat)
	}
	for i, channel := range format.Layout {
		if channel == "" {
			return fmt.Errorf("%w: missing label for channel %d", ErrPCMFormat, i)
		}
		for _, previous := range format.Layout[:i] {
			if channel == previous {
				return fmt.Errorf("%w: duplicate channel %q", ErrPCMFormat, channel)
			}
		}
	}

	t := reflect.TypeFor[T]()
	var kind PCMKind
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32:
		kind = SignedPCM
	case reflect.Uint8, reflect.Uint16, reflect.Uint32:
		kind = UnsignedPCM
	case reflect.Float32, reflect.Float64:
		kind = FloatPCM
	default:
		return fmt.Errorf("%w: unsupported stream sample type %v", ErrPCMFormat, t)
	}
	e := format.Encoding
	if e.Kind != kind || e.Bits <= 0 || e.Bits > t.Bits() || kind == FloatPCM && e.Bits != t.Bits() {
		return fmt.Errorf("%w: encoding %+v does not fit %v", ErrPCMFormat, e, t)
	}
	return nil
}
