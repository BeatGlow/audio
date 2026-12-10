package sf2

import (
	"bytes"
	"encoding/binary"
)

// A minimal SoundFont 2 writer for tests.

type tGen struct{ op, amt uint16 }

// g builds a generator with a signed amount.
func g(op int, amt int) tGen { return tGen{uint16(op), uint16(int16(amt))} }

// rng builds a key or velocity range generator.
func rng(op int, lo, hi int) tGen { return tGen{uint16(op), uint16(lo) | uint16(hi)<<8} }

func inst(i int) tGen   { return tGen{genInstrument, uint16(i)} }
func sample(i int) tGen { return tGen{genSampleID, uint16(i)} }

type tMod struct {
	src, dest uint16
	amount    int16
	amtSrc    uint16
	trans     uint16
}

func (m tMod) bytes() []byte {
	return le([]uint16{m.src, m.dest, uint16(m.amount), m.amtSrc, m.trans})
}

type tSample struct {
	name       string
	data       []int16
	low        []byte // sm24 bytes; nil for none.
	loopStart  uint32 // relative to the sample.
	loopEnd    uint32
	rate       uint32
	pitch      uint8
	correction int8
	typ        uint16
	// ogg is an Ogg Vorbis stream of an SF3 sample. It replaces data; the
	// loop points are then decoded frames from the start of the stream.
	ogg []byte
}

type tInst struct {
	name  string
	zones [][]tGen
	mods  [][]tMod // per zone, optional.
}

type tPreset struct {
	name      string
	bank, num uint16
	zones     [][]tGen
	mods      [][]tMod
}

type tBank struct {
	name      string
	version   [2]uint16
	presets   []tPreset
	insts     []tInst
	samples   []tSample
	sm24      bool
	noTermBag bool // omit the terminal bag records.
}

func chunk(id string, body []byte) []byte {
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
	return chunk("LIST", append([]byte(kind), bytes.Join(parts, nil)...))
}

func name20(s string) []byte {
	b := make([]byte, 20)
	copy(b, s)
	return b
}

func le(v any) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, v) // bytes.Buffer never fails.
	return b.Bytes()
}

func (bk tBank) info() []byte {
	ver := bk.version
	if ver == [2]uint16{} {
		ver = [2]uint16{2, 4}
	}
	return list("INFO",
		chunk("ifil", le(ver)),
		chunk("isng", []byte("EMU8000\x00")),
		chunk("INAM", []byte(bk.name+"\x00")),
		chunk("ICOP", []byte("test\x00")),
	)
}

func (bk tBank) bytes() []byte {
	// sdta
	var smpl, sm24 bytes.Buffer
	var shdr bytes.Buffer
	for _, s := range bk.samples {
		var start, end uint32
		if s.ogg != nil {
			start = uint32(smpl.Len())
			smpl.Write(s.ogg)
			end = uint32(smpl.Len())
			if smpl.Len()&1 == 1 {
				smpl.WriteByte(0)
			}
		} else {
			start = uint32(smpl.Len() / 2)
			for _, v := range s.data {
				_ = binary.Write(&smpl, binary.LittleEndian, v) // bytes.Buffer never fails.
			}
			end = start + uint32(len(s.data))
			for i := range s.data {
				if s.low != nil {
					sm24.WriteByte(s.low[i])
				} else {
					sm24.WriteByte(0)
				}
			}
			smpl.Write(make([]byte, 92)) // 46 zero frames of padding.
		}
		for sm24.Len() < smpl.Len()/2 {
			sm24.WriteByte(0)
		}
		loopStart, loopEnd := start+s.loopStart, start+s.loopEnd
		typ := s.typ
		if s.ogg != nil {
			loopStart, loopEnd = s.loopStart, s.loopEnd
			typ |= 0x10
		}
		shdr.Write(name20(s.name))
		shdr.Write(le([]uint32{start, end, loopStart, loopEnd, s.rate}))
		shdr.WriteByte(s.pitch)
		shdr.WriteByte(byte(s.correction))
		shdr.Write(le(uint16(0)))
		shdr.Write(le(typ))
	}
	shdr.Write(name20("EOS"))
	shdr.Write(make([]byte, 26))
	sd := [][]byte{chunk("smpl", smpl.Bytes())}
	if bk.sm24 {
		sd = append(sd, chunk("sm24", sm24.Bytes()))
	}

	// pdta
	var phdr, pbag, pmod, pgen, ihdr, ibag, imod, igen bytes.Buffer
	// Bags are written with running generator and modulator indexes per
	// list, so write each list's bags separately and fix the base.
	pg, pm, pb := 0, 0, 0
	for _, p := range bk.presets {
		phdr.Write(name20(p.name))
		phdr.Write(le([]uint16{p.num, p.bank, uint16(pb)}))
		phdr.Write(make([]byte, 12))
		for i, z := range p.zones {
			pbag.Write(le([]uint16{uint16(pg), uint16(pm)}))
			pb++
			for _, x := range z {
				pgen.Write(le([]uint16{x.op, x.amt}))
				pg++
			}
			if i < len(p.mods) {
				for _, x := range p.mods[i] {
					pmod.Write(x.bytes())
					pm++
				}
			}
		}
	}
	phdr.Write(name20("EOP"))
	phdr.Write(le([]uint16{0, 0, uint16(pb)}))
	phdr.Write(make([]byte, 12))
	if !bk.noTermBag {
		pbag.Write(le([]uint16{uint16(pg), uint16(pm)}))
	}
	pgen.Write(make([]byte, 4))
	pmod.Write(make([]byte, 10))

	ig, im, ib := 0, 0, 0
	for _, in := range bk.insts {
		ihdr.Write(name20(in.name))
		ihdr.Write(le(uint16(ib)))
		for i, z := range in.zones {
			ibag.Write(le([]uint16{uint16(ig), uint16(im)}))
			ib++
			for _, x := range z {
				igen.Write(le([]uint16{x.op, x.amt}))
				ig++
			}
			if i < len(in.mods) {
				for _, x := range in.mods[i] {
					imod.Write(x.bytes())
					im++
				}
			}
		}
	}
	ihdr.Write(name20("EOI"))
	ihdr.Write(le(uint16(ib)))
	if !bk.noTermBag {
		ibag.Write(le([]uint16{uint16(ig), uint16(im)}))
	}
	igen.Write(make([]byte, 4))
	imod.Write(make([]byte, 10))

	pd := list("pdta",
		chunk("phdr", phdr.Bytes()), chunk("pbag", pbag.Bytes()), chunk("pmod", pmod.Bytes()), chunk("pgen", pgen.Bytes()),
		chunk("inst", ihdr.Bytes()), chunk("ibag", ibag.Bytes()), chunk("imod", imod.Bytes()), chunk("igen", igen.Bytes()),
		chunk("shdr", shdr.Bytes()),
	)
	body := append([]byte("sfbk"), bytes.Join([][]byte{bk.info(), list("sdta", sd...), pd}, nil)...)
	return chunk("RIFF", body)
}

// rampSample returns a mono sample of n frames with a recognizable shape.
func rampSample(name string, n int) tSample {
	d := make([]int16, n)
	for i := range d {
		d[i] = int16(i*100 - 3000)
	}
	return tSample{name: name, data: d, rate: 22050, pitch: 60, loopStart: 4, loopEnd: uint32(n - 2)}
}

// simpleBank has one preset with one instrument zone and one sample.
func simpleBank(instZone []tGen, presetZone ...tGen) tBank {
	return tBank{
		name:    "test bank",
		presets: []tPreset{{name: "Piano", bank: 0, num: 0, zones: [][]tGen{append(append([]tGen{}, presetZone...), inst(0))}}},
		insts:   []tInst{{name: "Inst", zones: [][]tGen{append(append([]tGen{}, instZone...), sample(0))}}},
		samples: []tSample{rampSample("ramp", 64)},
	}
}
