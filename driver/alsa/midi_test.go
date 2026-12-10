package alsa

import (
	"context"
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestParseMIDIName(t *testing.T) {
	for _, tc := range []struct {
		name string
		want MIDIPort
	}{
		{"hw:1,0,0", MIDIPort{1, 0, 0}},
		{"hw:2,3,4", MIDIPort{2, 3, 4}},
		{"hw:1,2", MIDIPort{1, 2, 0}},
		{"hw:11", MIDIPort{11, 0, 0}},
		{" hw:0,0,1 ", MIDIPort{0, 0, 1}},
	} {
		got, err := ParseMIDIName(tc.name)
		if err != nil || got != tc.want {
			t.Errorf("ParseMIDIName(%q) = %+v, %v; want %+v", tc.name, got, err, tc.want)
		}
	}
	for _, name := range []string{"", "1,0,0", "hw:", "hw:x", "hw:1,", "hw:1,0,0,0", "hw:-1", "hw:01", "plughw:1,0", "hw:CARD=PCH,DEV=0"} {
		if got, err := ParseMIDIName(name); err == nil {
			t.Errorf("ParseMIDIName(%q) = %+v, want an error", name, got)
		}
	}
}

func TestMIDIPortNameAndPath(t *testing.T) {
	port := MIDIPort{Card: 1, Device: 2, Subdevice: 3}
	if got := port.String(); got != "hw:1,2,3" {
		t.Errorf("String = %q", got)
	}
	if got := port.Path(); got != "/dev/snd/midiC1D2" {
		t.Errorf("Path = %q", got)
	}
	back, err := ParseMIDIName(port.String())
	if err != nil || back != port {
		t.Errorf("round trip = %+v, %v", back, err)
	}
}

// rawMIDIControl answers the control ioctls of a card with devices 0 (one
// input), 1 (output only), 2 (a two-port input) and 4 (one input).
func rawMIDIControl(_ uintptr, command ioctlCommand, argument any) error {
	switch value := argument.(type) {
	case *int32:
		switch *value {
		case -1:
			*value = 0
		case 0:
			*value = 1
		case 1:
			*value = 2
		case 2:
			*value = 4
		default:
			*value = -1
		}
	case *rawMIDIInfo:
		if value.Stream != rawMIDIStreamInput {
			return syscall.EINVAL
		}
		switch value.Device {
		case 0:
			copy(value.ID[:], "UM-1")
			copy(value.Name[:], "UM-1")
			copy(value.Subname[:], "UM-1 MIDI 1")
			value.SubdevicesCount = 1
		case 2:
			copy(value.ID[:], "Hub")
			copy(value.Name[:], "MIDI Hub")
			copy(value.Subname[:], []string{"Hub A", "Hub B"}[value.Subdevice])
			value.SubdevicesCount = 2
		case 4:
			copy(value.Name[:], "Synth")
			value.SubdevicesCount = 0 // Treated as one subdevice.
		default:
			return syscall.ENXIO
		}
	}
	return nil
}

func TestListMIDIInputsSkipsOutputOnlyDevices(t *testing.T) {
	got, err := listMIDIInputs(rawMIDIControl, 3, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := []MIDIDevice{
		{MIDIPort{7, 0, 0}, "UM-1", "UM-1", "UM-1 MIDI 1"},
		{MIDIPort{7, 2, 0}, "Hub", "MIDI Hub", "Hub A"},
		{MIDIPort{7, 2, 1}, "Hub", "MIDI Hub", "Hub B"},
		{MIDIPort{7, 4, 0}, "", "Synth", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("listed %d inputs, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("input %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestListMIDIInputsReportsControlFailure(t *testing.T) {
	_, err := listMIDIInputs(func(uintptr, ioctlCommand, any) error { return syscall.EIO }, 3, 0)
	if err == nil {
		t.Fatal("expected an error")
	}
}

// The rawmidi struct layouts and ioctl numbers are fixed by the kernel ABI.
func TestRawMIDIABI(t *testing.T) {
	var info rawMIDIInfo
	if got := ioctlPointer(cmdRead|cmdWrite, &info, cmdControlRawMIDIInfo); got != 0xC10C5541 {
		t.Errorf("SNDRV_CTL_IOCTL_RAWMIDI_INFO = %#x, want 0xc10c5541", uintptr(got))
	}
	var next int32
	if got := ioctlPointer(cmdRead|cmdWrite, &next, cmdControlRawMIDINextDevice); got != 0xC0045540 {
		t.Errorf("SNDRV_CTL_IOCTL_RAWMIDI_NEXT_DEVICE = %#x, want 0xc0045540", uintptr(got))
	}
	if got := ioctlPointer(cmdWrite, &next, cmdControlRawMIDIPreferSubdevice); got != 0x40045542 {
		t.Errorf("SNDRV_CTL_IOCTL_RAWMIDI_PREFER_SUBDEVICE = %#x, want 0x40045542", uintptr(got))
	}
}

func TestOpenMIDIInputRejectsBadRequests(t *testing.T) {
	if _, err := OpenMIDIInput(context.Background(), "default"); err == nil {
		t.Error("a name without hw: was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenMIDIInput(ctx, "hw:0,0,0"); err == nil {
		t.Error("a cancelled context was accepted")
	}
	if _, err := OpenMIDIPort(context.Background(), MIDIPort{Card: -1}); err == nil {
		t.Error("a negative card was accepted")
	}
}

func TestMIDIUnsupportedOffLinux(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("raw MIDI is supported on Linux")
	}
	if _, err := MIDIInputs(context.Background()); !errors.Is(err, ErrMIDIUnsupported) {
		t.Errorf("MIDIInputs error = %v", err)
	}
	if _, err := OpenMIDIInput(context.Background(), "hw:0,0,0"); !errors.Is(err, ErrMIDIUnsupported) {
		t.Errorf("OpenMIDIInput error = %v", err)
	}
}

// Without sound hardware an open fails with a file error, not a panic.
func TestOpenMIDIInputMissingDevice(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs Linux")
	}
	_, err := OpenMIDIInput(context.Background(), "hw:250,0,0")
	if err == nil {
		t.Skip("card 250 exists")
	}
}

func TestMIDIInputReadsUntilCancelled(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wr.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in := newMIDIInput(ctx, MIDIPort{}, rd)
	defer func() { _ = in.Close() }()

	if _, err := wr.Write([]byte{0x90, 60, 100}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if n, err := in.Read(buf); err != nil || string(buf[:n]) != "\x90\x3c\x64" {
		t.Fatalf("Read = % x, %v", buf[:n], err)
	}

	result := make(chan error, 1)
	go func() {
		_, err := in.Read(buf)
		result <- err
	}()
	time.Sleep(20 * time.Millisecond) // Let the read block.
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Read after cancel = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not end the read")
	}
	if _, err := in.Read(buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("Read on a cancelled input = %v", err)
	}
	if err := in.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
}

// The context callback can fire inside newMIDIInput, before it returns.
func TestMIDIInputWithCancelledContextClosesSafely(t *testing.T) {
	for range 200 {
		rd, wr, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		in := newMIDIInput(ctx, MIDIPort{}, rd)
		if _, err := in.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
			t.Fatalf("Read = %v", err)
		}
		if err := in.Close(); err != nil {
			t.Fatal(err)
		}
		_ = wr.Close()
	}
}
