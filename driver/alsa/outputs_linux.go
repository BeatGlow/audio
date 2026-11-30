//go:build linux && (amd64 || arm64)

package alsa

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/BeatGlow/audio"
)

// PlaybackDevice is an ALSA PCM name and its optional display description.
type PlaybackDevice struct {
	Name        string // Pass as [PlaybackConfig.Device].
	Description string
}

// PlaybackDevices lists ALSA PCM names advertised for playback.
func PlaybackDevices(ctx context.Context) (_ []PlaybackDevice, err error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	api, err := loadPlaybackAPI()
	if err != nil {
		return nil, err
	}
	var hints *unsafe.Pointer
	if code := api.nameHint(-1, "pcm", &hints); code < 0 {
		return nil, fmt.Errorf("list ALSA PCM names: %w", syscall.Errno(-code))
	}
	if hints == nil {
		return nil, nil
	}
	defer func() {
		if code := api.freeNameHint(hints); code < 0 {
			err = errors.Join(err, fmt.Errorf("release ALSA PCM names: %w", syscall.Errno(-code)))
		}
	}()

	var devices []PlaybackDevice
	seen := make(map[string]bool)
	// ALSA returns an array of pointers terminated by a nil pointer.
	for slot := hints; *slot != nil; slot = (*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(slot), unsafe.Sizeof(*slot))) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		direction := api.nameHintValue(*slot, "IOID")
		if direction != "" && direction != "Output" {
			continue
		}
		name := api.nameHintValue(*slot, "NAME")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		devices = append(devices, PlaybackDevice{
			Name:        name,
			Description: api.nameHintValue(*slot, "DESC"),
		})
	}
	return devices, ctx.Err()
}

func (a *playbackAPI) nameHintValue(hint unsafe.Pointer, key string) string {
	value := a.getNameHint(hint, key)
	if value == nil {
		return ""
	}
	text := unix.BytePtrToString(value)
	a.free(unsafe.Pointer(value))
	return text
}
