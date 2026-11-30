package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const taggedMP3 = "../../testdata/mp3-gapless-mono-44100.mp3"

func TestFilenameShorthandPrintsSameCodecAndMetadataAsInfo(t *testing.T) {
	var explicit, shorthand strings.Builder
	if err := newCommand(&explicit, io.Discard).Run(t.Context(), []string{"ba", "info", taggedMP3}); err != nil {
		t.Fatal(err)
	}
	if err := newCommand(&shorthand, io.Discard).Run(t.Context(), []string{"ba", taggedMP3}); err != nil {
		t.Fatal(err)
	}
	if explicit.String() != shorthand.String() {
		t.Fatalf("shorthand output = %q, info output = %q", shorthand.String(), explicit.String())
	}
	for _, text := range []string{"Codec: MP3", "44100 Hz", "Waveform test"} {
		if !strings.Contains(explicit.String(), text) {
			t.Errorf("info output = %q, missing %q", explicit.String(), text)
		}
	}
}

func TestTranscodeUsesExtensionOrExplicitFormatWithoutOverwriting(t *testing.T) {
	tests := []struct {
		name, filename, format, magic string
	}{
		{name: "infer WAVE", filename: "output.WAV", magic: "RIFF"},
		{name: "override WAVE with AIFF", filename: "output.wav", format: "aiff", magic: "FORM"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), test.filename)
			args := []string{"ba", "transcode", taggedMP3, output}
			if test.format != "" {
				args = append(args, "--format", test.format)
			}
			if err := newCommand(io.Discard, io.Discard).Run(t.Context(), args); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasPrefix(data, []byte(test.magic)) {
				t.Fatalf("output header = %q, want %q", data[:min(4, len(data))], test.magic)
			}

			err = newCommand(io.Discard, io.Discard).Run(t.Context(), args)
			if !errors.Is(err, fs.ErrExist) {
				t.Fatalf("error for an existing output = %v, want %v", err, fs.ErrExist)
			}
			retained, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, retained) {
				t.Fatal("previous output changed")
			}
		})
	}
}
