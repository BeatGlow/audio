package synth_test

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	_ "github.com/BeatGlow/audio/media/codec/pcm"
	_ "github.com/BeatGlow/audio/media/container/wave"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

func TestLoadPCMInstrumentReleasesFileAndKeepsDecodedSamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clip.wav")
	data := make([]byte, 50)
	le := binary.LittleEndian
	copy(data, "RIFF")
	le.PutUint32(data[4:], 42)
	copy(data[8:], "WAVEfmt ")
	le.PutUint32(data[16:], 16)
	le.PutUint16(data[20:], 1)
	le.PutUint16(data[22:], 1)
	le.PutUint32(data[24:], 8000)
	le.PutUint32(data[28:], 16000)
	le.PutUint16(data[32:], 2)
	le.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	le.PutUint32(data[40:], 6)
	le.PutUint16(data[44:], 8192)
	le.PutUint16(data[46:], 16384)
	le.PutUint16(data[48:], 32768)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	instrument, err := synth.LoadPCMInstrument[float32](t.Context(), path, synth.PCMFileOptions{
		RootHz: 220,
		Loop: &synth.SampleLoop{
			StartFrame: 1,
			EndFrame:   3,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	voice, err := instrument.NewVoice(testClipFormat(8000))
	if err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, voice, synth.TriggerAt(0, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 220,
	}, 1, 0))
	got := make([]float32, 5)
	n, err := voice.ReadFrames(audio.Buffer[float32]{got})
	if n != 5 || err != nil || !slices.Equal(got, []float32{.25, .5, -1, .5, -1}) {
		t.Fatalf("decoded %v and read %d frames with %v", got, n, err)
	}
}

func TestLoadPCMInstrumentRejectsNilContextBeforeOpeningInput(t *testing.T) {
	var ctx context.Context
	if _, err := synth.LoadPCMInstrument[float32](ctx, "clip.wav", synth.PCMFileOptions{}); !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context returned %v", err)
	}
}
