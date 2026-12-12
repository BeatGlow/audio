package matroska_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
	"github.com/BeatGlow/audio/tag"
)

// Matroska tagging: REPLAYGAIN_GAIN and REPLAYGAIN_PEAK appear at the
// TargetTypeValue of what they describe, 30 for the track and 50 for the
// album. ReplayGain 2.0 specification, "Metadata format": track -6.48 dB with
// peak 0.988525, album -7.03 dB with peak 1.000000.
func TestReplayGainTargetLevels(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Namespace: "matroska", Name: "REPLAYGAIN_GAIN", Key: tag.ReplayGainTrackGain, Values: []string{"-6.48 dB"}, Scope: tag.ScopeTrack},
		{Namespace: "matroska", Name: "REPLAYGAIN_PEAK", Key: tag.ReplayGainTrackPeak, Values: []string{"0.988525"}, Scope: tag.ScopeTrack},
		{Namespace: "matroska", Name: "REPLAYGAIN_GAIN", Key: tag.ReplayGainAlbumGain, Values: []string{"-7.03 dB"}, Scope: tag.ScopeAlbum},
		{Namespace: "matroska", Name: "REPLAYGAIN_PEAK", Key: tag.ReplayGainAlbumPeak, Values: []string{"1.000000"}, Scope: tag.ScopeAlbum},
	}, nil)
	pcm := encodeStream[int32](t, "pcm-s16le", format(audio.SignedPCM, 16, 44100, audio.StereoLayout), 100)
	for _, strict := range []bool{true, false} {
		var out memFile
		m, err := matroska.Container{}.NewMuxer(context.Background(), &out, media.MuxOptions{Metadata: src, Strict: strict})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.AddStream(pcm.stream); err != nil {
			t.Fatal(err)
		}
		for _, p := range pcm.packets {
			if err := m.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Finish([]media.Stream{pcm.stream}); err != nil {
			t.Fatal(err)
		}
		info, err := media.Probe(context.Background(), bytes.NewReader(out.buf))
		if err != nil {
			t.Fatal(err)
		}
		// The track tags belong to the stream, the album tags to the file.
		meta := tag.WithFallback(info.Streams[0].Metadata, info.Metadata)
		want := tag.ReplayGain{
			Track: tag.Gain{DB: -6.48, Peak: 0.988525, HasDB: true, HasPeak: true},
			Album: tag.Gain{DB: -7.03, Peak: 1, HasDB: true, HasPeak: true},
		}
		if rg := meta.ReplayGain(); rg != want {
			t.Errorf("strict=%v: round trip = %+v, want %+v", strict, rg, want)
		}
		counts := map[string]int{}
		for _, f := range meta.SourceTags() {
			if f.Name == "REPLAYGAIN_GAIN" || f.Name == "REPLAYGAIN_PEAK" {
				counts[f.Name+f.Values[0]]++
			}
		}
		if len(counts) != 4 {
			t.Errorf("strict=%v: simple tags = %v, want four without duplicates", strict, counts)
		}
	}
}

// RFC 7845 section 5.1: the CodecPrivate of A_OPUS is the OpusHead, so the
// stream reports its output gain.
func TestOpusOutputGainFromWebM(t *testing.T) {
	data := readFile(t, "../../../testdata/opus-5-1.webm")
	info, err := media.Probe(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	db, ok := info.Streams[0].OutputGain()
	if !ok || db != float64(int16(uint16(info.Streams[0].Config[16])|uint16(info.Streams[0].Config[17])<<8))/256 {
		t.Errorf("OutputGain = %v, %v", db, ok)
	}
}
