package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer/midi"
	"github.com/BeatGlow/audio/synth"
	_ "github.com/BeatGlow/audio/synth/all"
	"github.com/BeatGlow/audio/tag"
)

// bankUsage is the help text of --midi-bank on ba info, transcode and play.
const bankUsage = "Bank that renders MIDI and RMI input instead of the built-in General MIDI bank: a SoundFont 2 or 3 file (.sf2, .sf3), a DLS file (.dls), an SFZ instrument (.sfz), a TiMidity configuration (.cfg) of Gravis UltraSound patches, or one patch (.pat) as program 0. An SFZ file or a patch is one instrument for every program on the melodic channels, and channel 10 is silent; SFZ samples are read from its directory. Other inputs are an error."

// bankFlag returns the --midi-bank flag.
func bankFlag() cli.Flag {
	return &cli.StringFlag{Name: "midi-bank", Usage: bankUsage, TakesFile: true}
}

// soundBank is a SoundFont or SFZ instrument loaded for --midi-bank.
type soundBank struct {
	path string
	bank *synth.Wavetable
}

// label names the bank for reports: its own name, else its file.
func (b *soundBank) label() string {
	if b.bank.Name != "" {
		return b.bank.Name
	}
	return b.path
}

// loadBank loads the bank named by --midi-bank with the registered bank formats:
// by signature, else by extension. It returns nil when the flag is not set.
//
// The file system is rooted at the volume root, so SFZ samples next to the
// file and absolute directories of a TiMidity configuration both resolve.
func loadBank(ctx context.Context, cmd *cli.Command) (*soundBank, error) {
	if !cmd.IsSet("midi-bank") {
		return nil, nil
	}
	path := cmd.String("midi-bank")
	if path == "" {
		return nil, cli.Exit("--midi-bank needs a file name", 2)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("load bank %q: %w", path, err)
	}
	volume := filepath.VolumeName(abs) + string(filepath.Separator)
	rel, err := filepath.Rel(volume, abs)
	if err != nil {
		return nil, fmt.Errorf("load bank %q: %w", path, err)
	}
	bank, err := synth.LoadBank(ctx, os.DirFS(volume), filepath.ToSlash(rel))
	if err != nil {
		return nil, fmt.Errorf("load bank %q: %w", path, err)
	}
	return &soundBank{path: path, bank: bank}, nil
}

// pcmReader is what the commands need from a decoded input.
type pcmReader[T audio.Sample] interface {
	audio.Source[T]
	Metadata() tag.Metadata
	Close() error
}

// openReader decodes file with the registered formats, or renders it with
// the bank of in when set. rateHz and output, the encoding the samples are
// stored in or zero, apply when a bank is set; the registered path takes
// them from options. SID input opens through openSIDReader when the SID
// settings route it there.
func openReader[T audio.Sample](
	ctx context.Context, file *audioInputFile, in inputSettings, rateHz int, output audio.Encoding,
	options ...media.ReaderOption,
) (pcmReader[T], error) {
	if in.bank == nil {
		if in.sids.subtune != 0 {
			options = append([]media.ReaderOption{media.WithTrack(in.sids.subtune)}, options...)
		}
		if in.sids.routed() {
			r, err := openSIDReader[T](ctx, file, in.sids, rateHz, options...)
			return r, romHint(err)
		}
		r, err := media.NewReader[T](ctx, file, options...)
		return r, romHint(err)
	}
	if in.sids.used() || in.sids.subtune != 0 {
		return nil, fmt.Errorf("--sid flags apply to SID input only, not MIDI with --midi-bank")
	}
	info, err := media.Probe(ctx, file)
	if err != nil {
		return nil, err
	}
	if info.Container != midi.Name {
		return nil, fmt.Errorf("--midi-bank applies to MIDI and RMI input only, not %s", describeInput(info.Container))
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	module, err := midi.Load(file, midi.WithBank(in.bank.bank))
	if err != nil {
		return nil, err
	}
	// Render in float and round once, as the registered MIDI reader does, so
	// that output and tail are the same with and without --midi-bank.
	rendered, err := module.NewFloatSource(ctx, rateHz, output)
	if err != nil {
		return nil, err
	}
	src, err := audio.ConvertSource[T](rendered, audio.NaturalEncoding[T]())
	if err != nil {
		return nil, err
	}
	seeker, _ := src.(audio.FrameSeeker)
	return &bankReader[T]{Source: src, seeker: seeker, meta: module.Metadata()}, nil
}

func describeInput(container string) string {
	if container == "" {
		return "an unrecognized format"
	}
	return container
}

// bankReader renders a MIDI module with a user bank.
type bankReader[T audio.Sample] struct {
	audio.Source[T]
	seeker audio.FrameSeeker
	meta   tag.Metadata
}

// SeekFrame positions the render at a frame; see [midi.Replay.SeekFrame].
func (r *bankReader[T]) SeekFrame(frame int64) error {
	if r.seeker == nil {
		return fmt.Errorf("render cannot seek: %w", errors.ErrUnsupported)
	}
	return r.seeker.SeekFrame(frame)
}

func (r *bankReader[T]) Metadata() tag.Metadata { return r.meta }

// Close does nothing: the replay owns no resources beyond memory.
func (r *bankReader[T]) Close() error { return nil }
