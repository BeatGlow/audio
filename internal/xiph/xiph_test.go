package xiph_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/xiph"
	"github.com/BeatGlow/audio/media"
)

// A wrong lacing round trip corrupts the Vorbis headers of every Ogg and
// Matroska file the module reads or writes.
func TestLaceRoundTrip(t *testing.T) {
	for _, sizes := range [][]int{{0, 0, 0}, {30, 61, 5}, {254, 255, 256}, {510, 511, 1}, {1}, {3, 2, 1, 0}} {
		packets := make([][]byte, len(sizes))
		for i, n := range sizes {
			packets[i] = bytes.Repeat([]byte{byte(i + 1)}, n)
		}
		got, err := xiph.Unlace(xiph.Lace(packets), len(packets))
		if err != nil {
			t.Fatalf("sizes %v: %v", sizes, err)
		}
		for i := range packets {
			if !bytes.Equal(got[i], packets[i]) {
				t.Errorf("sizes %v: packet %d is %d bytes, want %d", sizes, i, len(got[i]), len(packets[i]))
			}
		}
	}
}

// Malformed CodecPrivate must be refused instead of read past its end.
func TestUnlaceRejectsMalformed(t *testing.T) {
	tests := []struct {
		name  string
		data  []byte
		count int
	}{
		{"empty", nil, 3},
		{"count mismatch", []byte{1, 1, 'a', 'b'}, 3},
		{"zero count", []byte{0}, 0},
		{"length ends mid-run", []byte{2, 255}, 3},
		{"first packet past end", []byte{2, 9, 1, 'a'}, 3},
		{"second packet past end", []byte{2, 1, 9, 'a', 'b'}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := xiph.Unlace(tt.data, tt.count); !errors.Is(err, xiph.ErrLacing) || !errors.Is(err, media.ErrCorrupt) {
				t.Fatalf("error %v, want ErrLacing and ErrCorrupt", err)
			}
		})
	}
}

// A wrong packet length shifts every Opus timestamp of a stream.
func TestPacketTicks(t *testing.T) {
	tests := []struct {
		name string
		p    []byte
		want int64
		ok   bool
	}{
		{"empty", nil, 0, false},
		{"silk 20 ms one frame", []byte{1 << 3}, 960, true},
		{"hybrid 10 ms two frames", []byte{12<<3 | 1}, 960, true},
		{"celt 2.5 ms", []byte{16 << 3}, 120, true},
		{"celt 20 ms three frames", []byte{19<<3 | 3, 3}, 2880, true},
		{"code 3 without count", []byte{19<<3 | 3}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := xiph.PacketTicks(tt.p); got != tt.want || ok != tt.ok {
				t.Fatalf("got %d, %v, want %d, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

// opusHead builds a 48 kHz, 312 sample pre-skip header. Family 0 has no
// mapping table.
func opusHead(version, channels, family byte, streams, coupled byte, mapping ...byte) []byte {
	head := append([]byte("OpusHead"), version, channels, 0x38, 0x01, 0x80, 0xbb, 0, 0, 0, 0, family)
	if family != 0 {
		head = append(head, streams, coupled)
		head = append(head, mapping...)
	}
	return head
}

// An accepted OpusHead with a bad mapping would drive the decoder out of
// range, and a rejected valid one would hide the stream.
func TestParseHead(t *testing.T) {
	h, err := xiph.ParseHead(opusHead(1, 2, 0, 0, 0))
	if err != nil || h.Channels != 2 || h.PreSkip != 312 || h.InputRate != 48000 || h.Streams != 1 || h.Coupled != 1 {
		t.Fatalf("stereo head: %+v, %v", h, err)
	}
	h, err = xiph.ParseHead(opusHead(1, 3, 1, 2, 1, 0, 2, 1))
	if err != nil || !bytes.Equal(h.Mapping, []byte{0, 2, 1}) || len(h.Layout()) != 3 || h.Layout()[1] != audio.FrontCenter {
		t.Fatalf("family 1 head: %+v, %v", h, err)
	}
	h, err = xiph.ParseHead(opusHead(1, 3, 255, 3, 0, 0, 1, 255))
	if err != nil || h.Layout()[0] != audio.Channel("channel-1") {
		t.Fatalf("family 255 head: %+v, %v", h, err)
	}

	tests := []struct {
		name string
		head []byte
		want error
	}{
		{"short", []byte("OpusHead"), xiph.ErrMalformed},
		{"version 16", opusHead(16, 2, 0, 0, 0), xiph.ErrUnsupported},
		{"three channels family 0", opusHead(1, 3, 0, 0, 0), xiph.ErrMalformed},
		{"nine channels family 1", opusHead(1, 9, 1, 9, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8), xiph.ErrMalformed},
		{"unknown family", opusHead(1, 2, 7, 1, 0, 0, 0), xiph.ErrUnsupported},
		{"truncated mapping", opusHead(1, 2, 1, 1, 1, 0), xiph.ErrMalformed},
		{"no streams", opusHead(1, 2, 1, 0, 0, 0, 0), xiph.ErrMalformed},
		{"coupled above streams", opusHead(1, 2, 1, 1, 2, 0, 0), xiph.ErrMalformed},
		{"mapping index past streams", opusHead(1, 2, 1, 1, 0, 0, 2), xiph.ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := xiph.ParseHead(tt.head); !errors.Is(err, tt.want) {
				t.Fatalf("error %v, want %v", err, tt.want)
			}
		})
	}
}
