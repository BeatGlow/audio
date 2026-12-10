package sid_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer/sid"
)

// BenchmarkRender renders 10 s of each tune at 48 kHz. The speed metric is
// seconds of audio per second of CPU time.
func BenchmarkRender(b *testing.B) {
	const seconds, rate = 10, 48000
	for _, name := range tuneNames(b) {
		data := readTune(b, name)
		b.Run(name, func(b *testing.B) {
			buf := audio.NewBuffer[int32](2, 4800)
			for b.Loop() {
				src := source(b, data, rate, sid.WithDuration(time.Hour))
				for n := 0; n < seconds*rate; n += 4800 {
					if _, err := src.ReadFrames(buf); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(seconds*b.N)/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}

// BenchmarkSeek seeks from the start to 60 s. The metric is seconds of tune
// time covered per second of CPU time.
func BenchmarkSeek(b *testing.B) {
	const target, rate = 60, 48000
	for _, name := range tuneNames(b) {
		data := readTune(b, name)
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				src := source(b, data, rate, sid.WithDuration(time.Hour))
				if err := src.(audio.FrameSeeker).SeekFrame(target * rate); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(target*b.N)/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}

// BenchmarkTune loads each tune and renders 3 minutes at 48 kHz through the
// C64 machine and the SID output, init included. The speed metric is seconds
// of audio per second of CPU time. Run it with -benchtime 1x.
func BenchmarkTune(b *testing.B) {
	const seconds, rate = 180, 48000
	for _, name := range tuneNames(b) {
		data := readTune(b, name)
		b.Run(name, func(b *testing.B) {
			buf := audio.NewBuffer[int32](2, 4800)
			for b.Loop() {
				src := source(b, data, rate, sid.WithDuration(time.Hour))
				for n := 0; n < seconds*rate; n += 4800 {
					if _, err := src.ReadFrames(buf); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(seconds*b.N)/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}

// BenchmarkRestart seeks back to the start of a source that has played 1 s.
// The metric is restarts per second.
func BenchmarkRestart(b *testing.B) {
	const rate = 48000
	for _, name := range tuneNames(b) {
		data := readTune(b, name)
		b.Run(name, func(b *testing.B) {
			src := source(b, data, rate, sid.WithDuration(time.Hour))
			buf := audio.NewBuffer[int32](2, 4800)
			for b.Loop() {
				if _, err := src.ReadFrames(buf); err != nil {
					b.Fatal(err)
				}
				if err := src.(audio.FrameSeeker).SeekFrame(0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRenderStereo renders 10 s of a mono tune and of synthetic tunes
// with two and three chips, panned at full width and mixed to mono. The
// speed metric is seconds of audio per second of CPU time.
func BenchmarkRenderStereo(b *testing.B) {
	const seconds, rate = 10, 48000
	tunes := []struct {
		name string
		data []byte
	}{
		{"1sid", readTune(b, "Advanced")},
		{"2sid", multiSID(2)},
		{"3sid", multiSID(3)},
	}
	for _, tune := range tunes {
		for _, width := range []float64{1, 0} {
			if tune.name == "1sid" && width == 0 {
				continue
			}
			b.Run(fmt.Sprintf("%s/width%v", tune.name, width), func(b *testing.B) {
				buf := audio.NewBuffer[int32](2, 4800)
				for b.Loop() {
					src := source(b, tune.data, rate, sid.WithDuration(time.Hour), sid.WithStereo(width))
					for n := 0; n < seconds*rate; n += 4800 {
						if _, err := src.ReadFrames(buf); err != nil {
							b.Fatal(err)
						}
					}
				}
				b.ReportMetric(float64(seconds*b.N)/b.Elapsed().Seconds(), "x-realtime")
			})
		}
	}
}
