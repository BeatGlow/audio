package alsa

import (
	"syscall"
	"testing"
)

func ExampleOpen() {
	card, err := Open(0)
	if err != nil {
		panic("error opening card 0: " + err.Error())
	}
	println("opened card ", card)
}

func ExampleOpenDriver() {
	card, err := OpenDriver("snd_bcm2835")
	if err != nil {
		panic("error opening snd_bcm2835: " + err.Error())
	}
	println("opened card ", card)
}

func TestCardDevicesDescribePlaybackAndCaptureRows(t *testing.T) {
	card := Card{Index: 3}
	rows, err := card.devices(func(_ uintptr, _ ioctlCommand, argument any) error {
		switch value := argument.(type) {
		case *int32:
			switch *value {
			case -1:
				*value = 2
			case 2:
				*value = 4
			default:
				*value = -1
			}
		case *pcmInfo:
			switch {
			case value.Device == 2 && value.Stream == 0:
				copy(value.Name[:], "Speakers")
			case value.Device == 2 && value.Stream == 1:
				copy(value.Name[:], "Microphone")
			case value.Device == 4 && value.Stream == 1:
				copy(value.Name[:], "Line in")
			default:
				return syscall.ENOENT
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Device{
		{
			Type:    PCM,
			Index:   2,
			Path:    "/dev/snd/pcmC3D2p",
			Name:    "Speakers",
			CanPlay: true,
		},
		{
			Type:      PCM,
			Index:     2,
			Path:      "/dev/snd/pcmC3D2c",
			Name:      "Microphone",
			CanRecord: true,
		},
		{
			Type:      PCM,
			Index:     4,
			Path:      "/dev/snd/pcmC3D4c",
			Name:      "Line in",
			CanRecord: true,
		},
	}
	if len(rows) != len(want) {
		t.Fatalf("listed %d PCM descriptors, want %d", len(rows), len(want))
	}
	for i, row := range rows {
		if *row != want[i] {
			t.Errorf("PCM descriptor %d = %+v, want %+v", i, *row, want[i])
		}
	}
}
