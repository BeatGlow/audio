// Command xm-verification audits the pinned XM corpus.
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
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

//go:embed corpus.json
var manifest []byte

//go:embed suite.json
var suiteManifest []byte

//go:embed reference/testdata/*
var fixtures embed.FS

type entry struct {
	ID       int    `json:"archive_id"`
	Fixture  int    `json:"fixture_id"`
	Rank     int    `json:"xm_rank"`
	Filename string `json:"filename"`
	Checksum string `json:"sha256"`
}

type tick struct {
	Position sequencer.Position
	Frame    int64
}

type replayTrace struct {
	*xm.Replay[float32]
	ticks    []tick
	state    []xm.ChannelState
	channels int
}

func (r *replayTrace) StepTick(ctx *sequencer.TickContext) error {
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	r.ticks = append(r.ticks, tick{ctx.Position(), ctx.Frame()})
	r.state = r.AppendChannelStates(r.state)
	return nil
}

type audit struct {
	Ticks       []tick
	Frames      int
	Stop        sequencer.Position
	Terminal    string
	PCM         [32]byte
	Samples     []float32
	State       []xm.ChannelState
	Channels    int
	NativeClock bool
}

func render(song *xm.Module, rate, block, limit int, capture bool) (audit, error) {
	return renderWithOptions(song, rate, block, limit, capture, replayOptions{})
}

// replayOptions holds the replay settings this tool varies.
type replayOptions struct {
	wav             bool
	additionalPlays int
}

func (o replayOptions) options() []xm.Option {
	var opts []xm.Option
	if o.wav {
		opts = append(opts, xm.WithFastTrackerWAV())
	}
	if o.additionalPlays != 0 {
		opts = append(opts, xm.WithAdditionalPlays(o.additionalPlays))
	}
	return opts
}

func renderWithOptions(song *xm.Module, rate, block, limit int, capture bool, options replayOptions) (audit, error) {
	out := audit{NativeClock: options.wav}
	native, config, err := xm.NewReplay[float32](song, options.options()...)
	if err != nil {
		return out, err
	}
	config.MixGain = .5
	replay := &replayTrace{Replay: native, channels: song.Channels}
	format := audio.Format{
		RateHz:   rate,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	player, err := sequencer.NewReplayPlayer(format, replay, config)
	if err != nil {
		return out, err
	}

	left, right := make([]float32, block), make([]float32, block)
	scratch := make([]byte, block*8)
	digest := sha256.New()
	out.Terminal = "duration bound"
	for out.Frames < limit {
		next := min(block, limit-out.Frames)
		n, err := player.ReadFrames(audio.Buffer[float32]{left[:next], right[:next]})
		for frame := range n {
			if capture {
				out.Samples = append(out.Samples, left[frame], right[frame])
			}
			binary.LittleEndian.PutUint32(scratch[frame*8:], math.Float32bits(left[frame]))
			binary.LittleEndian.PutUint32(scratch[frame*8+4:], math.Float32bits(right[frame]))
		}
		_, _ = digest.Write(scratch[:n*8])
		out.Frames += n
		if err != nil {
			out.Terminal = err.Error()
			break
		}
		if n == 0 {
			return audit{}, errors.New("XM player made no progress")
		}
	}
	out.Stop = player.Position()
	out.Ticks = replay.ticks
	out.State, out.Channels = replay.state, replay.channels
	copy(out.PCM[:], digest.Sum(nil))
	return out, nil
}

func verifyEntry(dir string, seconds int, item entry, refs references, options replayOptions) error {
	fileName, id, rank := fmt.Sprintf("%d.xm", item.ID), item.ID, item.Rank
	if item.Fixture != 0 {
		fileName, id, rank = item.Filename, item.Fixture, item.Fixture
	}
	path := filepath.Join(dir, fileName)
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(file, (256<<20)+1))
	if closeErr := file.Close(); closeErr != nil {
		err = errors.Join(err, closeErr)
	}
	if err != nil {
		return err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != item.Checksum {
		return fmt.Errorf("%s: archive SHA-256 is %s, expected %s", item.Filename, got, item.Checksum)
	}
	song, err := xm.Parse(raw)
	fmt.Printf("%2d %s\n", rank, item.Filename)
	if err != nil {
		if refs.requireFastTracker {
			return fmt.Errorf("%s: %w", item.Filename, err)
		}
		fmt.Printf("    parse stopped: %v\n", err)
		return nil
	}
	for _, rate := range []int{44100, 48000} {
		short, err := renderWithOptions(song, rate, 113, seconds*rate, refs != (references{}), options)
		if err != nil {
			return fmt.Errorf("%s at %d Hz: %w", item.Filename, rate, err)
		}
		if refs.requireFastTracker && (short.Terminal != "EOF" && (item.ID != 0 || short.Terminal != "duration bound") || len(short.Ticks) == 0) {
			return fmt.Errorf("%s at %d Hz: incomplete XM playback after %d frames: %s", item.Filename, rate, short.Frames, short.Terminal)
		}
		long, err := renderWithOptions(song, rate, 1024, seconds*rate, false, options)
		if err != nil {
			return fmt.Errorf("%s at %d Hz: %w", item.Filename, rate, err)
		}
		if short.Frames != long.Frames || short.Stop != long.Stop || short.Terminal != long.Terminal ||
			short.PCM != long.PCM || !slices.Equal(short.Ticks, long.Ticks) || !slices.Equal(short.State, long.State) {
			return fmt.Errorf("%s at %d Hz: PCM or terminal trace changes with read size", item.Filename, rate)
		}
		fmt.Printf("    %5d Hz %8d frames %5d ticks: %s\n", rate, short.Frames, len(short.Ticks), short.Terminal)
		if err := refs.compare(id, rate, short); err != nil {
			return err
		}
	}
	return nil
}

func run(dir string, seconds, archiveID int, refs references, data []byte, options replayOptions) error {
	var corpus struct {
		Modules []entry `json:"modules"`
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		return err
	}
	fmt.Println(xm.ProfileName)
	var failures error
	for _, item := range corpus.Modules {
		if archiveID != 0 {
			if item.ID == archiveID {
				return verifyEntry(dir, seconds, item, refs, options)
			}
			continue
		}
		failures = errors.Join(failures, verifyEntry(dir, seconds, item, refs, options))
	}
	if archiveID != 0 {
		return fmt.Errorf("archive ID %d is outside the pinned XM corpus", archiveID)
	}
	return failures
}

func main() {
	dir := flag.String("corpus", "", "directory containing <archive_id>.xm downloads")
	suite := flag.String("suite", "", "directory containing the named OpenMPT XM validation fixtures")
	archiveID := flag.Int("archive-id", 0, "only verify this archive ID in the pinned corpus")
	seconds := flag.Int("seconds", 0, "stop playback after this many seconds (default 600 for corpus, 8 for suite)")
	demo := flag.String("demo-out", "", "write the Korobeiniki WAV demo at both rates")
	var refs references
	var options replayOptions
	flag.BoolVar(&options.wav, "ft2-wav-timing", false, "use FastTracker 2 WAV timing and pitch quantization")
	flag.BoolVar(&refs.requireFastTracker, "require-ft2-parity", false, "fail on FastTracker 2 trace, duration or PCM differences")
	flag.StringVar(&refs.fastTracker, "ft2", "", "directory containing FastTracker 2 clone captures")
	flag.StringVar(&refs.libxmp, "libxmp", "", "directory containing libxmp FastTracker 2-mode captures")
	flag.StringVar(&refs.openMPT, "openmpt", "", "directory containing OpenMPT linear-mixer captures")
	flag.Parse()
	if refs.requireFastTracker && (!options.wav || refs.fastTracker == "") {
		fmt.Fprintln(os.Stderr, "-require-ft2-parity needs -ft2 and -ft2-wav-timing")
		os.Exit(2)
	}
	if *seconds == 0 {
		*seconds = 600
		if *suite != "" {
			*seconds = 8
		}
	}
	if (*archiveID != 0 && *dir == "") || (*dir != "" && *suite != "") || (*dir == "" && *suite == "" && *demo == "") || *seconds < 1 || *seconds > 900 {
		fmt.Fprintln(os.Stderr, "provide -corpus, -suite, or -demo-out, and a -seconds value from 1 to 900")
		os.Exit(2)
	}
	input, data := *dir, manifest
	if *suite != "" {
		input, data = *suite, suiteManifest
	}
	var err error
	if input != "" {
		err = run(input, *seconds, *archiveID, refs, data, options)
	}
	if err == nil && *demo != "" {
		err = renderDemo(*demo)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
