package sid_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid"
)

// rsidTune is a minimal RSID v2 tune: init is RTS.
func rsidTune() []byte {
	h := make([]byte, 0x7C)
	copy(h, "RSID")
	h[5] = 2
	h[7] = 0x7C
	h[0x0A] = 0x10 // init $1000 (load address from the data)
	h[0x0F] = 1    // songs
	h[0x11] = 1    // start song
	return append(h, 0x00, 0x10, 0x60)
}

// RSID tunes need the C64 ROMs, which the package does not ship; without
// WithROMs or BEATGLOW_SID_ROMS, Load reads the tune and NewSource fails with
// ErrNoROMs. PSID tunes run on the built-in stand-ins and need nothing. A
// BEATGLOW_SID_ROMS directory without the ROMs makes Load fail.
func TestRSIDNeedsROMs(t *testing.T) {
	t.Setenv(sid.ROMEnv, "")
	m, err := sid.Load(bytes.NewReader(rsidTune()))
	if err != nil {
		t.Fatalf("RSID without ROMs does not load: %v", err)
	}
	if _, err := m.NewSource(t.Context(), 0); !errors.Is(err, sid.ErrNoROMs) {
		t.Fatalf("RSID without ROMs: NewSource %v, want ErrNoROMs", err)
	}
	if m.Metadata().TrackCount() != 1 {
		t.Error("RSID without ROMs has no metadata")
	}
	if _, err := sid.Load(bytes.NewReader(readTune(t, "Advanced"))); err != nil {
		t.Fatalf("PSID without ROMs: %v", err)
	}
	t.Setenv(sid.ROMEnv, t.TempDir())
	if _, err := sid.Load(bytes.NewReader(rsidTune())); !errors.Is(err, sid.ErrNoROMs) {
		t.Fatalf("RSID with an empty ROM directory: %v, want ErrNoROMs", err)
	}
}

// Only the ROM revisions the machine boots are accepted: sizes 8192, 8192
// and 4096 bytes and the CRC-32 of BASIC 901226-01, KERNAL 901227-03 and
// character ROM 901225-01 (C: the accepted set).
func TestROMsAreChecked(t *testing.T) {
	if _, err := sid.NewROMs(make([]byte, 8192), make([]byte, 8192), make([]byte, 4096)); err == nil {
		t.Error("blank images accepted")
	}
	if _, err := sid.NewROMs(make([]byte, 100), make([]byte, 8192), make([]byte, 4096)); err == nil {
		t.Error("short BASIC image accepted")
	}
	dir := t.TempDir()
	for _, f := range []struct {
		name string
		size int
	}{{"basic", 8192}, {"kernal", 8192}, {"chargen", 4096}} {
		if err := os.WriteFile(filepath.Join(dir, f.name), make([]byte, f.size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sid.LoadROMs(dir); err == nil {
		t.Error("blank ROM files accepted")
	}
	real := os.Getenv(sid.ROMEnv)
	if real == "" {
		t.Skip("set " + sid.ROMEnv + " to check real ROMs")
	}
	r, err := sid.LoadROMs(real)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(sid.ROMEnv, "")
	if _, err := sid.Load(bytes.NewReader(rsidTune()), sid.WithROMs(r)); err != nil {
		t.Fatalf("RSID with WithROMs: %v", err)
	}
}
