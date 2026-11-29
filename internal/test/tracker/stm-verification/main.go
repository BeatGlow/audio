// Command stm-verification audits first-pass tracker playback and renders the ranked preview.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/tracker/internal/verify"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/stm"
)

//go:embed corpus.json suite.json
var manifests embed.FS

type input struct {
	ID       int    `json:"id"`
	Archive  int    `json:"archive_id"`
	Rank     int    `json:"rank"`
	Title    string `json:"title"`
	Filename string `json:"filename"`
	Driver   string `json:"driver"`
	SHA256   string `json:"sha256"`
}

func main() {
	corpus := flag.String("corpus", "", "directory with pinned STM files named by archive ID")
	fixtures := flag.String("fixtures", "", "directory with generated STM fixtures")
	references := flag.String("references", "", "directory with st2play, st224, st23 and openmpt captures")
	demo := flag.String("demo", "", "directory for demo WAV files")
	flag.Parse()
	if err := run(*corpus, *fixtures, *references, *demo); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(corpus, fixtures, references, demo string) error {
	if corpus == "" || references == "" && demo == "" {
		return errors.New("specify -corpus and either -references or -demo")
	}
	if references != "" && fixtures == "" {
		return errors.New("the full audit also requires -fixtures")
	}
	chart, err := readManifest("corpus.json")
	if err != nil {
		return err
	}
	if len(chart) != 10 || chart[0].Rank != 1 {
		return errors.New("missing pinned STM chart rankings")
	}
	suite, err := readManifest("suite.json")
	if err != nil {
		return err
	}
	var failed []error
	for _, item := range append(chart, suite...) {
		if item.Archive == 0 && fixtures == "" || references == "" && item.Rank > 1 {
			continue
		}
		path, driver, reference, err := item.resolve(corpus, fixtures)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		m, err := loadPinned(path, item.SHA256)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		if err := verifyInput(m, item, references, demo, driver, reference); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

func readManifest(name string) ([]input, error) {
	raw, err := manifests.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var entries []input
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (i input) resolve(corpus, fixtures string) (string, stm.Driver, string, error) {
	if i.Archive != 0 {
		return filepath.Join(corpus, strconv.Itoa(i.Archive)+".stm"), stm.ST22, "st2play", nil
	}
	path := filepath.Join(fixtures, i.Filename)
	switch i.Driver {
	case "st22":
		return path, stm.ST22, "st2play", nil
	case "st224":
		return path, stm.ST224, "st224", nil
	case "st23":
		return path, stm.ST23, "st23", nil
	default:
		return "", 0, "", fmt.Errorf("unknown %s playback driver %q", i.Filename, i.Driver)
	}
}

func loadPinned(path, expected string) (*stm.Module, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256(raw)); digest != expected {
		return nil, fmt.Errorf("%s SHA-256 is %s, want %s", path, digest, expected)
	}
	return stm.Parse(raw)
}

func verifyInput(m *stm.Module, item input, references, demo string, driver stm.Driver, reference string) error {
	factory := func() (tracker.Replay, tracker.ReplayConfig[float32], error) {
		return stm.NewReplayWithDriver[float32](m, driver)
	}
	locate := func(order int) (int, int) {
		return order, int(m.Orders[order])
	}
	for _, rate := range []int{44100, 48000} {
		if references != "" {
			id := max(item.Archive, item.ID)
			if err := audit(factory, locate, item.Filename, filepath.Join(references, reference),
				filepath.Join(references, "openmpt"), id, rate); err != nil {
				return fmt.Errorf("%s at %d Hz: %w", item.Filename, rate, err)
			}
		}
		if demo == "" || item.Archive != 0 && item.Rank != 1 {
			continue
		}
		switch {
		case item.Rank == 1:
			if err := renderDemo(factory, demo, "the-white-tiger", rate, 26*time.Second, 20*time.Second); err != nil {
				return err
			}
		case driver == stm.ST23 || driver == stm.ST224:
			length := 680 * time.Millisecond
			if driver == stm.ST23 {
				length = 1450 * time.Millisecond
			}
			if err := renderDemo(factory, demo, item.Filename[:len(item.Filename)-4], rate, 0, length); err != nil {
				return err
			}
		}
	}
	return nil
}

func audit(factory verify.Replay, locate verify.Locate, name, nativeDir, openmptDir string, id, rate int) error {
	stem := fmt.Sprintf("%d-%d", id, rate)
	native := filepath.Join(nativeDir, stem)
	mpt := filepath.Join(openmptDir, stem)
	nativeFile, nativeFrames, err := openPCM(native + ".raw")
	if err != nil {
		return err
	}
	defer func() { _ = nativeFile.Close() }()
	openmptFile, openmptFrames, err := openPCM(mpt + ".raw")
	if err != nil {
		return err
	}
	defer func() { _ = openmptFile.Close() }()
	nativePCM := verify.ComparePCM(nativeFile, nativeFrames, rate)
	openmptPCM := verify.ComparePCM(openmptFile, openmptFrames, rate)
	first, err := verify.Render(factory, locate, rate, 113, 600*rate, func(block audio.Buffer[float32]) error {
		if err := nativePCM.Add(block); err != nil {
			return err
		}
		return openmptPCM.Add(block)
	})
	if err != nil {
		return err
	}
	second, err := verify.Render(factory, locate, rate, 1024, 600*rate, nil)
	if err != nil {
		return err
	}
	if !first.Same(second) {
		return errors.New("PCM or tick trace changed between read sizes")
	}
	if !first.End || first.Frames != nativeFrames {
		return fmt.Errorf(
			"render stopped at %d frames (EOF %t), native %d frames",
			first.Frames,
			first.End,
			nativeFrames,
		)
	}
	if err := compareTicks(native+".csv", first.Ticks); err != nil {
		return err
	}
	n, rms, peak, _ := nativePCM.Statistics()
	if n != first.Frames || rms != 0 || peak != 0 {
		return fmt.Errorf("native PCM compared %d frames, RMS %.9f, peak %.9f", n, rms, peak)
	}
	rowsFile, err := os.Open(mpt + ".csv")
	if err != nil {
		return err
	}
	defer func() { _ = rowsFile.Close() }()
	flow, err := verify.CompareOpenMPTRows(rowsFile, first.Ticks)
	if err != nil {
		return err
	}
	count, rms, peak, correlation := openmptPCM.Statistics()
	fmt.Printf(
		"%s %d Hz: %d ticks, %d exact native PCM frames, SHA-256 %x\n",
		name,
		rate,
		len(first.Ticks),
		n,
		first.PCM,
	)
	fmt.Printf("  OpenMPT %d frames, %d compared, RMS %.6f, peak %.6f, correlation %.6f. %s\n",
		openmptFrames, count, rms, peak, correlation, flow)
	return nil
}

func openPCM(path string) (*os.File, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	stat, err := f.Stat()
	if err != nil || stat.Size()%4 != 0 || stat.Size()/4 > int64(^uint(0)>>1) {
		_ = f.Close()
		return nil, 0, fmt.Errorf("invalid stereo S16LE capture %s", path)
	}
	return f, int(stat.Size() / 4), nil
}

func compareTicks(path string, actual []verify.Tick) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	reader := csv.NewReader(f)
	if header, err := reader.Read(); err != nil || len(header) != 6 || header[4] != "tick" {
		return errors.New("invalid native tick trace header")
	}
	for i, tick := range actual {
		want, err := reader.Read()
		if err != nil {
			return fmt.Errorf("read native tick %d: %w", i, err)
		}
		fields := [5]int64{tick.Frame, int64(tick.Order), int64(tick.Pattern), int64(tick.Row), int64(tick.Index)}
		for j, got := range fields {
			if value, err := strconv.ParseInt(want[j], 10, 64); err != nil || got != value {
				return fmt.Errorf("tick %d: got %+v, native %v", i, tick, want)
			}
		}
	}
	if _, err := reader.Read(); err != io.EOF {
		return errors.New("additional native ticks after the BeatGlow first pass")
	}
	return nil
}

func renderDemo(factory verify.Replay, dir, label string, rate int, start, length time.Duration) error {
	phrase := func(format audio.Format) (audio.Source[float32], int, error) {
		r, config, err := factory()
		if err != nil {
			return nil, 0, err
		}
		p, err := tracker.NewReplayPlayer(format, r, config)
		if err != nil {
			return nil, 0, err
		}
		_, err = p.SeekTime(start)
		frames := int(length * time.Duration(rate) / time.Second)
		return &previewFade{
			Source: p,
			end:    frames,
			edge:   rate / 100,
		}, frames, err
	}
	var first, second bytes.Buffer
	for _, read := range []struct {
		size int
		out  *bytes.Buffer
	}{{
		113,
		&first,
	}, {
		1024,
		&second,
	}} {
		if err := demoplay.RenderWAVAt(context.Background(), read.out, rate, read.size, phrase); err != nil {
			return err
		}
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		return errors.New("demo output changed with read size")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%d.wav", label, rate))
	if err := os.WriteFile(path, first.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Printf("WAV %s at %d Hz, identical at read sizes 113 and 1024\n", path, rate)
	return nil
}

type previewFade struct {
	audio.Source[float32]
	frame, end, edge int
}

func (p *previewFade) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	n, err := p.Source.ReadFrames(dst)
	for i := range n {
		frame := p.frame + i
		gain := float32(max(0, min(frame, p.end-1-frame, p.edge))) / float32(p.edge)
		for _, plane := range dst {
			plane[i] *= gain
		}
	}
	p.frame += n
	return n, err
}
