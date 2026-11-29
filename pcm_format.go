package audio

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// Channel identifies a plane's speaker position or a caller-defined discrete channel.
type Channel string

const (
	Mono        Channel = "M"
	FrontLeft   Channel = "FL"
	FrontRight  Channel = "FR"
	FrontCenter Channel = "FC"

	// Subwoofer is the low-frequency effects channel position.
	Subwoofer Channel = "LFE"
	// LFE is the low-frequency effects name for the Subwoofer position.
	LFE Channel = Subwoofer

	BackLeft           Channel = "BL"
	BackRight          Channel = "BR"
	FrontLeftOfCenter  Channel = "FLC"
	FrontRightOfCenter Channel = "FRC"
	BackCenter         Channel = "BC"
	SideLeft           Channel = "SL"
	SideRight          Channel = "SR"
	TopCenter          Channel = "TC"
	TopFrontLeft       Channel = "TFL"
	TopFrontCenter     Channel = "TFC"
	TopFrontRight      Channel = "TFR"
	TopBackLeft        Channel = "TBL"
	TopBackCenter      Channel = "TBC"
	TopBackRight       Channel = "TBR"
)

// Layout lists channel positions in plane order.
type Layout []Channel

// Common layouts are listed in plane order. Treat them as read-only.
var (
	// MonoLayout carries one monaural channel.
	MonoLayout = Layout{Mono}
	// StereoLayout carries front left and front right.
	StereoLayout = Layout{
		FrontLeft,
		FrontRight,
	}
	// StereoSubwooferLayout carries 2.1 audio in left, right, LFE order.
	StereoSubwooferLayout = Layout{
		FrontLeft,
		FrontRight,
		Subwoofer,
	}
	// Surround51Layout carries 5.1 audio with a back speaker pair.
	Surround51Layout = Layout{
		FrontLeft,
		FrontRight,
		FrontCenter,
		Subwoofer,
		BackLeft,
		BackRight,
	}
	// Surround71Layout carries 7.1 audio with both back and side speaker pairs.
	Surround71Layout = Layout{
		FrontLeft,
		FrontRight,
		FrontCenter,
		Subwoofer,
		BackLeft,
		BackRight,
		SideLeft,
		SideRight,
	}
)

// Kind is the numerical interpretation of a PCM sample.
type Kind uint8

const (
	SignedPCM Kind = iota + 1
	UnsignedPCM
	FloatPCM
)

// Encoding describes right-justified integer PCM or floating-point PCM.
// Bits is the valid integer depth or the IEEE float width.
type Encoding struct {
	Kind Kind
	Bits int
}

// Format describes the samples crossing a PCM endpoint.
type Format struct {
	RateHz   int
	Layout   Layout
	Encoding Encoding
}

// Clone returns a format whose layout has independent storage.
func (f Format) Clone() Format {
	f.Layout = slices.Clone(f.Layout)
	return f
}

// Equal compares rate, encoding, and ordered channel labels.
func (f Format) Equal(other Format) bool {
	return f.RateHz == other.RateHz && f.Encoding == other.Encoding && slices.Equal(f.Layout, other.Layout)
}

// ErrFormat indicates an invalid or incompatible PCM format.
var ErrFormat = errors.New("invalid PCM format")

// ValidateFormat checks the metadata and whether T can represent the samples.
func ValidateFormat[T Sample](format Format) error {
	if format.RateHz <= 0 || len(format.Layout) == 0 {
		return fmt.Errorf("%w: a positive sample rate and at least one channel are required", ErrFormat)
	}
	for i, channel := range format.Layout {
		if channel == "" {
			return fmt.Errorf("%w: missing label for channel %d", ErrFormat, i)
		}
		for _, previous := range format.Layout[:i] {
			if channel == previous {
				return fmt.Errorf("%w: duplicate channel %q", ErrFormat, channel)
			}
		}
	}

	t := reflect.TypeFor[T]()
	var kind Kind
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32:
		kind = SignedPCM
	case reflect.Uint8, reflect.Uint16, reflect.Uint32:
		kind = UnsignedPCM
	case reflect.Float32, reflect.Float64:
		kind = FloatPCM
	default:
		return fmt.Errorf("%w: unsupported stream sample type %v", ErrFormat, t)
	}
	e := format.Encoding
	if e.Kind != kind || e.Bits <= 0 || e.Bits > t.Bits() || kind == FloatPCM && e.Bits != t.Bits() {
		return fmt.Errorf("%w: encoding %+v does not fit %v", ErrFormat, e, t)
	}
	return nil
}
