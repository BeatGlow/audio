// Package pcmformat holds the PCM description shared by audio and codec.
package pcmformat

import "slices"

// Channel identifies a plane's speaker position or a caller-defined discrete channel.
type Channel string

const (
	Mono        Channel = "M"
	FrontLeft   Channel = "FL"
	FrontRight  Channel = "FR"
	FrontCenter Channel = "FC"
	LFE         Channel = "LFE"
	SideLeft    Channel = "SL"
	SideRight   Channel = "SR"
	BackLeft    Channel = "BL"
	BackRight   Channel = "BR"
	BackCenter  Channel = "BC"
)

// ChannelLayout lists channel positions in plane order.
type ChannelLayout []Channel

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
	Layout   ChannelLayout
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
