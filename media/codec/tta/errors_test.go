package tta_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/tta"
)

// A damaged frame must report media.ErrCorrupt so callers can tell a bad file
// from an I/O failure or an unsupported feature.
func TestDecodeDamagedFrameIsCorrupt(t *testing.T) {
	packets, s := encodeAll(t, format(2, 16), random(2, 16, 3000, 5), media.EncodeOptions{})
	dec, err := tta.Codec{}.NewDecoder(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dec.Close() }()

	damaged := bytes.Clone(packets[0].Data)
	damaged[3] ^= 0x10
	for name, data := range map[string][]byte{"wrong CRC": damaged, "short frame": {1, 2, 3}} {
		err := dec.Decode(media.Packet{Data: data, PTS: 0, Duration: 3000}, func(audio.Block) error { return nil })
		if !errors.Is(err, media.ErrCorrupt) {
			t.Errorf("%s: %v, want media.ErrCorrupt", name, err)
		}
		if errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: a damaged frame also reports media.ErrUnsupported: %v", name, err)
		}
	}
}

// A password-protected stream is a feature the decoder lacks, not damage.
func TestEncryptedStreamIsUnsupported(t *testing.T) {
	if !errors.Is(tta.ErrEncrypted, media.ErrUnsupported) || errors.Is(tta.ErrEncrypted, media.ErrCorrupt) {
		t.Errorf("ErrEncrypted = %v", tta.ErrEncrypted)
	}
}
