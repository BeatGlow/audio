package dolby

import (
	"fmt"

	"github.com/BeatGlow/audio/codec/dolby/header"
)

// audioFrame is what the audfrm of an E-AC-3 syncframe tells of its
// blocks.
type audioFrame struct {
	expstre, ahte                              bool
	snroffststr                                int
	transproce, blkswe, dithflage, bamode      bool
	frmfgaincode, dbaflde, skipflde, spxattene bool
	cplstre, cplinu                            [6]bool
	cplexpstr                                  [6]int
	chexpstr                                   [6][maxFull]int
	lfeexpstr                                  [6]int
	cplahtinu, lfeahtinu                       bool
	chahtinu                                   [maxFull]bool
	frmcsnroffst, frmfsnroffst                 int
	spxattencod                                [maxFull]int // -1 without attenuation
	firstspxcos, firstcplcos                   [maxFull]bool
	firstcplleak                               bool
}

// frameStrategies are the exponent strategies of the six blocks of each
// frmchexpstr and frmcplexpstr, of Table E2.10.
var frameStrategies = func() (t [32][6]uint8) {
	const r, a, b, c = expReuse, expD15, expD25, expD45
	rows := [32][6]uint8{
		{a, r, r, r, r, r}, {a, r, r, r, r, c}, {a, r, r, r, b, r}, {a, r, r, r, c, c},
		{b, r, r, b, r, r}, {b, r, r, b, r, c}, {b, r, r, c, b, r}, {b, r, r, c, c, c},
		{b, r, a, r, r, r}, {b, r, b, r, r, c}, {b, r, b, r, b, r}, {b, r, b, r, c, c},
		{b, r, c, b, r, r}, {b, r, c, b, r, c}, {b, r, c, c, b, r}, {b, r, c, c, c, c},
		{c, a, r, r, r, r}, {c, a, r, r, r, c}, {c, b, r, r, b, r}, {c, b, r, r, c, c},
		{c, b, r, b, r, r}, {c, b, r, b, r, c}, {c, b, r, c, b, r}, {c, b, r, c, c, c},
		{c, c, a, r, r, r}, {c, c, b, r, r, c}, {c, c, b, r, b, r}, {c, c, b, r, c, c},
		{c, c, c, b, r, r}, {c, c, c, b, r, c}, {c, c, c, c, b, r}, {c, c, c, c, c, c},
	}
	return rows
}()

// parseAudioFrame reads the audfrm of the E-AC-3 syncframe whose bsi r
// read.
func (d *coreDecoder) parseAudioFrame() error {
	r := &d.r
	h := &d.h
	f := &d.frm
	nf := h.FullChannels
	nb := h.Blocks
	f.expstre, f.ahte = true, false
	if nb == 6 {
		f.expstre = r.Flag()
		f.ahte = r.Flag()
	}
	f.snroffststr = r.Read(2)
	if f.snroffststr == 3 {
		return fmt.Errorf("%w: snroffststr 3", header.ErrFormat)
	}
	f.transproce = r.Flag()
	f.blkswe = r.Flag()
	f.dithflage = r.Flag()
	f.bamode = r.Flag()
	f.frmfgaincode = r.Flag()
	f.dbaflde = r.Flag()
	f.skipflde = r.Flag()
	f.spxattene = r.Flag()

	f.cplstre, f.cplinu = [6]bool{}, [6]bool{}
	ncplblks := 0
	if h.Mode > header.ModeMono {
		f.cplstre[0] = true
		f.cplinu[0] = r.Flag()
		for blk := 1; blk < nb; blk++ {
			f.cplstre[blk] = r.Flag()
			if f.cplstre[blk] {
				f.cplinu[blk] = r.Flag()
			} else {
				f.cplinu[blk] = f.cplinu[blk-1]
			}
		}
	}
	for blk := range nb {
		if f.cplinu[blk] {
			ncplblks++
		}
	}

	// The exponent strategies.
	if f.expstre {
		for blk := range nb {
			if f.cplinu[blk] {
				f.cplexpstr[blk] = r.Read(2)
			}
			for c := range nf {
				f.chexpstr[blk][c] = r.Read(2)
			}
		}
	} else {
		if h.Mode > header.ModeMono && ncplblks > 0 {
			s := r.Read(5)
			for blk := range 6 {
				f.cplexpstr[blk] = int(frameStrategies[s][blk])
			}
		}
		for c := range nf {
			s := r.Read(5)
			for blk := range 6 {
				f.chexpstr[blk][c] = int(frameStrategies[s][blk])
			}
		}
	}
	if h.LFE {
		for blk := range nb {
			f.lfeexpstr[blk] = r.Read(1)
		}
	}
	if h.StreamType == header.StreamIndependent {
		convexpstre := nb == 6 || r.Flag()
		if convexpstre {
			r.Skip(5 * nf) // convexpstr
		}
	}

	// AHT, which only a channel of exponents of block 0 alone can use.
	f.cplahtinu, f.lfeahtinu = false, false
	f.chahtinu = [maxFull]bool{}
	if f.ahte {
		ncplregs := 0
		for blk := range 6 {
			if f.cplstre[blk] || f.cplexpstr[blk] != expReuse {
				ncplregs++
			}
		}
		if ncplblks == 6 && ncplregs == 1 {
			f.cplahtinu = r.Flag()
		}
		for c := range nf {
			n := 0
			for blk := range 6 {
				if f.chexpstr[blk][c] != expReuse {
					n++
				}
			}
			if n == 1 {
				f.chahtinu[c] = r.Flag()
			}
		}
		if h.LFE {
			n := 0
			for blk := range 6 {
				if f.lfeexpstr[blk] != expReuse {
					n++
				}
			}
			if n == 1 {
				f.lfeahtinu = r.Flag()
			}
		}
	}

	if f.snroffststr == 0 {
		f.frmcsnroffst = r.Read(6)
		f.frmfsnroffst = r.Read(4)
	}
	if f.transproce {
		// Transient pre-noise processing, which this decoder leaves
		// out: the standard's decoder may improve transients with it.
		for range nf {
			if r.Flag() { // chintransproc
				r.Skip(10 + 8) // transprocloc, transproclen
			}
		}
	}
	for c := range nf {
		f.spxattencod[c] = -1
		if f.spxattene && r.Flag() { // chinspxatten
			f.spxattencod[c] = r.Read(5)
		}
	}
	if nb > 1 && r.Flag() { // blkstrtinfoe
		words := h.Size / 2
		bits := 0
		for 1<<bits < words {
			bits++
		}
		r.Skip((nb - 1) * (4 + bits))
	}
	for c := range nf {
		f.firstspxcos[c] = true
		f.firstcplcos[c] = true
	}
	f.firstcplleak = true
	if r.Over() {
		return fmt.Errorf("%w: syncframe too short", header.ErrFormat)
	}
	return nil
}
