package sid

import (
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/opl"
)

// The FM Sound Expander, the device a version 5 tune with the FM OPL flag
// asks for ("an FM OPL chip compatible with SFX Sound Expander / FM YAM",
// HVSC SID file format document, flags bit 11). The facts come from the
// reverse-engineered schematic of the Commodore SFX Sound Expander, issue
// 6B (zimmers.net, pub/cbm/schematics/cartridges/c64/sfx), and the Yamaha
// YM3526 and YM3812 datasheets:
//
//   - The chip is a YM3526 clocked by a 3.579 MHz crystal. Its CS is I/O 2
//     gated with phi 2, so it answers in all of $DF00-$DFFF, and its A0 is
//     address line A4. A write with A4 low selects a register, a write with
//     A4 high writes it; the register select mirrors at $DF00-$DF0F,
//     $DF20-$DF2F and so on, and the data port at $DF10-$DF1F, $DF30-$DF3F
//     and so on. Programs use $DF40 and $DF50.
//   - RD is a read with A5 high, so the status register reads with A5 high
//     and A4 low, at $DF20-$DF2F, $DF60-$DF6F, $DFA0-$DFAF and $DFE0-$DFEF.
//     A read with A4 high has "data not guaranteed" (datasheet); we return
//     $FF. Reads with A5 low leave the chip off the bus; with A3 high they
//     read the cartridge's music keyboard, which with no key down reads its
//     pull-ups. We return $FF for all of them.
//   - The chip's IRQ output goes to the cartridge port IRQ line, so the
//     timers can interrupt the CPU.
//   - The audio goes through a YM3014B DAC and a 15 kHz low-pass filter to
//     the cartridge's own audio output jack, not into the C64. The FM-YAM,
//     a YM3812 clone, has an audio input to mix the SID in. A player mixes
//     the two; no source gives their relative level, see fmLevel.

// fmLevel scales the FM output into the SID output. The synth voice gives
// the chip's 16-bit accumulator full scale as 1.0, and the SID output is in
// 16-bit units, where a SID voice at full amplitude and volume 15 peaks at
// 0.2 to 0.3 of full scale. Mapping full scale to full scale (C: no source
// gives the level) puts one FM channel at its loudest at about 0.12 of full scale and
// all nine near full scale.
const fmLevel = 32768

// fmBlock is the most FM frames rendered at once.
const fmBlock = 1024

// fmDevice is the FM Sound Expander on the I/O 2 page.
type fmDevice struct {
	p      *player
	voice  synth.Voice[float32]
	timers opl.Timers
	reg    uint8 // selected register
	frames int64 // FM frames rendered since the tune origin
	buf    audio.Buffer[float32]
}

func newFMDevice(p *player) (*fmDevice, error) {
	format := audio.Format{
		RateHz:   p.rate,
		Layout:   audio.Layout{audio.FrontCenter},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	v, err := synth.OPL[float32]{Variant: opl.YM3526}.NewVoice(format)
	if err != nil {
		return nil, err
	}
	if err := v.Schedule(synth.VoiceEvent{Control: synth.Trigger{Gain: 1}}); err != nil {
		return nil, err
	}
	return &fmDevice{
		p:      p,
		voice:  v,
		timers: opl.NewTimers(),
		buf:    audio.Buffer[float32]{make([]float32, fmBlock)},
	}, nil
}

// oplClock converts a CPU cycle to OPL master clock cycles, rounding down.
// The chip and the CPU both start at cycle 0, the power-on.
func (d *fmDevice) oplClock(cycle uint64) uint64 {
	hi, lo := bits.Mul64(cycle, fmClockNum)
	q, _ := bits.Div64(hi, lo, fmClockDen*d.p.clock)
	return q
}

// cpuCycle converts an OPL master clock cycle to the first CPU cycle at or
// after it.
func (d *fmDevice) cpuCycle(clock uint64) uint64 {
	hi, lo := bits.Mul64(clock, fmClockDen*d.p.clock)
	q, r := bits.Div64(hi, lo, fmClockNum)
	if r != 0 {
		q++
	}
	return q
}

// The OPL master clock as a fraction of 1 Hz: 157500000/44, the 315/88 MHz
// of opl.ClockHz.
const fmClockNum, fmClockDen = 157500000, 44

// Read implements c64.IO2Device.
func (d *fmDevice) Read(off byte, cycle uint64) byte {
	if off&0x30 == 0x20 {
		return byte(d.timers.Status(d.oplClock(cycle)))
	}
	return 0xff
}

// Write implements c64.IO2Device.
func (d *fmDevice) Write(off, v byte, cycle uint64) {
	if off&0x10 == 0 {
		d.reg = v
		return
	}
	d.timers.Write(d.reg, v, d.oplClock(cycle))
	p := d.p
	frame := d.frames
	if cycle > p.origin {
		hi, lo := bits.Mul64(cycle-p.origin, uint64(p.rate))
		q, _ := bits.Div64(hi, lo, p.clock)
		frame = max(frame, int64(q))
	}
	// Only invalid frames fail, and frame is never below the rendered ones.
	_ = d.voice.Schedule(synth.VoiceEvent{Frame: frame, Control: synth.OPLWrite{Address: uint16(d.reg), Value: v}})
}

// IRQ implements c64.IO2Device.
func (d *fmDevice) IRQ(cycle uint64) bool {
	return d.timers.Status(d.oplClock(cycle))&0x80 != 0
}

// NextEvent implements c64.IO2Device.
func (d *fmDevice) NextEvent(cycle uint64) uint64 {
	at, ok := d.timers.NextIRQ(d.oplClock(cycle))
	if !ok {
		return ^uint64(0)
	}
	return d.cpuCycle(at)
}

// mix renders the next len(l) FM frames and adds them to l, and to r unless
// r is nil (a mono mix, whose l is both channels).
func (d *fmDevice) mix(l, r []float32) {
	for len(l) > 0 {
		n := min(len(l), fmBlock)
		d.render(n)
		for i, x := range d.buf[0][:n] {
			l[i] += x * fmLevel
		}
		if r != nil {
			for i, x := range d.buf[0][:n] {
				r[i] += x * fmLevel
			}
			r = r[n:]
		}
		l = l[n:]
	}
}

// skipTo renders and drops FM frames up to frame, so that the chip state
// follows the tune through a fast-forward.
func (d *fmDevice) skipTo(frame int64) {
	for d.frames < frame {
		d.render(int(min(frame-d.frames, fmBlock)))
	}
}

func (d *fmDevice) render(n int) {
	_, _ = d.voice.ReadFrames(audio.Buffer[float32]{d.buf[0][:n]})
	d.frames += int64(n)
}
