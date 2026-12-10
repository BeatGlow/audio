package caf

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestVLQ(t *testing.T) {
	for _, v := range []uint64{0, 1, 127, 128, 300, 16383, 16384, 1 << 31, 1<<56 - 1} {
		b := appendVLQ(nil, v)
		d := desc{bytesPerPacket: 0, framesPerPacket: 4096}
		table := binary.BigEndian.AppendUint64(nil, 1)
		table = append(table, make([]byte, paktHeaderSize-8)...)
		table = append(table, b...)
		got, err := parsePakt(table, d)
		if err != nil || len(got.offsets) != 2 || uint64(got.offsets[1]) != v {
			t.Errorf("%d: offsets %v, %v", v, got.offsets, err)
		}
	}
}

func TestPaktVariableFrames(t *testing.T) {
	// Packets of unknown size and length carry both numbers.
	table := make([]byte, paktHeaderSize)
	binary.BigEndian.PutUint64(table, 3)
	for _, e := range [][2]uint64{{100, 4096}, {300, 1024}, {1, 7}} {
		table = appendVLQ(appendVLQ(table, e[0]), e[1])
	}
	got, err := parsePakt(table, desc{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.offsets, []int64{0, 100, 400, 401}) || !slices.Equal(got.frames, []int64{0, 4096, 5120, 5127}) {
		t.Errorf("offsets %v frames %v", got.offsets, got.frames)
	}
	// A table cut short keeps its whole entries.
	got, err = parsePakt(table[:len(table)-2], desc{})
	if err != nil || len(got.offsets) != 3 {
		t.Errorf("cut table: %v, %v", got.offsets, err)
	}
	// Fixed-size packets have no entries.
	got, err = parsePakt(table[:paktHeaderSize], desc{bytesPerPacket: 34, framesPerPacket: 64})
	if err != nil || got.offsets != nil {
		t.Errorf("fixed table: %v, %v", got.offsets, err)
	}
}

func TestLayoutRoundTrip(t *testing.T) {
	layouts := []audio.Layout{
		audio.Surround51Layout,
		audio.LayoutFromMask(6, 0x3f),
		audio.LayoutFromMask(8, 0x63f),
		audio.LayoutFromMask(4, 0x33),
		audio.LayoutFromMask(3, 0x7),
		{audio.FrontLeft, audio.FrontRight, audio.Subwoofer},
		{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackCenter},
		{audio.FrontCenter, audio.FrontLeft, audio.FrontRight},
		{"channel-1", "channel-2", "channel-3"},
		{audio.FrontLeft, audio.TopFrontLeft, audio.WideFrontRight, audio.SideLeft},
	}
	for _, layout := range layouts {
		data, err := encodeLayout(layout)
		if err != nil {
			t.Errorf("%v: %v", layout, err)
			continue
		}
		if data == nil {
			t.Errorf("%v: no chan chunk", layout)
			continue
		}
		if got := decodeLayout(data, len(layout)); !slices.Equal(got, layout) {
			t.Errorf("%v came back as %v", layout, got)
		}
	}
	for _, layout := range []audio.Layout{audio.MonoLayout, audio.StereoLayout} {
		if data, err := encodeLayout(layout); data != nil || err != nil {
			t.Errorf("%v: %v, %v", layout, data, err)
		}
	}
	if _, err := encodeLayout(audio.Layout{"speaker-x", "speaker-y", "speaker-z"}); err == nil {
		t.Error("an unknown speaker was described")
	}
}

func TestLayoutTags(t *testing.T) {
	// The tags Core Audio reports in afinfo.
	cases := []struct {
		tag  uint32
		want audio.Layout
	}{
		{101<<16 | 2, audio.StereoLayout},
		{121<<16 | 6, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackLeft, audio.BackRight}},
		{124<<16 | 6, audio.Layout{audio.FrontCenter, audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}},
		{187<<16 | 6, audio.Surround51Layout},
		{128<<16 | 8, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight}},
		{113<<16 | 3, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}},
	}
	for _, c := range cases {
		data := binary.BigEndian.AppendUint32(nil, c.tag)
		data = append(data, make([]byte, 8)...)
		if got := decodeLayout(data, len(c.want)); !slices.Equal(got, c.want) {
			t.Errorf("tag %#x = %v, want %v", c.tag, got, c.want)
		}
		// A tag for another channel count is not trusted.
		if got := decodeLayout(data, len(c.want)+1); got != nil {
			t.Errorf("tag %#x with a wrong count = %v", c.tag, got)
		}
	}
	// A bitmap names the speakers in bit order.
	data := binary.BigEndian.AppendUint32(nil, tagBitmap)
	data = binary.BigEndian.AppendUint32(data, 0x3f)
	data = append(data, 0, 0, 0, 0)
	if got := decodeLayout(data, 6); !slices.Equal(got, audio.LayoutFromMask(6, 0x3f)) {
		t.Errorf("bitmap = %v", got)
	}
	for _, short := range [][]byte{nil, data[:8]} {
		if decodeLayout(short, 6) != nil {
			t.Error("a short chunk was read")
		}
	}
}

func TestInfoParse(t *testing.T) {
	// Count 3, but the third pair is cut off, and invalid UTF-8 ends the read.
	body := binary.BigEndian.AppendUint32(nil, 3)
	body = append(body, "title\x00Song\x00artist\x00Band\x00album\x00Lo"...)
	m := parseInfo(body)
	if m.Title() != "Song" || len(m.Artists()) != 1 || m.Album() != "" {
		t.Errorf("tags %+v", m.SourceTags())
	}
	if len(parseInfo([]byte{0, 0}).SourceTags()) != 0 {
		t.Error("short chunk")
	}
}
