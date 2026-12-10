package mp3_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// decodedFrames reads a stream to its end and returns the PCM frames and the
// terminal error.
func decodedFrames(t *testing.T, input io.Reader) (int, error) {
	t.Helper()
	r, err := media.NewReader[int32](t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	pcm, end := drain[int32](r, len(r.PCMFormat().Layout))
	return len(pcm[0]), end
}

// A player must keep every audio frame in front of trailing tags and padding,
// and resume after short or long gaps, or the end of a track is cut off.
func TestAllAudioSurvivesTrailingMetadataAndGaps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trailer []byte
		frames  int
		resume  bool
	}{
		{"short stream with ID3v1", id3v1(), 4, false},
		{"short stream with appended ID3v2", id3v2("tail", 32<<10), 4, false},
		{"established stream with APEv2", ape(32 << 10), 20, false},
		{"established stream with zero padding", make([]byte, 32<<10), 20, false},
		{"audio resumes after one padding byte", make([]byte, 1), 20, true},
		{"audio resumes after a short zero gap", make([]byte, 4), 20, true},
		{"audio resumes after a long zero gap", make([]byte, 32<<10), 20, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := untagged(tc.frames)
			input, frames := slices.Concat(raw, tc.trailer), tc.frames
			if tc.resume {
				input, frames = slices.Concat(input, raw), 2*frames
			}
			for _, rd := range readings {
				got, err := decodedFrames(t, rd.wrap(input))
				if err != nil && !errors.Is(err, io.EOF) || got != frames*1152 {
					t.Errorf("%s: decoded %d frames, want %d: %v", rd.name, got, frames*1152, err)
				}
			}
		})
	}
}

// An 8 kHz MPEG-2.5 stream with mixed blocks must decode to silence at its
// own rate, not be rejected or resampled.
func TestEightKilohertzMixedBlocksDecodeToSilence(t *testing.T) {
	frame := make([]byte, 72)
	copy(frame, "\xff\xe3\x18\xc0")
	frame[4+5], frame[4+6] = 0x01, 0xa0
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(bytes.Repeat(frame, 3)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if f := r.PCMFormat(); f.RateHz != 8000 || len(f.Layout) != 1 {
		t.Fatalf("format = %+v, want 8 kHz mono", f)
	}
	pcm, end := drain[int32](r, 1)
	if end == nil || !errors.Is(end, io.EOF) || len(pcm[0]) != 3*576 {
		t.Fatalf("decoded %d samples, want %d: %v", len(pcm[0]), 3*576, end)
	}
	for i, s := range pcm[0] {
		if s != 0 {
			t.Fatalf("sample %d = %d, want silence", i, s)
		}
	}
}

// A source that fails after its last byte must not cost the frames already
// read.
func TestSourceFailureKeepsCompleteFrames(t *testing.T) {
	failure := errors.New("source lost")
	input := untagged(200)
	got, err := decodedFrames(t, &failingTail{data: input, err: failure})
	if !errors.Is(err, failure) || got != 200*1152 {
		t.Fatalf("decoded %d frames, want %d before the failure: %v", got, 200*1152, err)
	}
}

type failingTail struct {
	data []byte
	err  error
}

func (f *failingTail) Read(p []byte) (int, error) {
	n := copy(p, f.data)
	f.data = f.data[n:]
	if len(f.data) == 0 {
		return n, f.err
	}
	return n, nil
}
