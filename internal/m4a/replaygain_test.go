package m4a_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// ReplayGain 2.0 specification, "Metadata format": track -6.48 dB with peak
// 0.988525, album -7.03 dB with peak 1.000000. MP4 has no standard field, so
// the de facto freeform atoms in "com.apple.iTunes" carry them.
func TestReplayGainFreeformRoundTrip(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Namespace: "com.apple.iTunes", Name: "REPLAYGAIN_TRACK_GAIN", Key: tag.ReplayGainTrackGain, Values: []string{"-6.48 dB"}},
		{Namespace: "com.apple.iTunes", Name: "replaygain_track_peak", Key: tag.ReplayGainTrackPeak, Values: []string{"0.988525"}},
		{Namespace: "com.apple.iTunes", Name: "replaygain_album_gain", Key: tag.ReplayGainAlbumGain, Values: []string{"-7.03 dB"}},
		{Namespace: "com.apple.iTunes", Name: "replaygain_album_peak", Key: tag.ReplayGainAlbumPeak, Values: []string{"1.000000"}},
	}, nil)
	udta, err := m4a.EncodeMetadata(context.Background(), src, true)
	if err != nil {
		t.Fatal(err)
	}
	file := m4a.AppendBox(nil, "moov", udta)
	result, err := box.ReadTags(bytes.NewReader(file), int64(len(file)), 0)
	if err != nil {
		t.Fatal(err)
	}
	got := tag.NewMetadata(result.Texts, nil)
	want := tag.ReplayGain{
		Track: tag.Gain{DB: -6.48, Peak: 0.988525, HasDB: true, HasPeak: true},
		Album: tag.Gain{DB: -7.03, Peak: 1, HasDB: true, HasPeak: true},
	}
	if rg := got.ReplayGain(); rg != want {
		t.Errorf("round trip = %+v, want %+v", rg, want)
	}
	n := 0
	for _, f := range result.Texts {
		if f.Namespace != "com.apple.iTunes" {
			continue
		}
		n++
		if !strings.HasPrefix(f.Name, "replaygain_") {
			t.Errorf("freeform name %q is not lowercase replaygain_", f.Name)
		}
	}
	if n != 4 {
		t.Errorf("%d freeform items, want 4 without duplicates", n)
	}
	// An unrelated field still fails strict mode.
	other := tag.NewMetadata([]tag.SourceTag{{Name: "X", Values: []string{"x"}}}, nil)
	if _, err := m4a.EncodeMetadata(context.Background(), other, true); !errors.Is(err, media.ErrUnsupportedOption) {
		t.Errorf("strict unknown field = %v", err)
	}
}
