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
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio/media"
)

func TestTranscodeWritesAndDecodesTargets(t *testing.T) {
	tests := []struct {
		name, ext, format, magic, marker, container string
		codec                                       media.CodecID
		rate                                        int
	}{
		{name: "native FLAC", ext: ".FLAC", magic: "fLaC", container: "flac", codec: "flac", rate: 44100},
		{name: "TTA from extension", ext: ".TTA", magic: "ID3", container: "tta", codec: "tta", rate: 44100},
		{name: "ALAC from M4A extension", ext: ".M4A", marker: "ftypM4A ", container: "mp4", codec: "alac", rate: 44100},
		{name: "ALAC from MP4 extension", ext: ".mp4", marker: "ftypM4A ", container: "mp4", codec: "alac", rate: 44100},
		{name: "ALAC with short name", ext: ".audio", format: "m4a", marker: "ftypM4A ", container: "mp4", codec: "alac", rate: 44100},
		{name: "AAC-LC from ADTS extension", ext: ".AAC", magic: "ID3", container: "adts", codec: "aac", rate: 44100},
		{name: "AAC-LC in MP4", ext: ".m4a", format: "mp4/aac", marker: "ftypM4A ", container: "mp4", codec: "aac", rate: 44100},
		{name: "MP3", ext: ".MP3", magic: "ID3", container: "mp3", codec: "mp3", rate: 44100},
		{name: "Ogg Vorbis default", ext: ".OGG", magic: "OggS", container: "ogg", codec: "vorbis", rate: 44100},
		{name: "Ogg Vorbis explicit", ext: ".audio", format: "ogg/vorbis", magic: "OggS", container: "ogg", codec: "vorbis", rate: 44100},
		{name: "Ogg FLAC", ext: ".ogg", format: "ogg/flac", magic: "OggS", container: "ogg", codec: "flac", rate: 44100},
		{name: "Ogg FLAC with .oga", ext: ".oga", format: "ogg/flac", magic: "OggS", container: "ogg", codec: "flac", rate: 44100},
		{name: "Ogg Opus from extension", ext: ".opus", magic: "OggS", container: "ogg", codec: "opus", rate: 48000},
		{name: "Opus with .ogg", ext: ".ogg", format: "opus", magic: "OggS", container: "ogg", codec: "opus", rate: 48000},
		{name: "Matroska PCM from MKA extension", ext: ".MKA", magic: "\x1a\x45\xdf\xa3", container: "matroska", codec: "pcm-f32le", rate: 44100},
		{name: "Matroska PCM float64", ext: ".mka", format: "matroska/pcm-f64le", container: "matroska", codec: "pcm-f64le", rate: 44100},
		{name: "Matroska FLAC", ext: ".mka", format: "matroska/flac", container: "matroska", codec: "flac", rate: 44100},
		{name: "Matroska TTA", ext: ".mka", format: "matroska/tta", container: "matroska", codec: "tta", rate: 44100},
		{name: "Matroska AAC-LC", ext: ".mka", format: "matroska/aac", container: "matroska", codec: "aac", rate: 44100},
		{name: "Matroska Opus", ext: ".mka", format: "matroska/opus", container: "matroska", codec: "opus", rate: 48000},
		{name: "Matroska Vorbis", ext: ".mka", format: "matroska/vorbis", container: "matroska", codec: "vorbis", rate: 44100},
		{name: "WebM Opus from extension", ext: ".WEBM", magic: "\x1a\x45\xdf\xa3", marker: "webm", container: "matroska", codec: "opus", rate: 48000},
		{name: "WebM Vorbis", ext: ".webm", format: "webm/vorbis", marker: "webm", container: "matroska", codec: "vorbis", rate: 44100},
		{name: "WAVE A-law", ext: ".wav", format: "wave/alaw", magic: "RIFF", container: "wave", codec: "alaw", rate: 44100},
		{name: "WAVE mu-law", ext: ".wav", format: "wave/mulaw", magic: "RIFF", container: "wave", codec: "mulaw", rate: 44100},
		{name: "WAVE unsigned 8-bit", ext: ".wav", format: "wave/pcm-u8", magic: "RIFF", container: "wave", codec: "pcm-u8", rate: 44100},
		{name: "WAVE float32", ext: ".wav", format: "wav/pcm-f32le", magic: "RIFF", container: "wave", codec: "pcm-f32le", rate: 44100},
		{name: "RF64", ext: ".rf64", magic: "RF64", container: "wave", codec: "pcm-f32le", rate: 44100},
		{name: "BW64", ext: ".bw64", magic: "BW64", container: "wave", codec: "pcm-f32le", rate: 44100},
		{name: "AIFF", ext: ".aiff", magic: "FORM", marker: "AIFF", container: "aiff", codec: "pcm-s24be", rate: 44100},
		{name: "AIFF-C", ext: ".aifc", magic: "FORM", marker: "fl32", container: "aiff", codec: "pcm-f32be", rate: 44100},
		{name: "AIFF-C IMA4", ext: ".aifc", format: "aifc/ima4", magic: "FORM", marker: "ima4", container: "aiff", codec: "ima4", rate: 44100},
		{name: "AIFF-C float64", ext: ".aifc", format: "aifc/pcm-f64be", magic: "FORM", marker: "fl64", container: "aiff", codec: "pcm-f64be", rate: 44100},
		{name: "AIFF-C twos", ext: ".aifc", format: "aifc-twos", magic: "FORM", marker: "twos", container: "aiff", codec: "pcm-s16be", rate: 44100},
		{name: "CAF ALAC from extension", ext: ".caf", magic: "caff", container: "caf", codec: "alac", rate: 44100},
		{name: "CAF ALAC with short name", ext: ".audio", format: "caff", magic: "caff", container: "caf", codec: "alac", rate: 44100},
		{name: "CAF PCM", ext: ".caf", format: "caf/pcm-s24le", magic: "caff", container: "caf", codec: "pcm-s24le", rate: 44100},
		{name: "CAF big-endian float32", ext: ".caf", format: "caf/pcm-f32be", magic: "caff", container: "caf", codec: "pcm-f32be", rate: 44100},
		{name: "CAF A-law", ext: ".caf", format: "caf/alaw", magic: "caff", container: "caf", codec: "alaw", rate: 44100},
		{name: "DSF", ext: ".dsf", magic: "DSD ", container: "dsf", codec: "dsd", rate: 2822400},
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
			info, err := media.Probe(t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if info.Container != test.container || len(info.Streams) != 1 || info.Streams[0].Codec != test.codec {
				t.Fatalf("probe = %s with %+v, want %s with %s", info.Container, info.Streams, test.container, test.codec)
			}
			reader, err := media.NewReader[float64](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reader.Close() })
			if test.codec != "dsd" {
				if got := reader.PCMFormat().RateHz; got != test.rate {
					t.Errorf("decoded sample rate = %d, want %d", got, test.rate)
				}
			}
			if title := reader.Metadata().Title(); title != "Waveform test" && test.codec != "dsd" {
				t.Errorf("output title = %q", title)
			}
			block, err := reader.NextBlock()
			if err != nil || block.Frames() == 0 {
				t.Fatalf("decode first output block: %d frames, %v", block.Frames(), err)
			}
		})
	}
}

func TestTranscodeAppliesCodecOptions(t *testing.T) {
	tests := []struct {
		name  string
		flags []string
		ext   string
	}{
		{name: "DSD128", flags: []string{"--dsd-rate", "128"}, ext: ".dsf"},
		{name: "AAC bitrate", flags: []string{"--bitrate", "64"}, ext: ".aac"},
		{name: "MP3 bitrate", flags: []string{"--bitrate", "128"}, ext: ".mp3"},
		{name: "Vorbis quality", flags: []string{"--quality", "5"}, ext: ".ogg"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "output"+test.ext)
			args := append([]string{"ba", "transcode", taggedMP3, path}, test.flags...)
			if err := newCommand(io.Discard, io.Discard).Run(t.Context(), args); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			info, err := media.Probe(t.Context(), file)
			if err != nil {
				t.Fatal(err)
			}
			if test.ext == ".dsf" && (info.Streams[0].DSD == nil || info.Streams[0].DSD.RateHz != 44100*128) {
				t.Errorf("DSD stream = %+v", info.Streams[0].DSD)
			}
		})
	}

	path := filepath.Join(t.TempDir(), "output.flac")
	err := newCommand(io.Discard, io.Discard).Run(t.Context(), []string{"ba", "transcode", taggedMP3, path, "--bitrate", "64"})
	var usage cli.ExitCoder
	if !errors.As(err, &usage) || usage.ExitCode() != 2 {
		t.Fatalf("--bitrate for FLAC returned %v, want a usage error", err)
	}
}

func TestTranscodeRejectsUnknownAndMismatchedFormats(t *testing.T) {
	for _, format := range []string{"nonsense", "flac/opus", "mp3/nonsense", "dsf/pcm-s16le"} {
		path := filepath.Join(t.TempDir(), "output.bin")
		err := newCommand(io.Discard, io.Discard).Run(t.Context(), []string{"ba", "transcode", taggedMP3, path, "--format", format})
		var usage cli.ExitCoder
		if !errors.As(err, &usage) || usage.ExitCode() != 2 {
			t.Errorf("--format %s returned %v, want a usage error", format, err)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("--format %s left an output: %v", format, err)
		}
	}
}

func TestTranscodeFormatHelpListsTheRegistry(t *testing.T) {
	var help strings.Builder
	if err := newCommand(&help, io.Discard).Run(t.Context(), []string{"ba", "transcode", "--help"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"matroska:", "webm:", "mp4:", "ogg:", "pcm-s16le", "ima4", "container[/codec]"} {
		if !strings.Contains(help.String(), name) {
			t.Errorf("transcode help does not mention %q", name)
		}
	}
}

func TestOgaInferenceDefaultsToVorbis(t *testing.T) {
	output := filepath.Join(t.TempDir(), "output.oga")
	if err := newCommand(io.Discard, io.Discard).Run(t.Context(), []string{"ba", "transcode", taggedMP3, output}); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	info, err := media.Probe(t.Context(), file)
	if err != nil || info.Container != "ogg" || info.Streams[0].Codec != "vorbis" {
		t.Fatalf("probe = %+v, %v; want Vorbis in Ogg", info, err)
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
	if info, err := media.Probe(t.Context(), file); err != nil || info.Container != "flac" {
		t.Fatalf("output format = %+v, %v; want FLAC", info, err)
	}
	decoder, err := media.NewReader[int32](t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if title := decoder.Metadata().Title(); title != "APE fixture" {
		t.Fatalf("title = %q, want APE fixture", title)
	}
}
