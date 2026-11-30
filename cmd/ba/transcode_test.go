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

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

func TestTranscodeWritesAndDecodesNewTargets(t *testing.T) {
	tests := []struct {
		name, ext, format, magic, marker, codecName string
		rate                                        int
	}{
		{name: "native FLAC", ext: ".FLAC", magic: "fLaC", codecName: codec.CodecFLAC, rate: 44100},
		{name: "Ogg FLAC", ext: ".ogg", format: "ogg-flac", magic: "OggS", codecName: codec.CodecFLAC, rate: 44100},
		{name: "Ogg Opus", ext: ".opus", magic: "OggS", codecName: codec.CodecOpus, rate: 48000},
		{name: "Opus with .ogg", ext: ".ogg", format: "opus", magic: "OggS", codecName: codec.CodecOpus, rate: 48000},
		{name: "RF64", ext: ".rf64", magic: "RF64", rate: 44100},
		{name: "BW64", ext: ".bw64", magic: "BW64", rate: 44100},
		{name: "AIFF-C", ext: ".aifc", magic: "FORM", marker: "NONE", rate: 44100},
		{name: "AIFF-C IMA4", ext: ".aifc", format: "aifc-ima4", magic: "FORM", marker: "ima4", rate: 44100},
		{name: "AIFF-C float64", ext: ".aifc", format: "aifc-float64", magic: "FORM", marker: "fl64", rate: 44100},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "output"+test.ext)
			args := []string{"ba", "transcode", taggedMP3, path}
			if test.format != "" {
				args = append(args, "--format", test.format)
			}
			if err := newCommand(io.Discard, io.Discard).Run(t.Context(), args); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasPrefix(data, []byte(test.magic)) {
				t.Fatalf("output header = %q, want %q", data[:min(4, len(data))], test.magic)
			}
			if test.marker != "" && !bytes.Contains(data[:min(len(data), 64)], []byte(test.marker)) {
				t.Fatalf("missing %q in output header", test.marker)
			}
			input := bytes.NewReader(data)
			if test.codecName != "" {
				if got := codec.ReadSourceFormat(input).Codec; got != test.codecName {
					t.Fatalf("encoded codec = %q, want %q", got, test.codecName)
				}
			}
			decoder, err := audio.NewDecoder[float64](t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if got := decoder.PCMFormat().RateHz; got != test.rate {
				t.Errorf("decoded sample rate = %d, want %d", got, test.rate)
			}
			if title := decoder.Metadata().Title(); title != "Waveform test" {
				t.Errorf("output title = %q", title)
			}
			block, err := decoder.NextBlock()
			if err != nil || block.Frames() == 0 {
				t.Fatalf("decode first output block: %d frames, %v", block.Frames(), err)
			}
		})
	}
}

func TestOggInferenceRequiresAnAvailableDefaultOrAnExplicitEncoder(t *testing.T) {
	tests := []struct {
		ext  string
		hint string
	}{
		{ext: ".ogg", hint: "Ogg Vorbis"},
		{ext: ".oga", hint: "ogg-flac, opus"},
	}
	for _, test := range tests {
		t.Run(test.ext, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output"+test.ext)
			err := newCommand(io.Discard, io.Discard).Run(t.Context(), []string{"ba", "transcode", taggedMP3, output})
			var usage cli.ExitCoder
			if !errors.As(err, &usage) || usage.ExitCode() != 2 || !strings.Contains(err.Error(), test.hint) {
				t.Fatalf("transcode without --format returned %v, want a usage error mentioning %q", err, test.hint)
			}
			if _, err := os.Stat(output); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unexpected output after failed inference: %v", err)
			}
		})
	}
}
