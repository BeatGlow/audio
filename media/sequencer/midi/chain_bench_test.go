package midi_test

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer/midi"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/sf2"
)

// BenchmarkChain renders 30 seconds of a dense four channel song through the
// whole chain: SMF parsing, scheduling, the synthesizer and conversion to
// int32. The OPL case uses the built-in bank; the SoundFont case needs a
// General MIDI SoundFont at $BEATGLOW_BENCH_SF2 and is skipped without it.
func BenchmarkChain(b *testing.B) {
	song := buildDense(30)
	cases := []struct {
		name string
		bank func(b *testing.B) synth.Bank
	}{
		{"opl", func(*testing.B) synth.Bank { return synth.DefaultBank() }},
		{"sf2", func(b *testing.B) synth.Bank {
			path := os.Getenv("BEATGLOW_BENCH_SF2")
			if path == "" {
				b.Skip("BEATGLOW_BENCH_SF2 is not set")
			}
			f, err := os.Open(path)
			if err != nil {
				b.Skip(err)
			}
			defer func() { _ = f.Close() }()
			w, err := sf2.Load(f)
			if err != nil {
				b.Fatal(err)
			}
			return w
		}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			const rate = 48000
			bank := tc.bank(b)
			m, err := midi.Load(bytes.NewReader(song))
			if err != nil {
				b.Fatal(err)
			}
			buf := audio.NewBuffer[int32](2, 1024)
			b.ReportAllocs()
			b.ResetTimer()
			var frames int64
			for i := 0; i < b.N; i++ {
				r, err := midi.NewReplay[int32](m, rate, midi.WithBank(bank))
				if err != nil {
					b.Fatal(err)
				}
				for {
					n, err := r.ReadFrames(buf)
					frames += int64(n)
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(frames)/rate/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}
