package sid

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	chip "github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
	"github.com/BeatGlow/audio/tag"
)

// Module is a loaded tune with one subtune chosen.
type Module struct {
	file   *psid.File
	song   int
	model  Model
	length time.Duration  // Zero when unknown.
	stereo float64        // Stereo width, 0 to 1.
	rom    *c64.ROMSet    // Overrides the ROM set of the tune; for benchmarks.
	roms   *c64.ROMImages // The original ROMs of an RSID tune, or nil.
}

// Metadata reports the header strings and the subtune numbers. The tags
// are in the namespace [Name]; the package documentation lists the keys.
// Title, Artists and Date come from the name, author and released fields,
// TrackNumber is the chosen subtune and TrackCount the number of subtunes.
// Header text is read as Windows-1252.
func (m *Module) Metadata() tag.Metadata {
	f := m.file
	var fields []tag.SourceTag
	add := func(key tag.Key, name string, value string) {
		if value != "" {
			fields = append(fields, tag.SourceTag{Key: key, Namespace: Name, Name: name, Values: []string{value}})
		}
	}
	add(tag.Title, "title", f.Name)
	add(tag.Artists, "author", f.Author)
	add(tag.Date, "released", f.Released)
	add(tag.TrackNumber, "subtune", strconv.Itoa(m.song))
	add(tag.TrackCount, "subtunes", strconv.Itoa(f.Songs))
	add(tag.Unknown, "model", m.modelNames())
	add(tag.Unknown, "clock", m.clockName())
	if f.FMOPL {
		add(tag.Unknown, "fm", "YM3526")
	}
	if m.length > 0 {
		add(tag.Unknown, "length", formatLength(m.length))
	}
	return tag.NewMetadata(fields, nil)
}

func formatLength(d time.Duration) string {
	d = d.Round(time.Millisecond)
	return fmt.Sprintf("%d:%02d.%03d", int(d/time.Minute), int(d/time.Second)%60, int(d/time.Millisecond)%1000)
}

// modelNames lists the chip models of the tune, comma separated.
func (m *Module) modelNames() string {
	names := make([]string, 0, 3)
	for _, model := range m.models() {
		names = append(names, model.String())
	}
	return strings.Join(names, ", ")
}

// clockName names the video standard that sets the clock.
func (m *Module) clockName() string {
	if m.standard() == c64.NTSC {
		return "NTSC"
	}
	return "PAL"
}

// models returns the model of each chip of the tune.
func (m *Module) models() []chip.Model {
	pick := func(h psid.SIDModel, fallback chip.Model) chip.Model {
		switch m.model {
		case Model6581:
			return chip.Model6581
		case Model8580:
			return chip.Model8580
		}
		switch h {
		case psid.SIDModel6581:
			return chip.Model6581
		case psid.SIDModel8580:
			return chip.Model8580
		}
		return fallback
	}
	f := m.file
	first := pick(f.SIDModel, chip.Model6581)
	models := []chip.Model{first}
	for i := range f.SIDAddrs {
		// Version 3 and 4 headers give the second and third chip a model of
		// their own; version 5 and later chips use the first one.
		var h psid.SIDModel
		switch i {
		case 0:
			h = f.SID2Model
		case 1:
			h = f.SID3Model
		}
		models = append(models, pick(h, first))
	}
	return models
}

// standard returns the video standard: the header's, PAL when it does not say.
func (m *Module) standard() c64.Standard {
	return c64.TuneStandard(m.file)
}

// NewSource renders the tune as stereo signed 16-bit PCM in int32 at rateHz,
// or at sequencer.DefaultRateHz when rateHz is zero or outside the range
// the resampler supports. The source implements audio.FrameSeeker by
// running the tune without rendering, audio.FrameCounter once the length is
// known, and [LengthWaiter]. Without a known length it starts a background
// scan for the end of the tune; cancel ctx to stop the scan.
func (m *Module) NewSource(ctx context.Context, rateHz int) (audio.Source[int32], error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s, err := newSource(ctx, m, rateHz)
	if err != nil && rateHz != sequencer.DefaultRateHz && !errors.Is(err, ErrNoROMs) {
		s, err = newSource(ctx, m, sequencer.DefaultRateHz)
	}
	if err != nil {
		return nil, fmt.Errorf("sid: open at %d Hz: %w", rateHz, err)
	}
	return s, nil
}
