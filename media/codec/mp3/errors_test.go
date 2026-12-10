package mp3_test

import (
	"errors"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/mp3"
)

// A bad MP3 frame header must report media.ErrCorrupt so a player can skip or
// reject the file instead of treating it as an I/O failure.
func TestDecodeBadFrameIsCorrupt(t *testing.T) {
	d, err := registered(t).(media.DecodeCodec).NewDecoder(t.Context(), stream(audio.Format{RateHz: 44100, Layout: audio.MonoLayout}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	frame := make([]byte, 417)
	copy(frame, "\xff\xfb\x90\xc0")
	frame[0] = 0x12 // No frame sync.
	err = d.Decode(media.Packet{Data: frame}, func(audio.Block) error { t.Error("a bad packet produced audio"); return nil })
	if !errors.Is(err, media.ErrCorrupt) || !errors.Is(err, mp3.ErrCorruptStream) {
		t.Errorf("bad frame: %v, want media.ErrCorrupt and mp3.ErrCorruptStream", err)
	}
}
