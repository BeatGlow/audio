package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer/sid"
	"github.com/BeatGlow/audio/tag"
)

// sidUsage is the help text of the SID flags on every command that decodes
// input.
const (
	sidSubtuneUsage     = "Subtune of SID input to play, counted from 1. Defaults to the start song of the tune. Other inputs take it as the track number; inputs without tracks are an error."
	sidSongLengthsUsage = "Songlengths database for SID input, the Songlengths.md5 or legacy form, used instead of the built-in one. Other inputs are an error."
	sidModelUsage       = "Chip model, 6581 or 8580, of every SID chip of SID input. Defaults to the model in the tune header. Other inputs are an error."
	sidROMsUsage        = "Directory of the C64 BASIC, KERNAL and character ROMs (VICE's basic-901226-01.bin, kernal-901227-03.bin and chargen-901225-01.bin, or basic, kernal and chargen) that RSID tunes run on. Defaults to $BEATGLOW_SID_ROMS. PSID tunes do not need them. Other inputs are an error."
	sidStereoUsage      = "Stereo width for tunes with several SID chips, from 0 to 1. 0 mixes every chip to both channels; 1 pans two chips hard left and right, and three chips left, center and right; a version 5 header can choose another layout. Defaults to 0, mono. Tunes with one chip play in mono."
)

// sidFlags returns the SID flags shared by info, play and transcode.
func sidFlags() []cli.Flag {
	return []cli.Flag{
		&cli.IntFlag{Name: "sid-subtune", Usage: sidSubtuneUsage},
		&cli.StringFlag{Name: "sid-songlengths", Usage: sidSongLengthsUsage, TakesFile: true},
		&cli.StringFlag{Name: "sid-model", Usage: sidModelUsage},
		&cli.FloatFlag{Name: "sid-stereo", Usage: sidStereoUsage, HideDefault: true},
		&cli.StringFlag{Name: "sid-roms", Usage: sidROMsUsage, TakesFile: true},
	}
}

// inputSettings are the flags that change how an input is opened.
type inputSettings struct {
	bank *soundBank
	sids sidSettings
}

// sidSettings are the SID flags and the --duration of a command.
type sidSettings struct {
	subtune        int // Zero when not set.
	songLengths    *sid.SongLengths
	songLengthsSet bool
	model          sid.Model
	modelSet       bool
	stereo         float64
	stereoSet      bool
	roms           *sid.ROMs
	duration       time.Duration
	durationSet    bool
	// scanLength routes SID input through the SID path so that the caller can
	// wait for the length scan. It is not a flag.
	scanLength bool
}

// sidSettingsFrom reads the SID flags and --duration of cmd. Flags a command
// does not define are unset.
func sidSettingsFrom(cmd *cli.Command) (sidSettings, error) {
	var s sidSettings
	if cmd.IsSet("sid-subtune") {
		n := cmd.Int("sid-subtune")
		if n < 1 {
			return s, cli.Exit("--sid-subtune must be 1 or more", 2)
		}
		s.subtune = n
	}
	if cmd.IsSet("sid-songlengths") {
		name := cmd.String("sid-songlengths")
		if name == "" {
			return s, cli.Exit("--sid-songlengths needs a file name", 2)
		}
		db, err := readSongLengths(name)
		if err != nil {
			return s, err
		}
		s.songLengths, s.songLengthsSet = db, true
	}
	if cmd.IsSet("sid-model") {
		switch cmd.String("sid-model") {
		case "6581":
			s.model = sid.Model6581
		case "8580":
			s.model = sid.Model8580
		default:
			return s, cli.Exit("--sid-model must be 6581 or 8580", 2)
		}
		s.modelSet = true
	}
	if cmd.IsSet("sid-roms") {
		dir := cmd.String("sid-roms")
		if dir == "" {
			return s, cli.Exit("--sid-roms needs a directory", 2)
		}
		roms, err := sid.LoadROMs(dir)
		if err != nil {
			return s, cli.Exit(err, 2)
		}
		s.roms = roms
	}
	if cmd.IsSet("sid-stereo") {
		w := cmd.Float("sid-stereo")
		if !(w >= 0 && w <= 1) {
			return s, cli.Exit("--sid-stereo must be from 0 to 1", 2)
		}
		s.stereo, s.stereoSet = w, true
	}
	if cmd.IsSet("duration") {
		d := cmd.Duration("duration")
		if d <= 0 {
			return s, cli.Exit("--duration must be positive", 2)
		}
		s.duration, s.durationSet = d, true
	}
	return s, nil
}

func readSongLengths(name string) (*sid.SongLengths, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, fmt.Errorf("--sid-songlengths: %w", err)
	}
	defer func() { _ = f.Close() }()
	db, err := sid.ParseSongLengths(f)
	if err != nil {
		return nil, fmt.Errorf("--sid-songlengths %q: %w", name, err)
	}
	return db, nil
}

// used reports whether a flag only SID input accepts is set.
func (s sidSettings) used() bool {
	return s.songLengthsSet || s.modelSet || s.stereoSet || s.roms != nil
}

// routed reports whether the input opens through the SID path, which takes
// the flags the generic reader cannot pass.
func (s sidSettings) routed() bool { return s.used() || s.durationSet || s.scanLength }

// tuneOptions returns the sid package options of the settings.
func (s sidSettings) tuneOptions() []sid.Option {
	var opts []sid.Option
	if s.subtune != 0 {
		opts = append(opts, sid.WithSubtune(s.subtune))
	}
	if s.songLengthsSet {
		opts = append(opts, sid.WithSongLengths(s.songLengths))
	}
	if s.modelSet {
		opts = append(opts, sid.WithModel(s.model))
	}
	if s.stereoSet {
		opts = append(opts, sid.WithStereo(s.stereo))
	}
	if s.roms != nil {
		opts = append(opts, sid.WithROMs(s.roms))
	}
	if s.durationSet {
		opts = append(opts, sid.WithDuration(s.duration))
	}
	return opts
}

// openSIDReader loads the tune in file with the SID options and renders it at
// rateHz. A file that is not SID input opens through the generic reader when
// only --duration is set and is an error otherwise.
func openSIDReader[T audio.Sample](
	ctx context.Context, file *audioInputFile, sids sidSettings, rateHz int, options ...media.ReaderOption,
) (pcmReader[T], error) {
	info, err := media.Probe(ctx, file)
	if err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if info.Container != sid.Name {
		if sids.used() {
			return nil, fmt.Errorf("--sid-songlengths, --sid-model, --sid-stereo and --sid-roms apply to SID input only, not %s", describeInput(info.Container))
		}
		return media.NewReader[T](ctx, file, options...)
	}
	module, err := sid.Load(file, sids.tuneOptions()...)
	if err != nil {
		return nil, fmt.Errorf("load SID tune %q: %w", file.Name(), err)
	}
	native, err := module.NewSource(ctx, rateHz)
	if err != nil {
		return nil, err
	}
	// Samples keep the 16 valid bits of the native output unless T is
	// narrower, as the generic reader does.
	enc := audio.NaturalEncoding[T]()
	if enc.Kind == audio.SignedPCM {
		enc.Bits = min(enc.Bits, 16)
	}
	source, err := audio.ConvertSource[T](native, enc)
	if err != nil {
		return nil, err
	}
	return &sidReader[T]{Source: source, native: native, meta: module.Metadata()}, nil
}

// sidReader is a rendered SID tune. It converts the renderer's samples to T
// and reports the length the renderer knows.
type sidReader[T audio.Sample] struct {
	audio.Source[T]
	native audio.Source[int32]
	meta   tag.Metadata
}

// Metadata reports the tune's header and subtune numbers.
func (r *sidReader[T]) Metadata() tag.Metadata { return r.meta }

// Close does nothing: the tune is rendered from memory.
func (r *sidReader[T]) Close() error { return nil }

// SourceEncoding reports the renderer's native encoding.
func (r *sidReader[T]) SourceEncoding() audio.Encoding { return r.native.PCMFormat().Encoding }

// FrameCount reports the length in frames once the renderer knows it.
func (r *sidReader[T]) FrameCount() (int64, bool) {
	if c, ok := r.native.(audio.FrameCounter); ok {
		return c.FrameCount()
	}
	return 0, false
}

// WaitLength waits for the length scan of the tune and reports the length and
// whether it is known.
func (r *sidReader[T]) WaitLength(ctx context.Context) (time.Duration, bool) {
	if w, ok := r.native.(sid.LengthWaiter); ok {
		return w.WaitLength(ctx)
	}
	return r.Duration()
}

// Duration reports the length once it is known.
func (r *sidReader[T]) Duration() (time.Duration, bool) {
	n, ok := r.FrameCount()
	if !ok {
		return 0, false
	}
	rate := r.native.PCMFormat().RateHz
	return time.Duration(n) * time.Second / time.Duration(rate), true
}

// waitLength waits for the length scan of a SID reader and reports whether
// the stream has a known end.
func waitLength(ctx context.Context, reader any) bool {
	if w, ok := reader.(sid.LengthWaiter); ok {
		_, known := w.WaitLength(ctx)
		return known
	}
	return knownLength(reader)
}

// usesFM reports whether reader plays a SID tune for the FM Sound Expander.
func usesFM(reader interface{ Metadata() tag.Metadata }) bool {
	for _, f := range reader.Metadata().SourceTags() {
		if f.Namespace == sid.Name && f.Name == "fm" {
			return true
		}
	}
	return false
}

// romHint adds the ba way to supply the ROMs to a missing-ROM error.
func romHint(err error) error {
	if errors.Is(err, sid.ErrNoROMs) {
		return fmt.Errorf("%w; pass --sid-roms with their directory or set BEATGLOW_SID_ROMS", err)
	}
	return err
}

// knownLength reports whether reader knows where its stream ends.
func knownLength(reader any) bool {
	c, ok := reader.(audio.FrameCounter)
	if !ok {
		return false
	}
	_, known := c.FrameCount()
	return known
}

// limitSource ends a stream after a fixed number of frames.
type limitSource[T audio.Sample] struct {
	audio.Source[T]
	remaining int64
}

func (l *limitSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if l.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(dst.Frames()) > l.remaining {
		cut := make(audio.Buffer[T], len(dst))
		for ch := range dst {
			cut[ch] = dst[ch][:l.remaining]
		}
		dst = cut
	}
	n, err := l.Source.ReadFrames(dst)
	l.remaining -= int64(n)
	return n, err
}

// limitFrames returns source cut after d at rateHz.
func limitFrames[T audio.Sample](source audio.Source[T], d time.Duration, rateHz int) audio.Source[T] {
	frames := int64(d) * int64(rateHz) / int64(time.Second)
	return &limitSource[T]{Source: source, remaining: frames}
}
