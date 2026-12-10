package alsa

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// ErrMIDIUnsupported reports that the host has no ALSA raw MIDI interface.
var ErrMIDIUnsupported = errors.New("alsa: raw MIDI is unsupported on this platform")

const (
	rawMIDIStreamInput = 1 // SNDRV_RAWMIDI_STREAM_INPUT
)

// MIDIPort addresses an ALSA raw MIDI device: a card, a device on it and a
// subdevice of that.
type MIDIPort struct {
	Card      int
	Device    int
	Subdevice int
}

// ParseMIDIName parses an ALSA raw MIDI name of the form hw:CARD,DEVICE,SUBDEVICE
// with numbers. The device and the subdevice default to 0, so hw:1 is hw:1,0,0.
func ParseMIDIName(name string) (MIDIPort, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(name), "hw:")
	if !ok {
		return MIDIPort{}, fmt.Errorf("alsa: MIDI name %q needs the hw: prefix", name)
	}
	fields := strings.Split(rest, ",")
	if len(fields) > 3 {
		return MIDIPort{}, fmt.Errorf("alsa: MIDI name %q has more than card, device and subdevice", name)
	}
	var nums [3]int
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 0 || field != strconv.Itoa(n) {
			return MIDIPort{}, fmt.Errorf("alsa: MIDI name %q has a bad number %q", name, field)
		}
		nums[i] = n
	}
	return MIDIPort{Card: nums[0], Device: nums[1], Subdevice: nums[2]}, nil
}

// String returns the ALSA name, such as hw:1,0,0.
func (p MIDIPort) String() string {
	return fmt.Sprintf("hw:%d,%d,%d", p.Card, p.Device, p.Subdevice)
}

// Path returns the device node of the port, such as /dev/snd/midiC1D0. The
// node serves every subdevice of the device.
func (p MIDIPort) Path() string {
	return fmt.Sprintf("%s/midiC%dD%d", cardPath, p.Card, p.Device)
}

// MIDIDevice describes a raw MIDI input subdevice.
type MIDIDevice struct {
	MIDIPort
	ID      string // Identifier of the device.
	Name    string // Name of the device as the driver reports it.
	Subname string // Name of the subdevice, such as a port label.
}

// rawMIDIInfo is struct snd_rawmidi_info.
type rawMIDIInfo struct {
	Device          uint32
	Subdevice       uint32
	Stream          int32
	Card            int32
	Flags           uint32
	ID              [64]byte
	Name            [80]byte
	Subname         [32]byte
	SubdevicesCount uint32
	SubdevicesAvail uint32
	_               [64]byte
}

// listMIDIInputs lists the input subdevices of one card through its control
// device.
func listMIDIInputs(control func(uintptr, ioctlCommand, any) error, fd uintptr, card int) ([]MIDIDevice, error) {
	var devices []MIDIDevice
	next := int32(-1)
	for {
		if err := control(fd, ioctlPointer(cmdRead|cmdWrite, &next, cmdControlRawMIDINextDevice), &next); err != nil {
			return nil, err
		}
		if next < 0 {
			return devices, nil
		}
		info := rawMIDIInfo{Device: uint32(next), Stream: rawMIDIStreamInput, Card: int32(card)}
		if err := control(fd, ioctlPointer(cmdRead|cmdWrite, &info, cmdControlRawMIDIInfo), &info); err != nil {
			continue // The device has no input.
		}
		count := max(int(info.SubdevicesCount), 1)
		for sub := 0; sub < count; sub++ {
			if sub > 0 {
				info = rawMIDIInfo{Device: uint32(next), Subdevice: uint32(sub), Stream: rawMIDIStreamInput, Card: int32(card)}
				if err := control(fd, ioctlPointer(cmdRead|cmdWrite, &info, cmdControlRawMIDIInfo), &info); err != nil {
					continue
				}
			}
			devices = append(devices, MIDIDevice{
				MIDIPort: MIDIPort{Card: card, Device: int(next), Subdevice: sub},
				ID:       cstr(info.ID[:]),
				Name:     cstr(info.Name[:]),
				Subname:  cstr(info.Subname[:]),
			})
		}
	}
}

// MIDIInputs lists the raw MIDI input subdevices of every card, ordered by
// card, device and subdevice. It returns [ErrMIDIUnsupported] off Linux.
func MIDIInputs(ctx context.Context) ([]MIDIDevice, error) {
	if ctx == nil {
		return nil, errors.New("alsa: nil context")
	}
	if !midiSupported {
		return nil, ErrMIDIUnsupported
	}
	entries, err := os.ReadDir(cardPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var devices []MIDIDevice
	for _, entry := range entries {
		var card int
		if _, err := fmt.Sscanf(entry.Name(), "controlC%d", &card); err != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := os.Open(filepath.Join(cardPath, entry.Name()))
		if err != nil {
			continue
		}
		found, err := listMIDIInputs(ioctl, f.Fd(), card)
		_ = f.Close()
		if err != nil {
			continue
		}
		devices = append(devices, found...)
	}
	slices.SortFunc(devices, midiCompare)
	return devices, nil
}

func midiCompare(a, b MIDIDevice) int {
	return cmp.Or(cmp.Compare(a.Card, b.Card), cmp.Compare(a.Device, b.Device), cmp.Compare(a.Subdevice, b.Subdevice))
}

// MIDIInput reads raw MIDI bytes from a hardware port. Close it when done.
type MIDIInput struct {
	// Port is the opened port.
	Port MIDIPort

	f      *os.File
	ctx    context.Context
	stop   func() bool
	mu     sync.Mutex
	closed bool
	err    error
}

// OpenMIDIInput opens a raw MIDI input port by its ALSA name, such as hw:1,0,0.
// Cancelling ctx closes the port and ends a Read in progress with the cause of
// the cancellation. It returns [ErrMIDIUnsupported] off Linux.
func OpenMIDIInput(ctx context.Context, name string) (*MIDIInput, error) {
	port, err := ParseMIDIName(name)
	if err != nil {
		return nil, err
	}
	return OpenMIDIPort(ctx, port)
}

// OpenMIDIPort opens a raw MIDI input port by card, device and subdevice.
func OpenMIDIPort(ctx context.Context, port MIDIPort) (*MIDIInput, error) {
	if ctx == nil {
		return nil, errors.New("alsa: nil context")
	}
	if !midiSupported {
		return nil, ErrMIDIUnsupported
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if port.Card < 0 || port.Device < 0 || port.Subdevice < 0 {
		return nil, fmt.Errorf("alsa: invalid MIDI port %+v", port)
	}
	if port.Subdevice > 0 {
		// The kernel applies the preference to an open made by the task that
		// holds the control device open and set it, so keep to one thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		ctl, err := os.Open(fmt.Sprintf("%s/controlC%d", cardPath, port.Card))
		if err != nil {
			return nil, fmt.Errorf("alsa: open MIDI control for %s: %w", port, err)
		}
		defer func() { _ = ctl.Close() }()
		sub := int32(port.Subdevice)
		if err := ioctl(ctl.Fd(), ioctlPointer(cmdWrite, &sub, cmdControlRawMIDIPreferSubdevice), &sub); err != nil {
			return nil, fmt.Errorf("alsa: select MIDI subdevice of %s: %w", port, err)
		}
	}
	return openMIDIFile(ctx, port)
}

func openMIDIFile(ctx context.Context, port MIDIPort) (*MIDIInput, error) {
	f, err := os.OpenFile(port.Path(), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("alsa: open MIDI input %s: %w", port, err)
	}
	return newMIDIInput(ctx, port, f), nil
}

func newMIDIInput(ctx context.Context, port MIDIPort, f *os.File) *MIDIInput {
	in := &MIDIInput{Port: port, f: f, ctx: ctx}
	// The callback can run at once when ctx is done; Close waits here.
	in.mu.Lock()
	defer in.mu.Unlock()
	in.stop = context.AfterFunc(ctx, func() { _ = in.Close() })
	return in
}

// Read blocks until the port delivers bytes, the context is cancelled or the
// port is closed.
func (in *MIDIInput) Read(p []byte) (int, error) {
	if err := context.Cause(in.ctx); err != nil {
		return 0, err
	}
	n, err := in.f.Read(p)
	if err != nil {
		if cause := context.Cause(in.ctx); cause != nil {
			err = cause
		}
	}
	return n, err
}

// Close releases the port. It is safe to call more than once and to call
// while another goroutine reads.
func (in *MIDIInput) Close() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.closed {
		in.closed = true
		if in.stop != nil {
			in.stop()
		}
		in.err = in.f.Close()
	}
	return in.err
}
