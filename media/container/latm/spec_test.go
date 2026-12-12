package latm_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/latm"
)

// These tests build streams from the bit syntax of ISO/IEC 14496-3 subpart 1:
// AudioSyncStream (1.7.3.1), AudioMuxElement (1.7.3.1), StreamMuxConfig
// (1.7.3.1), PayloadLengthInfo and PayloadMux (1.7.3.1), LatmGetValue
// (1.7.3.2). The semantics are in 1.7.4.

// asc48 is the AudioSpecificConfig of AAC-LC, 48 kHz, two channels, 1024
// sample frames (1.6.2.1, 4.4.1): object type 2 (00010), frequency index 3
// (0011), channel configuration 2 (0010), frameLengthFlag, dependsOnCoreCoder
// and extensionFlag all 0.
var asc48 = []byte{0x11, 0x90}

// bw is an MSB-first bit writer.
type bw struct{ mpeg4audio.BitWriter }

func (w *bw) put(v uint64, n int) { w.Put(v, n) }

// bytes writes whole bytes at the current, possibly unaligned, position.
func (w *bw) bytes(p []byte) {
	for _, b := range p {
		w.Put(uint64(b), 8)
	}
}

// latmValue writes LatmGetValue: bytesForValue (2 bits, count less one) and
// the value in that many bytes.
func (w *bw) latmValue(v uint32, n int) {
	w.Put(uint64(n-1), 2)
	for i := n - 1; i >= 0; i-- {
		w.Put(uint64(v>>(8*i)), 8)
	}
}

// smc holds the StreamMuxConfig fields the tests vary.
type smc struct {
	version      int // audioMuxVersion.
	versionA     int // audioMuxVersionA.
	sameTiming   int // allStreamsSameTimeFraming.
	numSubFrames int
	numProgram   int
	numLayer     int
	asc          []byte
	ascFill      int // Extra fillBits after the ASC, version 1.
	frameLength  int // frameLengthType.
	otherBits    int // otherDataLenBits, 0 for none.
	crc          bool
}

func newSMC() smc { return smc{sameTiming: 1, asc: asc48, frameLength: 0} }

func (c smc) write(w *bw) {
	w.put(uint64(c.version), 1)
	if c.version == 1 {
		w.put(uint64(c.versionA), 1)
		if c.versionA == 1 {
			return
		}
		w.latmValue(0x123, 2) // taraBufferFullness.
	}
	w.put(uint64(c.sameTiming), 1)
	w.put(uint64(c.numSubFrames), 6)
	w.put(uint64(c.numProgram), 4)
	w.put(uint64(c.numLayer), 3)
	if c.version == 0 {
		w.bytes(c.asc) // AudioSpecificConfig() inline.
	} else {
		w.latmValue(uint32(8*len(c.asc)+c.ascFill), 1) // ascLen.
		w.bytes(c.asc)
		w.put(0, c.ascFill) // fillBits.
	}
	w.put(uint64(c.frameLength), 3)
	if c.frameLength == 0 {
		w.put(0xff, 8) // latmBufferFullness.
	}
	if c.otherBits == 0 {
		w.put(0, 1) // otherDataPresent.
	} else {
		w.put(1, 1)
		if c.version == 1 {
			w.latmValue(uint32(c.otherBits), 2)
		} else {
			// otherDataLenEsc and otherDataLenTmp, most significant byte
			// first, the escape set on all but the last.
			w.put(1, 1)
			w.put(uint64(c.otherBits>>8), 8)
			w.put(0, 1)
			w.put(uint64(c.otherBits&0xff), 8)
		}
	}
	if c.crc {
		w.put(1, 1)
		w.put(0xa5, 8) // crcCheckSum.
	} else {
		w.put(0, 1)
	}
}

// element builds one AudioSyncStream frame holding an AudioMuxElement(1).
// With c nil the element sets useSameStreamMux. Each payload gets its
// PayloadLengthInfo, 255 bytes escaped as 255 plus the rest.
func element(c *smc, other int, payloads ...[]byte) []byte {
	var w bw
	if c == nil {
		w.put(1, 1) // useSameStreamMux.
	} else {
		w.put(0, 1)
		c.write(&w)
	}
	for _, p := range payloads {
		n := len(p)
		for ; n >= 255; n -= 255 {
			w.put(255, 8)
		}
		w.put(uint64(n), 8)
		w.bytes(p)
	}
	for ; other > 0; other-- {
		w.put(1, 1) // otherDataBit.
	}
	body := w.Bytes() // Padded with byte_alignment().
	return append([]byte{0x56, 0xe0 | byte(len(body)>>8), byte(len(body))}, body...)
}

func collect(t *testing.T, d *latm.Decoder) [][]byte {
	t.Helper()
	var out [][]byte
	for {
		au, err := d.Next()
		if err != nil {
			t.Fatal(err)
		}
		if au == nil {
			return out
		}
		out = append(out, au)
	}
}

func pattern(n int, seed byte) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = seed + byte(i*7)
	}
	return p
}

func TestUseSameStreamMux(t *testing.T) {
	a, b, c := pattern(21, 1), pattern(300, 2), pattern(5, 3)
	cfg := newSMC()
	d := latm.NewDecoder()
	if d.Config() != nil || d.ConfigChanged() {
		t.Fatal("a new decoder has no config")
	}
	d.Feed(element(&cfg, 0, a))
	d.Feed(element(nil, 0, b)) // 300 bytes: length field 255 then 45.
	d.Feed(element(nil, 0, c))
	got := collect(t, d)
	if len(got) != 3 || !bytes.Equal(got[0], a) || !bytes.Equal(got[1], b) || !bytes.Equal(got[2], c) {
		t.Fatalf("got %d access units", len(got))
	}
	if !bytes.Equal(d.Config(), asc48) || !d.ConfigChanged() || d.ConfigChanged() {
		t.Fatalf("config %x", d.Config())
	}
	// The same config again is no change. A different one is.
	d.Feed(element(&cfg, 0, a))
	collect(t, d)
	if d.ConfigChanged() {
		t.Fatal("same ASC reported as changed")
	}
	cfg.asc = []byte{0x12, 0x10} // 44.1 kHz.
	d.Feed(element(&cfg, 0, a))
	collect(t, d)
	if !d.ConfigChanged() || !bytes.Equal(d.Config(), cfg.asc) {
		t.Fatalf("changed config not reported: %x", d.Config())
	}
}

func TestAudioMuxVersion1(t *testing.T) {
	// ascLen counts the AudioSpecificConfig and the fillBits after it
	// (1.7.4.3.1), so the decoder must return only the 16 bits of the ASC.
	cfg := newSMC()
	cfg.version = 1
	cfg.ascFill = 5
	p := pattern(40, 9)
	d := latm.NewDecoder()
	d.Feed(element(&cfg, 0, p))
	got := collect(t, d)
	if len(got) != 1 || !bytes.Equal(got[0], p) || !bytes.Equal(d.Config(), asc48) {
		t.Fatalf("got %d units, config %x", len(got), d.Config())
	}
	// Version 1 with other data, whose length is a LatmGetValue.
	cfg.otherBits, cfg.crc = 37, true
	d.Feed(element(&cfg, 37, p))
	d.Feed(element(nil, 37, p))
	if got := collect(t, d); len(got) != 2 || !bytes.Equal(got[1], p) {
		t.Fatalf("with other data: %d units", len(got))
	}
}

func TestVersion1ExplicitSBR(t *testing.T) {
	// Hierarchical signalling, object type 5 (1.6.2.1): AAC-LC core at
	// 24 kHz (index 6), SBR output at 48 kHz (index 3), stereo.
	var w bw
	w.put(5, 5)
	w.put(6, 4)
	w.put(2, 4)
	w.put(3, 4) // extensionSamplingFrequencyIndex.
	w.put(2, 5) // audioObjectType.
	w.put(0, 3) // GASpecificConfig flags.
	sbr := w.Bytes()
	cfg := newSMC()
	cfg.version, cfg.asc = 1, sbr
	d := latm.NewDecoder()
	d.Feed(element(&cfg, 0, pattern(10, 1)))
	if got := collect(t, d); len(got) != 1 || !bytes.Equal(d.Config(), sbr) {
		t.Fatalf("config %x, want %x", d.Config(), sbr)
	}
}

func TestOtherDataAndCRCVersion0(t *testing.T) {
	// otherDataLenBits of 300 needs the escape: 0x01 then 0x2c.
	cfg := newSMC()
	cfg.otherBits, cfg.crc = 300, true
	p := pattern(12, 4)
	d := latm.NewDecoder()
	d.Feed(element(&cfg, 300, p))
	d.Feed(element(nil, 300, p))
	got := collect(t, d)
	if len(got) != 2 || !bytes.Equal(got[0], p) || !bytes.Equal(got[1], p) {
		t.Fatalf("got %d units", len(got))
	}
}

func TestSubFrames(t *testing.T) {
	// numSubFrames 2 means three PayloadLengthInfo and PayloadMux pairs.
	cfg := newSMC()
	cfg.numSubFrames = 2
	a, b, c := pattern(3, 1), pattern(255, 2), pattern(1, 3)
	d := latm.NewDecoder()
	d.Feed(element(&cfg, 0, a, b, c))
	got := collect(t, d)
	if len(got) != 3 || !bytes.Equal(got[0], a) || !bytes.Equal(got[1], b) || !bytes.Equal(got[2], c) {
		t.Fatalf("got %d units", len(got))
	}
}

func TestTruncated(t *testing.T) {
	cfg := newSMC()
	frame := element(&cfg, 0, pattern(50, 1))
	for cut := range len(frame) {
		d := latm.NewDecoder()
		d.Feed(frame[:cut])
		au, err := d.Next()
		if au != nil || err != nil {
			t.Fatalf("cut at %d: %v, %v", cut, au, err)
		}
		d.Feed(frame[cut:])
		if got := collect(t, d); len(got) != 1 {
			t.Fatalf("cut at %d: %d units after the rest arrived", cut, len(got))
		}
	}
}

func TestCorruptElement(t *testing.T) {
	cfg := newSMC()
	good := element(&cfg, 0, pattern(20, 1))
	// The length field claims 100 payload bytes, the element holds 20.
	var w bw
	w.put(0, 1)
	cfg.write(&w)
	w.put(100, 8)
	w.bytes(pattern(20, 1))
	body := w.Bytes()
	bad := append([]byte{0x56, 0xe0, byte(len(body))}, body...)

	d := latm.NewDecoder()
	d.Feed(bad)
	d.Feed(good)
	_, err := d.Next()
	if !errors.Is(err, media.ErrCorrupt) {
		t.Fatalf("got %v", err)
	}
	if got := collect(t, d); len(got) != 1 || !bytes.Equal(got[0], pattern(20, 1)) {
		t.Fatalf("no resynchronization: %d units", len(got))
	}
	if d.Config() == nil {
		t.Fatal("the good element's config is lost")
	}

	// A StreamMuxConfig cut short is corrupt as well (useSameStreamMux 0,
	// audioMuxVersion 0, then the fields run out), and does not replace the
	// config the decoder holds.
	short := []byte{0x56, 0xe0, 0x02, 0x20, 0x00}
	d.Feed(short)
	d.Feed(good)
	if _, err := d.Next(); !errors.Is(err, media.ErrCorrupt) {
		t.Fatalf("short config: %v", err)
	}
	collect(t, d)
	if !bytes.Equal(d.Config(), asc48) {
		t.Fatalf("config %x", d.Config())
	}
}

func TestGarbageBeforeSync(t *testing.T) {
	cfg := newSMC()
	p := pattern(30, 5)
	// No 0x56 byte in the garbage, and one 0x56 not followed by 111.
	garbage := []byte{0x00, 0xff, 0x12, 0x56, 0x10, 0x99, 0x01}
	d := latm.NewDecoder()
	d.Feed(garbage)
	if au, err := d.Next(); au != nil || err != nil {
		t.Fatalf("garbage alone: %v, %v", au, err)
	}
	d.Feed(element(&cfg, 0, p))
	if got := collect(t, d); len(got) != 1 || !bytes.Equal(got[0], p) {
		t.Fatalf("got %d units", len(got))
	}
	// A sync word split across Feed calls.
	frame := element(nil, 0, p)
	d.Feed(append(bytes.Clone(garbage), frame[0]))
	collect(t, d)
	d.Feed(frame[1:])
	if got := collect(t, d); len(got) != 1 || !bytes.Equal(got[0], p) {
		t.Fatalf("split sync word: %d units", len(got))
	}
}

func TestUnsupported(t *testing.T) {
	good := newSMC()
	tests := []struct {
		name string
		edit func(*smc)
	}{
		{"audioMuxVersionA", func(c *smc) { c.version, c.versionA = 1, 1 }},
		{"two programs", func(c *smc) { c.numProgram = 1 }},
		{"two layers", func(c *smc) { c.numLayer = 1 }},
		{"frameLengthType 1", func(c *smc) { c.frameLength = 1 }},
		{"separate time framing", func(c *smc) { c.sameTiming = 0 }},
		{"CELP object type", func(c *smc) { c.asc = []byte{0x40, 0x10} }}, // Object type 8.
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newSMC()
			tt.edit(&c)
			d := latm.NewDecoder()
			d.Feed(element(&c, 0, pattern(8, 1)))
			d.Feed(element(&good, 0, pattern(8, 2)))
			_, err := d.Next()
			if !errors.Is(err, media.ErrUnsupported) {
				t.Fatalf("got %v", err)
			}
			// The decoder moves on to the supported frame.
			if got := collect(t, d); len(got) != 1 {
				t.Fatalf("%d units after the unsupported frame", len(got))
			}
		})
	}
}

func TestProgramConfigASC(t *testing.T) {
	// channelConfiguration 0 puts a program_config_element in the ASC
	// (4.4.1.1), byte aligned relative to the ASC. Version 0 has no length
	// field, so the parser must find its end: object type 2, 48 kHz, one
	// front channel element, a 3-byte comment.
	var w bw
	w.put(2, 5)
	w.put(3, 4)
	w.put(0, 4) // channelConfiguration.
	w.put(0, 3) // frameLengthFlag, dependsOnCoreCoder, extensionFlag.
	w.put(0, 4) // element_instance_tag.
	w.put(1, 2) // object_type.
	w.put(3, 4) // sampling_frequency_index.
	w.put(1, 4) // num_front_channel_elements.
	w.put(0, 4) // num_side.
	w.put(0, 4) // num_back.
	w.put(0, 2) // num_lfe.
	w.put(0, 3) // num_assoc_data.
	w.put(0, 4) // num_valid_cc.
	w.put(0, 3) // The three mixdown present flags.
	w.put(0, 1) // front is_cpe.
	w.put(0, 4) // front tag.
	w.put(0, 1) // Pad to a byte boundary relative to the ASC start.
	w.put(3, 8) // comment_field_bytes.
	w.bytes([]byte("abc"))
	asc := w.Bytes()
	cfg := newSMC()
	cfg.asc = asc
	p := pattern(9, 1)
	d := latm.NewDecoder()
	d.Feed(element(&cfg, 0, p))
	if got := collect(t, d); len(got) != 1 || !bytes.Equal(got[0], p) || !bytes.Equal(d.Config(), asc) {
		t.Fatalf("config %x, want %x", d.Config(), asc)
	}
}
