package codec_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio"
)

func TestOpenReportsTheCodecOnInvalidFLAC(t *testing.T) {
	data := make([]byte, 42)
	copy(data, "fLaC")
	for _, input := range []struct {
		name   string
		reader io.Reader
	}{
		{"file", bytes.NewReader(data)},
		{"stream", bytes.NewBuffer(data)},
	} {
		t.Run(input.name, func(t *testing.T) {
			_, err := audio.NewDecoder[int32](t.Context(), input.reader)
			if err == nil || !strings.HasPrefix(err.Error(), "codec: open FLAC: ") {
				t.Fatalf("opening invalid FLAC returned %v", err)
			}
		})
	}
}

func TestOpenReportsTheCodecOnTruncatedFLAC(t *testing.T) {
	data := make([]byte, 12)
	copy(data, "fLaC")
	_, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.HasPrefix(err.Error(), "codec: open FLAC: ") {
		t.Fatalf("opening truncated FLAC returned %v", err)
	}
}

func TestOpenHonorsTheBackingSampleRate(t *testing.T) {
	mp3, err := os.ReadFile("../testdata/mp3-left-44100.mp3")
	if err != nil {
		t.Fatal(err)
	}
	d, err := audio.NewDecoder[float32](
		t.Context(),
		bytes.NewReader(mp3),
		audio.WithSampleRate(44100),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = audio.NewDecoder[float32](t.Context(), bytes.NewReader(mp3), audio.WithSampleRate(48000))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if got := d.PCMFormat().RateHz; got != 48000 {
		t.Fatalf("requested 48000 Hz, decoder reports %d", got)
	}
}
