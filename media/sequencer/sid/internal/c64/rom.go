package c64

import (
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
)

// ROM replacements. Every byte below was assembled by hand from the source in
// the comments; no Commodore ROM image was used. Only the entry points are
// the documented C64 KERNAL addresses (see the C64 Programmer's Reference
// Guide, KERNAL jump table, and the standard memory map of the vector area).

// Documented KERNAL addresses.
const (
	addrNMI      = 0xfe43 // NMI entry
	addrNMIDef   = 0xfe47 // default NMI handler
	addrBRKDef   = 0xfe66 // default BRK handler
	addrRestore  = 0xfebc // PLA TAY PLA TAX PLA RTI
	addrIRQ      = 0xff48 // IRQ and BRK entry
	addrIRQDef   = 0xea31 // default IRQ handler
	addrAckIRQ   = 0xea7e // acknowledge CIA1, then restore
	addrRestIRQ  = 0xea81 // restore registers and RTI
	addrReset    = 0xfce2 // reset entry
	addrIOBASE   = 0xfff3
	resetLoop    = 0xfd27 // the wait loop at the end of the reset routine
	jumpTableLow = 0xff81 // KERNAL jump table, 3 byte slots up to $FFF3
)

// ROMSet selects the ROM images of a machine.
type ROMSet int

// ROM sets.
const (
	// ROMStub is the zero value: BASIC and KERNAL are small stubs that
	// make an interrupt and the jump table work, and the character ROM is
	// blank. The machine is ready as soon as the stub reset has run.
	ROMStub ROMSet = iota

	// ROMOriginal maps the original Commodore ROMs (BASIC V2 901226-01,
	// KERNAL rev 3 901227-03, character 901225-01) from [Config.Images] and
	// starts the machine through the KERNAL reset vector. New returns when
	// BASIC shows its READY prompt and waits for input.
	ROMOriginal
)

// ROMImages holds the original Commodore ROM images, which the package does
// not ship. [ROMImages.Check] accepts exactly BASIC V2 901226-01, KERNAL rev
// 3 901227-03 and character ROM 901225-01 (C: the boot waits for the
// READY loop of that KERNAL, and the reset state is cached per standard).
type ROMImages struct {
	Basic, Kernal, Char []byte
}

// ErrROMImage reports a ROM image of the wrong size or revision.
var ErrROMImage = errors.New("c64: unsupported ROM image")

// romChecks are the sizes and CRC-32 checksums of the supported images.
var romChecks = []struct {
	name string
	size int
	crc  uint32
}{
	{"BASIC 901226-01", 8192, 0xf833d117},
	{"KERNAL 901227-03", 8192, 0xdbe3e7c7},
	{"character 901225-01", 4096, 0xec4272ee},
}

// ROMFiles are the file names LoadROMDir looks for, in the order of the
// [ROMImages] fields: VICE's names first, then the short names.
var ROMFiles = [3][]string{
	{"basic-901226-01.bin", "basic"},
	{"kernal-901227-03.bin", "kernal"},
	{"chargen-901225-01.bin", "chargen"},
}

// LoadROMDir reads and checks the ROM images in dir.
func LoadROMDir(dir string) (*ROMImages, error) {
	var imgs [3][]byte
	for i, names := range ROMFiles {
		var err error
		for _, name := range names {
			if imgs[i], err = os.ReadFile(filepath.Join(dir, name)); err == nil {
				break
			}
		}
		if err != nil {
			return nil, fmt.Errorf("c64: no %s in %s: %w", names[0], dir, err)
		}
	}
	r := &ROMImages{Basic: imgs[0], Kernal: imgs[1], Char: imgs[2]}
	if err := r.Check(); err != nil {
		return nil, err
	}
	return r, nil
}

// Check reports whether the images are the supported revisions.
func (r *ROMImages) Check() error {
	for i, b := range [][]byte{r.Basic, r.Kernal, r.Char} {
		c := romChecks[i]
		if len(b) != c.size {
			return fmt.Errorf("%w: %s is %d bytes, want %d", ErrROMImage, c.name, len(b), c.size)
		}
		if sum := crc32.ChecksumIEEE(b); sum != c.crc {
			return fmt.Errorf("%w: %s has CRC-32 %08x, want %08x", ErrROMImage, c.name, sum, c.crc)
		}
	}
	return nil
}

const (
	// readyLoop is the address of the KERNAL keyboard wait loop that BASIC
	// reaches through CHRIN once it has printed READY.
	readyLoop = 0xe5cd

	// readyLimit bounds the cycles of the reset to READY.
	readyLimit = 20_000_000
)

type seg struct {
	addr uint16
	code []byte
}

// kernalSegs holds the code: the interrupt code, then the jump table slots.
// After the segments come the hardware vectors.
var kernalSegs = append(append([]seg{}, irqSegs...), jumpSegs...)

// irqSegs is the interrupt code: the IRQ, BRK and NMI entries, the default
// handlers and the register restore code.
var irqSegs = []seg{
	// $FF48 IRQ and BRK entry:
	//	PHA; TXA; PHA; TYA; PHA     push A, X and Y
	//	TSX; LDA $0104,X            the pushed P is above the three bytes
	//	AND #$10; BEQ irq           B flag clear: IRQ
	//	JMP ($0316)                 BRK
	// irq: JMP ($0314)
	{addrIRQ, []byte{
		0x48, 0x8a, 0x48, 0x98, 0x48,
		0xba, 0xbd, 0x04, 0x01,
		0x29, 0x10, 0xf0, 0x03,
		0x6c, 0x16, 0x03,
		0x6c, 0x14, 0x03,
	}},
	// $FE43 NMI entry: SEI; JMP ($0318)
	{addrNMI, []byte{0x78, 0x6c, 0x18, 0x03}},
	// $FE47 default NMI handler:
	//	PHA; TXA; PHA; TYA; PHA
	//	LDA $DD0D                   acknowledge CIA2
	//	JMP $FEBC
	{addrNMIDef, []byte{
		0x48, 0x8a, 0x48, 0x98, 0x48,
		0xad, 0x0d, 0xdd,
		0x4c, 0xbc, 0xfe,
	}},
	// $FE66 default BRK handler: JMP $FEBC
	{addrBRKDef, []byte{0x4c, 0xbc, 0xfe}},
	// $FEBC restore and return: PLA; TAY; PLA; TAX; PLA; RTI
	{addrRestore, []byte{0x68, 0xa8, 0x68, 0xaa, 0x68, 0x40}},
	// $EA31 default IRQ handler: LDA $DC0D; JMP $EA81
	{addrIRQDef, []byte{0xad, 0x0d, 0xdc, 0x4c, 0x81, 0xea}},
	// $EA7E acknowledge CIA1: LDA $DC0D
	// $EA81 restore: PLA; TAY; PLA; TAX; PLA; RTI
	{addrAckIRQ, []byte{0xad, 0x0d, 0xdc, 0x68, 0xa8, 0x68, 0xaa, 0x68, 0x40}},
}

// jumpSegs are the KERNAL jump table slots with code.
var jumpSegs = []seg{
	// Jump table slots with a defined return value. All other slots are RTS.
	// READST $FFB7, CHRIN $FFCF, GETIN $FFE4: LDA #$00; RTS
	{0xffb7, []byte{0xa9, 0x00, 0x60}},
	{0xffcf, []byte{0xa9, 0x00, 0x60}},
	{0xffe4, []byte{0xa9, 0x00, 0x60}},
	// STOP $FFE1: LDA #$01; RTS (Z clear: STOP not pressed)
	{0xffe1, []byte{0xa9, 0x01, 0x60}},
	// IOBASE $FFF3: LDX #$00; LDY #$DC; RTS (CIA1 base). Runs over the
	// slot into the unused bytes before the vectors.
	{addrIOBASE, []byte{0xa2, 0x00, 0xa0, 0xdc, 0x60}},
}

// vectorSegs are the hardware vectors: NMI, reset, and IRQ and BRK.
var vectorSegs = []seg{
	{0xfffa, []byte{lo8(addrNMI), hi8(addrNMI)}},
	{0xfffc, []byte{lo8(addrReset), hi8(addrReset)}},
	{0xfffe, []byte{lo8(addrIRQ), hi8(addrIRQ)}},
}

// ramHandlerSegs returns the parts of the stub KERNAL that a PSID tune needs
// in the RAM below the KERNAL to take interrupts with the KERNAL banked out:
// the interrupt code and the hardware vectors, at their KERNAL addresses.
func ramHandlerSegs() []seg { return append(append([]seg{}, irqSegs...), vectorSegs...) }

// resetCode builds the reset routine at $FCE2:
//
//	LDX #$FF; SEI; TXS; CLD
//	LDA #$37; STA $01           port data first, so the ROMs stay mapped
//	LDA #$2F; STA $00           then the direction: all ROMs and I/O
//	LDA #$31; STA $0314         IRQ vector -> $EA31
//	LDA #$EA; STA $0315
//	LDA #$66; STA $0316         BRK vector -> $FE66
//	LDA #$FE; STA $0317
//	LDA #$47; STA $0318         NMI vector -> $FE47
//	LDA #$FE; STA $0319
//	LDA #lo; STA $DC04          CIA1 timer A latch: the system rate
//	LDA #hi; STA $DC05
//	LDA #$7F; STA $DC0D         mask all CIA1 interrupts
//	LDA #$81; STA $DC0D         unmask timer A
//	LDA #cra; STA $DC0E         start, force load, continuous, TOD 50/60 Hz
//	CLI
//	loop: JMP loop              $FD27
//
// The latch values are the KERNAL ones, $4025 for PAL and $4295 for NTSC,
// the clock divided by 60 (985248/60 and 1022727/60, rounded),
// which give a system IRQ of about 60 Hz.
func resetCode(std Standard) []byte {
	lo, hi, cra := byte(0x25), byte(0x40), byte(0x91)
	if std == NTSC {
		lo, hi, cra = 0x95, 0x42, 0x11
	}
	return []byte{
		0xa2, 0xff, 0x78, 0x9a, 0xd8,
		0xa9, 0x37, 0x85, 0x01,
		0xa9, 0x2f, 0x85, 0x00,
		0xa9, 0x31, 0x8d, 0x14, 0x03,
		0xa9, 0xea, 0x8d, 0x15, 0x03,
		0xa9, 0x66, 0x8d, 0x16, 0x03,
		0xa9, 0xfe, 0x8d, 0x17, 0x03,
		0xa9, 0x47, 0x8d, 0x18, 0x03,
		0xa9, 0xfe, 0x8d, 0x19, 0x03,
		0xa9, lo, 0x8d, 0x04, 0xdc,
		0xa9, hi, 0x8d, 0x05, 0xdc,
		0xa9, 0x7f, 0x8d, 0x0d, 0xdc,
		0xa9, 0x81, 0x8d, 0x0d, 0xdc,
		0xa9, cra, 0x8d, 0x0e, 0xdc,
		0x58,
		0x4c, lo8(resetLoop), hi8(resetLoop),
	}
}

// buildROMs fills the ROM images.
//
//   - BASIC: all RTS ($60).
//   - KERNAL: RTS filled, so a stray JSR returns. The jump table slots at
//     $FF81-$FFF3 are RTS; the slots listed in kernalSegs return a defined
//     value, the others leave A, X and Y alone.
//   - Character ROM: zero filled. The real glyphs are not included.
func buildROMs(m *Machine, cfg Config) {
	if cfg.ROM == ROMOriginal {
		if cfg.Images == nil {
			panic("c64: ROMOriginal without Config.Images")
		}
		copy(m.basic[:], cfg.Images.Basic)
		copy(m.kernal[:], cfg.Images.Kernal)
		copy(m.char[:], cfg.Images.Char)
		return
	}
	std := cfg.Standard
	for i := range m.basic {
		m.basic[i] = 0x60
	}
	for i := range m.kernal {
		m.kernal[i] = 0x60
	}
	put := func(s seg) { copy(m.kernal[s.addr-0xe000:], s.code) }
	for _, s := range kernalSegs {
		put(s)
	}
	put(seg{addrReset, resetCode(std)})
	for _, s := range vectorSegs {
		put(s)
	}
}

func lo8(v uint16) byte { return byte(v) }
func hi8(v uint16) byte { return byte(v >> 8) }
