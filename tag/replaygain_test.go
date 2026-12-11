package tag_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio/tag"
)

func field(key tag.Key, scope tag.Scope, value string) tag.SourceTag {
	return tag.SourceTag{Key: key, Scope: scope, Values: []string{value}}
}

// ReplayGain 2.0 specification, "Metadata format": gain is "[-]a.bb dB" and
// peak is "c.dddddd"; players accept a leading "+", other digit counts and
// capitalization, and ignore other malformed values.
func TestReplayGainTagValues(t *testing.T) {
	tests := []struct {
		gain     string
		db       float64
		ok       bool
		peak     string
		peakWant float64
		peakOK   bool
	}{
		{"-6.48 dB", -6.48, true, "0.988525", 0.988525, true},
		{"-7.03 dB", -7.03, true, "1.000000", 1, true},
		{"+1.5 db", 1.5, true, "1", 1, true},
		{"  3.25DB ", 3.25, true, " 0.5 ", 0.5, true},
		{"-0.00 dB", 0, true, "0", 0, true},
		{"1.", 1, true, ".5", 0.5, true},
		{"", 0, false, "", 0, false},
		{"dB", 0, false, "-0.5", 0, false},
		{"NaN", 0, false, "NaN", 0, false},
		{"+Inf dB", 0, false, "Inf", 0, false},
		{"1e3 dB", 0, false, "1e-1", 0, false},
		{"0x10 dB", 0, false, "0x1p-2", 0, false},
		{"1_0 dB", 0, false, "1_0", 0, false},
		{"--1 dB", 0, false, "1.2.3", 0, false},
		{"loud", 0, false, "peak", 0, false},
	}
	for _, tt := range tests {
		m := tag.NewMetadata([]tag.SourceTag{
			field(tag.ReplayGainTrackGain, tag.ScopeFile, tt.gain),
			field(tag.ReplayGainTrackPeak, tag.ScopeFile, tt.peak),
		}, nil)
		g := m.ReplayGain().Track
		if g.HasDB != tt.ok || tt.ok && g.DB != tt.db {
			t.Errorf("gain %q = %v, %v; want %v, %v", tt.gain, g.DB, g.HasDB, tt.db, tt.ok)
		}
		if g.HasPeak != tt.peakOK || tt.peakOK && g.Peak != tt.peakWant {
			t.Errorf("peak %q = %v, %v; want %v, %v", tt.peak, g.Peak, g.HasPeak, tt.peakWant, tt.peakOK)
		}
	}
}

// RFC 7845 section 5.2.1: the value is a base-10 ASCII integer from -32768
// to 32767 in Q7.8, with an optional leading plus or minus sign, relative to
// -23 LUFS. The ReplayGain 2.0 reference is -18 LUFS, so 5 dB are added.
func TestR128Gain(t *testing.T) {
	tests := []struct {
		value string
		db    float64
		ok    bool
	}{
		{"0", 5, true},
		{"256", 6, true},
		{"-256", 4, true},
		{"+256", 6, true},
		{"-0", 5, true},
		{"0000256", 6, true},
		{"-00512", 3, true},
		{"32767", 32767.0/256 + 5, true},
		{"-32768", -128 + 5, true},
		{"32768", 0, false},
		{"-32769", 0, false},
		{"1.5", 0, false},
		{"256 dB", 0, false},
		{" 256", 0, false},
		{"+", 0, false},
		{"-", 0, false},
		{"", 0, false},
		{"0x100", 0, false},
		{"1e2", 0, false},
	}
	for _, tt := range tests {
		for _, key := range []tag.Key{tag.R128TrackGain, tag.R128AlbumGain} {
			m := tag.NewMetadata([]tag.SourceTag{field(key, tag.ScopeFile, tt.value)}, nil)
			rg := m.ReplayGain()
			g := rg.Track
			if key == tag.R128AlbumGain {
				g = rg.Album
			}
			if g.HasDB != tt.ok || tt.ok && math.Abs(g.DB-tt.db) > 1e-12 {
				t.Errorf("%v %q = %v, %v; want %v, %v", key, tt.value, g.DB, g.HasDB, tt.db, tt.ok)
			}
		}
	}
}

// R128 wins over REPLAYGAIN for the same level: Opus applies R128 on top of
// the header output gain and RFC 7845 section 5.2.1 says Opus comments
// should not carry REPLAYGAIN tags.
func TestReplayGainPrecedence(t *testing.T) {
	m := tag.NewMetadata([]tag.SourceTag{
		field(tag.ReplayGainTrackGain, tag.ScopeFile, "-6.48 dB"),
		field(tag.R128TrackGain, tag.ScopeFile, "-512"),
		field(tag.ReplayGainAlbumGain, tag.ScopeFile, "-7.03 dB"),
		field(tag.R128AlbumGain, tag.ScopeFile, "bad"),
	}, nil)
	rg := m.ReplayGain()
	if !rg.Track.HasDB || rg.Track.DB != 3 {
		t.Errorf("track = %+v, want R128 -512 = 3 dB", rg.Track)
	}
	if !rg.Album.HasDB || rg.Album.DB != -7.03 {
		t.Errorf("album = %+v, want the REPLAYGAIN value when R128 is invalid", rg.Album)
	}
	if rg.Track.HasPeak || rg.Album.HasPeak {
		t.Error("peak without a tag")
	}
}

// The scope priority of Metadata.First applies: a track scope value wins over
// a file scope value of the same key.
func TestReplayGainScope(t *testing.T) {
	m := tag.NewMetadata([]tag.SourceTag{
		field(tag.ReplayGainTrackGain, tag.ScopeFile, "-1 dB"),
		field(tag.ReplayGainTrackGain, tag.ScopeTrack, "-2 dB"),
	}, nil)
	if got := m.ReplayGain().Track.DB; got != -2 {
		t.Errorf("track gain = %v, want -2", got)
	}
	if rg := (tag.Metadata{}).ReplayGain(); rg != (tag.ReplayGain{}) {
		t.Errorf("zero metadata = %+v", rg)
	}
}
