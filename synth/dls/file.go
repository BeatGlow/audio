package dls

// Instrument header flags.
const (
	insDrums = 1 << 31 // F_INSTRUMENT_DRUMS.
)

// Wave loop types of the wsmp chunk.
const (
	loopForward = 0 // WLOOP_TYPE_FORWARD.
	loopRelease = 1 // WLOOP_TYPE_RELEASE, DLS Level 2.
)

// Minimum sizes of the fixed parts of the chunks.
const (
	insHeaderSize = 12
	rgnHeaderSize = 12
	wlnkSize      = 12
	wsmpSize      = 20
	connBlockSize = 12
	artHeaderSize = 8
)

// wsmp is a wave sample chunk.
type wsmp struct {
	unity    uint8
	fineTune int16
	gain     int32 // 1/655360 dB.
	loop     bool  // the first loop, if any.
	loopType uint32
	loopFrom uint32
	loopLen  uint32
}

// wlnk is a wave link chunk.
type wlnk struct {
	options uint16
	channel uint32
	index   uint32
}

// region is a parsed rgn or rgn2 list.
type region struct {
	keyLo, keyHi uint8
	velLo, velHi uint8
	group        uint16
	wsmp         *wsmp
	link         *wlnk
	conns        []conn
}

// instrument is a parsed ins list.
type instrument struct {
	name    string
	bank    uint32
	program uint32
	conns   []conn
	regions []region
}

// wave is a parsed wave list.
type wave struct {
	name     string
	hasFmt   bool
	tag      uint16
	channels uint16
	rate     uint32
	bits     uint16
	data     []byte
	wsmp     *wsmp
}

// parser carries the counters of what the parse leaves out.
type parser struct {
	maxRegions int
	regions    int
	ignored    int // connections not applied.
}

func parseWsmp(b []byte) (*wsmp, error) {
	if len(b) < wsmpSize {
		return nil, errf("wsmp chunk of %d bytes, want at least %d", len(b), wsmpSize)
	}
	w := &wsmp{unity: uint8(min(le16(b[4:]), 127)), fineTune: int16(le16(b[6:])), gain: int32(le32(b[8:]))}
	hdr, n := int(le32(b)), le32(b[16:])
	if n == 0 {
		return w, nil
	}
	if hdr < wsmpSize || hdr > len(b) || len(b)-hdr < 16 {
		return nil, errf("wsmp chunk has %d loops but no room for one", n)
	}
	l := b[hdr:]
	w.loop, w.loopType, w.loopFrom, w.loopLen = true, le32(l[4:]), le32(l[8:]), le32(l[12:])
	return w, nil
}

func parseWlnk(b []byte) (*wlnk, error) {
	if len(b) < wlnkSize {
		return nil, errf("wlnk chunk of %d bytes, want %d", len(b), wlnkSize)
	}
	return &wlnk{options: le16(b), channel: le32(b[4:]), index: le32(b[8:])}, nil
}

// parseArt reads an art1 or art2 chunk and adds the connections that the
// converter uses to list.
func (p *parser) parseArt(b []byte, list []conn) ([]conn, error) {
	if len(b) < artHeaderSize {
		return nil, errf("articulation chunk of %d bytes", len(b))
	}
	hdr, n := uint64(le32(b)), uint64(le32(b[4:]))
	if hdr < artHeaderSize || hdr > uint64(len(b)) {
		return nil, errf("articulation header size %d", hdr)
	}
	if n > (uint64(len(b))-hdr)/connBlockSize {
		return nil, errf("articulation chunk of %d bytes holds fewer than %d connections", len(b), n)
	}
	b = b[hdr:]
	for range n {
		c := conn{
			src: le16(b), ctl: le16(b[2:]), dst: le16(b[4:]), trans: le16(b[6:]),
			scale: int32(le32(b[8:])),
		}
		b = b[connBlockSize:]
		keep, ignored := classify(c)
		if ignored {
			p.ignored++
		}
		if keep {
			list = add(list, c)
		}
	}
	return list, nil
}

// parseArts parses the art1 and art2 chunks of a lart or lar2 list.
func (p *parser) parseArts(body []byte, list []conn) ([]conn, error) {
	cs, err := walk(body)
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		if c.id == "art1" || c.id == "art2" {
			if list, err = p.parseArt(c.data, list); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

func (p *parser) parseRegion(body []byte) (region, error) {
	var r region
	cs, err := walk(body)
	if err != nil {
		return r, err
	}
	haveHdr := false
	for _, c := range cs {
		switch c.id {
		case "rgnh":
			if len(c.data) < rgnHeaderSize {
				return r, errf("rgnh chunk of %d bytes, want %d", len(c.data), rgnHeaderSize)
			}
			d := c.data
			r.keyLo, r.keyHi = uint8(min(le16(d), 127)), uint8(min(le16(d[2:]), 127))
			r.velLo, r.velHi = uint8(min(le16(d[4:]), 127)), uint8(min(le16(d[6:]), 127))
			r.group = le16(d[10:])
			if r.velLo == 0 && r.velHi == 0 {
				// Leniency: some writers leave the velocity range zero.
				r.velHi = 127
			}
			haveHdr = true
		case "wsmp":
			if r.wsmp, err = parseWsmp(c.data); err != nil {
				return r, err
			}
		case "wlnk":
			if r.link, err = parseWlnk(c.data); err != nil {
				return r, err
			}
		case "LIST":
			if kind, in, ok := c.list(); ok && (kind == "lart" || kind == "lar2") {
				if r.conns, err = p.parseArts(in, r.conns); err != nil {
					return r, err
				}
			}
		}
	}
	if !haveHdr {
		return r, errf("region without rgnh chunk")
	}
	return r, nil
}

func (p *parser) parseInstrument(body []byte) (instrument, error) {
	var ins instrument
	cs, err := walk(body)
	if err != nil {
		return ins, err
	}
	haveHdr := false
	for _, c := range cs {
		if c.id == "insh" {
			if len(c.data) < insHeaderSize {
				return ins, errf("insh chunk of %d bytes, want %d", len(c.data), insHeaderSize)
			}
			ins.bank, ins.program = le32(c.data[4:]), le32(c.data[8:])
			haveHdr = true
			continue
		}
		kind, in, ok := c.list()
		if !ok {
			continue
		}
		switch kind {
		case "lart", "lar2":
			if ins.conns, err = p.parseArts(in, ins.conns); err != nil {
				return ins, err
			}
		case "lrgn":
			rs, err := walk(in)
			if err != nil {
				return ins, err
			}
			for _, rc := range rs {
				rk, rb, ok := rc.list()
				if !ok || (rk != "rgn " && rk != "rgn2") {
					continue
				}
				if p.regions++; p.regions > p.maxRegions {
					return ins, errf("more than %d regions", p.maxRegions)
				}
				r, err := p.parseRegion(rb)
				if err != nil {
					return ins, err
				}
				ins.regions = append(ins.regions, r)
			}
		case "INFO":
			is, err := walk(in)
			if err != nil {
				return ins, err
			}
			for _, ic := range is {
				if ic.id == "INAM" {
					ins.name = zstr(ic.data)
				}
			}
		}
	}
	if !haveHdr {
		return ins, errf("instrument without insh chunk")
	}
	return ins, nil
}

// parseWave reads the sub-chunks of a wave list.
func parseWave(body []byte) (*wave, error) {
	cs, err := walk(body)
	if err != nil {
		return nil, err
	}
	w := &wave{}
	haveData := false
	for _, c := range cs {
		switch c.id {
		case "fmt ":
			if len(c.data) < 16 {
				return nil, errf("fmt chunk of %d bytes, want at least 16", len(c.data))
			}
			w.hasFmt = true
			w.tag, w.channels = le16(c.data), le16(c.data[2:])
			w.rate, w.bits = le32(c.data[4:]), le16(c.data[14:])
		case "data":
			if !haveData {
				w.data, haveData = c.data, true
			}
		case "wsmp":
			if w.wsmp, err = parseWsmp(c.data); err != nil {
				return nil, err
			}
		case "LIST":
			if kind, in, ok := c.list(); ok && kind == "INFO" {
				is, err := walk(in)
				if err != nil {
					return nil, err
				}
				for _, ic := range is {
					if ic.id == "INAM" {
						w.name = zstr(ic.data)
					}
				}
			}
		}
	}
	return w, nil
}
