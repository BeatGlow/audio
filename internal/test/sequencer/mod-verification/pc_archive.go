package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/BeatGlow/audio/internal/test/sequencer/internal/verify"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

var pcArchiveCorpus = []struct {
	name, file, reference, signature, sha256 string
	frames                                   [2]int
}{
	{"Orkidea", "modarchive-200783.mod", "modarchive-200783", "4CHN", "b6aa7b69e6646e1bbe4a4ffbda8d222b088d7d1fb88d68de41f096727837fed8", [2]int{2469600, 2687328}},
	{"Serenity", "modarchive-184754.mod", "184754", "6CHN", "5d4e9451dcd3ae07a2201ddfd25e0851ede75fd2fde17e2840dee62239cb4af3", [2]int{12539100, 13644588}},
	{"Forever Young", "modarchive-42764.mod", "modarchive-42764", "8CHN", "9defac6ad5960a3fb625f02f9ab5a3dd6b1e03a35e38eb120dea434f76c08771", [2]int{10112256, 11011968}},
	{"Moon Trip", "st3-Moon Trip.mod", "moon", "8CHN", "ee2a6f8b6209011433fd22b0f604201f81bf3b23c40b173b301e39d07e403f7a", [2]int{1693440, 1843200}},
	{"Demian", "modarchive-171872.mod", "modarchive-171872", "12CH", "f8eba81f97e8bb13421d3081dfbb45e7851d918fe08dfcade84705b84508334e", [2]int{10614528, 11551104}},
	{"DREAMS_.MOD", "tt-dreams.mod", "dreams", "16CH", "fc20460ef6eaea615c036150eee0b64b0daf1697e6f96bdab4693769762d2656", [2]int{4064256, 4423680}},
	{"Thrones", "32ch-modarchive-172293.mod", "thrones", "32CH", "102a81b0470b3a5eefb017684e97e23768c83e2b9e68825eed862c2266c46f08", [2]int{18131904, 19734528}},
}

func verifyPCArchive(out io.Writer, corpusDir, referenceDir string, seconds int) error {
	_, err := fmt.Fprintln(out, "PC MOD archive vs libopenmpt 0.8.10 linear stereo")
	if err != nil {
		return err
	}
	var failures error
	for _, entry := range pcArchiveCorpus {
		data, err := readPinnedModule(filepath.Join(corpusDir, entry.file), entry.sha256)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s: %w", entry.name, err))
			continue
		}
		if len(data) < 1084 || string(data[1080:1084]) != entry.signature {
			failures = errors.Join(failures, fmt.Errorf("%s: expected %s signature", entry.name, entry.signature))
			continue
		}
		m, err := mod.Parse(data)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s: %w", entry.name, err))
			continue
		}
		if _, err := fmt.Fprintf(out, "%s (%s, %d channels)\n", entry.name, entry.signature, m.ChannelCount()); err != nil {
			return errors.Join(failures, err)
		}
		for i, rate := range []int{44100, 48000} {
			stem := filepath.Join(referenceDir, fmt.Sprintf("%s-%d", entry.reference, rate))
			if err := verifyPCArchiveRate(out, m, stem, rate, entry.frames[i], seconds); err != nil {
				failures = errors.Join(failures, fmt.Errorf("%s at %d Hz: %w", entry.name, rate, err))
			}
		}
	}
	return failures
}

func verifyPCArchiveRate(out io.Writer, m *mod.Module, stem string, rate, referenceFrames, seconds int) error {
	if seconds*rate <= referenceFrames {
		return fmt.Errorf("-seconds must exceed the %.3f second reference", float64(referenceFrames)/float64(rate))
	}
	referenceRows, err := readOpenMPTFixtureRows(stem + ".csv")
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(stem + ".raw")
	if err != nil {
		return err
	}
	if len(raw) != referenceFrames*4 {
		return fmt.Errorf("%s.raw has %d bytes, want %d", stem, len(raw), referenceFrames*4)
	}
	got, err := renderWithOptions(m, rate, seconds*rate, 1024, renderOptions{capture: true, useReplayDefaults: true})
	if err != nil {
		return err
	}

	_, printErr := fmt.Fprintf(out, "  %d Hz: BeatGlow %d frames (%s), reference %d frames (EOF)\n",
		rate, got.Frames, got.Final, referenceFrames)
	var failures error
	if got.Final != io.EOF.Error() || got.Frames != referenceFrames {
		failures = fmt.Errorf("EOF differs: got %d frames (%s), want %d frames", got.Frames, got.Final, referenceFrames)
	}
	failures = errors.Join(failures, printErr, comparePCArchiveRows(out, referenceRows, rowAnchors(got.Ticks)))

	frames := min(got.Frames, referenceFrames)
	pcm, err := verify.CompareSamples(raw, stem+".raw", rate, 0, got.Samples[:frames*2])
	if err != nil {
		return errors.Join(failures, err)
	}
	failures = errors.Join(failures, verify.PrintPCM(out, pcm, rate))
	worst := pcm.WorstRMSWindow
	_, err = fmt.Fprintf(out, "    compared %d frames, worst RMS window at frame %d (%.3f s): RMS %.5f, peak %.5f, correlation %.4f\n",
		pcm.Frames, worst.Frame, float64(worst.Frame)/float64(rate), worst.RMS, worst.Peak, worst.Correlation)
	failures = errors.Join(failures, err)
	if pcm.Failed > 0 {
		failures = errors.Join(failures, fmt.Errorf("%d of %d PCM windows exceed bounds", pcm.Failed, pcm.Windows))
	}
	return failures
}

func comparePCArchiveRows(out io.Writer, reference, actual []verify.RowAnchor) error {
	firstPosition, firstFrame := -1, -1
	var maxDrift int64
	for i := range min(len(reference), len(actual)) {
		want, got := reference[i], actual[i]
		if want.Order != got.Order || want.Row != got.Row {
			firstPosition = i
			break
		}
		drift := got.Frame - want.Frame
		if drift != 0 && firstFrame == -1 {
			firstFrame = i
		}
		maxDrift = max(maxDrift, drift, -drift)
	}
	_, err := fmt.Fprintf(out, "    rows: BeatGlow %d, reference %d, max frame drift on shared row prefix %d\n",
		len(actual), len(reference), maxDrift)
	var failures error
	if firstPosition != -1 {
		got, want := actual[firstPosition], reference[firstPosition]
		failures = fmt.Errorf("row visit %d is order %d row %d, want order %d row %d",
			firstPosition+1, got.Order, got.Row, want.Order, want.Row)
	} else if len(actual) != len(reference) {
		failures = fmt.Errorf("row count differs: got %d, want %d", len(actual), len(reference))
	}
	if firstFrame != -1 {
		got, want := actual[firstFrame], reference[firstFrame]
		failures = errors.Join(failures, fmt.Errorf("order %d row %d begins at frame %d, want %d", got.Order, got.Row, got.Frame, want.Frame))
	}
	if failures != nil {
		_, detailErr := fmt.Fprintf(out, "    %v\n", failures)
		err = errors.Join(err, detailErr)
	}
	return errors.Join(err, failures)
}
