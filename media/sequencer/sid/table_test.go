package sid_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/sid"
)

// Probe takes a PSID or RSID magic with version 1 to 5 (S: HVSC
// SID_file_format.txt, "+00 magicID" and "+04 version").
func TestProbe(t *testing.T) {
	head := func(magic string, version uint16) []byte {
		b := []byte(magic + "\x00\x00")
		binary.BigEndian.PutUint16(b[4:], version)
		return b
	}
	for _, tc := range []struct {
		name string
		data []byte
		size int64
		want bool
	}{
		{"PSID v1", head("PSID", 1), 6, true},
		{"PSID v2", head("PSID", 2), 6, true},
		{"PSID v5", head("PSID", 5), 6, true},
		{"RSID v2", head("RSID", 2), 6, true},
		{"unknown size", head("RSID", 3), -1, true},
		{"version 0", head("PSID", 0), 6, false},
		{"version 6", head("PSID", 6), 6, false},
		{"other magic", head("XSID", 2), 6, false},
		{"lower case", head("psid", 2), 6, false},
		{"short", []byte("PSID\x00"), 5, false},
		{"short, unknown size", []byte("PSID\x00"), -1, false},
	} {
		got, err := sid.Sequencer.Probe(context.Background(), bytes.NewReader(tc.data), tc.size)
		if err != nil || got != tc.want {
			t.Errorf("%s: Probe = %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
}

// NewSource renders at the asked rate, and at sequencer.DefaultRateHz when
// the rate is zero or the resampler cannot reach it (C: the fallback).
func TestNewSourceRateFallback(t *testing.T) {
	data := readTune(t, "Advanced")
	for _, tc := range []struct{ rate, want int }{
		{0, sequencer.DefaultRateHz},
		{44100, 44100},
		{8000, 8000},
		{1, sequencer.DefaultRateHz},
		{100_000_000, sequencer.DefaultRateHz},
	} {
		src := source(t, data, tc.rate)
		if got := src.PCMFormat().RateHz; got != tc.want {
			t.Errorf("rate %d: source at %d Hz, want %d", tc.rate, got, tc.want)
		}
	}
}

// A Songlengths entry is taken as playing time, so an NTSC tune ends after
// the same wall time as a PAL one (C: the entries are minutes and seconds,
// and we do not scale them by the clock).
func TestNTSCLengthIsPlayingTime(t *testing.T) {
	for _, ntsc := range []bool{false, true} {
		data := bytes.Clone(readTune(t, "Advanced"))
		if ntsc {
			flags := binary.BigEndian.Uint16(data[0x76:])
			binary.BigEndian.PutUint16(data[0x76:], flags&^0x0c|0x08)
		}
		db, err := sid.ParseSongLengths(bytes.NewReader([]byte("[Database]\n" + md5Hex(data) + "=0:02.000\n")))
		if err != nil {
			t.Fatal(err)
		}
		src := source(t, data, 8000, sid.WithSongLengths(db))
		if n, ok := src.(audio.FrameCounter).FrameCount(); !ok || n != 16000 {
			t.Errorf("NTSC %v: %d frames, %v, want 16000", ntsc, n, ok)
		}
	}
}

// Metadata reports the documented keys in the namespace SID (C: the key
// names; the values come from the header, S: HVSC SID_file_format.txt).
func TestMetadataKeys(t *testing.T) {
	m, err := sid.Load(bytes.NewReader(readTune(t, "Maduplec3")), sid.WithDuration(65250*time.Millisecond), sid.WithModel(sid.Model8580))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range m.Metadata().SourceTags() {
		if f.Namespace != sid.Name {
			t.Errorf("tag %q in namespace %q, want %q", f.Name, f.Namespace, sid.Name)
		}
		got[f.Name] = f.Values[0]
	}
	for key, want := range map[string]string{
		"subtune": "2", "subtunes": "2", "model": "8580", "clock": "PAL", "length": "1:05.250",
	} {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
	for _, key := range []string{"title", "author", "released"} {
		if got[key] == "" {
			t.Errorf("%s missing", key)
		}
	}
	if _, ok := got["fm"]; ok {
		t.Error("fm tag on a tune without the FM flag")
	}
	keys := []string{"title", "author", "released", "subtune", "subtunes", "model", "clock", "length"}
	for key := range got {
		if !slices.Contains(keys, key) {
			t.Errorf("undocumented key %q", key)
		}
	}
}
