// Command mod-verification verifies an unmodified Mod Archive download corpus.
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

	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/mod"
)

//go:embed corpus.json reference/testdata/*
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
	Position   tracker.Position
	Frame      int64
	Channels   [4]mod.ChannelState
	Speed, BPM uint8
}

type observed struct {
	*mod.Replay[float32]
	ticks []tick
}

func (r *observed) StepTick(ctx *tracker.TickContext) error {
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	speed, bpm := r.ClockState()
	r.ticks = append(r.ticks, tick{
		ctx.Position(),
		ctx.Frame(),
		r.ChannelStates(),
		speed,
		bpm,
	})
	return nil
}

type result struct {
	Frames  int              `json:"frames"`
	Stop    tracker.Position `json:"stop"`
	Final   string           `json:"terminal"`
	PCM     [32]byte         `json:"-"`
	Ticks   []tick
	Samples []float32
}

type referencePaths struct {
	proTracker, openMPTLinear, openMPTAmiga string
}

func run(dir string, references referencePaths, seconds int, out io.Writer) error {
	raw, err := documents.ReadFile("corpus.json")
	if err != nil {
		return err
	}
	var corpus manifest
	if err := json.Unmarshal(raw, &corpus); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, mod.Profile); err != nil {
		return err
	}
	var failures error
	for _, entry := range corpus.Modules {
		if err := verify(entry, dir, references, seconds, out); err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s: %w", entry.Filename, err))
		}
	}
	return failures
}

func verify(entry archiveModule, dir string, references referencePaths, seconds int, out io.Writer) error {
	data, err := readArchiveFile(entry, dir)
	if err != nil {
		return err
	}
	m, err := mod.Parse(data)
	if err != nil {
		_, err := fmt.Fprintf(out, "%2d %s: parser rejected file: %v\n", entry.Rank, entry.Filename, err)
		return err
	}
	if _, err := fmt.Fprintf(out, "%2d %s (%s)\n", entry.Rank, entry.Filename, m.Title); err != nil {
		return err
	}
	for _, rate := range []int{44100, 48000} {
		first, err := render(m, rate, seconds*rate, 113, references != (referencePaths{}))
		if err != nil {
			return err
		}
		second, err := render(m, rate, seconds*rate, 1024, false)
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
			status, registers, err := referenceTiming(references.proTracker, entry.ID, rate, first.Ticks)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(out, "    ProTracker 2: %s\n    Registers: %s\n", status, registers); err != nil {
				return err
			}
			pcm, err := comparePCM(references.proTracker, entry.ID, rate, (17*rate+24000)/48000, first.Samples)
			if err != nil {
				return err
			}
			if err := printPCM(out, pcm, rate); err != nil {
				return err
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
			rows, err := openMPTRows(secondary.path, entry.ID, rate, first.Ticks)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(out, "    OpenMPT %s: %s\n", secondary.mode, rows); err != nil {
				return err
			}
			pcm, err := comparePCM(secondary.path, entry.ID, rate, secondary.delay, first.Samples)
			if err != nil {
				return err
			}
			if err := printPCM(out, pcm, rate); err != nil {
				return err
			}
		}
	}
	return nil
}

func printPCM(out io.Writer, pcm pcmComparison, rate int) error {
	if pcm.Frames == 0 {
		_, err := fmt.Fprintln(out, "    PCM: no playable frames before deferred command")
		return err
	}
	summary := "all windows within bounds"
	if pcm.Failed > 0 {
		summary = fmt.Sprintf(
			"%d/%d windows exceed bounds, first at %.3f s",
			pcm.Failed,
			pcm.Windows,
			float64(pcm.FirstFailed)/float64(rate),
		)
	}
	_, err := fmt.Fprintf(
		out,
		"    PCM: RMS error %.5f, peak error %.5f, correlation %.4f (%s)\n",
		pcm.RMS,
		pcm.Peak,
		pcm.Correlation,
		summary,
	)
	return err
}

func readArchiveFile(entry archiveModule, dir string) ([]byte, error) {
	name := filepath.Join(dir, fmt.Sprintf("%d.mod", entry.ID))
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
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != entry.SHA256 {
		return nil, fmt.Errorf("archive file hash is %s, expected %s", got, entry.SHA256)
	}
	return data, nil
}

func render(m *mod.Module, rate, limit, block int, capture bool) (result, error) {
	native, config, err := mod.NewReplay[float32](m)
	if err != nil {
		return result{}, err
	}
	config.MixGain = .5
	replay := &observed{Replay: native}
	player, err := tracker.NewReplayPlayer(audio.Format{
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
	if capture {
		samples = make([]float32, 0, 2*min(limit, rate))
	}
	final := "duration bound"
	for frames < limit {
		size := min(block, limit-frames)
		n, err := player.ReadFrames(audio.Buffer[float32]{left[:size], right[:size]})
		for i := range n {
			if capture {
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
	dir := flag.String("corpus", "", "directory with the archive downloads, named <archive_id>.mod")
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
	demo := flag.String("demo-out", "", "write both WAV rates for the original MOD baseline fixture")
	flag.Parse()
	if (*dir == "" && *demo == "") || *seconds < 1 || *seconds > 180 {
		fmt.Fprintln(os.Stderr, "provide -corpus or -demo-out and a -seconds value from 1 to 180")
		os.Exit(2)
	}
	var err error
	if *dir != "" {
		err = run(*dir, references, *seconds, os.Stdout)
	}
	if *demo != "" {
		err = errors.Join(err, renderDemo(*demo))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
