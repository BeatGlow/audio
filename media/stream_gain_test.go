package media_test

import (
	"encoding/binary"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// openHead builds an OpusHead of RFC 7845 section 5.1: signature, version 1,
// channel count, pre-skip, input rate, Q7.8 output gain and mapping family 0.
func openHead(gain int16) []byte {
	h := []byte("OpusHead")
	h = append(h, 1, 2)
	h = binary.LittleEndian.AppendUint16(h, 312)
	h = binary.LittleEndian.AppendUint32(h, 48000)
	h = binary.LittleEndian.AppendUint16(h, uint16(gain))
	return append(h, 0)
}

func TestStreamOutputGain(t *testing.T) {
	tests := []struct {
		name   string
		stream media.Stream
		db     float64
		ok     bool
	}{
		{"zero", media.Stream{Codec: "opus", Config: openHead(0)}, 0, true},
		{"positive", media.Stream{Codec: "opus", Config: openHead(256)}, 1, true},
		{"negative", media.Stream{Codec: "opus", Config: openHead(-3 * 256 / 2)}, -1.5, true},
		{"minimum", media.Stream{Codec: "opus", Config: openHead(-32768)}, -128, true},
		{"maximum", media.Stream{Codec: "opus", Config: openHead(32767)}, 32767.0 / 256, true},
		{"no codec set", media.Stream{Config: openHead(512)}, 2, true},
		{"other codec", media.Stream{Codec: "flac", Config: openHead(512)}, 0, false},
		{"short", media.Stream{Codec: "opus", Config: openHead(512)[:18]}, 0, false},
		{"bad signature", media.Stream{Codec: "opus", Config: append([]byte("OpusTail"), make([]byte, 11)...)}, 0, false},
		{"unknown version", media.Stream{Codec: "opus", Config: append([]byte(nil), openHead(0)...)}, 0, false},
	}
	tests[len(tests)-1].stream.Config[8] = 0x10
	for _, tt := range tests {
		db, ok := tt.stream.OutputGain()
		if db != tt.db || ok != tt.ok {
			t.Errorf("%s: OutputGain = %v, %v; want %v, %v", tt.name, db, ok, tt.db, tt.ok)
		}
	}
}
