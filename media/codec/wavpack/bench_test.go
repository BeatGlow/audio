package wavpack_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func BenchmarkDecodePCM(b *testing.B) {
	for _, fixture := range pcmFixtures(b) {
		b.Run(fixture.Name, func(b *testing.B) {
			if fixture.Floating {
				benchmarkPCM[float32](b, fixture)
			} else {
				benchmarkPCM[int32](b, fixture)
			}
		})
	}
}

func benchmarkPCM[T audio.Sample](b *testing.B, fixture pcmFixture) {
	b.Helper()
	b.ReportAllocs()
	b.SetBytes(int64(fixtureFrames * len(fixture.Layout) * 4))
	ctx := b.Context()
	for b.Loop() {
		var options []media.ReaderOption
		if len(fixture.Correction) != 0 {
			options = correctionOption(fixture.Correction)
		}
		reader, err := media.NewReader[T](ctx, bytes.NewReader(fixture.Main), options...)
		if err != nil {
			b.Fatal(err)
		}
		frames := 0
		for {
			block, err := reader.NextBlock()
			frames += block.Frames()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				b.Fatal(err)
			}
		}
		if frames != fixtureFrames {
			b.Fatalf("decoded %d frames, want %d", frames, fixtureFrames)
		}
		if err := reader.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
