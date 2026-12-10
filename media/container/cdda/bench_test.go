package cdda_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/cdda"
)

// The benchmarks decode one minute of a BIN/CUE image to int32 PCM, once
// with the demuxer and the PCM codec.

func benchDisc(b *testing.B) (path string, frames int64) {
	b.Helper()
	dir := b.TempDir()
	const sectors = 60 * 75
	data := make([]byte, sectors*2352)
	for i := range data {
		data[i] = byte(i * 7)
	}
	if err := os.WriteFile(filepath.Join(dir, "disc.bin"), data, 0o600); err != nil {
		b.Fatal(err)
	}
	path = filepath.Join(dir, "disc.cue")
	if err := os.WriteFile(path, []byte("FILE disc.bin BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	return path, sectors * 588
}

func BenchmarkDecode(b *testing.B) {
	path, frames := benchDisc(b)
	b.Run("new", func(b *testing.B) {
		codec, _ := media.LookupCodec(cdda.CodecPCM)
		b.SetBytes(frames * 4)
		b.ReportAllocs()
		for b.Loop() {
			f, err := os.Open(path)
			if err != nil {
				b.Fatal(err)
			}
			d, err := cdda.Container{}.NewDemuxer(b.Context(), media.Input{Reader: f, Size: -1}, media.DemuxOptions{})
			if err != nil {
				b.Fatal(err)
			}
			dec, err := codec.(media.DecodeCodec).NewDecoder(b.Context(), d.Streams()[0])
			if err != nil {
				b.Fatal(err)
			}
			var total int64
			emit := func(blk audio.Block) error { total += int64(blk.Frames()); return nil }
			for {
				p, err := d.ReadPacket()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				if err := dec.Decode(p, emit); err != nil {
					b.Fatal(err)
				}
			}
			if total != frames {
				b.Fatalf("%d frames", total)
			}
			_ = dec.Close()
			_ = d.Close()
			_ = f.Close()
		}
	})
}
