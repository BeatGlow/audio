package main

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio/media/sequencer/sid"
)

const (
	sidAdvanced  = "../../media/sequencer/sid/testdata/Advanced.sid"
	sidMaduplec3 = "../../media/sequencer/sid/testdata/Maduplec3.sid"
	sidJingles   = "../../media/sequencer/sid/testdata/Guldkornekspressen_Jingles.sid"
	monoFLAC     = "../../testdata/mono-levels-16000.flac"
)

// runBA runs ba with args and returns its standard output.
func runBA(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := newCommand(&out, io.Discard).Run(t.Context(), append([]string{"ba"}, args...))
	return out.String(), err
}

// wavFrames returns the frame count and the sample bytes of a 16-bit WAVE
// file.
func wavFrames(t *testing.T, path string) (int, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f := bytes.Index(data, []byte("fmt "))
	i := bytes.Index(data, []byte("data"))
	if f < 0 || i < 0 || i+8 > len(data) {
		t.Fatalf("%s: no fmt or data chunk", path)
	}
	channels := int(binary.LittleEndian.Uint16(data[f+10 : f+12]))
	size := int(binary.LittleEndian.Uint32(data[i+4 : i+8]))
	samples := data[i+8:]
	if size > len(samples) {
		size = len(samples)
	}
	return size / (2 * channels), samples[:size]
}

// songLengthsFile writes a Songlengths database with one entry for the tune
// at path, of length lengthText, and returns its file name.
func songLengthsFile(t *testing.T, path, lengthText string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := md5.Sum(data)
	line := hex.EncodeToString(sum[:]) + "=" + lengthText + "\n"
	db := filepath.Join(t.TempDir(), "Songlengths.md5")
	if err := os.WriteFile(db, []byte("[Database]\n"+line), 0o600); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSIDSubtuneSelectsTune(t *testing.T) {
	out, err := runBA(t, "info", "--sid-subtune", "1", sidMaduplec3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Track number:  1") || !strings.Contains(out, "Track count:   2") || !strings.Contains(out, "SID/clock:     PAL") {
		t.Fatalf("info with --sid-subtune 1 reports:\n%s", out)
	}
	// Maduplec3 starts at subtune 2, so subtune 1 renders different audio.
	dir := t.TempDir()
	first := filepath.Join(dir, "first.wav")
	def := filepath.Join(dir, "default.wav")
	if _, err := runBA(t, "transcode", "--duration", "2s", "--sid-subtune", "1", sidMaduplec3, first); err != nil {
		t.Fatal(err)
	}
	if _, err := runBA(t, "transcode", "--duration", "2s", sidMaduplec3, def); err != nil {
		t.Fatal(err)
	}
	_, a := wavFrames(t, first)
	_, b := wavFrames(t, def)
	if bytes.Equal(a, b) {
		t.Fatal("subtune 1 renders the same audio as the start subtune 2")
	}
}

func TestSIDSubtuneOutOfRange(t *testing.T) {
	_, err := runBA(t, "info", "--sid-subtune", "9", sidAdvanced)
	if err == nil || !strings.Contains(err.Error(), "invalid track") {
		t.Fatalf("error = %v, want an invalid track error", err)
	}
}

func TestSIDTrackFlagRejectsOtherInput(t *testing.T) {
	_, err := runBA(t, "info", "--sid-subtune", "1", monoFLAC)
	if err == nil || !strings.Contains(err.Error(), "track selection unsupported") {
		t.Fatalf("error = %v, want a track selection error", err)
	}
}

func TestSIDDurationEndsOutput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.wav")
	if _, err := runBA(t, "transcode", "--duration", "2s", sidAdvanced, out); err != nil {
		t.Fatal(err)
	}
	frames, _ := wavFrames(t, out)
	if frames != 2*48000 {
		t.Fatalf("frames = %d, want %d", frames, 2*48000)
	}
}

func TestSIDDurationCutsOtherInput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.wav")
	if _, err := runBA(t, "transcode", "--duration", "500ms", monoFLAC, out); err != nil {
		t.Fatal(err)
	}
	// The source is 16 kHz mono, and WAVE keeps both.
	if frames, _ := wavFrames(t, out); frames != 8000 {
		t.Fatalf("frames = %d, want 8000", frames)
	}
}

// stuckTune is a PSID tune that holds one note forever: the scan finds neither
// a silence nor a loop.
func stuckTune() []byte {
	hdr := make([]byte, 0x7c)
	copy(hdr, "PSID")
	hdr[5], hdr[7] = 2, 0x7c
	hdr[0x08], hdr[0x09] = 0x10, 0x00 // load $1000
	hdr[0x0a], hdr[0x0b] = 0x10, 0x00 // init $1000
	hdr[0x0c], hdr[0x0d] = 0x10, 0x10 // play $1010
	hdr[0x0f], hdr[0x11] = 1, 1
	code := []byte{
		0xa9, 0xf0, 0x8d, 0x06, 0xd4, // sustain
		0xa9, 0x0f, 0x8d, 0x18, 0xd4, // volume
		0xa9, 0x11, 0x8d, 0x04, 0xd4, // gate on
		0x60,
	}
	code = append(code, make([]byte, 0x10-len(code))...)
	return append(hdr, append(code, 0x60)...)
}

// A SID tune with no Songlengths entry waits for the length scan, and fails
// only when the scan finds no end.
func TestSIDWithoutEntryIsScanned(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "empty.md5")
	if err := os.WriteFile(db, []byte("[Database]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stuck := filepath.Join(dir, "stuck.sid")
	if err := os.WriteFile(stuck, stuckTune(), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.wav")
	if _, err := runBA(t, "transcode", "--sid-songlengths", db, sidJingles, out); err != nil {
		t.Fatal(err)
	}
	// The tune falls silent after 2.75 s.
	if frames, _ := wavFrames(t, out); frames < 2600*48 || frames > 2900*48 {
		t.Fatalf("frames = %d, want about 2.75 s at 48 kHz", frames)
	}

	out = filepath.Join(dir, "stuck.wav")
	_, err := runBA(t, "transcode", "--sid-songlengths", db, stuck, out)
	if err == nil || !strings.Contains(err.Error(), "no known length") || !strings.Contains(err.Error(), "--duration") {
		t.Fatalf("error = %v, want a missing length error naming --duration", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("output was created")
	}
	// The same tune with --duration is not an error.
	if _, err := runBA(t, "transcode", "--sid-songlengths", db, "--duration", "1s", stuck, out); err != nil {
		t.Fatal(err)
	}
	if frames, _ := wavFrames(t, out); frames != 48000 {
		t.Fatalf("frames = %d, want 48000", frames)
	}
}

func TestSIDSongLengthsDatabase(t *testing.T) {
	db := songLengthsFile(t, sidAdvanced, "0:07")
	out, err := runBA(t, "info", "--sid-songlengths", db, sidAdvanced)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "SID/length:    0:07.000") {
		t.Fatalf("info with a custom database reports:\n%s", out)
	}
	wav := filepath.Join(t.TempDir(), "out.wav")
	if _, err := runBA(t, "transcode", "--sid-songlengths", db, sidAdvanced, wav); err != nil {
		t.Fatal(err)
	}
	if frames, _ := wavFrames(t, wav); frames != 7*48000 {
		t.Fatalf("frames = %d, want the 7 s of the database", frames)
	}
}

func TestSIDInvalidModel(t *testing.T) {
	_, err := runBA(t, "info", "--sid-model", "7", sidAdvanced)
	if err == nil || !strings.Contains(err.Error(), "must be 6581 or 8580") {
		t.Fatalf("error = %v, want a model error", err)
	}
	out, err := runBA(t, "info", "--sid-model", "8580", sidAdvanced)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "SID/model:     8580") {
		t.Fatalf("info with --sid-model 8580 reports:\n%s", out)
	}
}

func TestSIDFlagsRejectOtherInput(t *testing.T) {
	db := filepath.Join(t.TempDir(), "Songlengths.md5")
	if err := os.WriteFile(db, []byte("[Database]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"info", "--sid-model", "6581", monoFLAC},
		{"info", "--sid-songlengths", db, monoFLAC},
		{"info", "--sid-stereo", "0.5", monoFLAC},
	} {
		_, err := runBA(t, args...)
		if err == nil || !strings.Contains(err.Error(), "apply to SID input only") {
			t.Fatalf("%v: error = %v, want a SID-only error", args, err)
		}
	}
}

// multiSIDTune builds a PSID v4 tune of n chips. Each chip plays a full-level
// triangle at its own pitch from the init routine; the play routine does
// nothing. The chips sit at $D400, $D420 and $D440.
func multiSIDTune(n int) []byte {
	const load = 0x1000
	regs := []uint16{0x1D45, 0x2E91, 0x492D}
	var code []byte
	for i := range n {
		base := 0xD400 + 0x20*i
		poke := func(reg int, v byte) {
			a := uint16(base + reg)
			code = append(code, 0xA9, v, 0x8D, byte(a), byte(a>>8)) // LDA #v; STA a
		}
		poke(0x18, 0x0F) // Volume.
		poke(0x05, 0x00) // Attack and decay.
		poke(0x06, 0xF0) // Sustain at full level.
		poke(0x00, byte(regs[i]))
		poke(0x01, byte(regs[i]>>8))
		poke(0x04, 0x11) // Triangle, gate on.
	}
	code = append(code, 0x60) // RTS: init.
	play := load + len(code)
	code = append(code, 0x60) // RTS: play.

	h := make([]byte, 0x7C)
	copy(h, "PSID")
	binary.BigEndian.PutUint16(h[4:], 4)
	binary.BigEndian.PutUint16(h[6:], 0x7C)
	binary.BigEndian.PutUint16(h[0x0A:], load)
	binary.BigEndian.PutUint16(h[0x0C:], uint16(play))
	binary.BigEndian.PutUint16(h[0x0E:], 1)
	binary.BigEndian.PutUint16(h[0x10:], 1)
	copy(h[0x16:], "multi")
	h[0x7A] = 0x42 // Second SID at $D420.
	if n > 2 {
		h[0x7B] = 0x44 // Third SID at $D440.
	}
	h = append(h, load&0xFF, load>>8)
	return append(h, code...)
}

// A stereo width outside 0 to 1 is a usage error, reported before the input
// opens.
func TestSIDStereoOutOfRange(t *testing.T) {
	for _, width := range []string{"-0.1", "1.5"} {
		_, err := runBA(t, "info", "--sid-stereo", width, sidAdvanced)
		var usage cli.ExitCoder
		if err == nil || !errors.As(err, &usage) || usage.ExitCode() != 2 || !strings.Contains(err.Error(), "--sid-stereo must be from 0 to 1") {
			t.Fatalf("--sid-stereo %s: error = %v, want a usage error", width, err)
		}
	}
}

// Width 1 pans the chips of a three-chip tune apart; width 0 mixes them to
// both channels alike.
func TestSIDStereoPansThreeChips(t *testing.T) {
	dir := t.TempDir()
	tune := filepath.Join(dir, "three.sid")
	if err := os.WriteFile(tune, multiSIDTune(3), 0o600); err != nil {
		t.Fatal(err)
	}
	render := func(width, name string) []byte {
		t.Helper()
		out := filepath.Join(dir, name)
		if _, err := runBA(t, "transcode", "--duration", "1s", "--sid-stereo", width, tune, out); err != nil {
			t.Fatal(err)
		}
		frames, samples := wavFrames(t, out)
		if frames != 48000 || len(samples) != frames*4 {
			t.Fatalf("%s: frames = %d, %d bytes, want 48000 frames of stereo 16-bit", name, frames, len(samples))
		}
		return samples
	}
	differs := func(samples []byte) bool {
		for i := 0; i+4 <= len(samples); i += 4 {
			if !bytes.Equal(samples[i:i+2], samples[i+2:i+4]) {
				return true
			}
		}
		return false
	}
	if wide := render("1", "wide.wav"); !differs(wide) {
		t.Fatal("width 1 renders identical left and right channels")
	}
	if mono := render("0", "mono.wav"); differs(mono) {
		t.Fatal("width 0 renders different left and right channels")
	}
}

// A bad --duration on play fails before any output device opens.
func TestPlayDurationMustBePositive(t *testing.T) {
	_, err := runBA(t, "play", "--duration", "0s", monoFLAC)
	if err == nil || !strings.Contains(err.Error(), "--duration must be positive") {
		t.Fatalf("err %v", err)
	}
}

// An RSID tune without the C64 ROMs fails with a hint to --sid-roms, and
// --sid-roms rejects a directory without them.
func TestSIDRSIDNeedsROMs(t *testing.T) {
	roms := os.Getenv(sid.ROMEnv)
	t.Setenv(sid.ROMEnv, "")
	h := make([]byte, 0x7C)
	copy(h, "RSID")
	h[5], h[7], h[0x0A], h[0x0F], h[0x11] = 2, 0x7C, 0x10, 1, 1
	tune := filepath.Join(t.TempDir(), "rsid.sid")
	if err := os.WriteFile(tune, append(h, 0x00, 0x10, 0x60), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runBA(t, "info", tune); err != nil {
		t.Fatalf("info without ROMs: %v", err)
	}
	_, err := runBA(t, "transcode", "--duration", "1s", tune, filepath.Join(t.TempDir(), "out.wav"))
	if !errors.Is(err, sid.ErrNoROMs) || !strings.Contains(err.Error(), "--sid-roms") {
		t.Fatalf("error = %v, want ErrNoROMs with a --sid-roms hint", err)
	}
	if _, err := runBA(t, "info", "--sid-roms", t.TempDir(), tune); err == nil {
		t.Fatal("an empty --sid-roms directory was accepted")
	}
	if roms != "" {
		if _, err := runBA(t, "transcode", "--duration", "1s", "--sid-roms", roms, tune, filepath.Join(t.TempDir(), "out.wav")); err != nil {
			t.Fatalf("--sid-roms %s: %v", roms, err)
		}
	}
}
