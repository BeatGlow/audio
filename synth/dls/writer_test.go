package dls

import (
	"bytes"
	"encoding/binary"
	"math"
)

// A minimal DLS writer for tests.

type tConn struct {
	src, ctl, dst, trans uint16
	scale                int32
}

// sc is a lScale value for a number of units.
func sc(units float64) int32 { return int32(math.Round(units * 65536)) }

// gainSc is a lScale value for dB.
func gainSc(db float64) int32 { return int32(math.Round(db * 655360)) }

func tc(s ...tConn) []tConn { return s }

// c builds a connection from a source to a destination without control.
func c(src, dst uint16, scale int32) tConn { return tConn{src: src, dst: dst, scale: scale} }

type tLoop struct{ typ, start, length uint32 }

type tWsmp struct {
	unity uint16
	tune  int16
	gain  int32
	loops []tLoop
}

type tRegion struct {
	keyLo, keyHi uint16
	velLo, velHi uint16
	group        uint16
	wsmp         *tWsmp
	noLink       bool
	wave         uint32 // index into the pool table.
	channel      uint32
	conns        []tConn
	v2           bool // rgn2 and lar2/art2.
}

func newRegion(wave uint32) tRegion {
	return tRegion{keyHi: 127, velHi: 127, wave: wave, channel: 1}
}

type tIns struct {
	name    string
	bank    uint32
	program uint32
	conns   []tConn
	regions []tRegion
	v2      bool
}

type tWave struct {
	name     string
	tag      uint16 // 0 means PCM.
	channels uint16 // 0 means 1.
	bits     uint16 // 0 means 16.
	rate     uint32
	data     []byte
	wsmp     *tWsmp
}

// pcm16 encodes 16-bit samples.
func pcm16(v ...int16) []byte {
	var b bytes.Buffer
	for _, s := range v {
		_ = binary.Write(&b, binary.LittleEndian, s)
	}
	return b.Bytes()
}

type tDLS struct {
	name    string
	ins     []tIns
	waves   []tWave
	cues    []int // wave of each cue; nil is the identity.
	noPtbl  bool
	noColh  bool
	noWvpl  bool
	version [2]uint16
}

func wchunk(id string, body []byte) []byte {
	var b bytes.Buffer
	b.WriteString(id)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(body))) // bytes.Buffer never fails.
	b.Write(body)
	if len(body)&1 == 1 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

func list(kind string, parts ...[]byte) []byte {
	return wchunk("LIST", append([]byte(kind), bytes.Join(parts, nil)...))
}

func le(v ...any) []byte {
	var b bytes.Buffer
	for _, x := range v {
		_ = binary.Write(&b, binary.LittleEndian, x) // bytes.Buffer never fails.
	}
	return b.Bytes()
}

func (w *tWsmp) bytes() []byte {
	b := le(uint32(20), w.unity, w.tune, w.gain, uint32(0), uint32(len(w.loops)))
	for _, l := range w.loops {
		b = append(b, le(uint32(16), l.typ, l.start, l.length)...)
	}
	return b
}

func art(id string, conns []tConn) []byte {
	b := le(uint32(8), uint32(len(conns)))
	for _, c := range conns {
		b = append(b, le(c.src, c.ctl, c.dst, c.trans, c.scale)...)
	}
	return wchunk(id, b)
}

func artList(v2 bool, conns []tConn) []byte {
	if v2 {
		return list("lar2", art("art2", conns))
	}
	return list("lart", art("art1", conns))
}

func (r tRegion) bytes() []byte {
	parts := [][]byte{wchunk("rgnh", le(r.keyLo, r.keyHi, r.velLo, r.velHi, uint16(0), r.group))}
	if r.wsmp != nil {
		parts = append(parts, wchunk("wsmp", r.wsmp.bytes()))
	}
	if !r.noLink {
		parts = append(parts, wchunk("wlnk", le(uint16(0), uint16(0), r.channel, r.wave)))
	}
	if r.conns != nil {
		parts = append(parts, artList(r.v2, r.conns))
	}
	kind := "rgn "
	if r.v2 {
		kind = "rgn2"
	}
	return list(kind, parts...)
}

func (in tIns) bytes() []byte {
	var rgns [][]byte
	for _, r := range in.regions {
		rgns = append(rgns, r.bytes())
	}
	parts := [][]byte{
		wchunk("insh", le(uint32(len(in.regions)), in.bank, in.program)),
		list("lrgn", rgns...),
	}
	if in.conns != nil {
		parts = append(parts, artList(in.v2, in.conns))
	}
	parts = append(parts, list("INFO", wchunk("INAM", []byte(in.name+"\x00"))))
	return list("ins ", parts...)
}

func (w tWave) bytes() []byte {
	tag, ch, bits := w.tag, w.channels, w.bits
	if tag == 0 {
		tag = 1
	}
	if ch == 0 {
		ch = 1
	}
	if bits == 0 {
		bits = 16
	}
	rate := w.rate
	if rate == 0 {
		rate = 22050
	}
	align := ch * bits / 8
	parts := [][]byte{
		wchunk("fmt ", le(tag, ch, rate, rate*uint32(align), align, bits)),
		wchunk("data", w.data),
	}
	if w.wsmp != nil {
		parts = append(parts, wchunk("wsmp", w.wsmp.bytes()))
	}
	parts = append(parts, list("INFO", wchunk("INAM", []byte(w.name+"\x00"))))
	return list("wave", parts...)
}

func (d tDLS) bytes() []byte {
	var parts [][]byte
	if !d.noColh {
		parts = append(parts, wchunk("colh", le(uint32(len(d.ins)))))
	}
	ver := d.version
	if ver == [2]uint16{} {
		ver = [2]uint16{1, 1}
	}
	parts = append(parts, wchunk("vers", le(ver[1], ver[0], uint32(0))))
	var ins [][]byte
	for _, in := range d.ins {
		ins = append(ins, in.bytes())
	}
	parts = append(parts, list("lins", ins...))

	// The wave pool, with the offsets of its waves.
	var pool []byte
	var offs []uint32
	for _, w := range d.waves {
		offs = append(offs, uint32(len(pool)))
		pool = append(pool, w.bytes()...)
	}
	if !d.noPtbl {
		cues := d.cues
		if cues == nil {
			for i := range d.waves {
				cues = append(cues, i)
			}
		}
		tbl := le(uint32(8), uint32(len(cues)))
		for _, c := range cues {
			tbl = append(tbl, le(offs[c])...)
		}
		parts = append(parts, wchunk("ptbl", tbl))
	}
	if !d.noWvpl {
		parts = append(parts, wchunk("LIST", append([]byte("wvpl"), pool...)))
	}
	parts = append(parts, list("INFO",
		wchunk("INAM", []byte(d.name+"\x00")),
		wchunk("ICOP", []byte("test copyright\x00")),
		wchunk("ICMT", []byte("a comment\x00")),
	))
	body := append([]byte("DLS "), bytes.Join(parts, nil)...)
	return append(append([]byte("RIFF"), le(uint32(len(body)))...), body...)
}

// simple is a bank with one instrument with one region over one wave.
func simple(conns []tConn) tDLS {
	r := newRegion(0)
	r.conns = conns
	return tDLS{
		name:  "test bank",
		ins:   []tIns{{name: "Piano", program: 5, regions: []tRegion{r}}},
		waves: []tWave{{name: "ramp", data: pcm16(-3000, -100, 0, 100, 3000, 5000), wsmp: &tWsmp{unity: 60}}},
	}
}
