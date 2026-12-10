package alsa_test

import (
	"context"
	"fmt"

	"github.com/BeatGlow/audio/driver/alsa"
)

func ExampleDeviceLayout() {
	// Use a PCM name from the ALSA configuration, such as "default" or
	// "hw:1,0". DeviceLayout opens the PCM briefly and closes it again.
	// Sound server plugins such as pipewire and pulse accept any channel map,
	// so a PCM that is such a plugin reports stereo. Without Linux ALSA
	// support it returns driver.ErrUnsupported.
	layout, err := alsa.DeviceLayout(context.Background(), "default")
	if err != nil {
		panic(err)
	}
	fmt.Println("device layout:", layout)
}
