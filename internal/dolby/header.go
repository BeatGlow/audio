package dolby

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/internal/crc"
	"github.com/BeatGlow/audio/media"
)

// ErrFormat identifies malformed AC-3 or E-AC-3 data.
var ErrFormat = media.Corruptf("dolby: invalid data")

// ErrUnsupported identifies a valid feature outside the decoder's capability.
var ErrUnsupported = fmt.Errorf("dolby: %w", errors.ErrUnsupported)

// syncWord starts every syncframe.
const syncWord = 0x0B77

// Frame contains the synchronization and bitstream information for a syncframe.
type Frame struct {
	FSCod         int
	FrameSizeCode int
	Size          int // of the syncframe, in bytes
	BSID          int
	Mode          int
	FullChannels  int // the full-bandwidth channels
	LFE           bool
	EndBit        int // the bit after the bsi
	RateHz        int // the sampling frequency, in Hz

	// E-AC-3's, of Annex E: whether the frame is of its syntax (BSID 11
	// to 16), its stream type and substream, and the number of blocks.
	Enhanced                bool
	StreamType, SubstreamID int
	Blocks                  int
	ChannelMap              uint16 // custom map of a dependent substream
}

// frameWords returns the size of a syncframe of frmsizecod at fscod, in
// 16-bit words, as Table 5.18 gives it.
func frameWords(fscod, frmsizecod int) int {
	rate := bitrates[frmsizecod>>1]
	switch fscod {
	case 0:
		return 2 * rate
	case 1:
		return rate*320/147 + frmsizecod&1
	default:
		return 3 * rate
	}
}

// parse reads the syncinfo and the bsi of the syncframe r reads, from its
// start, and leaves r after the bsi: of AC-3, or of E-AC-3, as the bsid,
// which both have 5 bytes into the frame, tells. It needs only the first
// bytes of the frame, and doesn't check that r holds it whole.
func (h *Frame) parse(r *bitReader) error {
	start := r.Pos
	if r.Int(16) != syncWord {
		return fmt.Errorf("%w: no syncword", ErrFormat)
	}
	// Peek at the bsid, which both syntaxes have 5 bytes into the frame.
	look := *r
	look.Skip(24)
	h.BSID = look.Int(5)
	r.Pos = start + 16
	switch {
	case h.BSID > 10 && h.BSID <= 16:
		return h.parseEAC3(r)
	case h.BSID == 9 || h.BSID == 10:
		return fmt.Errorf("ac3: bsid %d: %w", h.BSID, ErrUnsupported)
	case h.BSID > 16:
		return fmt.Errorf("%w: bsid %d", ErrFormat, h.BSID)
	}
	*h = Frame{
		BSID:   h.BSID,
		Blocks: 6,
	}
	r.Skip(16) // crc1
	h.FSCod = r.Int(2)
	h.FrameSizeCode = r.Int(6)
	r.Skip(5) // bsid
	if h.FSCod == 3 {
		return fmt.Errorf("%w: fscod 3", ErrFormat)
	}
	if h.FrameSizeCode >= 2*len(bitrates) {
		return fmt.Errorf("%w: frmsizecod %d", ErrFormat, h.FrameSizeCode)
	}
	h.RateHz = sampleRates[h.FSCod]
	h.Size = 2 * frameWords(h.FSCod, h.FrameSizeCode)
	r.Skip(3) // bsmod
	h.Mode = r.Int(3)
	h.FullChannels = modeChannels[h.Mode]
	if h.Mode&1 != 0 && h.Mode != ModeMono {
		r.Skip(2) // cmixlev
	}
	if h.Mode&4 != 0 {
		r.Skip(2) // surmixlev
	}
	if h.Mode == ModeStereo {
		r.Skip(2) // dsurmod
	}
	h.LFE = r.Flag()
	r.Skip(5) // dialnorm
	skipProgramInfo(r)
	if h.Mode == ModeDualMono {
		r.Skip(5) // dialnorm2, of Ch2
		skipProgramInfo(r)
	}
	r.Skip(2) // copyrightb, origbs
	if h.BSID == 6 {
		if r.Flag() { // xbsi1e
			r.Skip(2 + 3*4) // dmixmod, Lt/Rt and Lo/Ro mix levels
		}
		if r.Flag() { // xbsi2e
			r.Skip(14)
		}
	} else {
		if r.Flag() { // timecod1e
			r.Skip(14)
		}
		if r.Flag() { // timecod2e
			r.Skip(14)
		}
	}
	if r.Flag() { // addbsie
		r.Skip((r.Int(6) + 1) * 8)
	}
	if r.Err != nil {
		return fmt.Errorf("%w: syncframe too short", ErrFormat)
	}
	h.EndBit = r.Pos
	return nil
}

// skipProgramInfo skips what the bsi tells of a program after its
// dialnorm: compr, langcod, mixlevel and roomtyp, each when it is there.
func skipProgramInfo(r *bitReader) {
	if r.Flag() { // compre
		r.Skip(8) // compr
	}
	if r.Flag() { // langcode
		r.Skip(8) // langcod
	}
	if r.Flag() { // audprodie
		r.Skip(5 + 2) // mixlevel, roomtyp
	}
}

// crcTable is the CRC of each byte, of the generator x^16 + x^15 + x^2 + 1.
// CheckCRC checks the CRCs of a syncframe, whole in frame: of AC-3, both,
// of its first 5/8 and of all of it after the syncword; of E-AC-3, its
// one, of all of it after the syncword.
func CheckCRC(frame []byte, eac3 bool) error {
	if len(frame) < 8 {
		return fmt.Errorf("%w: syncframe too short", ErrFormat)
	}
	five8 := 2
	if !eac3 {
		words := len(frame) / 2
		five8 = 2 * (words>>1 + words>>3)
	}
	if crc.Checksum16(frame[2:five8]) != 0 {
		return fmt.Errorf("%w: crc1 mismatch", ErrFormat)
	}
	if crc.Checksum16(frame[five8:]) != 0 {
		return fmt.Errorf("%w: crc2 mismatch", ErrFormat)
	}
	return nil
}

var sampleRates = [...]int{48000, 44100, 32000}

var bitrates = [...]int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 576, 640}

// Audio coding modes, the acmod of a stream: its full-bandwidth channels,
// as the front ones / the surround ones.
const (
	ModeDualMono = 0 // 1+1: two independent mono channels, Ch1 and Ch2
	ModeMono     = 1 // 1/0: C
	ModeStereo   = 2 // 2/0: L, R
	Mode30       = 3 // 3/0: L, C, R
	Mode21       = 4 // 2/1: L, R, S
	Mode31       = 5 // 3/1: L, C, R, S
	Mode22       = 6 // 2/2: L, R, Ls, Rs
	Mode32       = 7 // 3/2: L, C, R, Ls, Rs
)

// modeChannels are the full-bandwidth channels of each audio coding mode.
var modeChannels = [8]int{2, 1, 2, 3, 3, 4, 4, 5}
