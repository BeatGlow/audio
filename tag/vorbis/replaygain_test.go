package vorbis_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/vorbis"
)

// ReplayGain 2.0 specification, "Metadata format": track -6.48 dB with peak
// 0.988525 and album -7.03 dB with peak 1.000000.
func replayGainSource() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{
		{Namespace: "vorbis", Name: "replaygain_track_gain", Key: tag.ReplayGainTrackGain, Values: []string{"-6.48 dB"}},
		{Namespace: "vorbis", Name: "REPLAYGAIN_TRACK_PEAK", Key: tag.ReplayGainTrackPeak, Values: []string{"0.988525"}},
		{Namespace: "vorbis", Name: "REPLAYGAIN_ALBUM_GAIN", Key: tag.ReplayGainAlbumGain, Values: []string{"-7.03 dB"}},
		{Namespace: "vorbis", Name: "REPLAYGAIN_ALBUM_PEAK", Key: tag.ReplayGainAlbumPeak, Values: []string{"1.000000"}},
	}, nil)
}

func countNamed(m tag.Metadata, name string) int {
	n := 0
	for _, f := range m.SourceTags() {
		if strings.EqualFold(f.Name, name) {
			n++
		}
	}
	return n
}

func TestReplayGainRoundTrip(t *testing.T) {
	payload, err := vorbis.Encode(context.Background(), replayGainSource(), vorbis.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := vorbis.Parse(payload)
	if err != nil {
		t.Fatal(err)
	}
	rg := got.ReplayGain()
	want := tag.ReplayGain{
		Track: tag.Gain{DB: -6.48, Peak: 0.988525, HasDB: true, HasPeak: true},
		Album: tag.Gain{DB: -7.03, Peak: 1, HasDB: true, HasPeak: true},
	}
	if rg != want {
		t.Errorf("round trip = %+v, want %+v", rg, want)
	}
	for _, name := range []string{"REPLAYGAIN_TRACK_GAIN", "REPLAYGAIN_TRACK_PEAK", "REPLAYGAIN_ALBUM_GAIN", "REPLAYGAIN_ALBUM_PEAK"} {
		if n := countNamed(got, name); n != 1 {
			t.Errorf("%s written %d times, want 1", name, n)
		}
	}
	for _, f := range got.SourceTags() {
		if f.Name == "REPLAYGAIN_TRACK_GAIN" && f.Values[0] != "-6.48 dB" {
			t.Errorf("gain text = %q, want \"-6.48 dB\"", f.Values[0])
		}
		if f.Name == "REPLAYGAIN_ALBUM_PEAK" && f.Values[0] != "1.000000" {
			t.Errorf("peak text = %q, want 1.000000", f.Values[0])
		}
	}
}

// RFC 7845 section 5.2.1: R128 fields are Q7.8 integers relative to -23 LUFS
// and the comments should not carry REPLAYGAIN fields.
func TestEncodeOpusWritesR128(t *testing.T) {
	packet, err := vorbis.EncodeOpus(context.Background(), replayGainSource(), vorbis.Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := vorbis.Parse(packet[len("OpusTags"):])
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got.SourceTags() {
		if strings.HasPrefix(strings.ToUpper(f.Name), "REPLAYGAIN_") {
			t.Errorf("Opus comments carry %s", f.Name)
		}
	}
	// round((-6.48 - 5) * 256) = -2939 and round((-7.03 - 5) * 256) = -3080.
	want := map[string]string{"R128_TRACK_GAIN": "-2939", "R128_ALBUM_GAIN": "-3080"}
	for _, f := range got.SourceTags() {
		if w, ok := want[f.Name]; ok {
			if f.Values[0] != w {
				t.Errorf("%s = %q, want %q", f.Name, f.Values[0], w)
			}
			delete(want, f.Name)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing fields %v", want)
	}
	rg := got.ReplayGain()
	if math.Abs(rg.Track.DB-(-6.48)) > 0.5/256 || math.Abs(rg.Album.DB-(-7.03)) > 0.5/256 {
		t.Errorf("R128 round trip = %+v", rg)
	}
	if rg.Track.HasPeak || rg.Album.HasPeak {
		t.Error("Opus has no field for a peak")
	}
	_, err = vorbis.EncodeOpus(context.Background(), replayGainSource(), vorbis.Options{Strict: true})
	if !errors.Is(err, media.ErrUnsupportedOption) {
		t.Errorf("strict Opus with a peak = %v, want ErrUnsupportedOption", err)
	}
}

// An R128 source written as Vorbis gets REPLAYGAIN fields with the +5 dB
// conversion and no R128 field, and the reverse.
func TestR128SourceToVorbis(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{
		{Namespace: "vorbis", Name: "R128_TRACK_GAIN", Key: tag.R128TrackGain, Values: []string{"-512"}},
	}, nil)
	payload, err := vorbis.Encode(context.Background(), src, vorbis.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := vorbis.Parse(payload)
	if n := countNamed(got, "R128_TRACK_GAIN"); n != 0 {
		t.Errorf("R128 written to Vorbis %d times", n)
	}
	if g := got.ReplayGain().Track; !g.HasDB || g.DB != 3 {
		t.Errorf("track = %+v, want 3 dB", g)
	}
	// Values clamp to int16 on the way to Opus.
	big := tag.NewMetadata([]tag.SourceTag{
		{Key: tag.ReplayGainTrackGain, Values: []string{"500 dB"}},
		{Key: tag.ReplayGainAlbumGain, Values: []string{"-500 dB"}},
	}, nil)
	packet, err := vorbis.EncodeOpus(context.Background(), big, vorbis.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := vorbis.Parse(packet[len("OpusTags"):])
	for _, f := range parsed.SourceTags() {
		switch f.Name {
		case "R128_TRACK_GAIN":
			if f.Values[0] != "32767" {
				t.Errorf("track clamp = %s", f.Values[0])
			}
		case "R128_ALBUM_GAIN":
			if f.Values[0] != "-32768" {
				t.Errorf("album clamp = %s", f.Values[0])
			}
		}
	}
}
