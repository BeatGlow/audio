package opl

// Y8950 ADPCM playback from sample RAM. The sources are the Y8950
// application manual (Yamaha, "Y8950 (MSX-AUDIO) Application Manual",
// scanned by Albert Beevendorp, 2001), cited by page and section, and the
// Y8950 datasheet 1986.08. Recording, the AD/DA converter modes, the
// keyboard and I/O ports, ROM, the 64-kbit DRAM mode and CPU-fed synthesis
// are not emulated.

// Status register bits of the Y8950 ADPCM unit (S: application manual,
// page 35, 3-9). IRQ is shared with the timers.
const (
	StatusPCMBusy Status = 0x01 // PCM BSY
	StatusBufRdy  Status = 0x08 // BUF RDY
	StatusEOS     Status = 0x10 // EOS
)

// statusOPL2 is the low status bits of the YM3526 and YM3812 (see
// [Chip.Status]).
const statusOPL2 Status = 0x06

// Register $04 and $07 bits of the ADPCM unit (S: application manual, page
// 15, 3-1-3, and page 16, 3-1-6).
const (
	ctlMaskBufRdy = 0x08 // $04 MASK BUF RDY
	ctlMaskEOS    = 0x10 // $04 MASK EOS
	adpcmReset    = 0x01 // $07 RESET
	adpcmRepeat   = 0x10 // $07 REPEAT
	adpcmMemData  = 0x20 // $07 MEMORY DATA
	adpcmRec      = 0x40 // $07 REC
	adpcmStart    = 0x80 // $07 START
)

// sampleRAMSize is the sample RAM: eight 256-kbit DRAMs, 256 KiB (S:
// application manual, page 33, 3-7 (1), and page 38, 4-2). Register $08
// bits 0 (ROM) and 1 (64K) are stored and ignored: we model this RAM only.
const sampleRAMSize = 256 << 10

// The quantization width starts at, and stays within, these limits (U: the
// manual gives no initial width or limits; MAME fmopl renders match them;
// ymfm's output is too coarse to read
// them).
const (
	adpcmStepMin = 127
	adpcmStepMax = 24576
)

// adpcmStepFactor is the rate of change of the quantization width per
// ADPCM code in 64ths: 0.89, 1.20, 1.59, 2.00 and 2.39, which round to the
// 0.9, 1.2, 1.6, 2.0 and 2.4 of Table I-2 (S: application manual, page 5,
// 1-4). The exact fractions and the truncation are C, as the manual prints
// one decimal: MAME fmopl and ymfm agree on these 64ths (weight 3), and
// with exact tenths their decoded output differs from ours by 62 to 90
// percent RMS on data encoded for them.
var adpcmStepFactor = [8]int32{57, 57, 57, 57, 77, 102, 128, 153}

// adpcm is the Y8950 ADPCM unit.
type adpcm struct {
	// ram is the sample RAM, allocated with a Y8950 chip.
	ram []byte
	// control is $07, memType $08 bits 0 to 3.
	control, memType uint8
	// start, stop and deltaN are $09/$0A, $0B/$0C and $10/$11; level is
	// EG-CTRL, $12.
	start, stop, deltaN uint16
	level               int32
	maskEOS, maskBufRdy bool
	eos, bufRdy         bool
	// playing is set while synthesis from memory runs. nibble and end are
	// the next and the last nibble address, position the 16-bit fraction
	// of the sampling interval that Delta-N advances.
	playing      bool
	nibble, end  uint32
	position     uint32
	value, prior int32 // the decoded data VOICE(n+1) and VOICE(n)
	step         int32 // quantization width
	// write is the byte address of the next $0F memory write.
	write uint32
}

func newADPCM() adpcm {
	// $04 bits 3 and 4, the masks of BUF RDY and EOS, are set at
	// initialization (S: application manual, page 15, 3-1-3).
	return adpcm{ram: make([]byte, sampleRAMSize), maskEOS: true, maskBufRdy: true}
}

// writeADPCM handles a Y8950 write to $04, $07, $08 and $09 to $12. It
// reports whether the register belongs to the ADPCM unit.
func (c *Chip) writeADPCM(address, value uint8) bool {
	a := &c.adpcm
	switch address {
	case 0x04:
		// RST clears every flag and ignores the other bits; a mask holds
		// its flag at 0 (S: application manual, page 15, 3-1-3).
		if value&ctlReset != 0 {
			a.eos, a.bufRdy = false, false
			return true
		}
		a.maskEOS, a.maskBufRdy = value&ctlMaskEOS != 0, value&ctlMaskBufRdy != 0
		if a.maskEOS {
			a.eos = false
		}
		if a.maskBufRdy {
			a.bufRdy = false
		}
	case 0x07:
		a.setControl(value)
	case 0x08:
		a.memType = value & 0x0f
		return false // CSM and NOTE SEL are FM bits
	case 0x09:
		a.start = a.start&0xff00 | uint16(value)
		a.write = uint32(a.start) * 4
	case 0x0a:
		a.start = a.start&0xff | uint16(value)<<8
		a.write = uint32(a.start) * 4
	case 0x0b:
		a.stop = a.stop&0xff00 | uint16(value)
	case 0x0c:
		a.stop = a.stop&0xff | uint16(value)<<8
	case 0x0d, 0x0e:
		// PRESCALE sets the AD/DA conversion rate, not synthesis (S:
		// application manual, page 19, 3-1-10, and page 20, 3-1-12).
	case 0x0f:
		a.writeMemory(value)
	case 0x10:
		a.deltaN = a.deltaN&0xff00 | uint16(value)
	case 0x11:
		a.deltaN = a.deltaN&0xff | uint16(value)<<8
	case 0x12:
		a.level = int32(value)
	default:
		return false
	}
	return true
}

// lastByte is the byte address of the last byte before the stop address.
// Start and stop addresses count units of 32 bits, and the stop address
// names the last bit of its unit (S: application manual, page 18 and 19,
// 3-1-8 and 3-1-9, address bits A0 to A4 fixed to 0 for start and 1 for
// stop, and page 33, 3-7 (1)).
func (a *adpcm) lastByte() uint32 { return uint32(a.stop)*4 + 3 }

// setControl handles a write to $07.
func (a *adpcm) setControl(value uint8) {
	rising := value&^a.control&adpcmStart != 0
	a.control = value
	switch {
	case value&adpcmReset != 0 || value&adpcmStart == 0:
		// RESET returns the synthesis circuit to its initial state, and
		// clearing START ends synthesis (S: application manual, page 16,
		// 3-1-6).
		a.playing = false
	case rising && value&(adpcmMemData|adpcmRec) == adpcmMemData:
		// With the data in external memory, synthesis starts when START is
		// set (S: application manual, page 16, 3-1-6 D7, and page 32, 3-5
		// (4)). A write that keeps START set, such as $A0 to release
		// REPEAT, changes only the other bits (S: page 32, 3-5 (4)).
		a.playing = true
		a.nibble = uint32(a.start) * 8
		a.end = a.lastByte()*2 + 1
		a.position = 0
		a.value, a.prior, a.step = 0, 0, adpcmStepMin
		a.decode()
	}
	if value&(adpcmRec|adpcmMemData) == adpcmRec|adpcmMemData {
		// Entering memory write mode starts at the start address (U: the
		// manual's sequence writes $07 before $09 and $0A, which also
		// reload the address).
		a.write = uint32(a.start) * 4
	}
}

// writeMemory stores a $0F write in sample RAM while memory write mode
// (REC and MEMORY DATA, START clear) is set, and advances the address. The
// write completes at once and sets BUF RDY; a write past the stop address
// is dropped and sets EOS (S: application manual, page 34, 3-7 (3) (a),
// and page 35, 3-9; U: the timing of both flags).
func (a *adpcm) writeMemory(value uint8) {
	if a.control&(adpcmStart|adpcmRec|adpcmMemData) != adpcmRec|adpcmMemData {
		return
	}
	if a.write > a.lastByte() || a.write >= sampleRAMSize {
		a.eos = !a.maskEOS
		return
	}
	a.ram[a.write] = value
	a.write++
	a.bufRdy = !a.maskBufRdy
	if a.write > a.lastByte() {
		a.eos = !a.maskEOS
	}
}

// decode moves to the next ADPCM code. The high nibble of a byte comes
// first (S: application manual, page 20, 3-1-11). Past the stop address
// synthesis ends and sets EOS, or with REPEAT starts again from the start
// address (S: page 16, 3-1-6 D4; page 35, 3-9 D4). The decoder state
// restarts with the loop (W: MAME fmopl and ymfm renders restart the
// decoded values at each pass, weight 3), and EOS is set at every pass (U:
// the manual sets EOS when synthesis ends and does not say whether a
// repeated pass ends it; no reference status was read).
func (a *adpcm) decode() {
	if a.nibble > a.end {
		a.eos = !a.maskEOS
		if a.control&adpcmRepeat == 0 {
			a.playing = false
			return
		}
		a.nibble = uint32(a.start) * 8
		a.value, a.step = 0, adpcmStepMin
	}
	b := a.ram[(a.nibble>>1)%sampleRAMSize]
	code := int32(b>>4) & 15
	if a.nibble&1 != 0 {
		code = int32(b) & 15
	}
	a.nibble++
	// X(n+1) = (1-2*L4) * (L3 + L2/2 + L1/4 + 1/8) * D(n) + X(n), D(n+1) =
	// f(L3, L2, L1) * D(n) (S: application manual, page 5, 1-4,
	// expressions and Table I-2). The data is 16 bits (S: page 4, 1-4
	// (a) (2)) and saturates (U).
	d := (2*(code&7) + 1) * a.step / 8
	if code&8 != 0 {
		d = -d
	}
	a.value = min(max(a.value+d, -32768), 32767)
	a.step = min(max(a.step*adpcmStepFactor[code&7]/64, adpcmStepMin), adpcmStepMax)
}

// sample advances synthesis by one native sample and returns the output.
// Delta-N is the sampling interval in 1/65536 of a native sample, and the
// output interpolates linearly between the last two decoded values (S:
// application manual, page 20, 3-1-12, at 50 kHz, the native rate). The
// output is VOICE * EG with EG-CTRL in 256 steps (S: page 20, 3-1-13).
// It adds to the FM data at 1/8 scale, so full-scale ADPCM is twice a
// full-level FM channel (C, as the manual gives no ratio: MAME fmopl and
// ymfm agree, weight 3).
func (a *adpcm) sample() int32 {
	a.position += uint32(a.deltaN)
	if a.position >= 1<<16 {
		a.position -= 1 << 16
		a.prior = a.value
		a.decode()
		if !a.playing {
			return 0
		}
	}
	v := a.prior + int32(int64(a.value-a.prior)*int64(a.position)>>16)
	return v * a.level >> 11
}

// status returns the ADPCM bits of the status register.
func (a *adpcm) status() Status {
	var s Status
	if a.eos {
		s |= StatusEOS | StatusIRQ
	}
	if a.bufRdy {
		s |= StatusBufRdy | StatusIRQ
	}
	if a.playing {
		s |= StatusPCMBusy
	}
	return s
}

// Status returns the status register bits that are not timer flags; the
// timer flags come from [Timers], so OR the two. On the Y8950 these are
// the ADPCM flags EOS, BUF RDY and PCM BSY, and IRQ while EOS or BUF RDY
// is set (S: Y8950 application manual, page 35, 3-9). The YM3526 and
// YM3812 read 1 in bits 1 and 2 and the YMF262 reads 0 there, which is how
// software tells an OPL3 from an OPL2 (U: the manuals leave the bits
// undefined; ymfm, MAME fmopl and AdLibEmu read $06 on the OPL2, ymfm and
// Nuked OPL3 read 0 on the YMF262).
func (c *Chip) Status() Status {
	switch c.variant {
	case YM3526, YM3812:
		return statusOPL2
	case Y8950:
		return c.adpcm.status()
	}
	return 0
}
