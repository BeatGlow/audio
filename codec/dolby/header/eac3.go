package header

import (
	"errors"
	"fmt"
)

// E-AC-3, of Annex E of A/52 and of ETSI TS 102 366: its bsi, and its
// audfrm, which tells the strategies of the blocks of a frame.

// Stream types, of strmtyp.
const (
	StreamIndependent = 0
	StreamDependent   = 1
	StreamConverted   = 2 // independent, converted from AC-3
)

// blocksOf are the blocks of a frame of each numblkscod.
var blocksOf = [4]int{1, 2, 3, 6}

// parseEAC3 reads the bsi of an E-AC-3 syncframe, after its syncword.
func (h *Frame) parseEAC3(r *Bits) error {
	*h = Frame{
		BSID:     h.BSID,
		Enhanced: true,
	}
	h.StreamType = r.Read(2)
	h.SubstreamID = r.Read(3)
	h.Size = 2 * (r.Read(11) + 1)
	h.FSCod = r.Read(2)
	numblkscod := r.Read(2)
	if h.FSCod == 3 {
		// The reduced sample rates of fscod2: the standard doesn't say
		// which hearing threshold their bit allocation takes.
		if numblkscod == 3 {
			return fmt.Errorf("%w: reserved E-AC-3 reduced sample rate code", ErrFormat)
		}
		return fmt.Errorf(
			"ac3: E-AC-3 at %d Hz: %w",
			[3]int{24000, 22050, 16000}[numblkscod],
			errors.ErrUnsupported,
		)
	}
	h.RateHz = sampleRates[h.FSCod]
	h.Blocks = blocksOf[numblkscod]
	h.Mode = r.Read(3)
	h.FullChannels = modeChannels[h.Mode]
	h.LFE = r.Flag()
	r.Skip(5) // bsid
	if h.StreamType == 3 {
		return fmt.Errorf("%w: strmtyp 3", ErrFormat)
	}
	r.Skip(5)     // dialnorm
	if r.Flag() { // compre
		r.Skip(8)
	}
	if h.Mode == ModeDualMono {
		r.Skip(5) // dialnorm2
		if r.Flag() {
			r.Skip(8) // compr2
		}
	}
	if h.StreamType == StreamDependent && r.Flag() { // chanmape
		h.ChannelMap = uint16(r.Read(16))
	}
	if r.Flag() { // mixmdate
		if h.Mode > ModeStereo {
			r.Skip(2) // dmixmod
		}
		if h.Mode&1 != 0 && h.Mode > ModeStereo {
			r.Skip(6) // ltrtcmixlev and lorocmixlev
		}
		if h.Mode&4 != 0 {
			r.Skip(6) // ltrtsurmixlev and lorosurmixlev
		}
		if h.LFE && r.Flag() { // lfemixlevcode
			r.Skip(5)
		}
		if h.StreamType == StreamIndependent {
			if r.Flag() { // pgmscle
				r.Skip(6)
			}
			if h.Mode == ModeDualMono && r.Flag() { // pgmscl2e
				r.Skip(6)
			}
			if r.Flag() { // extpgmscle
				r.Skip(6)
			}
			switch r.Read(2) { // mixdef
			case 1:
				r.Skip(5) // premixcmpsel, drcsrc, premixcmpscl
			case 2:
				r.Skip(12) // mixdata
			case 3:
				r.Skip(8 * (r.Read(5) + 2)) // mixdeflen, then mixdata
			}
			if h.Mode < ModeStereo {
				if r.Flag() { // paninfoe
					r.Skip(8 + 6)
				}
				if h.Mode == ModeDualMono && r.Flag() { // paninfo2e
					r.Skip(8 + 6)
				}
			}
			if r.Flag() { // frmmixcfginfoe
				if h.Blocks == 1 {
					r.Skip(5)
				} else {
					for range h.Blocks {
						if r.Flag() { // blkmixcfginfoe
							r.Skip(5)
						}
					}
				}
			}
		}
	}
	if r.Flag() { // infomdate
		r.Skip(3 + 1 + 1) // bsmod, copyrightb, origbs
		if h.Mode == ModeStereo {
			r.Skip(2 + 2) // dsurmod, dheadphonmod
		}
		if h.Mode >= Mode22 {
			r.Skip(2) // dsurexmod
		}
		if r.Flag() { // audprodie
			r.Skip(5 + 2 + 1)
		}
		if h.Mode == ModeDualMono && r.Flag() { // audprodi2e
			r.Skip(5 + 2 + 1)
		}
		r.Skip(1) // sourcefscod, as fscod < 3
	}
	if h.StreamType == StreamIndependent && h.Blocks != 6 {
		r.Skip(1) // convsync
	}
	if h.StreamType == StreamConverted {
		blkid := h.Blocks == 6 || r.Flag()
		if blkid {
			r.Skip(6) // frmsizecod
		}
	}
	if r.Flag() { // addbsie
		r.Skip((r.Read(6) + 1) * 8)
	}
	if r.Over() {
		return fmt.Errorf("%w: syncframe too short", ErrFormat)
	}
	h.EndBit = r.Position
	return nil
}
