package matroska_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"math/bits"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
)

// A small EBML writer for hand-built files.

func vsize(n int) []byte {
	w := (bits.Len64(uint64(n)+1) + 6) / 7
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], 1<<(7*w)|uint64(n))
	return raw[8-w:]
}

func idBytes(id uint32) []byte {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], id)
	w := (bits.Len32(id) + 7) / 8
	return raw[4-w:]
}

func el(id uint32, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	return bytes.Join([][]byte{idBytes(id), vsize(len(body)), body}, nil)
}

// unknown writes an element whose size is unknown.
func unknown(id uint32, parts ...[]byte) []byte {
	return bytes.Join(append([][]byte{idBytes(id), {0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}}, parts...), nil)
}

func uintEl(id uint32, v uint64) []byte {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], v)
	w := max(1, (bits.Len64(v)+7)/8)
	return el(id, raw[8-w:])
}

func intEl(id uint32, v int64) []byte {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], uint64(v))
	return el(id, raw[:])
}

func floatEl(id uint32, v float64) []byte {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], math.Float64bits(v))
	return el(id, raw[:])
}

func strEl(id uint32, s string) []byte { return el(id, []byte(s)) }

// trackSpec describes a hand-built audio track.
type trackDef struct {
	number     uint64
	uid        uint64
	codec      string
	private    []byte
	rate       float64
	channels   uint64
	bits       uint64
	notDefault bool
	disabled   bool
	encoded    bool
	defaultDur uint64
	delay      uint64
	kind       uint64 // Zero for audio.
}

func (d trackDef) entry() []byte {
	kind := d.kind
	if kind == 0 {
		kind = 2
	}
	parts := [][]byte{uintEl(0xd7, d.number), uintEl(0x73c5, d.uid), uintEl(0x83, kind), strEl(0x86, d.codec)}
	if d.notDefault {
		parts = append(parts, uintEl(0x88, 0))
	}
	if d.disabled {
		parts = append(parts, uintEl(0xb9, 0))
	}
	if d.encoded {
		parts = append(parts, el(0x6d80, el(0x6240, uintEl(0x5031, 0))))
	}
	if d.defaultDur != 0 {
		parts = append(parts, uintEl(0x23e383, d.defaultDur))
	}
	if d.delay != 0 {
		parts = append(parts, uintEl(0x56aa, d.delay))
	}
	if len(d.private) != 0 {
		parts = append(parts, el(0x63a2, d.private))
	}
	audio := [][]byte{floatEl(0xb5, d.rate), uintEl(0x9f, d.channels)}
	if d.bits != 0 {
		audio = append(audio, uintEl(0x6264, d.bits))
	}
	parts = append(parts, el(0xe1, audio...))
	return el(0xae, parts...)
}

// blockDef is one block of a hand-built cluster.
type blockDef struct {
	track   uint64
	rel     int16
	lacing  byte // 0 none, 2 Xiph, 4 fixed, 6 EBML.
	frames  [][]byte
	padding *int64
	dur     *uint64
	group   bool
}

func (b blockDef) element() []byte {
	var body []byte
	body = bytes.Join([][]byte{trackVint(b.track), {byte(uint16(b.rel) >> 8), byte(b.rel), b.lacing}}, nil)
	switch b.lacing {
	case 0:
		body = append(body, b.frames[0]...)
	case 2:
		body = append(body, byte(len(b.frames)-1))
		for _, f := range b.frames[:len(b.frames)-1] {
			n := len(f)
			for n >= 255 {
				body = append(body, 255)
				n -= 255
			}
			body = append(body, byte(n))
		}
		body = append(body, bytes.Join(b.frames, nil)...)
	case 4:
		body = append(body, byte(len(b.frames)-1))
		body = append(body, bytes.Join(b.frames, nil)...)
	case 6:
		body = append(body, byte(len(b.frames)-1))
		body = append(body, ebmlLaceSizes(b.frames)...)
		body = append(body, bytes.Join(b.frames, nil)...)
	}
	if !b.group {
		return el(0xa3, body)
	}
	parts := [][]byte{el(0xa1, body)}
	if b.padding != nil {
		parts = append(parts, intEl(0x75a2, *b.padding))
	}
	if b.dur != nil {
		parts = append(parts, uintEl(0x9b, *b.dur))
	}
	return el(0xa0, parts...)
}

func trackVint(n uint64) []byte {
	if n < 127 {
		return []byte{byte(0x80 | n)}
	}
	return []byte{byte(0x40 | n>>8), byte(n)}
}

// ebmlLaceSizes writes the sizes of all but the last frame: the first as an
// unsigned vint and the rest as signed differences.
func ebmlLaceSizes(frames [][]byte) []byte {
	var out []byte
	for i, f := range frames[:len(frames)-1] {
		if i == 0 {
			out = append(out, vsize(len(f))...)
			continue
		}
		diff := len(f) - len(frames[i-1])
		w := 1
		for diff < -((1<<(7*w-1))-1) || diff > (1<<(7*w-1))-1 {
			w++
		}
		v := uint64(diff + (1<<(7*w-1) - 1))
		var raw [8]byte
		binary.BigEndian.PutUint64(raw[:], 1<<(7*w)|v)
		out = append(out, raw[8-w:]...)
	}
	return out
}

type clusterDef struct {
	ts     uint64
	blocks []blockDef
	size   bool // Unknown size.
}

func (c clusterDef) element() []byte {
	parts := [][]byte{uintEl(0xe7, c.ts)}
	for _, b := range c.blocks {
		parts = append(parts, b.element())
	}
	if c.size {
		return unknown(0x1f43b675, parts...)
	}
	return el(0x1f43b675, parts...)
}

// fileDef builds a whole file.
type fileDef struct {
	docType    string
	scale      uint64
	title      string
	tracks     []trackDef
	clusters   []clusterDef
	cues       bool
	unknownSeg bool
	tags       []byte
	attach     []byte
	afterTags  []byte // A Tags element after the clusters.
}

func (f fileDef) bytes() []byte {
	doc := f.docType
	if doc == "" {
		doc = "matroska"
	}
	head := el(0x1a45dfa3, uintEl(0x4286, 1), strEl(0x4282, doc), uintEl(0x4287, 4), uintEl(0x4285, 2))
	info := []byte{}
	if f.scale != 0 {
		info = append(info, uintEl(0x2ad7b1, f.scale)...)
	}
	if f.title != "" {
		info = append(info, strEl(0x7ba9, f.title)...)
	}
	var body []byte
	body = append(body, el(0x1549a966, info)...)
	var entries [][]byte
	for _, t := range f.tracks {
		entries = append(entries, t.entry())
	}
	body = append(body, el(0x1654ae6b, entries...)...)
	body = append(body, f.tags...)
	body = append(body, f.attach...)
	segStart := len(body)
	_ = segStart
	var cues [][]byte
	for _, c := range f.clusters {
		if f.cues {
			ct := uint64(0)
			if len(c.blocks) > 0 {
				ct = c.ts
			}
			cues = append(cues, el(0xbb, uintEl(0xb3, ct), el(0xb7, uintEl(0xf7, f.tracks[0].number), uintEl(0xf1, uint64(len(body))))))
		}
		body = append(body, c.element()...)
	}
	if f.cues {
		body = append(body, el(0x1c53bb6b, cues...)...)
	}
	body = append(body, f.afterTags...)
	if f.unknownSeg {
		return bytes.Join([][]byte{head, idBytes(0x18538067), {0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, body}, nil)
	}
	return bytes.Join([][]byte{head, el(0x18538067, body)}, nil)
}

func input(b []byte) media.Input {
	return media.Input{Reader: bytes.NewReader(b), At: bytes.NewReader(b), Size: int64(len(b))}
}

func forwardInput(b []byte) media.Input {
	return media.Input{Reader: struct{ io.Reader }{bytes.NewReader(b)}, Size: -1}
}

func open(t testing.TB, b []byte, o media.DemuxOptions) media.Demuxer {
	t.Helper()
	d, err := matroska.Container{}.NewDemuxer(context.Background(), input(b), o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func openForward(t testing.TB, b []byte) media.Demuxer {
	t.Helper()
	d, err := matroska.Container{}.NewDemuxer(context.Background(), forwardInput(b), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// packets reads every packet, copying the data.
func packets(t testing.TB, d media.Demuxer) []media.Packet {
	t.Helper()
	var out []media.Packet
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("read packet %d: %v", len(out), err)
		}
		p.Data = bytes.Clone(p.Data)
		out = append(out, p)
	}
}

func pcm16(frames int, seed int) []byte {
	b := make([]byte, frames*2)
	for i := range frames {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(seed+i)))
	}
	return b
}
