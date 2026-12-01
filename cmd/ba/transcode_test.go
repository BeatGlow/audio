package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	alacHeader "github.com/BeatGlow/audio/codec/alac/header"
	flacHeader "github.com/BeatGlow/audio/codec/flac/header"
	mp3Header "github.com/BeatGlow/audio/codec/mp3/header"
	opusHeader "github.com/BeatGlow/audio/codec/opus/header"
	vorbisHeader "github.com/BeatGlow/audio/codec/vorbis/header"
	"github.com/BeatGlow/audio/codec/wave"
	waveHeader "github.com/BeatGlow/audio/codec/wave/header"
)

var registerTestEncoder = sync.OnceFunc(func() {
	audio.Register(audio.Registration{
		Name:        "test-wave",
		OpenEncoder: (wave.PCM{Container: wave.RIFF}).OpenEncoder,
		Extensions:  []string{".test-wave"},
	})
})

func TestTranscodeWritesAndDecodesNewTargets(t *testing.T) {
	registerTestEncoder()
	tests := []struct {
		name, ext, format, magic, marker, codecName string
		rate                                        int
	}{
		{name: "native FLAC", ext: ".FLAC", magic: "fLaC", codecName: flacHeader.Identifier, rate: 44100},
		{name: "ALAC from M4A extension", ext: ".M4A", marker: "ftypM4A ", codecName: alacHeader.Identifier, rate: 44100},
		{name: "ALAC from MP4 extension", ext: ".mp4", marker: "ftypM4A ", codecName: alacHeader.Identifier, rate: 44100},
		{name: "ALAC explicit", ext: ".audio", format: "alac", marker: "ftypM4A ", codecName: alacHeader.Identifier, rate: 44100},
		{name: "AAC-LC from ADTS extension", ext: ".AAC", magic: "ID3", codecName: adts.Identifier, rate: 44100},
		{name: "AAC-LC in MP4 explicit", ext: ".m4a", format: "aac-mp4", marker: "ftypM4A ", codecName: adts.Identifier, rate: 44100},
		{name: "MP3", ext: ".MP3", magic: "ID3", codecName: mp3Header.Identifier, rate: 44100},
		{name: "Ogg Vorbis default", ext: ".OGG", magic: "OggS", codecName: vorbisHeader.Identifier, rate: 44100},
		{name: "Ogg Vorbis explicit", ext: ".audio", format: "ogg-vorbis", magic: "OggS", codecName: vorbisHeader.Identifier, rate: 44100},
		{name: "Ogg FLAC", ext: ".ogg", format: "ogg-flac", magic: "OggS", codecName: flacHeader.Identifier, rate: 44100},
		{name: "Ogg FLAC with .oga", ext: ".oga", format: "ogg-flac", magic: "OggS", codecName: flacHeader.Identifier, rate: 44100},
		{name: "Ogg Opus", ext: ".opus", magic: "OggS", codecName: opusHeader.Identifier, rate: 48000},
		{name: "Opus with .ogg", ext: ".ogg", format: "opus", magic: "OggS", codecName: opusHeader.Identifier, rate: 48000},
		{name: "Matroska PCM from MKA extension", ext: ".MKA", magic: "\x1a\x45\xdf\xa3", codecName: waveHeader.Identifier, rate: 44100},
		{name: "Matroska PCM float64", ext: ".mka", format: "matroska-float64", codecName: waveHeader.Identifier, rate: 44100},
		{name: "Matroska FLAC", ext: ".mka", format: "matroska-flac", codecName: flacHeader.Identifier, rate: 44100},
		{name: "Matroska AAC-LC", ext: ".mka", format: "matroska-aac", codecName: adts.Identifier, rate: 44100},
		{name: "Matroska Opus", ext: ".mka", format: "matroska-opus", codecName: opusHeader.Identifier, rate: 48000},
		{name: "Matroska Vorbis", ext: ".mka", format: "matroska-vorbis", codecName: vorbisHeader.Identifier, rate: 44100},
		{name: "WebM Opus from extension", ext: ".WEBM", magic: "\x1a\x45\xdf\xa3", marker: "webm", codecName: opusHeader.Identifier, rate: 48000},
		{name: "WebM Vorbis", ext: ".webm", format: "webm-vorbis", marker: "webm", codecName: vorbisHeader.Identifier, rate: 44100},
		{name: "WAVE A-law", ext: ".wav", format: "wav-alaw", magic: "RIFF", codecName: waveHeader.ALawIdentifier, rate: 44100},
		{name: "WAVE mu-law", ext: ".wav", format: "wav-mulaw", magic: "RIFF", codecName: waveHeader.MuLawIdentifier, rate: 44100},
		{name: "RF64", ext: ".rf64", magic: "RF64", rate: 44100},
		{name: "BW64", ext: ".bw64", magic: "BW64", rate: 44100},
		{name: "AIFF-C", ext: ".aifc", magic: "FORM", marker: "NONE", rate: 44100},
		{name: "AIFF-C IMA4", ext: ".aifc", format: "aifc-ima4", magic: "FORM", marker: "ima4", rate: 44100},
		{name: "AIFF-C float64", ext: ".aifc", format: "aifc-float64", magic: "FORM", marker: "fl64", rate: 44100},
		{name: "registered encoder inferred from suffix", ext: ".test-wave", magic: "RIFF", rate: 44100},
		{name: "registered encoder selected by name", ext: ".audio", format: "TEST-WAVE", magic: "RIFF", rate: 44100},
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
				if got, _ := audio.ReadSourceFormat(input); got != test.codecName {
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

func TestOgaInferenceRequiresAnExplicitEncoder(t *testing.T) {
	output := filepath.Join(t.TempDir(), "output.oga")
	err := newCommand(io.Discard, io.Discard).Run(t.Context(), []string{"ba", "transcode", taggedMP3, output})
	var usage cli.ExitCoder
	if !errors.As(err, &usage) || usage.ExitCode() != 2 || !strings.Contains(err.Error(), "ogg-flac, opus, vorbis") {
		t.Fatalf("transcode without --format returned %v, want a usage error listing the Ogg codecs", err)
	}
	if _, err := os.Stat(output); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected output after failed inference: %v", err)
	}
}

func TestTranscodeReadsAPEFromStandardInput(t *testing.T) {
	data, err := os.ReadFile("../../testdata/ape/normal16-seek.b64")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "converted.flac")
	cmd := newCommand(io.Discard, io.Discard)
	cmd.Reader = bytes.NewReader(stream)
	if err := cmd.Run(t.Context(), []string{"ba", "transcode", "-", output}); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if gotCodec, gotRate := audio.ReadSourceFormat(file); gotCodec != flacHeader.Identifier {
		t.Fatalf("output format = %q at %d Hz, want FLAC", gotCodec, gotRate)
	}
	decoder, err := audio.NewDecoder[int32](t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if title := decoder.Metadata().Title(); title != "APE fixture" {
		t.Fatalf("title = %q, want APE fixture", title)
	}
}
