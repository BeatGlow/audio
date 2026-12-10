// Command mtm-verification checks MTM playback against references.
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
	"strings"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mtm"
)

//go:embed corpus.json fixtures.json
var manifests embed.FS

type entry struct {
	Archive     int    `json:"archive_id"`
	Rank        int    `json:"rank"`
	Filename    string `json:"filename"`
	SHA256      string `json:"sha256"`
	Reject      string `json:"reject"`
	OpenMPTOnly bool   `json:"openmpt_only"`
}

func main() {
	modules := flag.String("modules", "", "directory containing the archive modules by numeric ID")
	fixtures := flag.String("fixtures", "", "directory containing the generated MTM fixture suite")
	openmpt := flag.String("openmpt", "", "directory containing OpenMPT CSV and S16LE captures")
	native := flag.String("native", "", "directory containing aligned MultiTracker stereo S16LE captures")
	demo := flag.String("demo", "", "directory for ranked playable WAV excerpts")
	output := flag.String("out", "", "write the ranked 48 kHz WAV to this path without running the audit")
	goPCM := flag.String("go-pcm", "", "directory for first-pass Go stereo S16LE captures")
	flag.Parse()
	if *modules == "" || (*output == "" && *openmpt == "") {
		flag.Usage()
		os.Exit(2)
	}
	var err error
	if *output != "" {
		err = renderRankOne(*modules, *output)
	} else {
		err = run(*modules, *fixtures, *openmpt, *native, *demo, *goPCM)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(modules, fixtures, openmpt, native, demo, goPCM string) error {
	if goPCM != "" {
		if err := os.MkdirAll(goPCM, 0o755); err != nil {
			return err
		}
	}
	var failures []error
	for _, source := range []struct {
		dir, filename string
	}{{
		modules,
		"corpus.json",
	}, {
		fixtures,
		"fixtures.json",
	}} {
		if source.dir == "" {
			continue
		}
		entries, err := readEntries(source.filename)
		if err != nil {
			return err
		}
		for _, item := range entries {
			if err := audit(item, source.dir, openmpt, native, demo, goPCM); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", item.Filename, err))
			}
		}
	}
	return errors.Join(failures...)
}

func readEntries(name string) ([]entry, error) {
	data, err := manifests.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var entries []entry
	err = json.Unmarshal(data, &entries)
	return entries, err
}

func renderRankOne(modules, path string) error {
	entries, err := readEntries("corpus.json")
	if err != nil {
		return err
	}
	for _, item := range entries {
		if item.Rank != 1 {
			continue
		}
		data, _, err := readModule(item, modules)
		if err != nil {
			return err
		}
		m, err := mtm.Parse(data)
		if err != nil {
			return err
		}
		return rankedPreview(m, path, 48000)
	}
	return errors.New("corpus manifest is missing rank one")
}

func readModule(item entry, modules string) ([]byte, string, error) {
	base := item.Filename
	if item.Archive != 0 {
		base = fmt.Sprintf("%d.mtm", item.Archive)
	}
	data, err := os.ReadFile(filepath.Join(modules, base))
	if err != nil {
		return nil, base, err
	}
	if actual := fmt.Sprintf("%x", sha256.Sum256(data)); actual != item.SHA256 {
		return nil, base, fmt.Errorf("source SHA-256 %s, want %s", actual, item.SHA256)
	}
	return data, base, nil
}

func audit(item entry, modules, openmpt, native, demo, goPCM string) error {
	data, base, err := readModule(item, modules)
	if err != nil {
		return err
	}
	m, err := mtm.Parse(data)
	if item.Reject != "" {
		if err == nil || !strings.Contains(err.Error(), item.Reject) {
			return fmt.Errorf("got %v, expected parser error containing %q", err, item.Reject)
		}
		fmt.Printf("%s rejected: %v\n", item.Filename, err)
		return nil
	}
	if err != nil {
		return err
	}
	if item.OpenMPTOnly {
		if _, _, err := mtm.NewReplay[float32](m, mtm.WithProfile(mtm.RenaissanceGUS)); !errors.Is(err, mtm.ErrRenaissanceRows) {
			return fmt.Errorf("row-limit error from Renaissance profile = %v, want %v", err, mtm.ErrRenaissanceRows)
		}
		fmt.Printf("%s requires the OpenMPT profile\n", item.Filename)
		native, goPCM = "", ""
	}
	fmt.Printf("#%d %s (%d channels, %d orders)\n", item.Rank, item.Filename, m.Channels, len(m.Orders))
	locate := func(order int) (int, int) { return order, int(m.Orders[order]) }
	for _, rate := range []int{44100, 48000} {
		if demo != "" {
			if err := renderPreviews(m, item, demo, rate); err != nil {
				return err
			}
		}
		stem := fmt.Sprintf("%s-%d", base, rate)
		if err := compare(m, locate, rate, filepath.Join(openmpt, stem), native, goPCM, stem, item.OpenMPTOnly); err != nil {
			return fmt.Errorf("%d Hz: %w", rate, err)
		}
	}
	return nil
}

func compare(m *mtm.Module, locate verify.Locate, rate int, openmpt, native, goPCM, stem string, openMPTOnly bool) error {
	reference, refFrames, err := openRaw(openmpt + ".raw")
	if err != nil {
		return err
	}
	defer func() { _ = reference.Close() }()
	rows, err := os.Open(openmpt + ".csv")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var nativeReference, nativeRows *os.File
	var nativeFrames int
	if native != "" {
		nativeReference, nativeFrames, err = openRaw(filepath.Join(native, stem+".raw"))
		if err != nil {
			return err
		}
		defer func() { _ = nativeReference.Close() }()
		nativeRows, err = os.Open(filepath.Join(native, stem+".csv"))
		if err != nil {
			return err
		}
		defer func() { _ = nativeRows.Close() }()
	}

	var capture io.Writer
	if goPCM != "" {
		file, err := os.Create(filepath.Join(goPCM, stem+".raw"))
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		capture = file
	}
	var raw [113 * 4]byte
	for _, mode := range []struct {
		name   string
		timing mtm.Profile
	}{
		{
			"Renaissance GUS",
			mtm.RenaissanceGUS,
		},
		{
			"OpenMPT software",
			mtm.OpenMPT,
		},
	} {
		if mode.timing == mtm.RenaissanceGUS && openMPTOnly {
			continue
		}
		if _, err := reference.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if _, err := rows.Seek(0, io.SeekStart); err != nil {
			return err
		}
		measureOpenMPT := verify.ComparePCM(reference, refFrames, rate)
		var measureNative *verify.PCM
		if nativeReference != nil {
			if _, err := nativeReference.Seek(0, io.SeekStart); err != nil {
				return err
			}
			if _, err := nativeRows.Seek(0, io.SeekStart); err != nil {
				return err
			}
			measureNative = verify.ComparePCM(nativeReference, nativeFrames, rate)
		}
		factory := func() (sequencer.Replay, sequencer.ReplayConfig[float32], error) {
			return mtm.NewReplay[float32](m, mtm.WithProfile(mode.timing))
		}
		first, err := verify.RenderFirstPass(
			factory,
			locate,
			rate,
			113,
			600*rate,
			func(block audio.Buffer[float32]) error {
				if capture != nil && mode.timing == mtm.RenaissanceGUS {
					for i := range block.Frames() {
						for ch := range 2 {
							value := math.Round(float64(block[ch][i]) * 32768)
							binary.LittleEndian.PutUint16(raw[4*i+2*ch:], uint16(int16(min(max(value, -32768), 32767))))
						}
					}
					if _, err := capture.Write(raw[:4*block.Frames()]); err != nil {
						return err
					}
				}
				if measureNative != nil {
					if err := measureNative.Add(block); err != nil {
						return err
					}
				}
				return measureOpenMPT.Add(block)
			},
		)
		if err != nil {
			return err
		}
		second, err := verify.RenderFirstPass(factory, locate, rate, 1024, 600*rate, nil)
		if err != nil {
			return err
		}
		if !first.Same(second) {
			return errors.New("PCM or tick trace changed between read sizes 113 and 1024")
		}
		if !first.End && !first.Loop {
			return errors.New("replay did not reach EOF or a loop within 600 seconds")
		}
		flow, err := verify.CompareOpenMPTRows(rows, first.Ticks)
		if err != nil {
			return err
		}
		fmt.Printf(
			"  %d Hz %s: %d frames, EOF %t, loop %t, %d ticks, PCM SHA-256 %x\n",
			rate,
			mode.name,
			first.Frames,
			first.End,
			first.Loop,
			len(first.Ticks),
			first.PCM,
		)
		fmt.Printf("    OpenMPT reference %d frames. %s\n", refFrames, flow)
		printPCM("OpenMPT", measureOpenMPT)
		if measureNative != nil {
			nativeFlow, err := verify.CompareRows(nativeRows, first.Ticks, "MultiTracker display")
			if err != nil {
				return err
			}
			fmt.Printf("    MultiTracker reference %d aligned frames. %s\n", nativeFrames, nativeFlow)
			printPCM("MultiTracker", measureNative)
		}
	}
	return nil
}

func printPCM(name string, pcm *verify.PCM) {
	n, rms, peak, correlation := pcm.Statistics()
	count, first := pcm.Deviations()
	fmt.Printf("    %s PCM overlap %d frames, RMS %.6f, peak %.6f, correlation %.6f, %d deviating windows (first %d)\n",
		name, n, rms, peak, correlation, count, first)
}

func openRaw(path string) (*os.File, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	stat, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	if stat.Size() == 0 || stat.Size()%4 != 0 || stat.Size()/4 > int64(^uint(0)>>1) {
		_ = f.Close()
		return nil, 0, fmt.Errorf("invalid stereo S16LE capture %s", path)
	}
	return f, int(stat.Size() / 4), nil
}
