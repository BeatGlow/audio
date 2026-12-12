package id3_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/id3"
)

// ReplayGain 2.0 specification, "Metadata format", ID3v2: four TXXX frames
// whose descriptions are the field names.
func TestReplayGainRoundTrip(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{
		{Namespace: "id3", Name: "TXXX", Qualifier: "replaygain_track_gain", Key: tag.ReplayGainTrackGain, Values: []string{"-6.48 dB"}},
		{Namespace: "id3", Name: "TXXX", Qualifier: "REPLAYGAIN_TRACK_PEAK", Key: tag.ReplayGainTrackPeak, Values: []string{"0.988525"}},
		{Namespace: "id3", Name: "TXXX", Qualifier: "REPLAYGAIN_ALBUM_GAIN", Key: tag.ReplayGainAlbumGain, Values: []string{"-7.03 dB"}},
		{Namespace: "id3", Name: "TXXX", Qualifier: "REPLAYGAIN_ALBUM_PEAK", Key: tag.ReplayGainAlbumPeak, Values: []string{"1.000000"}},
		{Namespace: "id3", Name: "TXXX", Qualifier: "R128_TRACK_GAIN", Key: tag.R128TrackGain, Values: []string{"-2939"}},
	}, nil)
	data, err := id3.Encode(context.Background(), src, id3.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := id3.Parse(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	want := tag.ReplayGain{
		Track: tag.Gain{DB: -6.48, Peak: 0.988525, HasDB: true, HasPeak: true},
		Album: tag.Gain{DB: -7.03, Peak: 1, HasDB: true, HasPeak: true},
	}
	// The R128 source wins on the way in. Its conversion, -2939/256 + 5, is
	// written with two decimals, which gives -6.48 again.
	if rg := got.ReplayGain(); rg != want {
		t.Errorf("round trip = %+v, want %+v", rg, want)
	}
	counts := map[string]int{}
	for _, f := range got.SourceTags() {
		if f.Name == "TXXX" {
			counts[f.Qualifier]++
		}
	}
	if len(counts) != 4 {
		t.Errorf("TXXX descriptions = %v", counts)
	}
	for name, n := range counts {
		if n != 1 {
			t.Errorf("%s written %d times", name, n)
		}
	}
}

func TestReplayGainTextRoundTrip(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{
		{Key: tag.ReplayGainTrackGain, Values: []string{"-6.48 dB"}},
		{Key: tag.ReplayGainTrackPeak, Values: []string{"0.988525"}},
	}, nil)
	data, err := id3.Encode(context.Background(), src, id3.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"REPLAYGAIN_TRACK_GAIN", "-6.48 dB", "REPLAYGAIN_TRACK_PEAK", "0.988525"} {
		if !bytes.Contains(data, []byte(s)) {
			t.Errorf("tag lacks %q", s)
		}
	}
}
