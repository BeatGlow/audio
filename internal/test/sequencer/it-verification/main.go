// Command it-verification replays pinned IT songs.
package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/it"
)

//go:embed corpus.json
var corpus []byte

//go:embed suite.json
var suite []byte

type entry struct {
	ID       int    `json:"archive_id"`
	Fixture  int    `json:"fixture_id"`
	Filename string `json:"filename"`
	Checksum string `json:"sha256"`
}

type tick struct {
	Position sequencer.Position
	Frame    int64
}

type replayTrace struct {
	*it.Replay[float32]
	ticks  []tick
	orders []int
}

func (r *replayTrace) StepTick(ctx *sequencer.TickContext) error {
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	position := ctx.Position()
	if position.Order < len(r.orders) {
		position.Order = r.orders[position.Order]
	}
	r.ticks = append(r.ticks, tick{Position: position, Frame: ctx.Frame()})
	return nil
}

type audit struct {
	ticks            []tick
	frames           int
	digest           [32]byte
	samples          []float32
	terminal         string
	wavDriver        bool
	stoppedAtRestart bool
}

// replayOptions holds the replay settings this tool varies.
type replayOptions struct {
	wav           bool
	stopAfterLoop bool
}

func (o replayOptions) options() []it.Option {
	var opts []it.Option
	if o.wav {
		opts = append(opts, it.WithImpulseTrackerWAV())
	}
	if o.stopAfterLoop {
		opts = append(opts, it.WithStopAfterLoop())
	}
	return opts
}

func render(song *it.Module, rate, frames, block int, capture bool, options replayOptions) (audit, error) {
	replay, config, err := it.NewReplay[float32](song, options.options()...)
	if err != nil {
		return audit{}, err
	}
	trace := &replayTrace{Replay: replay, orders: song.PlayableOrders}
	format := audio.Format{
		RateHz: rate, Layout: audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	player, err := sequencer.NewReplayPlayer(format, trace, config)
	if err != nil {
		return audit{}, err
	}
	digest := sha256.New()
	dst := audio.Buffer[float32]{make([]float32, block), make([]float32, block)}
	raw := make([]byte, 8*block)
	out := audit{terminal: "duration bound", wavDriver: options.wav}
	for out.frames < frames {
		size := min(block, frames-out.frames)
		n, playbackErr := player.ReadFrames(audio.Buffer[float32]{dst[0][:size], dst[1][:size]})
		for i := range n {
			binary.LittleEndian.PutUint32(raw[i*8:], math.Float32bits(dst[0][i]))
			binary.LittleEndian.PutUint32(raw[i*8+4:], math.Float32bits(dst[1][i]))
			if capture {
				out.samples = append(out.samples, dst[0][i], dst[1][i])
			}
		}
		_, _ = digest.Write(raw[:8*n])
		out.frames += n
		if playbackErr != nil {
			out.terminal = playbackErr.Error()
			break
		}
		if n == 0 {
			return out, io.ErrNoProgress
		}
	}
	out.ticks = trace.ticks
	out.stoppedAtRestart = trace.StoppedAtRestart()
	copy(out.digest[:], digest.Sum(nil))
	return out, nil
}

func compareReference(dir, name string, id, rate int, out audit, require bool) error {
	if dir == "" || out.frames == 0 {
		return nil
	}
	var anchors []verify.RowAnchor
	for _, event := range out.ticks {
		if event.Position.Tick == 0 {
			if n := len(anchors); n > 0 && anchors[n-1].Order == event.Position.Order && anchors[n-1].Row == event.Position.Row {
				continue
			}
			anchors = append(anchors, verify.RowAnchor{
				Order: event.Position.Order, Row: event.Position.Row, Frame: event.Frame,
			})
		}
	}
	stem := filepath.Join(dir, fmt.Sprintf("%d-%d", id, rate))
	path := stem + ".raw"
	raw, err := os.ReadFile(path)
	if !require && os.IsNotExist(err) && name == "it2play" && unavailableNativeSource(id) {
		fmt.Printf("    %s: source outside this reference's loader profile\n", name)
		return nil
	}
	if err != nil {
		return err
	}
	var status string
	var exact bool
	if name == "it2play" {
		status, exact, err = compareNativeTicks(stem+".csv", out.ticks, out.stoppedAtRestart)
	} else {
		status, err = verify.OpenMPTRows(dir, id, rate, anchors)
	}
	if err != nil {
		return err
	}
	fmt.Printf("    %s: %s\n", name, status)
	frames := min(len(raw)/4, out.frames)
	if name == "OpenMPT" && out.wavDriver {
		// The original WAV driver inverts both channels. Keep relative
		// stereo phase and compare the two mixes with matching polarity.
		for i := 0; i < frames*4; i += 2 {
			sample := int(int16(binary.LittleEndian.Uint16(raw[i:])))
			binary.LittleEndian.PutUint16(raw[i:], uint16(min(32767, -sample)))
		}
		fmt.Println("    OpenMPT PCM polarity aligned to the IT WAV driver")
	}
	comparison, err := verify.CompareSamples(raw, path, rate, 0, out.samples[:frames*2])
	if err != nil {
		return err
	}
	if frames != out.frames || len(raw)/4 != out.frames {
		fmt.Printf("    PCM length: reference %d frames, BeatGlow %d frames\n", len(raw)/4, out.frames)
	}
	if err := verify.PrintPCM(os.Stdout, comparison, rate); err != nil {
		return err
	}
	if require && (!exact || comparison.Failed != 0 || frames < out.frames || !out.stoppedAtRestart && len(raw)/4 != out.frames) {
		return fmt.Errorf("it2play parity gate failed at %d Hz (%d PCM windows outside bounds)", rate, comparison.Failed)
	}
	return nil
}

func unavailableNativeSource(id int) bool {
	switch id {
	case 39657, 39717, 189056:
		return true
	default:
		return false
	}
}

func compareNativeTicks(path string, ticks []tick, firstPass bool) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = file.Close() }()
	reader := csv.NewReader(file)
	header, err := reader.Read()
	if err != nil {
		return "", false, err
	}
	if len(header) != 6 || header[0] != "frame" || header[3] != "row" {
		return "", false, fmt.Errorf("%s: invalid it2play tick trace", path)
	}
	var drift int64
	for i, event := range ticks {
		record, err := reader.Read()
		if err == io.EOF {
			return fmt.Sprintf("reference ended after %d of %d BeatGlow ticks", i, len(ticks)), false, nil
		}
		if err != nil {
			return "", false, err
		}
		frame, frameErr := strconv.ParseInt(record[0], 10, 64)
		order, orderErr := strconv.Atoi(record[1])
		row, rowErr := strconv.Atoi(record[3])
		if err := errors.Join(frameErr, orderErr, rowErr); err != nil {
			return "", false, fmt.Errorf("%s tick %d: %w", path, i, err)
		}
		if order != event.Position.Order || row != event.Position.Row {
			return fmt.Sprintf("first tick-flow difference after %d ticks: reference order %d row %d, BeatGlow order %d row %d",
				i, order, row, event.Position.Order, event.Position.Row), false, nil
		}
		delta := frame - event.Frame
		drift = max(drift, delta, -delta)
	}
	if _, err := reader.Read(); err != io.EOF {
		if err != nil {
			return "", false, err
		}
		return fmt.Sprintf("reference continues after %d matching positions, max frame drift %d", len(ticks), drift), firstPass && drift == 0, nil
	}
	return fmt.Sprintf("%d tick positions match, max frame drift %d", len(ticks), drift), drift == 0, nil
}

func verifyEntry(item entry, dir string, seconds int, native, openMPT string, options replayOptions, require bool) error {
	id, filename := item.Fixture, item.Filename
	if item.ID != 0 {
		id, filename = item.ID, fmt.Sprintf("%d.it", item.ID)
	}
	fmt.Printf("%d %s\n", id, item.Filename)
	raw, err := os.ReadFile(filepath.Join(dir, filename))
	if err != nil {
		return err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != item.Checksum {
		return fmt.Errorf("checksum is %s, expected %s", got, item.Checksum)
	}
	options.stopAfterLoop = item.ID != 0
	song, err := it.Parse(raw)
	if err != nil {
		return err
	}
	var failures error
	for _, rate := range []int{44100, 48000} {
		got, err := render(song, rate, seconds*rate, 113, native != "" || openMPT != "", options)
		if err != nil {
			return err
		}
		long, err := render(song, rate, seconds*rate, 1024, false, options)
		if err != nil {
			return err
		}
		if got.frames != long.frames || got.digest != long.digest || got.terminal != long.terminal || !slices.Equal(got.ticks, long.ticks) {
			return fmt.Errorf("playback changes with read size at %d Hz", rate)
		}
		fmt.Printf("  %d Hz: %d frames, %d ticks, %s\n", rate, got.frames, len(got.ticks), got.terminal)
		if got.terminal != io.EOF.Error() && (item.ID != 0 || got.terminal != "duration bound") {
			failures = errors.Join(failures, fmt.Errorf("%d Hz: %s", rate, got.terminal))
		}
		failures = errors.Join(failures, compareReference(native, "it2play", id, rate, got, require))
		failures = errors.Join(failures, compareReference(openMPT, "OpenMPT", id, rate, got, false))
	}
	return failures
}

func main() {
	corpusDir := flag.String("corpus", "", "directory containing chart files named by Mod Archive ID")
	suiteDir := flag.String("suite", "", "directory containing the official IT fixtures")
	native := flag.String("it2play", "", "directory containing it2play row CSV and S16LE PCM captures")
	openMPT := flag.String("openmpt", "", "directory containing OpenMPT row CSV and S16LE PCM captures")
	seconds := flag.Int("seconds", 0, "playback limit in seconds")
	require := flag.Bool("require-it2play", false, "fail if an it2play timing or PCM comparison is outside tolerance")
	only := flag.Int("id", 0, "single archive or fixture ID")
	var options replayOptions
	flag.BoolVar(&options.wav, "it-wav-timing", false, "use the Impulse Tracker WAV-export clock and mixer")
	flag.Parse()
	if (*corpusDir == "") == (*suiteDir == "") || *seconds < 0 || *seconds > 3600 {
		fmt.Fprintln(os.Stderr, "select -corpus or -suite and a playback limit up to 3600 seconds")
		os.Exit(2)
	}
	if *require && (*native == "" || !options.wav) {
		fmt.Fprintln(os.Stderr, "-require-it2play needs -it2play and -it-wav-timing")
		os.Exit(2)
	}
	dir, manifest, defaultSeconds := *corpusDir, corpus, 2400
	if *suiteDir != "" {
		dir, manifest, defaultSeconds = *suiteDir, suite, 45
	}
	if *seconds == 0 {
		*seconds = defaultSeconds
	}
	var entries []entry
	if err := json.Unmarshal(manifest, &entries); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	failures, verified := 0, 0
	fmt.Println(it.ProfileName)
	for _, item := range entries {
		if *only != 0 && item.ID != *only && item.Fixture != *only {
			continue
		}
		verified++
		if err := verifyEntry(item, dir, *seconds, *native, *openMPT, options, *require); err != nil {
			failures++
			fmt.Printf("  %s: %v\n", item.Filename, err)
		}
	}
	fmt.Printf("%d files checked, %d playback or capture failures\n", verified, failures)
	if failures != 0 || verified == 0 {
		os.Exit(1)
	}
}
