package vorbis_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/matroska"
	_ "github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/vorbis"
)

func field(name string, values ...string) tag.SourceTag {
	return tag.SourceTag{Namespace: "vorbis", Name: name, Values: values}
}

func canonical(key tag.Key, name string, values ...string) tag.SourceTag {
	f := field(name, values...)
	f.Key = key
	return f
}

func samples(t testing.TB) map[string]tag.Metadata {
	t.Helper()
	out := map[string]tag.Metadata{
		"empty": {},
		"canonical": tag.NewMetadata([]tag.SourceTag{
			canonical(tag.Title, "TITLE", "A tone"),
			canonical(tag.Artists, "ARTIST", "One", "Two"),
			canonical(tag.Album, "ALBUM", "Album"),
			canonical(tag.TrackNumber, "tracknumber", "3/12"),
			canonical(tag.TrackCount, "TRACKTOTAL", "12"),
			canonical(tag.DiscNumber, "DISCNUMBER", "1"),
			canonical(tag.Genres, "GENRE", "Test"),
			canonical(tag.ReplayGainTrackGain, "REPLAYGAIN_TRACK_GAIN", "-3.20 dB"),
			field("BAD=NAME", "x"),
			field("METADATA_BLOCK_PICTURE", "AAAA"),
			{Namespace: "id3", Name: "TXXX", Values: []string{"elsewhere"}},
		}, nil),
		"invalid UTF-8": tag.NewMetadata([]tag.SourceTag{canonical(tag.Title, "TITLE", "a\xffb"), field("OK", "1")}, nil),
	}
	for _, name := range []string{"opus-stereo.opus", "vorbis-stereo.ogg", "vorbis-51.ogg", "opus-5-1.webm"} {
		data, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		info, err := media.Probe(t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out[name] = info.Metadata
	}
	return out
}

func TestPacketsHaveTheirFraming(t *testing.T) {
	m := samples(t)["canonical"]
	payload, err := vorbis.Encode(t.Context(), m, vorbis.Options{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := vorbis.EncodeVorbis(t.Context(), m, vorbis.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(v, append(append([]byte("\x03vorbis"), payload...), 1)) {
		t.Error("Vorbis packet")
	}
	if _, err := vorbis.EncodeOpus(t.Context(), m, vorbis.Options{}); err != nil {
		t.Fatal(err)
	}
	// Opus writes R128 fields where the other packets write REPLAYGAIN, so
	// compare the packets of metadata without a gain.
	var plain []tag.SourceTag
	for _, f := range m.SourceTags() {
		if f.Key < tag.ReplayGainTrackGain || f.Key > tag.R128AlbumGain {
			plain = append(plain, f)
		}
	}
	m = tag.NewMetadata(plain, nil)
	if payload, err = vorbis.Encode(t.Context(), m, vorbis.Options{}); err != nil {
		t.Fatal(err)
	}
	o, err := vorbis.EncodeOpus(t.Context(), m, vorbis.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(o, append([]byte("OpusTags"), payload...)) {
		t.Error("Opus packet")
	}
	for _, f := range []func([]byte) (tag.Metadata, error){vorbis.ParseVorbis, vorbis.ParseOpus} {
		if _, err := f([]byte("short")); err == nil {
			t.Error("accepted a bad packet")
		}
	}
	if got, err := vorbis.ParseVorbis(v); err != nil || got.Title() != "A tone" {
		t.Errorf("ParseVorbis: %q, %v", got.Title(), err)
	}
	if got, err := vorbis.ParseOpus(o); err != nil || got.Title() != "A tone" {
		t.Errorf("ParseOpus: %q, %v", got.Title(), err)
	}
}

func TestParseRoundTrips(t *testing.T) {
	for name, m := range samples(t) {
		payload, err := vorbis.Encode(t.Context(), m, vorbis.Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := vorbis.Parse(payload)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		again, err := vorbis.Encode(t.Context(), got, vorbis.Options{})
		if err != nil || !bytes.Equal(again, payload) {
			t.Errorf("%s: parse and encode again differ (%v)", name, err)
		}
		if name != "invalid UTF-8" && (got.Title() != m.Title() || got.TrackCount() != m.TrackCount()) {
			t.Errorf("%s: canonical fields differ", name)
		}
	}
}

func artwork(mime string, role tag.ArtworkRole, desc string, data []byte, declared int64) tag.Artwork {
	return tag.NewArtwork(mime, role, desc, declared, func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	})
}

func TestArtworkRoundTrip(t *testing.T) {
	front := bytes.Repeat([]byte("front-cover"), 1000)
	back := []byte("\x89PNG back")
	m := tag.NewMetadata([]tag.SourceTag{canonical(tag.Title, "TITLE", "Cover")}, []tag.Artwork{
		artwork("image/jpeg", tag.ArtworkFront, "Front", front, int64(len(front))),
		artwork("image/png", tag.ArtworkBack, "", back, -1),
		artwork("image/gif", tag.ArtworkOther, "Other", []byte("GIF"), 3),
	})
	payload, err := vorbis.Encode(t.Context(), m, vorbis.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(payload, []byte(vorbis.PictureField+"=")) != 3 {
		t.Fatal("expected three picture fields")
	}
	small, err := vorbis.Encode(t.Context(), m, vorbis.Options{NoArtwork: true})
	if err != nil || bytes.Contains(small, []byte(vorbis.PictureField)) {
		t.Fatalf("NoArtwork: %v", err)
	}
	got, err := vorbis.Parse(payload)
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range got.SourceTags() {
		if strings.EqualFold(tg.Name, vorbis.PictureField) {
			t.Fatal("a picture stayed a text field")
		}
	}
	arts := got.Artwork()
	if len(arts) != 3 {
		t.Fatalf("%d pictures", len(arts))
	}
	for i, want := range []struct {
		mime string
		role tag.ArtworkRole
		desc string
		data []byte
	}{
		{"image/jpeg", tag.ArtworkFront, "Front", front},
		{"image/png", tag.ArtworkBack, "", back},
		{"image/gif", tag.ArtworkOther, "Other", []byte("GIF")},
	} {
		a := arts[i]
		if a.MIMEType != want.mime || a.Role != want.role || a.Description != want.desc || a.Size != int64(len(want.data)) {
			t.Errorf("picture %d: %+v", i, a)
		}
		r, err := a.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r)
		_ = r.Close()
		if !bytes.Equal(data, want.data) {
			t.Errorf("picture %d: image differs", i)
		}
	}
}

func TestArtworkLimitsAndStrict(t *testing.T) {
	ok := artwork("image/png", tag.ArtworkFront, "", []byte("png"), 3)
	for name, bad := range map[string]tag.Artwork{
		"not an image":  artwork("text/plain", tag.ArtworkFront, "", []byte("x"), 1),
		"empty":         artwork("image/png", tag.ArtworkFront, "", nil, -1),
		"too large":     artwork("image/png", tag.ArtworkFront, "", make([]byte, 5000), -1),
		"too large set": artwork("image/png", tag.ArtworkFront, "", make([]byte, 5000), 5000),
	} {
		m := tag.NewMetadata(nil, []tag.Artwork{bad, ok})
		o := vorbis.Options{Limit: 4000}
		payload, err := vorbis.Encode(t.Context(), m, o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, _ := vorbis.Parse(payload)
		if len(got.Artwork()) != 1 {
			t.Errorf("%s: %d pictures kept, want the valid one", name, len(got.Artwork()))
		}
		o.Strict = true
		if _, err := vorbis.Encode(t.Context(), m, o); !errors.Is(err, media.ErrUnsupportedOption) {
			t.Errorf("%s strict: %v", name, err)
		}
	}
	wrong := tag.NewMetadata(nil, []tag.Artwork{artwork("image/png", tag.ArtworkFront, "", []byte("abc"), 2)})
	if _, err := vorbis.Encode(t.Context(), wrong, vorbis.Options{}); err == nil {
		t.Error("no error for a wrong declared size")
	}
	if _, err := vorbis.Encode(nil, tag.Metadata{}, vorbis.Options{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := vorbis.Encode(ctx, tag.NewMetadata(nil, []tag.Artwork{ok}), vorbis.Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

func TestParseKeepsFieldsBeforeDamage(t *testing.T) {
	m := tag.NewMetadata([]tag.SourceTag{canonical(tag.Title, "TITLE", "Kept"), canonical(tag.Album, "ALBUM", "Lost")}, nil)
	payload, _ := vorbis.Encode(t.Context(), m, vorbis.Options{})
	got, err := vorbis.Parse(payload[:len(payload)-3])
	if err == nil || got.Title() != "Kept" || got.Album() != "" {
		t.Fatalf("title %q album %q error %v", got.Title(), got.Album(), err)
	}
	// The picture field is reserved, so source text under that name is dropped.
	bad := tag.NewMetadata([]tag.SourceTag{field("METADATA_BLOCK_PICTURE", "not base64!")}, nil)
	if p, _ := vorbis.Encode(t.Context(), bad, vorbis.Options{}); bytes.Contains(p, []byte("not base64")) {
		t.Error("a reserved field was written")
	}
}
