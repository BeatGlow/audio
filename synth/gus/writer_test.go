package gus

import (
	"bytes"
	"encoding/binary"
	"math"
)

// tWave is one wave sample of a test patch.
type tWave struct {
	name      string
	data      []byte // raw wave data; use pcm16 and pcm8 to make it.
	rate      uint16
	fractions byte
	loopStart uint32 // bytes.
	loopEnd   uint32
	low, high uint32 // milliHz.
	root      uint32
	balance   byte
	rates     [6]byte
	offsets   [6]byte
	tremolo   [3]byte // sweep, rate, depth.
	vibrato   [3]byte
	modes     byte
	scaleFreq int16
	scaleFact uint16
}

// tPatch is a test patch file.
type tPatch struct {
	magic        string // "GF1PATCH110" when empty.
	id           string // "ID#000002" when empty.
	desc, name   string
	noInstrument bool // the header counts no instrument.
	noLayer      bool // the instrument counts no layer.
	waves        []tWave
	waveCount    int // the count in the layer header; len(waves) when 0.
}

// newWave is a looping, flat envelope 16 bit wave that covers every key at
// the root frequency of A4.
func newWave(data []byte) tWave {
	return tWave{
		name: "wave", data: data, rate: 44100,
		low: 1, high: 20000000, root: 440000,
		balance: 7, scaleFact: 1024, scaleFreq: 60,
		modes:   mode16Bit,
		rates:   [6]byte{63, 63, 63, 63, 63, 63},
		offsets: [6]byte{255, 255, 255, 0, 0, 0},
	}
}

func (p tPatch) bytes() []byte {
	le := binary.LittleEndian
	var b bytes.Buffer
	hdr := make([]byte, headerSize)
	magic := p.magic
	if magic == "" {
		magic = "GF1PATCH110"
	}
	id := p.id
	if id == "" {
		id = "ID#000002"
	}
	copy(hdr, magic)
	copy(hdr[12:], id)
	copy(hdr[22:82], p.desc)
	if !p.noInstrument {
		hdr[82] = 1
	}
	le.PutUint16(hdr[85:], uint16(len(p.waves)))
	b.Write(hdr)

	ih := make([]byte, instHeaderSize)
	le.PutUint16(ih, 0)
	copy(ih[2:18], p.name)
	if !p.noLayer {
		ih[22] = 1
	}
	b.Write(ih)

	lh := make([]byte, layerSize)
	n := p.waveCount
	if n == 0 {
		n = len(p.waves)
	}
	lh[6] = byte(n)
	b.Write(lh)

	for _, w := range p.waves {
		h := make([]byte, waveSize)
		copy(h, w.name)
		h[7] = w.fractions
		le.PutUint32(h[8:], uint32(len(w.data)))
		le.PutUint32(h[12:], w.loopStart)
		le.PutUint32(h[16:], w.loopEnd)
		le.PutUint16(h[20:], w.rate)
		le.PutUint32(h[22:], w.low)
		le.PutUint32(h[26:], w.high)
		le.PutUint32(h[30:], w.root)
		le.PutUint16(h[34:], 1)
		h[36] = w.balance
		copy(h[37:43], w.rates[:])
		copy(h[43:49], w.offsets[:])
		copy(h[49:52], w.tremolo[:])
		copy(h[52:55], w.vibrato[:])
		h[55] = w.modes
		le.PutUint16(h[56:], uint16(w.scaleFreq))
		le.PutUint16(h[58:], w.scaleFact)
		b.Write(h)
		b.Write(w.data)
	}
	return b.Bytes()
}

// pcm16 returns signed 16 bit little endian data.
func pcm16(v ...int16) []byte {
	out := make([]byte, 2*len(v))
	for i, s := range v {
		binary.LittleEndian.PutUint16(out[2*i:], uint16(s))
	}
	return out
}

// sine16 is n frames of a sine with the given period in frames.
func sine16(n int, period float64) []byte {
	v := make([]int16, n)
	for i := range v {
		v[i] = int16(math.Round(20000 * math.Sin(2*math.Pi*float64(i)/period)))
	}
	return pcm16(v...)
}

// constant16 is n frames of one value.
func constant16(n int, v int16) []byte {
	s := make([]int16, n)
	for i := range s {
		s[i] = v
	}
	return pcm16(s...)
}
