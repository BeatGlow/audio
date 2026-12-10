// Package mos6526 emulates the MOS 6526 and 6526A Complex Interface Adapter
// (CIA) of the Commodore 64: two 16-bit timers, two 8-bit ports, the TOD
// clock, the serial register and the interrupt control register.
//
// The chip is lazy. It keeps no clock of its own: every [Chip.Read],
// [Chip.Write] and [Chip.Advance] names the CPU cycle and the chip first
// catches up to that cycle. Timers are run in bulk by arithmetic, so idle
// time costs a few operations however long it is. [Chip.NextEvent] tells the
// machine when the IRQ output can next change, so it can skip ahead.
//
// # Timing model
//
// Register semantics follow the MOS 6526 data sheet (S). The cycle-level
// choices below follow the data sheet timing diagrams (S) and the CIA test
// notes that accompany Wolfgang Lorenz's C64 test suite (W). They are not
// derived from any emulator source.
//
// Cycle numbers: the state "at cycle c" includes every step of cycle c, and
// an access in cycle c sees the chip after those steps. A step is one phi2
// clock edge of the chip.
//
//   - A write to CRx that sets the start bit in cycle W makes the first
//     decrement happen in cycle W+3. A write that clears it lets the timer
//     count in W+1 and W+2 and stops it from W+3. A force load shows the
//     latch from W+2 (here at once: no 6510 read can come earlier) and a
//     running timer counts again from W+4. These are the patterns of
//     Lorenz's CIA1TB123 table.
//   - The underflow is the step from 1 to 0. In that cycle U the counter
//     already reads the latch, it holds the latch in U+1 and counts from
//     U+2, so the period is latch+1 cycles. A one-shot timer clears its start
//     bit in U and stops.
//   - The ICR flag is set in U: a read in U sees it and clears it (Lorenz,
//     ICR01).
//   - The IRQ output asserts when a flag and its mask are both set. On the
//     6526A that is in the cycle the flag is set (U). On the old 6526 it is
//     one cycle later (U+1). This one-cycle model difference is the only one
//     implemented. A read of the ICR in the window between flag and assertion
//     clears the flag and cancels the pending assertion. The old 6526 NMI
//     timing matches VICE 3.10 (W: vsid with its default old CIA, black
//     box). libsidplayfp 3.1.2 (W, black box) matches the counter values
//     and flag cycles, but its default old CIA asserts the NMI one cycle
//     earlier, like the 6526A here, and its 8521 one cycle earlier still.
//     The references disagree; we follow VICE (C).
//   - A write that unmasks a pending flag asserts IRQ one cycle after the
//     write on the 6526A and two cycles after on the 6526.
//   - Reading the ICR returns the flags, with bit 7 set when a flag and its
//     mask are both set, then clears the flags and releases IRQ. Bit 7 does
//     not wait for the delayed output of the 6526.
//   - Timer B counting timer A underflows decrements in the cycle of the
//     underflow of A. Counting the CNT pin is not supported: CNT is held high
//     and a timer set to count it never counts.
//   - The serial register shifts out only. After a write of the register with
//     CRA bit 6 set, 16 underflows of timer A (two per bit) complete the byte
//     and set ICR bit 3. Input mode never completes, as nothing drives CNT.
//
// Labels in the code mark the evidence of each detail: S for a
// specification or data sheet, W for a weaker source (wiki, forum, test
// suite notes, or a black-box run of a reference emulator), C for our own
// choice where the sources are silent or disagree, and U for unknown.
package mos6526
