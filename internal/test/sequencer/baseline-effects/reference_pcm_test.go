package main

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/it"
	"github.com/BeatGlow/audio/media/sequencer/mod"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

//go:embed reference/testdata/*.csv.gz reference/testdata/*.s16le
var referenceFiles embed.FS

type tickStart struct {
	position sequencer.Position
	frame    int64
}

func TestArchiveTickTracesAgainstReference(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		for _, entry := range playlist {
			t.Run(fmt.Sprintf("%s/%d", entry.format, rate), func(t *testing.T) {
				var probe *observedReplay
				var orderMap []int
				frames := entry.seconds * rate
				switch entry.format {
				case "mod":
					probe = observeModule(t, entry.file, mod.Parse, newSoftwareMOD, rate, frames)
				case "xm":
					probe = observeModule(t, entry.file, xm.Parse, xm.NewReplay[float32], rate, frames)
				case "s3m":
					probe = observeModule(t, entry.file, func(data []byte) (*s3m.Module, error) {
						song, err := s3m.Parse(data)
						if err == nil {
							orderMap = song.PlayableOrders
						}
						return song, err
					}, s3m.NewReplay[float32], rate, frames)
				case "it":
					probe = observeModule(t, entry.file, func(data []byte) (*it.Module, error) {
						song, err := it.Parse(data)
						if err == nil {
							orderMap = song.PlayableOrders
						}
						return song, err
					}, it.NewReplay[float32], rate, frames)
				}
				want := readReferenceTicks(t, entry.format, rate, int64(frames))
				if len(probe.timeline) != len(want) {
					t.Errorf("rendered %d ticks, reference %d", len(probe.timeline), len(want))
				}
				for i, actual := range probe.timeline[:min(len(probe.timeline), len(want))] {
					if orderMap != nil {
						actual.position.Order = orderMap[actual.position.Order]
					}
					if actual != want[i] {
						t.Fatalf("tick %d = %+v, reference %+v", i, actual, want[i])
					}
				}
			})
		}
	}
}

func readReferenceTicks(t *testing.T, profile string, rate int, frames int64) []tickStart {
	t.Helper()
	filename := fmt.Sprintf("reference/testdata/%s-%d.csv.gz", profile, rate)
	data, err := referenceFiles.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	csv := csv.NewReader(reader)
	rows, err := csv.ReadAll()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	var exact float64
	var ticks []tickStart
	for _, row := range rows[1:] {
		frame := int64(math.Round(exact))
		if frame >= frames {
			break
		}
		var value [8]int
		for i := range value {
			value[i], err = strconv.Atoi(row[i])
			if err != nil {
				t.Fatal(err)
			}
		}
		bpm := value[7]
		ticks = append(ticks, tickStart{
			sequencer.Position{
				Order: value[0],
				Row:   value[2],
				Tick:  value[3],
			},
			frame,
		})
		if profile == "mod" {
			// For the clone, use the CIA count reported by its BPM. It
			// dumps the floor of cumulative frames; the Go source rounds.
			exact += float64(rate) * float64(1773447/bpm+1) / 709379
		} else {
			// libxmp truncates each software tick before mixing. Use its
			// BPM trace to compare under the shared cumulative policy.
			exact += 2.5 * float64(rate) / float64(bpm)
		}
	}
	return ticks
}

func TestArchivePCMExcerptsAgainstReference(t *testing.T) {
	const rate = 48000
	const frames = 12000
	cases := []struct {
		start                  int
		rms, peak, correlation float64
	}{
		{
			0,
			.025,
			.30,
			.94,
		},
		{
			0,
			.035,
			.30,
			.97,
		},
		{
			0,
			.035,
			.22,
			.94,
		},
		{
			1208640,
			.027,
			.25,
			.97,
		},
	}
	for i, entry := range playlist {
		t.Run(entry.format, func(t *testing.T) {
			data, err := songs.ReadFile("testdata/" + entry.file)
			if err != nil {
				t.Fatal(err)
			}
			format := audio.Format{
				RateHz: rate,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: audio.Encoding{
					Kind: audio.FloatPCM,
					Bits: 32,
				},
			}
			player, err := entry.open(format, data, entry.gain, nil, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			tc := cases[i]
			buffer := audio.Buffer[float32]{make([]float32, 512), make([]float32, 512)}
			for left := tc.start; left > 0; {
				n := min(left, 512)
				if count, err := player.ReadFrames(audio.Buffer[float32]{buffer[0][:n], buffer[1][:n]}); count != n || err != nil {
					t.Fatalf("seek by reading %d/%d frames: %v", count, n, err)
				}
				left -= n
			}
			buffer = audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
			if count, err := player.ReadFrames(buffer); count != frames || err != nil {
				t.Fatalf("read %d/%d reference frames: %v", count, frames, err)
			}
			pcm, err := referenceFiles.ReadFile("reference/testdata/" + entry.format + "-48000.s16le")
			if err != nil {
				t.Fatal(err)
			}
			if len(pcm) != 4*frames {
				t.Fatalf("reference has %d frames, want %d", len(pcm)/4, frames)
			}
			var diff, peak, energy, refEnergy, cross float64
			for i := range frames {
				for ch := range 2 {
					j := 4*i + 2*ch
					want := float64(int16(binary.LittleEndian.Uint16(pcm[j:]))) / 32768
					got := float64(buffer[ch][i])
					delta := got - want
					diff += delta * delta
					peak = max(peak, math.Abs(delta))
					energy += got * got
					refEnergy += want * want
					cross += got * want
				}
			}
			rms := math.Sqrt(diff / (2 * frames))
			corr := cross / math.Sqrt(energy*refEnergy)
			t.Logf("RMS error %.4f, peak error %.4f, correlation %.4f", rms, peak, corr)
			if !(rms <= tc.rms && peak <= tc.peak && corr >= tc.correlation) {
				t.Error("PCM excerpt differs from the pinned reference beyond the documented limits")
			}
		})
	}
}
