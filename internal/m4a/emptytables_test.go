package m4a

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// box builds an ISO/IEC 14496-12 box (clause 4.2) whose size covers the
// header and the concatenated payload parts.
func mkBox(typ string, parts ...[]byte) []byte {
	payload := bytes.Join(parts, nil)
	return boxBytes(uint32(8+len(payload)), typ, payload)
}

// fullBox prefixes version 0 and the flags of a FullBox (clause 4.2).
func fullBox(typ string, flags uint32, parts ...[]byte) []byte {
	var vf [4]byte
	binary.BigEndian.PutUint32(vf[:], flags&0xffffff)
	return mkBox(typ, append([][]byte{vf[:]}, parts...)...)
}

func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// mp4aEntry is an AudioSampleEntry (14496-12 clause 12.2.3) for AAC-LC at
// 48 kHz in mono, with its esds (ISO/IEC 14496-14 clause 5.6).
func mp4aEntry() []byte {
	entry := make([]byte, 28)
	binary.BigEndian.PutUint16(entry[6:], 1)          // data_reference_index
	binary.BigEndian.PutUint16(entry[16:], 1)         // channelcount
	binary.BigEndian.PutUint16(entry[18:], 16)        // samplesize
	binary.BigEndian.PutUint32(entry[24:], 48000<<16) // samplerate, 16.16
	// AudioSpecificConfig (ISO/IEC 14496-3 clause 1.6.2.1): object type 2
	// (AAC LC), sampling frequency index 3 (48000), channel configuration 1.
	asc := []byte{0x11, 0x88}
	decSpecific := append([]byte{0x05, byte(len(asc))}, asc...)
	// DecoderConfigDescriptor (ISO/IEC 14496-1 clause 7.2.6.6): object type
	// 0x40 (MPEG-4 Audio), stream type 5 (audio) shifted left two with the
	// reserved bit set, buffer size and bit rates zero.
	decConfig := append([]byte{0x40, 0x15, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, decSpecific...)
	decConfig = append([]byte{0x04, byte(len(decConfig))}, decConfig...)
	sl := []byte{0x06, 0x01, 0x02} // SLConfigDescriptor, predefined 2 (MP4)
	es := append([]byte{0, 1, 0}, decConfig...)
	es = append(es, sl...)
	es = append([]byte{0x03, byte(len(es))}, es...)
	return mkBox("mp4a", entry, fullBox("esds", 0, es))
}

// emptyTable is the payload of an stts, stsc or stco with entry_count 0
// (clauses 8.6.1.2, 8.7.4 and 8.7.5).
func emptyTable(typ string) []byte { return fullBox(typ, 0, u32(0)) }

// emptyStsz has sample_size 0 and sample_count 0 (clause 8.7.3.2).
func emptyStsz() []byte { return fullBox("stsz", 0, u32(0), u32(0)) }

// audioMoovFile returns ftyp then a moov with one sound track whose minf holds
// the given children (clauses 8.2 to 8.5).
func audioMoovFile(minf ...[]byte) []byte {
	mvhd := fullBox("mvhd", 0, make([]byte, 8), u32(48000), u32(0), make([]byte, 80))
	tkhd := fullBox("tkhd", 1, make([]byte, 8), u32(1), make([]byte, 68))
	mdhd := fullBox("mdhd", 0, make([]byte, 8), u32(48000), u32(0), make([]byte, 4))
	hdlr := fullBox("hdlr", 0, u32(0), []byte("soun"), make([]byte, 13))
	trak := mkBox("trak", tkhd, mkBox("mdia", mdhd, hdlr, mkBox("minf", minf...)))
	return append(ftypBox(), mkBox("moov", mvhd, trak)...)
}

func stsd() []byte { return fullBox("stsd", 0, u32(1), mp4aEntry()) }

// openBoth opens file as the default AAC reader and as the mp4 container
// does, by track index.
func openBoth(t *testing.T, file []byte) []error {
	t.Helper()
	_, plain := NewReader(bytes.NewReader(file))
	_, indexed := NewReader(bytes.NewReader(file), WithAudioTrack(0))
	return []error{plain, indexed}
}

func TestEmptySampleTablesAreNoAudio(t *testing.T) {
	// A writer that fills the tables when it finishes leaves every table
	// with no entries until then.
	file := audioMoovFile(mkBox("stbl", stsd(), emptyTable("stts"), emptyTable("stsc"), emptyStsz(), emptyTable("stco")))
	for i, err := range openBoth(t, file) {
		if !errors.Is(err, media.ErrNoAudio) {
			t.Errorf("open %d: err = %v; want ErrNoAudio", i, err)
		}
	}
}

func TestTrackWithoutSampleTablesIsNoAudio(t *testing.T) {
	file := audioMoovFile(mkBox("dinf"))
	for i, err := range openBoth(t, file) {
		if !errors.Is(err, media.ErrNoAudio) {
			t.Errorf("open %d: err = %v; want ErrNoAudio", i, err)
		}
	}
}

func TestInconsistentSampleTablesAreNotNoAudio(t *testing.T) {
	cases := map[string][]byte{
		// stsz is mandatory in an stbl that has others (clause 8.7.3.1).
		"missing stsz": mkBox("stbl", stsd(), emptyTable("stts"), emptyTable("stsc"), emptyTable("stco")),
		// No samples, yet one chunk.
		"chunk without samples": mkBox("stbl", stsd(), emptyTable("stts"), emptyTable("stsc"), emptyStsz(),
			fullBox("stco", 0, u32(1), u32(0))),
		// No samples, yet stts times one.
		"timed without samples": mkBox("stbl", stsd(), fullBox("stts", 0, u32(1), u32(1), u32(1024)),
			emptyTable("stsc"), emptyStsz(), emptyTable("stco")),
	}
	for name, stbl := range cases {
		for i, err := range openBoth(t, audioMoovFile(stbl)) {
			if err == nil || errors.Is(err, media.ErrNoAudio) {
				t.Errorf("%s, open %d: err = %v; want a failure other than ErrNoAudio", name, i, err)
			}
		}
	}
	for i, err := range openBoth(t, audioMoovFile(cases["missing stsz"])) {
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("missing stsz, open %d: err = %v; want ErrCorrupt", i, err)
		}
	}
}
