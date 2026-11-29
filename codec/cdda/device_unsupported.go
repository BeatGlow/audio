//go:build ios || android || (!darwin && !linux)

package cdda

import (
	"fmt"
	"os"

	"github.com/BeatGlow/audio"
)

var errDriveUnsupported = fmt.Errorf("%w: optical devices on this platform", audio.ErrUnsupportedFormat)

func openDrive(string) (*os.File, error)            { return nil, errDriveUnsupported }
func isCDDevice(*os.File) bool                      { return false }
func readDeviceTOC(*os.File) ([]byte, error)        { return nil, errDriveUnsupported }
func readDeviceAudio(*os.File, []byte, int64) error { return errDriveUnsupported }
