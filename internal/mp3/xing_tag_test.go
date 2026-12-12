package mp3_test

import (
	"encoding/binary"
	"testing"

	core "github.com/BeatGlow/audio/internal/mp3"
)

// The layouts below follow the public Xing VBR header description: after the
// frame header (ISO/IEC 11172-3 clause 2.4.1.3, no CRC) and the side
// information (17 bytes for MPEG-1 mono, 32 for stereo, 9 for MPEG-2 mono) come
// "Xing" or "Info", 4 bytes of flags, then the frames (flag 1), bytes (flag 2),
// TOC of 100 bytes (flag 4) and quality (flag 8) fields, each present only when
// its flag is set. The VBRI layout (Fraunhofer) is at offset 36: "VBRI",
// version, delay, quality (2 bytes each), bytes and frames (4 bytes each).

func xingFrame(mpeg1Mono bool, id string, flags uint32, fields ...[]byte) []byte {
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00}) // MPEG-1 Layer III, no CRC, 128 kbit/s, 44.1 kHz.
	offset := 4 + 32
	if mpeg1Mono {
		frame[3] = 0xc0
		offset = 4 + 17
	}
	copy(frame[offset:], id)
	binary.BigEndian.PutUint32(frame[offset+4:], flags)
	offset += 8
	for _, f := range fields {
		offset += copy(frame[offset:], f)
	}
	return frame
}

func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func TestParseXingTag(t *testing.T) {
	toc := make([]byte, 100)
	for i := range toc {
		toc[i] = byte(i * 2)
	}
	frame := xingFrame(false, "Xing", 0xf, be32(1234), be32(567890), toc, be32(77))
	tag, ok := core.ParseXingTag(frame, 44100, 2)
	if !ok || !tag.HasFrames || tag.Frames != 1234 || !tag.HasBytes || tag.Bytes != 567890 || !tag.HasTOC {
		t.Fatalf("all fields: %+v, %v", tag, ok)
	}
	if string(tag.TOC[:]) != string(toc) {
		t.Error("TOC differs")
	}
	if want := 4 + 32 + 8 + 4 + 4 + 100 + 4; tag.LAMEOffset != want {
		t.Errorf("LAME offset %d, want %d", tag.LAMEOffset, want)
	}
	frames, lame, ok := core.ParseXing(frame, 44100, 2)
	if !ok || frames != 1234 || lame != tag.LAMEOffset {
		t.Errorf("ParseXing: %d, %d, %v", frames, lame, ok)
	}

	// Info with only the byte count and the TOC: the frame count stays absent.
	frame = xingFrame(false, "Info", 6, be32(1000), toc)
	tag, ok = core.ParseXingTag(frame, 44100, 2)
	if !ok || tag.HasFrames || !tag.HasBytes || tag.Bytes != 1000 || !tag.HasTOC || tag.TOC[99] != 198 {
		t.Errorf("bytes and TOC: %+v, %v", tag, ok)
	}

	// Mono has 17 bytes of side information.
	frame = xingFrame(true, "Xing", 1, be32(9))
	if tag, ok = core.ParseXingTag(frame, 44100, 1); !ok || tag.Frames != 9 || tag.HasBytes || tag.HasTOC {
		t.Errorf("mono: %+v, %v", tag, ok)
	}

	// Not a tag, and a tag cut short.
	if _, ok = core.ParseXingTag(xingFrame(false, "Xin?", 1, be32(9)), 44100, 2); ok {
		t.Error("accepted a wrong id")
	}
	if _, ok = core.ParseXingTag(xingFrame(false, "Xing", 4, toc)[:4+32+8+50], 44100, 2); ok {
		t.Error("accepted a truncated TOC")
	}
	if _, ok = core.ParseXingTag(nil, 44100, 2); ok {
		t.Error("accepted an empty frame")
	}
}

func TestParseVBRITag(t *testing.T) {
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	copy(frame[36:], "VBRI")
	binary.BigEndian.PutUint16(frame[40:], 1)
	binary.BigEndian.PutUint32(frame[46:], 424242)
	binary.BigEndian.PutUint32(frame[50:], 9999)
	tag, ok := core.ParseVBRITag(frame)
	if !ok || tag.Bytes != 424242 || tag.Frames != 9999 {
		t.Errorf("tag %+v, %v", tag, ok)
	}
	if frames, ok := core.ParseVBRI(frame); !ok || frames != 9999 {
		t.Errorf("ParseVBRI %d, %v", frames, ok)
	}
	if _, ok := core.ParseVBRITag(frame[:60]); ok {
		t.Error("accepted a short frame")
	}
	copy(frame[36:], "VBRX")
	if _, ok := core.ParseVBRITag(frame); ok {
		t.Error("accepted a wrong id")
	}
}
