package mpegts

import (
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media/container/latm"
)

// latmFramer splits AAC in LATM and LOAS, stream type 0x11. The latm package
// finds the audio mux elements, so the byte offsets of the units are unknown,
// and a PES packet's PTS goes to the first unit that comes out after it.
type latmFramer struct{ d *latm.Decoder }

func newLATMFramer() framer { return &latmFramer{d: latm.NewDecoder()} }

func (f *latmFramer) feed(p []byte) { f.d.Feed(p) }

// reset keeps the decoder and its configuration. The latm API has no way to
// drop a partial element, and the decoder finds the next sync on its own.
func (f *latmFramer) reset() {}

func (f *latmFramer) next(bool) (unit, error) {
	for {
		au, err := f.d.Next()
		if err != nil || au == nil {
			return unit{}, err
		}
		cfg := f.d.Config()
		if cfg == nil {
			continue // A unit before its configuration is of no use.
		}
		dur := int64(samplesPerAACFrame)
		if a, err := mpeg4audio.ParseASC(cfg); err == nil && a.FrameLengthFlag {
			dur = 960
		}
		return unit{start: -1, data: au, hdr: cfg, dur: dur}, nil
	}
}
