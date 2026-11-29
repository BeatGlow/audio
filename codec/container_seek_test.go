package codec_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
)

func TestContainerSeekReturnsPCMAtTheRequestedFrame(t *testing.T) {
	for _, tc := range []struct {
		file      string
		frames    int64
		tolerance float64
	}{
		{file: "opus-stereo.opus", frames: 15216, tolerance: 0.001},
		{file: "opus-progressive.mp4", frames: 15216, tolerance: 0.001},
		{file: "opus-fragmented.mp4", frames: 15216, tolerance: 0.001},
		{file: "flac-stereo-24.oga", frames: 13980},
	} {
		t.Run(tc.file, func(t *testing.T) {
			raw := containerFixture(t, tc.file)
			input := &seekReadCounter{Reader: bytes.NewReader(raw)}
			decoder, err := audio.NewDecoder[float32](t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			seeker, ok := decoder.(audio.FrameSeeker)
			if !ok {
				t.Fatal("seekable file did not expose audio.FrameSeeker")
			}
			counter, ok := decoder.(audio.FrameCounter)
			if !ok {
				t.Fatal("seekable file did not expose audio.FrameCounter")
			}
			sequential, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sequential.Close() })
			reference := audio.Buffer[float32]{make([]float32, tc.frames), make([]float32, tc.frames)}
			n, err := sequential.ReadFrames(reference)
			if n != int(tc.frames) || err != nil && !errors.Is(err, io.EOF) {
				t.Fatalf("sequential PCM = %d frames with %v", n, err)
			}
			beforeIndex := input.bytesRead
			if n, known := counter.FrameCount(); !known || n != tc.frames {
				t.Fatalf("FrameCount = %d, known %t, want %d", n, known, tc.frames)
			}
			if tc.file == "flac-stereo-24.oga" && input.bytesRead-beforeIndex >= len(raw)/2 {
				t.Fatalf("index read %d of %d encoded bytes", input.bytesRead-beforeIndex, len(raw))
			}
			block := audio.Buffer[float32]{make([]float32, 96), make([]float32, 96)}
			for i, frame := range []int64{tc.frames - 100, 173, tc.frames / 2, 0} {
				before := input.bytesRead
				if err := seeker.SeekFrame(frame); err != nil {
					t.Fatalf("seek to %d: %v", frame, err)
				}
				if i == 0 && tc.file == "flac-stereo-24.oga" && input.bytesRead-before >= len(raw)/2 {
					t.Fatalf("indexed seek read %d of %d encoded bytes", input.bytesRead-before, len(raw))
				}
				if err := seeker.SeekFrame(tc.frames + 1); err == nil {
					t.Fatal("seek beyond the end succeeded")
				}
				n, err := decoder.ReadFrames(block)
				if err != nil || n != block.Frames() {
					t.Fatalf("read at %d = %d frames with %v", frame, n, err)
				}
				for ch, plane := range block {
					for i, sample := range plane {
						want := reference[ch][frame+int64(i)]
						if !(math.Abs(float64(sample-want)) <= tc.tolerance) {
							t.Fatalf("seek %d frame %d channel %d = %.8f, sequential %.8f", frame, frame+int64(i), ch, sample, want)
						}
					}
				}
			}
			if err := seeker.SeekFrame(tc.frames); err != nil {
				t.Fatalf("seek to end: %v", err)
			}
			if _, err := decoder.NextBlock(); !errors.Is(err, io.EOF) {
				t.Fatalf("read at end = %v, want EOF", err)
			}
			if err := seeker.SeekFrame(0); err != nil {
				t.Fatalf("seek after EOF: %v", err)
			}
			if n, err := decoder.ReadFrames(block); err != nil || n != block.Frames() || block[0][7] != reference[0][7] {
				t.Fatalf("rewound decoder returned %d frames, error %v", n, err)
			}
		})
	}
}

type seekReadCounter struct {
	*bytes.Reader
	bytesRead int
}

func (r *seekReadCounter) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	r.bytesRead += n
	return n, err
}
