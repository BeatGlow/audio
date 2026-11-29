package alsa

import "fmt"

type DeviceType int

const (
	UnknownDeviceType DeviceType = iota // Unrecognized device type.
	PCM                                 // PCM device.
)

func (t DeviceType) String() string {
	switch t {
	case PCM:
		return "PCM"
	default:
		return fmt.Sprintf("unknown type %d", t)
	}
}

// Device describes one stream direction on an ALSA PCM device.
// To play PCM, open a [Playback] with [OpenPlayback] and
// read the negotiated format from [Playback.PCMFormat].
type Device struct {
	Type      DeviceType
	Index     int
	Path      string // Kernel device node.
	Name      string
	CanPlay   bool
	CanRecord bool
}

func (dev Device) String() string {
	return dev.Name
}
