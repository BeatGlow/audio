package sf2

import (
	"encoding/binary"
	"strings"
)

// Record sizes of the pdta sub-chunks.
const (
	phdrSize = 38
	bagSize  = 4
	modSize  = 10
	genSize  = 4
	instSize = 22
	shdrSize = 46
)

type phdrRec struct {
	name    string
	program uint16
	bank    uint16
	bag     int
}

type instRec struct {
	name string
	bag  int
}

type bagRec struct{ gen, mod int }

type genRec struct{ oper, amount uint16 }

type modRec struct {
	src, dest uint16
	amount    int16
	amtSrc    uint16
	trans     uint16
}

type shdrRec struct {
	name               string
	start, end         uint32
	startLoop, endLoop uint32
	rate               uint32
	pitch              uint8
	correction         int8
	link, typ          uint16
}

// pdta holds the hydra records. The last record of phdr, inst and shdr is
// the terminal record and is not a preset, instrument or sample.
type pdta struct {
	phdr []phdrRec
	pbag []bagRec
	pmod []modRec
	pgen []genRec
	inst []instRec
	ibag []bagRec
	imod []modRec
	igen []genRec
	shdr []shdrRec
}

// sdta holds the raw sample chunks.
type sdta struct {
	smpl []byte // 16-bit little endian frames.
	sm24 []byte // optional low bytes, one per frame.
}

func le16(b []byte) uint16 { return binary.LittleEndian.Uint16(b) }
func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// zstr decodes a zero terminated string field.
func zstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return strings.TrimRight(string(b), " ")
}

// parseINFO reads the INFO list.
func parseINFO(s *scope, info *Info) error {
	haveVersion := false
	for {
		id, size, ok, err := s.next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		switch id {
		case "ifil", "isng", "INAM", "ICOP", "ICMT", "irom", "iver", "ICRD", "IENG", "ISFT", "IPRD":
		default:
			if err := s.skip(id, size); err != nil {
				return err
			}
			continue
		}
		b, err := s.body(id, size)
		if err != nil {
			return err
		}
		switch id {
		case "ifil":
			if len(b) != 4 {
				return errf("ifil chunk of %d bytes, want 4", len(b))
			}
			info.VersionMajor, info.VersionMinor = le16(b), le16(b[2:])
			haveVersion = true
		case "isng":
			info.Engine = zstr(b)
		case "INAM":
			info.Name = zstr(b)
		case "ICOP":
			info.Copyright = zstr(b)
		case "ICMT":
			info.Comment = zstr(b)
		}
	}
	if !haveVersion {
		return errf("INFO list has no ifil chunk")
	}
	if info.VersionMajor != 2 && info.VersionMajor != 3 {
		return errf("unsupported SoundFont version %d.%d", info.VersionMajor, info.VersionMinor)
	}
	// Leniency: isng and INAM are required by the specification but missing
	// from some files; they stay empty.
	return nil
}

// parseSDTA reads the sdta list.
func parseSDTA(s *scope) (sdta, error) {
	var d sdta
	var haveSmpl, haveSm24 bool
	for {
		id, size, ok, err := s.next()
		if err != nil {
			return d, err
		}
		if !ok {
			return d, nil
		}
		switch id {
		case "smpl":
			if haveSmpl {
				return d, errf("duplicate smpl chunk")
			}
			haveSmpl = true
			if d.smpl, err = s.body(id, size); err != nil {
				return d, err
			}
		case "sm24":
			if haveSm24 {
				return d, errf("duplicate sm24 chunk")
			}
			haveSm24 = true
			if d.sm24, err = s.body(id, size); err != nil {
				return d, err
			}
		default:
			if err := s.skip(id, size); err != nil {
				return d, err
			}
		}
	}
}

// pdtaOrder is the mandatory order of the pdta sub-chunks.
var pdtaOrder = [...]struct {
	id   string
	size int
}{
	{"phdr", phdrSize}, {"pbag", bagSize}, {"pmod", modSize}, {"pgen", genSize},
	{"inst", instSize}, {"ibag", bagSize}, {"imod", modSize}, {"igen", genSize},
	{"shdr", shdrSize},
}

// parsePDTA reads the pdta list: nine chunks in a fixed order.
func parsePDTA(s *scope) (*pdta, error) {
	var raw [len(pdtaOrder)][]byte
	for i, want := range pdtaOrder {
		id, size, ok, err := s.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errf("pdta list ends before %q", want.id)
		}
		if id != want.id {
			return nil, errf("pdta chunk %q where %q is required", id, want.id)
		}
		if int(size)%want.size != 0 {
			return nil, errf("%s chunk of %d bytes is not a multiple of %d", id, size, want.size)
		}
		if raw[i], err = s.body(id, size); err != nil {
			return nil, err
		}
	}
	// Leniency: unknown trailing chunks in pdta are ignored.
	for {
		id, size, ok, err := s.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		if err := s.skip(id, size); err != nil {
			return nil, err
		}
	}

	p := &pdta{}
	for b := raw[0]; len(b) > 0; b = b[phdrSize:] {
		p.phdr = append(p.phdr, phdrRec{
			name: zstr(b[:20]), program: le16(b[20:]), bank: le16(b[22:]), bag: int(le16(b[24:])),
		})
	}
	p.pbag = readBags(raw[1])
	p.pmod = readMods(raw[2])
	p.pgen = readGens(raw[3])
	for b := raw[4]; len(b) > 0; b = b[instSize:] {
		p.inst = append(p.inst, instRec{name: zstr(b[:20]), bag: int(le16(b[20:]))})
	}
	p.ibag = readBags(raw[5])
	p.imod = readMods(raw[6])
	p.igen = readGens(raw[7])
	for b := raw[8]; len(b) > 0; b = b[shdrSize:] {
		p.shdr = append(p.shdr, shdrRec{
			name: zstr(b[:20]), start: le32(b[20:]), end: le32(b[24:]),
			startLoop: le32(b[28:]), endLoop: le32(b[32:]), rate: le32(b[36:]),
			pitch: b[40], correction: int8(b[41]), link: le16(b[42:]), typ: le16(b[44:]),
		})
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	return p, nil
}

func readBags(b []byte) []bagRec {
	out := make([]bagRec, 0, len(b)/bagSize)
	for ; len(b) > 0; b = b[bagSize:] {
		out = append(out, bagRec{gen: int(le16(b)), mod: int(le16(b[2:]))})
	}
	return out
}

func readGens(b []byte) []genRec {
	out := make([]genRec, 0, len(b)/genSize)
	for ; len(b) > 0; b = b[genSize:] {
		out = append(out, genRec{oper: le16(b), amount: le16(b[2:])})
	}
	return out
}

func readMods(b []byte) []modRec {
	out := make([]modRec, 0, len(b)/modSize)
	for ; len(b) > 0; b = b[modSize:] {
		out = append(out, modRec{
			src: le16(b), dest: le16(b[2:]), amount: int16(le16(b[4:])),
			amtSrc: le16(b[6:]), trans: le16(b[8:]),
		})
	}
	return out
}

// validate checks that the index fields of the hierarchy are in range and
// never decrease.
func (p *pdta) validate() error {
	prev := 0
	for i, h := range p.phdr {
		if h.bag < prev || h.bag > len(p.pbag) {
			return errf("preset %d has bag index %d out of order or range", i, h.bag)
		}
		prev = h.bag
	}
	prev = 0
	for i, h := range p.inst {
		if h.bag < prev || h.bag > len(p.ibag) {
			return errf("instrument %d has bag index %d out of order or range", i, h.bag)
		}
		prev = h.bag
	}
	if err := validateBags("pbag", p.pbag, len(p.pgen), len(p.pmod)); err != nil {
		return err
	}
	return validateBags("ibag", p.ibag, len(p.igen), len(p.imod))
}

func validateBags(name string, bags []bagRec, nGen, nMod int) error {
	g, m := 0, 0
	for i, b := range bags {
		if b.gen < g || b.gen > nGen || b.mod < m || b.mod > nMod {
			return errf("%s %d has generator or modulator index out of order or range", name, i)
		}
		g, m = b.gen, b.mod
	}
	return nil
}
