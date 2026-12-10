package sid

import (
	"bytes"
	"os"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
)

// BenchmarkRSIDRender renders 10 s of RSID tunes on the stub ROMs and on the
// original ROMs. The speed metric is seconds of tune time per second of CPU
// time. The HVSC tune is skipped when the tree is missing.
func BenchmarkRSIDRender(b *testing.B) {
	needROMs(b)
	const seconds = 10
	tunes := map[string][]byte{"synthetic": benchRSID(false), "synthetic-basic": benchRSID(true)}
	for name, path := range map[string]string{
		"hvsc-rsid":  "/MUSICIANS/0-9/4-Mat/Final_Boss.sid",
		"hvsc-basic": "/DEMOS/A-F/Fanfare_BASIC.sid",
	} {
		root := os.Getenv("BEATGLOW_HVSC_DIR")
		if root == "" {
			continue
		}
		if data, err := os.ReadFile(root + path); err == nil && bytes.HasPrefix(data, []byte("RSID")) {
			tunes[name] = data
		}
	}
	for name, data := range tunes {
		for _, rom := range []struct {
			name string
			set  c64.ROMSet
		}{{"stub", c64.ROMStub}, {"original", c64.ROMOriginal}} {
			if (name == "hvsc-basic" || name == "synthetic-basic") && rom.set == c64.ROMStub {
				continue // BASIC needs the original ROMs
			}
			b.Run(name+"/"+rom.name, func(b *testing.B) {
				mod, err := Load(bytes.NewReader(data), WithSongLengths(nil))
				if err != nil {
					b.Fatal(err)
				}
				mod.rom = &rom.set
				for b.Loop() {
					p, err := newPlayer(mod, 48000, nil)
					if err != nil {
						b.Fatal(err)
					}
					for p.now < p.origin+seconds*p.clock {
						p.advance()
						p.take(p.avail())
						p.compact()
					}
				}
				b.ReportMetric(float64(seconds*b.N)/b.Elapsed().Seconds(), "x-realtime")
			})
		}
	}
}
