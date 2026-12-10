package audio

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// Kind is the numerical interpretation of a PCM sample.
type Kind uint8

const (
	SignedPCM   Kind = iota + 1 // Signed integer PCM.
	UnsignedPCM                 // Unsigned integer PCM.
	FloatPCM                    // Floating-point PCM.
)

// Encoding describes right-justified integer PCM or floating-point PCM.
// Integer sample codes must fit the declared valid bit depth.
type Encoding struct {
	Kind Kind
	Bits int // Valid integer depth or IEEE float width.
}

// NaturalEncoding returns the PCM encoding that uses every bit of T: float
// for a float type, unsigned for an unsigned integer type, otherwise signed.
func NaturalEncoding[T Sample]() Encoding {
	switch t := reflect.TypeFor[T](); t.Kind() {
	case reflect.Float32, reflect.Float64:
		return Encoding{Kind: FloatPCM, Bits: t.Bits()}
	case reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return Encoding{Kind: UnsignedPCM, Bits: t.Bits()}
	default:
		return Encoding{Kind: SignedPCM, Bits: t.Bits()}
	}
}

// Format describes the samples crossing a PCM endpoint.
type Format struct {
	RateHz   int    // Samples per second per channel.
	Layout   Layout // Channel labels in plane order.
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
var ErrFormat = errors.New("audio: invalid PCM format")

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
	return validateEncoding[T](format.Encoding)
}

func validateEncoding[T Sample](e Encoding) error {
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
	if e.Kind != kind || e.Bits <= 0 || e.Bits > t.Bits() || kind == FloatPCM && e.Bits != t.Bits() {
		return fmt.Errorf("%w: encoding %+v does not fit %v", ErrFormat, e, t)
	}
	return nil
}
