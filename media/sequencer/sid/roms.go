package sid

import (
	"errors"
	"fmt"
	"os"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
)

// ROMEnv names the environment variable that [Load] reads for the directory
// of the C64 ROMs when an RSID tune comes without [WithROMs]. A directory
// that does not hold them makes Load fail.
const ROMEnv = "BEATGLOW_SID_ROMS"

// ErrNoROMs reports an RSID tune without the C64 ROMs: neither [WithROMs]
// nor the [ROMEnv] directory supplied them. Load still reads such a tune and
// its metadata; [Module.NewSource] fails with ErrNoROMs.
var ErrNoROMs = errors.New("sid: RSID tunes need the C64 ROMs, which are not included")

// ROMs holds the Commodore 64 BASIC, KERNAL and character ROM images that
// RSID tunes run on. The package does not ship them. Only BASIC V2
// 901226-01, KERNAL 901227-03 and character ROM 901225-01 are accepted.
type ROMs struct{ img *c64.ROMImages }

// LoadROMs reads the ROM images from dir. It looks for VICE's file names
// (basic-901226-01.bin, kernal-901227-03.bin, chargen-901225-01.bin), then
// for basic, kernal and chargen.
func LoadROMs(dir string) (*ROMs, error) {
	img, err := c64.LoadROMDir(dir)
	if err != nil {
		return nil, fmt.Errorf("sid: %w", err)
	}
	return &ROMs{img}, nil
}

// NewROMs checks and wraps ROM images already in memory.
func NewROMs(basic, kernal, chargen []byte) (*ROMs, error) {
	img := &c64.ROMImages{Basic: basic, Kernal: kernal, Char: chargen}
	if err := img.Check(); err != nil {
		return nil, fmt.Errorf("sid: %w", err)
	}
	return &ROMs{img}, nil
}

// WithROMs supplies the C64 ROMs for RSID tunes. PSID tunes run on built-in
// stand-ins and do not need them.
func WithROMs(r *ROMs) Option { return func(o *options) { o.roms = r } }

// romsFor returns the ROM images a tune needs: none for a PSID tune, else
// those of WithROMs, else those of the ROMEnv directory, else none.
func romsFor(rsid bool, o options) (*c64.ROMImages, error) {
	if !rsid {
		return nil, nil
	}
	if o.roms != nil {
		return o.roms.img, nil
	}
	dir := os.Getenv(ROMEnv)
	if dir == "" {
		return nil, nil
	}
	r, err := LoadROMs(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNoROMs, ROMEnv, err)
	}
	return r.img, nil
}
