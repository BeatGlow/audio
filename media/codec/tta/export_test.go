package tta

// Names the external tests use.
const (
	HeaderSize  = headerSize
	MaxChannels = maxChannels
)

// Header is the parsed TTA1 header, for the external tests.
type Header = header

var (
	FrameSamples = frameSamples
	ParseHeader  = parseHeader
	Layout       = defaultLayout
)

// FrameSamples exposes frameSamples to the external tests.
func (h header) FrameSamples() int { return h.frameSamples() }
