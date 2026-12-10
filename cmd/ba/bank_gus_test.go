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

// writePatch writes a one wave GF1 patch: a looping 16 bit sine, covering
// every key, recorded at the pitch of A4.
func writePatch(t *testing.T, path, name string) {
	t.Helper()
	const frames = 2205
	data := make([]byte, 2*frames)
	for i := range frames {
		v := int16(math.Round(16000 * math.Sin(2*math.Pi*440*float64(i)/44100)))
		binary.LittleEndian.PutUint16(data[2*i:], uint16(v))
	}
	b := make([]byte, 129+63+47+96)
	copy(b, "GF1PATCH110")
	copy(b[12:], "ID#000002")
	b[82] = 1
	copy(b[129+2:], name)
	b[129+22] = 1
	b[129+63+6] = 1
	w := b[129+63+47:]
	copy(w, "sine")
	binary.LittleEndian.PutUint32(w[8:], uint32(len(data)))
	binary.LittleEndian.PutUint32(w[12:], 2*200)
	binary.LittleEndian.PutUint32(w[16:], 2*2000)
	binary.LittleEndian.PutUint16(w[20:], 44100)
	binary.LittleEndian.PutUint32(w[22:], 1)
	binary.LittleEndian.PutUint32(w[26:], 20000000)
	binary.LittleEndian.PutUint32(w[30:], 440000)
	w[36] = 7
	copy(w[37:43], []byte{63, 63, 63, 63, 63, 63})
	copy(w[43:49], []byte{255, 255, 255, 0, 0, 0})
	w[55] = 1 | 4 | 0x20 | 0x40
	binary.LittleEndian.PutUint16(w[58:], 1024)
	if err := os.WriteFile(path, append(b, data...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBankAcceptsTiMidityConfig(t *testing.T) {
	def := transcodeMIDI(t)
	dir := t.TempDir()
	writePatch(t, filepath.Join(dir, "sine.pat"), "Sine")
	cfg := filepath.Join(dir, "gus.cfg")
	if err := os.WriteFile(cfg, []byte("bank 0\n0 sine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := transcodeMIDI(t, "--midi-bank", cfg)
	if len(bytes.Trim(got, "\x00")) == 0 {
		t.Fatal("output with a configuration is silent")
	}
	if bytes.Equal(got, def) {
		t.Fatal("output equals the output of the default bank")
	}
}

func TestBankConfigResolvesAbsoluteDirectories(t *testing.T) {
	patches, cfgDir := t.TempDir(), t.TempDir()
	writePatch(t, filepath.Join(patches, "sine.pat"), "Sine")
	cfg := filepath.Join(cfgDir, "gus.cfg")
	if err := os.WriteFile(cfg, []byte("dir "+patches+"\n0 sine.pat\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := transcodeMIDI(t, "--midi-bank", cfg)
	if len(bytes.Trim(got, "\x00")) == 0 {
		t.Fatal("output is silent: the absolute dir was not used")
	}
	// A relative bank path works as well.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(cfgDir)
	rel := transcodeMIDIAt(t, wd, "--midi-bank", "gus.cfg")
	if !bytes.Equal(rel, got) {
		t.Error("a relative bank path renders differently")
	}
}

// transcodeMIDIAt is transcodeMIDI for a test that changed directory: the
// MIDI file is found from dir.
func transcodeMIDIAt(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out.wav")
	argv := append([]string{"ba", "transcode"}, args...)
	argv = append(argv, filepath.Join(dir, scaleMIDI), out)
	if err := newCommand(io.Discard, io.Discard).Run(t.Context(), argv); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data[bytes.Index(data, []byte("data"))+8:]
}

func TestBankAcceptsSinglePatch(t *testing.T) {
	dir := t.TempDir()
	pat := filepath.Join(dir, "sine.PAT")
	writePatch(t, pat, "Sine")
	got := transcodeMIDI(t, "--midi-bank", pat)
	if len(bytes.Trim(got, "\x00")) == 0 {
		t.Fatal("output with a patch is silent")
	}

	var out bytes.Buffer
	if err := newCommand(&out, io.Discard).Run(t.Context(), []string{"ba", "info", "--json", "--midi-bank", pat, scaleMIDI}); err != nil {
		t.Fatal(err)
	}
	var info struct {
		Bank string `json:"bank"`
	}
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Bank != "Sine" {
		t.Errorf("bank %q", info.Bank)
	}
}

func TestBankRejectsBadGUSInput(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.pat")
	if err := os.WriteFile(bad, []byte("not a patch"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.cfg")
	if err := os.WriteFile(empty, []byte("# no programs\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, bank, want string }{
		{"missing patch", filepath.Join(dir, "none.pat"), "open bank"},
		{"invalid patch", bad, "load bank"},
		{"missing config", filepath.Join(dir, "none.cfg"), "load bank"},
		{"config without programs", empty, "defines no program"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := newCommand(io.Discard, io.Discard).Run(t.Context(),
				[]string{"ba", "transcode", "--midi-bank", tc.bank, scaleMIDI, filepath.Join(dir, "o.wav")})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
