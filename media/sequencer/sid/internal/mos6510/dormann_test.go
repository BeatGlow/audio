package mos6510

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Klaus Dormann's 6502 functional test, run from a local clone. The test
// suite is GPL-3.0 and is not part of this repository; the image is read from
// the directory named by DORMANN_6502_DIR.
//
// Addresses from bin_files/6502_functional_test.lst:
const (
	// Line 620 'org 0'. The footer says the binary spans $0000 through $ffff.
	dormannLoadAddr uint16 = 0x0000

	// Line 740 'start cld' under 'org code_segment' (line 739, $400 per
	// line 115). The footer says "Program start address is at $0400".
	dormannStartAddr uint16 = 0x0400

	// Line 678 'test_case ds 1' under 'org data_segment' (line 677, $0200).
	dormannTestCaseAddr uint16 = 0x0200

	// Line 13376 is the 'success' macro call; its 'jmp *' is on line 13377
	// (bytes 4c 69 34 at $3469, "test passed, no errors").
	dormannSuccessAddr uint16 = 0x3469
)

// dormannMaxCycles caps the run so a broken core cannot hang the test. The
// full test takes on the order of 10^8 cycles on a correct 6502.
const dormannMaxCycles uint64 = 200_000_000

// dormannBus has no IO pages and no events: the test runs from RAM only.
type dormannBus struct{}

func (dormannBus) Read(uint16) byte   { return 0 }
func (dormannBus) Write(uint16, byte) {}
func (dormannBus) Event(c *CPU)       { c.NextEvent = math.MaxUint64 }

func TestDormannFunctional(t *testing.T) {
	dir := os.Getenv("DORMANN_6502_DIR")
	if dir == "" {
		t.Skip("DORMANN_6502_DIR not set")
	}
	image, err := os.ReadFile(filepath.Join(dir, "bin_files", "6502_functional_test.bin"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("6502_functional_test.bin not found in DORMANN_6502_DIR")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(image) != 65536 {
		t.Fatalf("image is %d bytes, want 65536", len(image))
	}

	c := New(dormannBus{}, Model{})
	copy(c.RAM[dormannLoadAddr:], image)
	c.PC = dormannStartAddr
	c.NextEvent = math.MaxUint64

	for c.Cycles < dormannMaxCycles {
		prev := c.PC
		c.Step()
		if c.PC != prev {
			continue
		}
		// A trap is a jmp or branch to itself: PC did not move.
		if c.PC == dormannSuccessAddr {
			return
		}
		t.Fatalf("trapped at $%04X after %d cycles (test_case $%02X): A=$%02X X=$%02X Y=$%02X S=$%02X P=$%02X",
			c.PC, c.Cycles, c.RAM[dormannTestCaseAddr], c.A, c.X, c.Y, c.S, c.P)
	}
	t.Fatalf("no trap after %d cycles at PC=$%04X (test_case $%02X)",
		c.Cycles, c.PC, c.RAM[dormannTestCaseAddr])
}
