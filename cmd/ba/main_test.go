package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const taggedMP3 = "../../testdata/mp3-gapless-mono-44100.mp3"

func TestInfoReportsUntitledProTrackerMODCodec(t *testing.T) {
	const fixture = "../../internal/test/sequencer/module-replay/testdata/ode-to-joy.mod"
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	clear(data[:20])
	copy(data[1080:1084], "M!K!")
	path := filepath.Join(t.TempDir(), "untitled.mod")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := newCommand(&output, io.Discard).Run(t.Context(), []string{"ba", "info", "--json", path}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Sequencer string `json:"sequencer"`
		Streams   []struct {
			SampleRateHz int      `json:"sample_rate_hz"`
			Layout       []string `json:"channel_layout"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Sequencer != "MOD" || len(got.Streams) != 1 || got.Streams[0].SampleRateHz != 48000 ||
		!slices.Equal(got.Streams[0].Layout, []string{"FL", "FR"}) {
		t.Fatalf("incorrect MOD info:\n%s", output.Bytes())
	}
}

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
	want := "Container:  mp3\n" +
		"Stream 0:   mp3, 44100 Hz, 1 channel (mono), 185ms\n\n" +
		"Title:      Waveform test\n"
	if explicit.String() != want {
		t.Errorf("info output:\n%s\nwant:\n%s", explicit.String(), want)
	}
}

func TestHelpShowsStructuredOutputFlagsOnlyOnInfo(t *testing.T) {
	var root, info strings.Builder
	if err := newCommand(&root, io.Discard).Run(t.Context(), []string{"ba"}); err != nil {
		t.Fatal(err)
	}
	if err := newCommand(&info, io.Discard).Run(t.Context(), []string{"ba", "info", "--help"}); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--json", "--yaml"} {
		if strings.Contains(root.String(), flag) {
			t.Errorf("top-level help lists %s", flag)
		}
	}
	for _, flags := range []string{"--json, -j", "--yaml, -y"} {
		if !strings.Contains(info.String(), flags) {
			t.Errorf("info help is missing %s", flags)
		}
	}
}

func TestInfoMachineOutputPreservesRepeatedAndCustomTags(t *testing.T) {
	file := mp3WithCustomTags(t)
	tests := []struct {
		name      string
		args      []string
		unmarshal func([]byte, any) error
	}{
		{name: "JSON via info", args: []string{"ba", "info", "-j", file}, unmarshal: json.Unmarshal},
		{name: "YAML via info", args: []string{"ba", "info", "-y", file}, unmarshal: yaml.Unmarshal},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			if err := newCommand(&output, io.Discard).Run(t.Context(), test.args); err != nil {
				t.Fatal(err)
			}
			var got struct {
				Container string `json:"container" yaml:"container"`
				Streams   []struct {
					Codec        string   `json:"codec" yaml:"codec"`
					SampleRateHz int      `json:"sample_rate_hz" yaml:"sample_rate_hz"`
					Layout       []string `json:"channel_layout" yaml:"channel_layout"`
				} `json:"streams" yaml:"streams"`
				Metadata []struct {
					Key       string   `json:"key" yaml:"key"`
					Namespace string   `json:"namespace" yaml:"namespace"`
					Name      string   `json:"name" yaml:"name"`
					Qualifier string   `json:"qualifier" yaml:"qualifier"`
					Values    []string `json:"values" yaml:"values"`
				} `json:"metadata" yaml:"metadata"`
			}
			if err := test.unmarshal(output.Bytes(), &got); err != nil {
				t.Fatalf("parse machine output: %v\n%s", err, output.String())
			}
			if len(got.Streams) != 1 || got.Streams[0].Codec != "mp3" || got.Streams[0].SampleRateHz != 44100 ||
				!slices.Equal(got.Streams[0].Layout, []string{"FL", "FR"}) {
				t.Errorf("unexpected codec information:\n%s", output.String())
			}
			if len(got.Metadata) != 2 {
				t.Fatalf("expected two metadata fields:\n%s", output.String())
			}
			artists, custom := got.Metadata[0], got.Metadata[1]
			if artists.Key != "artist" || !slices.Equal(artists.Values, []string{"Ada", "Mila"}) {
				t.Errorf("artists = %+v", artists)
			}
			if custom.Key != "" || custom.Namespace != "id3" || custom.Name != "TXXX" ||
				custom.Qualifier != "Catalog" || !slices.Equal(custom.Values, []string{"BX-42"}) {
				t.Errorf("custom tag = %+v", custom)
			}
		})
	}
}

func mp3WithCustomTags(t *testing.T) string {
	t.Helper()
	song, err := os.ReadFile("../../testdata/mp3-left-44100.mp3")
	if err != nil {
		t.Fatal(err)
	}

	// ID3v2.4 with two artist values and a user-defined text frame.
	frames := []byte("TPE1\x00\x00\x00\x09\x00\x00\x03Ada\x00Mila" +
		"TXXX\x00\x00\x00\x0e\x00\x00\x03Catalog\x00BX-42")
	header := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(len(frames))}
	path := filepath.Join(t.TempDir(), "tags.mp3")
	if err := os.WriteFile(path, slices.Concat(header, frames, song), 0600); err != nil {
		t.Fatal(err)
	}
	return path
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

// mp3-left-44100.mp3 has no Xing tag: 13 frames of 128 kbit/s at 44100 Hz,
// 1152 samples each (ISO/IEC 11172-3 2.4.2.3), 339.59 ms. Probe estimates the
// length from the size and the bitrate, and info marks it as an estimate.
func TestInfoMarksEstimatedMP3Length(t *testing.T) {
	const fixture = "../../testdata/mp3-left-44100.mp3"
	var text, structured bytes.Buffer
	if err := newCommand(&text, io.Discard).Run(t.Context(), []string{"ba", "info", fixture}); err != nil {
		t.Fatal(err)
	}
	if want := "Stream 0:   mp3, 44100 Hz, 2 channels (stereo), about 339ms\n"; !strings.Contains(text.String(), want) {
		t.Errorf("info output:\n%s\nwant a line %q", text.String(), want)
	}
	if err := newCommand(&structured, io.Discard).Run(t.Context(), []string{"ba", "info", "--json", fixture}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Streams []struct {
			DurationMS        int64 `json:"duration_ms"`
			DurationEstimated bool  `json:"duration_estimated"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(structured.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Streams) != 1 || got.Streams[0].DurationMS != 339 || !got.Streams[0].DurationEstimated {
		t.Fatalf("incorrect MP3 info:\n%s", structured.Bytes())
	}
}
