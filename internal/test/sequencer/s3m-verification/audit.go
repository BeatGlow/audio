package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
)

type fixture struct {
	ID       int    `json:"fixture_id"`
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
}

type auditInput struct {
	id, seconds         int
	title, path, digest string
}

func audit(corpus, suite, references string, chart []chartTrack) error {
	if suite == "" {
		return errors.New("the full audit requires -fixtures")
	}
	var cases []auditInput
	for _, track := range chart {
		path := filepath.Join(corpus, fmt.Sprintf("%d.s3m", track.ID))
		cases = append(cases, auditInput{
			track.ID,
			600,
			track.Title,
			path,
			track.SHA256,
		})
	}
	fixtures, err := loadFixtureManifest()
	if err != nil {
		return err
	}
	for _, f := range fixtures {
		cases = append(cases, auditInput{
			1000 + f.ID,
			45,
			f.Filename,
			filepath.Join(suite, f.Filename),
			f.SHA256,
		})
	}
	var failures []error
	for _, input := range cases {
		m, err := parsePinned(input.path, input.digest)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, rate := range []int{44100, 48000} {
			for _, native := range []struct {
				card  string
				clock s3m.Clock
			}{{
				"sbpro",
				s3m.SoundBlasterClock,
			}, {
				"gus",
				s3m.GravisClock,
			}} {
				err := auditReplay(m, input, references, native.card, native.clock, rate)
				if err != nil {
					failures = append(failures, fmt.Errorf("%s %s %d Hz: %w", input.title, native.card, rate, err))
				}
			}
		}
	}
	return errors.Join(failures...)
}

func loadFixtureManifest() ([]fixture, error) {
	data, err := documents.ReadFile("suite.json")
	if err != nil {
		return nil, err
	}
	var fixtures []fixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		return nil, err
	}
	return fixtures, nil
}

func auditReplay(m *s3m.Module, input auditInput, root, card string, clock s3m.Clock, rate int) error {
	stem := fmt.Sprintf("%d-%d", input.id, rate)
	native := filepath.Join(root, card, stem)
	independent := filepath.Join(root, "openmpt", stem)
	source, nativePCM, nativeFrames, err := openPCM(native+".raw", rate)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	cross, crossPCM, crossFrames, err := openPCM(independent+".raw", rate)
	if err != nil {
		return err
	}
	defer func() { _ = cross.Close() }()
	factory := func() (sequencer.Replay, sequencer.ReplayConfig[float32], error) {
		return s3m.NewReplay[float32](m, s3m.WithClock(clock))
	}
	locate := func(order int) (int, int) {
		nativeOrder := m.PlayableOrders[order]
		return nativeOrder, int(m.Orders[nativeOrder])
	}
	limit := input.seconds * rate
	first, err := verify.Render(factory, locate, rate, 1024, limit, func(pcm audio.Buffer[float32]) error {
		if err := nativePCM.Add(pcm); err != nil {
			return err
		}
		return crossPCM.Add(pcm)
	})
	if err != nil {
		return err
	}
	second, err := verify.Render(factory, locate, rate, 113, limit, nil)
	if err != nil {
		return err
	}
	if !first.Same(second) {
		return errors.New("PCM or ticks changed between read sizes 113 and 1024")
	}
	matched, timing := compareNativeTicks(native+".csv", first.Ticks)
	reportPCM := func(p *verify.PCM) string {
		frames, rms, peak, correlation := p.Statistics()
		failed, start := p.Deviations()
		return fmt.Sprintf("%d compared, RMS %.6f, peak %.6f, correlation %.6f, %d windows outside tolerance (first frame %d)",
			frames, rms, peak, correlation, failed, start)
	}
	fmt.Printf("%s %s %d Hz: %d frames (native %d, OpenMPT %d), EOF=%t, %d matched ticks, SHA-256 %x\n",
		input.title, card, rate, first.Frames, nativeFrames, crossFrames, first.End, matched, first.PCM)
	fmt.Printf("  native PCM %s\n  OpenMPT PCM %s\n", reportPCM(nativePCM), reportPCM(crossPCM))
	rows, err := os.Open(independent + ".csv")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	flow, err := verify.CompareOpenMPTRows(rows, first.Ticks)
	if err != nil {
		return err
	}
	fmt.Printf("  OpenMPT rows %s\n", flow)
	if first.Frames != nativeFrames {
		return errors.Join(timing, fmt.Errorf("native duration differs by %+d frames", first.Frames-nativeFrames))
	}
	if !first.End {
		return errors.Join(timing, errors.New("replay reached the safety bound"))
	}
	if failed, first := nativePCM.Deviations(); failed != 0 {
		return errors.Join(
			timing,
			fmt.Errorf("%d native PCM windows outside tolerance, first at frame %d", failed, first),
		)
	}
	return timing
}

func openPCM(path string, rate int) (*os.File, *verify.PCM, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, 0, err
	}
	stat, err := file.Stat()
	if err != nil || stat.Size()%4 != 0 || stat.Size()/4 > int64(^uint(0)>>1) {
		_ = file.Close()
		return nil, nil, 0, fmt.Errorf("invalid stereo S16LE capture %s", path)
	}
	frames := int(stat.Size() / 4)
	return file, verify.ComparePCM(file, frames, rate), frames, nil
}

func compareNativeTicks(path string, actual []verify.Tick) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }()
	r := csv.NewReader(file)
	header, err := r.Read()
	if err != nil || len(header) != 6 || header[0] != "frame" || header[4] != "tick" {
		return 0, fmt.Errorf("%s: invalid native trace header", path)
	}
	for i, got := range actual {
		fields, err := r.Read()
		if err != nil {
			return i, fmt.Errorf("native trace at tick %d: %w", i, err)
		}
		for column, value := range []int64{got.Frame, int64(got.Order), int64(got.Pattern), int64(got.Row), int64(got.Index)} {
			expected, err := strconv.ParseInt(fields[column], 10, 64)
			if err != nil || value != expected {
				return i, fmt.Errorf("tick %d: BeatGlow %+v, native %v", i, got, fields)
			}
		}
	}
	if _, err := r.Read(); err != io.EOF {
		return len(actual), fmt.Errorf("native trace has additional data after %d ticks", len(actual))
	}
	return len(actual), nil
}
