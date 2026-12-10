package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	scaleMIDI = "../../testdata/midi/scale-format0.mid"
	tonesBank = "../../testdata/sf2/tones.sf2"
)

// transcodeMIDI renders scaleMIDI to a WAVE file with args and returns its
// bytes after the "data" chunk header.
func transcodeMIDI(t *testing.T, args ...string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out.wav")
	argv := append([]string{"ba", "transcode"}, args...)
	argv = append(argv, scaleMIDI, out)
	if err := newCommand(io.Discard, io.Discard).Run(t.Context(), argv); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("data"))
	if i < 0 {
		t.Fatal("no data chunk in output")
	}
	return data[i+8:]
}

func TestTranscodeBankRendersMIDIWithSoundFont(t *testing.T) {
	def := transcodeMIDI(t)
	got := transcodeMIDI(t, "--midi-bank", tonesBank)
	if len(got) == 0 || len(bytes.Trim(got, "\x00")) == 0 {
		t.Fatalf("output with --midi-bank is silent (%d bytes)", len(got))
	}
	if bytes.Equal(got, def) {
		t.Fatal("output with --midi-bank equals the output of the default bank")
	}
}

func TestBankRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	notBank := filepath.Join(dir, "not.sf2")
	if err := os.WriteFile(notBank, []byte("not a soundfont"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing bank", []string{"transcode", "--midi-bank", filepath.Join(dir, "none.sf2"), scaleMIDI, filepath.Join(dir, "a.wav")}, "open bank"},
		{"invalid bank", []string{"transcode", "--midi-bank", notBank, scaleMIDI, filepath.Join(dir, "b.wav")}, "load bank"},
		{"non-MIDI input", []string{"transcode", "--midi-bank", tonesBank, taggedMP3, filepath.Join(dir, "c.wav")}, "--midi-bank applies to MIDI and RMI input only"},
		{"non-MIDI info", []string{"info", "--midi-bank", tonesBank, taggedMP3}, "--midi-bank applies to MIDI and RMI input only"},
		{"non-MIDI play", []string{"play", "--midi-bank", tonesBank, taggedMP3}, "--midi-bank applies to MIDI and RMI input only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := newCommand(io.Discard, io.Discard).Run(t.Context(), append([]string{"ba"}, tc.args...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "c.wav")); statErr == nil {
				t.Fatal("output was created")
			}
		})
	}
}

func TestInfoBankNamesTheSoundFont(t *testing.T) {
	var out bytes.Buffer
	if err := newCommand(&out, io.Discard).Run(t.Context(), []string{"ba", "info", "--json", "--midi-bank", tonesBank, scaleMIDI}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Sequencer string `json:"sequencer"`
		Bank      string `json:"bank"`
		Streams   []struct {
			SampleRateHz int `json:"sample_rate_hz"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Sequencer != "MIDI" || got.Bank != "BeatGlow test tones" || len(got.Streams) != 1 || got.Streams[0].SampleRateHz == 0 {
		t.Fatalf("incorrect info:\n%s", out.Bytes())
	}

	out.Reset()
	if err := newCommand(&out, io.Discard).Run(t.Context(), []string{"ba", "info", scaleMIDI}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Bank:") {
		t.Fatalf("info without --midi-bank names a bank:\n%s", out.String())
	}
}

func TestHelpDocumentsBankOnPlayTranscodeAndInfo(t *testing.T) {
	for _, name := range []string{"play", "transcode", "info"} {
		var out bytes.Buffer
		err := newCommand(&out, io.Discard).Run(t.Context(), []string{"ba", name, "--help"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "--midi-bank") {
			t.Errorf("ba %s --help does not document --midi-bank:\n%s", name, out.String())
		}
	}
}

// writeSFZBank writes a one region SFZ instrument with a looped sine sample
// into dir and returns the path of the SFZ file.
func writeSFZBank(t *testing.T, dir string) string {
	t.Helper()
	const rate = 22050
	pcm := make([]int16, rate/2)
	for i := range pcm {
		pcm[i] = int16(12000 * math.Sin(2*math.Pi*441*float64(i)/rate))
	}
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(36+2*len(pcm)))
	wav.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(&wav, binary.LittleEndian, v)
	}
	wav.WriteString("data")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(2*len(pcm)))
	_ = binary.Write(&wav, binary.LittleEndian, pcm)
	if err := os.MkdirAll(filepath.Join(dir, "samples"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "samples", "sine.wav"), wav.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sine.sfz")
	text := "<control> default_path=samples/\n<region> sample=sine.wav pitch_keycenter=69 loop_mode=loop_continuous\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBankLoadsSFZ(t *testing.T) {
	bank := writeSFZBank(t, t.TempDir())
	def := transcodeMIDI(t)
	got := transcodeMIDI(t, "--midi-bank", bank)
	if len(bytes.Trim(got, "\x00")) == 0 {
		t.Fatalf("output with an SFZ bank is silent (%d bytes)", len(got))
	}
	if bytes.Equal(got, def) {
		t.Fatal("output with an SFZ bank equals the output of the default bank")
	}

	var out bytes.Buffer
	if err := newCommand(&out, io.Discard).Run(t.Context(), []string{"ba", "info", "--json", "--midi-bank", bank, scaleMIDI}); err != nil {
		t.Fatal(err)
	}
	var info struct {
		Bank string `json:"bank"`
	}
	if err := json.Unmarshal(out.Bytes(), &info); err != nil || info.Bank != "sine" {
		t.Fatalf("info bank %q, %v:\n%s", info.Bank, err, out.Bytes())
	}

	broken := filepath.Join(t.TempDir(), "broken.sfz")
	if err := os.WriteFile(broken, []byte("<region> sample=missing.wav"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := newCommand(io.Discard, io.Discard).Run(t.Context(), []string{"ba", "transcode", "--midi-bank", broken, scaleMIDI, filepath.Join(t.TempDir(), "x.wav")})
	if err == nil || !strings.Contains(err.Error(), "load bank") {
		t.Fatalf("error = %v, want load bank", err)
	}
}
