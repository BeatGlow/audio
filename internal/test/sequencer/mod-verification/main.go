// Command mod-verification compares MOD corpora against pinned references.
package main

import (
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

//go:embed corpus.json openmpt-fixtures.json vblank-fixtures.json reference/testdata/*
var documents embed.FS

type archiveModule struct {
	Rank     int    `json:"mod_rank"`
	ID       int    `json:"archive_id"`
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
}

type manifest struct {
	Modules []archiveModule `json:"modules"`
}

type tick struct {
	Position                 sequencer.Position
	Frame                    int64
	Channels, OutputChannels [4]mod.ChannelState
	Speed, BPM               uint8
}

type observed struct {
	*mod.Replay[float32]
	ticks []tick
}

func (r *observed) StepTick(ctx *sequencer.TickContext) error {
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	speed, bpm := r.ClockState()
	r.ticks = append(r.ticks, tick{
		Position:       ctx.Position(),
		Frame:          ctx.Frame(),
		Channels:       r.ChannelStates(),
		OutputChannels: r.OutputChannelStates(),
		Speed:          speed,
		BPM:            bpm,
	})
	return nil
}

type result struct {
	Frames  int                `json:"frames"`
	Stop    sequencer.Position `json:"stop"`
	Final   string             `json:"terminal"`
	PCM     [32]byte           `json:"-"`
	Ticks   []tick
	Samples []float32
}

type referencePaths struct {
	proTracker, openMPTLinear, openMPTAmiga string
}

type verificationOptions struct {
	seconds                                   int
	wholeSong, paula, openMPTCases, palVBlank bool
}

func run(dir string, references referencePaths, options verificationOptions, out io.Writer) error {
	name := "corpus.json"
	profile := mod.ProfileName
	switch {
	case options.openMPTCases:
		name = "openmpt-fixtures.json"
	case options.palVBlank:
		name = "vblank-fixtures.json"
		profile = "four-channel ProTracker MOD (PAL VBlank)"
	}
	raw, err := documents.ReadFile(name)
	if err != nil {
		return err
	}
	var corpus manifest
	if err := json.Unmarshal(raw, &corpus); err != nil {
		return err
	}
	mixer := "linear interpolation"
	if options.paula {
		mixer = "Paula"
	}
	if _, err := fmt.Fprintf(out, "%s, %s mixer\n", profile, mixer); err != nil {
		return err
	}
	var failures error
	for _, entry := range corpus.Modules {
		if err := verifyEntry(entry, dir, references, options, out); err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s: %w", entry.Filename, err))
		}
	}
	return failures
}

func verifyEntry(entry archiveModule, dir string, references referencePaths, options verificationOptions, out io.Writer) error {
	data, err := readArchiveFile(entry, dir)
	if err != nil {
		return err
	}
	m, err := mod.Parse(data)
	if err != nil {
		if options.wholeSong {
			return fmt.Errorf("parser rejected file: %w", err)
		}
		_, printErr := fmt.Fprintf(out, "%2d %s: parser rejected file: %v\n", entry.Rank, entry.Filename, err)
		return printErr
	}
	if _, err := fmt.Fprintf(out, "%2d %s (%s)\n", entry.Rank, entry.Filename, m.Title); err != nil {
		return err
	}
	var failures error
	fixtureOracle := options.openMPTCases && options.wholeSong &&
		references.openMPTAmiga != "" && usesOpenMPTOracle(entry.Filename)
	for _, rate := range []int{44100, 48000} {
		settings := renderOptions{
			capture:         references != (referencePaths{}),
			stopAtOrderLoop: options.wholeSong,
			paula:           options.paula,
		}
		if options.palVBlank {
			settings.profile = append(settings.profile, mod.WithTiming(mod.PALVBlank))
		}
		first, err := renderWithOptions(m, rate, options.seconds*rate, 113, settings)
		if err != nil {
			return err
		}
		settings.capture = false
		second, err := renderWithOptions(m, rate, options.seconds*rate, 1024, settings)
		if err != nil {
			return err
		}
		if !equal(first, second) {
			return fmt.Errorf("%d Hz: PCM or terminal replay trace changes with read size", rate)
		}
		if _, err := fmt.Fprintf(
			out,
			"  %5d Hz  %7d frames  %5d ticks  %s\n",
			rate,
			first.Frames,
			len(first.Ticks),
			first.Final,
		); err != nil {
			return err
		}
		if references.proTracker != "" {
			endFrame := -1
			if options.wholeSong {
				endFrame = first.Frames
			}
			timing := timingOptions{endFrame: endFrame, paula: options.paula}
			status, registers, err := referenceTiming(references.proTracker, entry.ID, rate, first.Ticks, timing)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(out, "    ProTracker 2: %s\n    Registers: %s\n", status, registers); err != nil {
				return err
			}
			if options.wholeSong && !fixtureOracle {
				if first.Final != io.EOF.Error() {
					failures = errors.Join(failures, fmt.Errorf("%d Hz: stops with %s", rate, first.Final))
				}
				if status != matchingTiming(len(first.Ticks)) || registers != matchingRegisters(len(first.Ticks)) {
					failures = errors.Join(failures, fmt.Errorf("%d Hz: %s; %s", rate, status, registers))
				}
			}
			delay := (17*rate + 24000) / 48000
			if options.paula {
				delay = 0
			}
			compare := verify.ComparePCMFile
			if fixtureOracle {
				compare = compareCapturedPrefix
			}
			pcm, err := compare(references.proTracker, entry.ID, rate, delay, first.Samples)
			if err != nil {
				failures = errors.Join(failures, err)
			} else {
				if err := verify.PrintPCM(out, pcm, rate); err != nil {
					return err
				}
				if options.wholeSong && !fixtureOracle && pcm.Failed > 0 {
					failures = errors.Join(failures, fmt.Errorf("%d Hz: %d PCM windows exceed bounds", rate, pcm.Failed))
				}
			}
		}
		for _, secondary := range []struct {
			path, mode string
			delay      int
		}{
			{
				references.openMPTLinear,
				"linear",
				0,
			},
			{
				references.openMPTAmiga,
				"amiga",
				(5*rate + 14000) / 48000,
			},
		} {
			if secondary.path == "" {
				continue
			}
			rows, err := verify.OpenMPTRows(secondary.path, entry.ID, rate, rowAnchors(first.Ticks))
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(out, "    OpenMPT %s: %s\n", secondary.mode, rows); err != nil {
				return err
			}
			compare := verify.ComparePCMFile
			if options.openMPTCases {
				compare = compareCapturedPrefix
			}
			pcm, err := compare(secondary.path, entry.ID, rate, secondary.delay, first.Samples)
			if err != nil {
				return err
			}
			if err := verify.PrintPCM(out, pcm, rate); err != nil {
				return err
			}
		}
		if fixtureOracle {
			failures = errors.Join(failures, verifyOpenMPTFixture(out, references.openMPTAmiga, entry, rate, first))
		}
	}
	return failures
}

func readArchiveFile(entry archiveModule, dir string) ([]byte, error) {
	name := filepath.Join(dir, fmt.Sprintf("%d.mod", entry.ID))
	return readPinnedModule(name, entry.SHA256)
}

func readPinnedModule(name, wantSHA256 string) ([]byte, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, (256<<20)+1))
	if closeErr := file.Close(); closeErr != nil {
		err = errors.Join(err, closeErr)
	}
	if err != nil {
		return nil, err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != wantSHA256 {
		return nil, fmt.Errorf("archive file hash is %s, expected %s", got, wantSHA256)
	}
	return data, nil
}

type renderOptions struct {
	capture, stopAtOrderLoop, paula bool
	useReplayDefaults               bool
	profile                         []mod.Option
}

func render(m *mod.Module, rate, limit, block int, capture bool) (result, error) {
	return renderWithOptions(m, rate, limit, block, renderOptions{capture: capture})
}

func renderWithOptions(m *mod.Module, rate, limit, block int, options renderOptions) (result, error) {
	replayOptions := []mod.Option{mod.WithSoftware(), mod.WithDialect(mod.ProTracker)}
	if options.paula {
		replayOptions = append([]mod.Option{mod.WithPaula(), mod.WithDialect(mod.ProTracker)}, options.profile...)
	}
	native, config, err := mod.NewReplay[float32](m, replayOptions...)
	if err != nil {
		return result{}, err
	}
	if !options.useReplayDefaults {
		if !options.paula {
			config.MixGain = .5
		}
		config.StopAtOrderLoop = options.stopAtOrderLoop
	}
	replay := &observed{Replay: native}
	player, err := sequencer.NewReplayPlayer(audio.Format{
		RateHz: rate,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, replay, config)
	if err != nil {
		return result{}, err
	}
	left, right := make([]float32, block), make([]float32, block)
	encoded := make([]byte, block*8)
	digest := sha256.New()
	frames := 0
	var samples []float32
	if options.capture {
		samples = make([]float32, 0, 2*min(limit, rate))
	}
	final := "duration bound"
	for frames < limit {
		size := min(block, limit-frames)
		n, err := player.ReadFrames(audio.Buffer[float32]{left[:size], right[:size]})
		for i := range n {
			if options.capture {
				samples = append(samples, left[i], right[i])
			}
			binary.LittleEndian.PutUint32(encoded[8*i:], math.Float32bits(left[i]))
			binary.LittleEndian.PutUint32(encoded[8*i+4:], math.Float32bits(right[i]))
		}
		_, _ = digest.Write(encoded[:8*n])
		frames += n
		if err != nil {
			final = err.Error()
			break
		}
	}
	return result{
		frames,
		player.Position(),
		final,
		[32]byte(digest.Sum(nil)),
		replay.ticks,
		samples,
	}, nil
}

func equal(a, b result) bool {
	if a.Frames != b.Frames || a.Stop != b.Stop || a.Final != b.Final || a.PCM != b.PCM || len(a.Ticks) != len(b.Ticks) {
		return false
	}
	for i, t := range a.Ticks {
		if t != b.Ticks[i] {
			return false
		}
	}
	return true
}

func main() {
	dir := flag.String("corpus", "", "directory with the module downloads, named <id>.mod")
	var references referencePaths
	flag.StringVar(
		&references.proTracker,
		"references",
		"",
		"directory with pinned ProTracker CSV and raw stereo S16LE files",
	)
	flag.StringVar(
		&references.openMPTLinear,
		"openmpt-linear",
		"",
		"directory with OpenMPT linear-mixer CSV and PCM files",
	)
	flag.StringVar(
		&references.openMPTAmiga,
		"openmpt-amiga",
		"",
		"directory with OpenMPT Amiga-mixer CSV and PCM files",
	)
	seconds := flag.Int("seconds", 60, "stop each render after this many seconds")
	wholeSong := flag.Bool("whole-song", false, "require verified EOF, tick, register and PCM matches through one song pass")
	paula := flag.Bool("paula", false, "render with the Paula mixer")
	openMPTCases := flag.Bool("openmpt-fixtures", false, "use the pinned OpenMPT fixture corpus")
	palVBlank := flag.Bool("pal-vblank-fixtures", false, "use the archival PAL VBlank fixture corpus")
	pcArchive := flag.Bool("pc-archive", false, "compare the pinned PC MOD archive corpus through EOF against -openmpt-linear")
	demo := flag.String("demo-out", "", "write both WAV rates for the original MOD baseline fixture")
	flag.Parse()
	if (*dir == "" && *demo == "") || *seconds < 1 || *seconds > 900 {
		fmt.Fprintln(os.Stderr, "provide -corpus or -demo-out and a -seconds value from 1 to 900")
		os.Exit(2)
	}
	if *pcArchive && (*dir == "" || references.openMPTLinear == "" || *openMPTCases || *palVBlank || *paula || *wholeSong) {
		fmt.Fprintln(os.Stderr, "-pc-archive requires -corpus and -openmpt-linear and selects a separate whole-song corpus")
		os.Exit(2)
	}
	if *wholeSong && (*dir == "" || references.proTracker == "") {
		fmt.Fprintln(os.Stderr, "-whole-song requires -corpus and -references")
		os.Exit(2)
	}
	if *palVBlank && (!*paula || *openMPTCases || *dir == "") {
		fmt.Fprintln(os.Stderr, "-pal-vblank-fixtures requires -corpus and -paula and selects a separate corpus from -openmpt-fixtures")
		os.Exit(2)
	}
	var err error
	if *pcArchive {
		err = verifyPCArchive(os.Stdout, *dir, references.openMPTLinear, *seconds)
	} else if *dir != "" {
		err = run(*dir, references, verificationOptions{
			seconds: *seconds, wholeSong: *wholeSong, paula: *paula, openMPTCases: *openMPTCases, palVBlank: *palVBlank,
		}, os.Stdout)
	}
	if *demo != "" {
		err = errors.Join(err, renderDemo(*demo))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func rowAnchors(ticks []tick) []verify.RowAnchor {
	var anchors []verify.RowAnchor
	for _, tick := range ticks {
		if tick.Position.Tick != 0 {
			continue
		}
		if len(anchors) > 0 {
			last := anchors[len(anchors)-1]
			if last.Order == tick.Position.Order && last.Row == tick.Position.Row {
				continue
			}
		}
		anchors = append(anchors, verify.RowAnchor{Frame: tick.Frame, Order: tick.Position.Order, Row: tick.Position.Row})
	}
	return anchors
}
