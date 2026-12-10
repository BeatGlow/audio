package sid

// NumRegs is the number of write registers, $00 to $18.
const NumRegs = 0x19

// Filter mode bits of Frame.Mode, the upper nibble of $D418.
const (
	ModeLowPass   = 1 << iota // LP
	ModeBandPass              // BP
	ModeHighPass              // HP
	ModeVoice3Off             // 3 OFF
)

// Filter route bits of Frame.Route, the lower nibble of $D417.
const (
	RouteVoice1 = 1 << iota
	RouteVoice2
	RouteVoice3
	RouteExt
)

// Frame is the digital state of one cycle, as returned by [Chip.Frame].
type Frame struct {
	Model Model
	Cycle uint64 // number of cycles clocked, this frame included

	// Per voice: 12-bit waveform, 8-bit envelope and their raw product
	// (20 bits, before any DAC or analog stage).
	Wave  [3]uint16
	Env   [3]uint8
	Voice [3]uint32

	Cutoff     uint16 // 11-bit filter cutoff ($15 low 3 bits, $16)
	Resonance  uint8  // $17 bits 4-7
	Route      uint8  // Route* bits, $17 bits 0-3
	Mode       uint8  // Mode* bits, $18 bits 4-7
	Volume     uint8  // $18 bits 0-3
	Regs       *[NumRegs]byte
	Oscillator [3]uint32 // 24-bit phase accumulators
}

// Block is the digital state of a run of consecutive cycles, as handed to a
// [Mixer]. The registers cannot change inside a run, so the control fields
// hold for every cycle. Sample i of Wave and Env is the state after the
// step of cycle Cycle+i. All slices have the same length and are only valid
// during the call.
type Block struct {
	Model Model
	Cycle uint64 // number of cycles clocked, the first sample included

	Wave [3][]uint16 // 12-bit waveform per voice
	Env  [3][]uint8  // 8-bit envelope per voice

	Cutoff    uint16 // 11-bit filter cutoff ($15 low 3 bits, $16)
	Resonance uint8  // $17 bits 4-7
	Route     uint8  // Route* bits, $17 bits 0-3
	Mode      uint8  // Mode* bits, $18 bits 4-7
	Volume    uint8  // $18 bits 0-3
	Regs      *[NumRegs]byte
}

// Mixer turns a [Block] of cycles into output samples at the chip clock
// rate, one per cycle. A later analog stage (filter, DAC model) implements it
// and may keep state between calls. len(out) equals the length of the block
// slices.
type Mixer interface {
	MixBlock(b *Block, out []int32)
}

// LinearMixer is the default mixer. Each voice is (wave-$800)*env, the
// voices are summed, multiplied by the volume and scaled down by 1024, so
// the result fits 16 bits (full scale about +-23500). There is no filter:
// voices routed to it are added like the others. Voice 3 is left out when
// 3 OFF is set and voice 3 is not routed to the filter, as in the data sheet.
type LinearMixer struct{}

// Mix is the sample of one [Frame]. [LinearMixer.MixBlock] gives the same
// values for a whole block.
func (LinearMixer) Mix(f *Frame) int32 {
	var sum int32
	for i := 0; i < 3; i++ {
		if i == 2 && f.Mode&ModeVoice3Off != 0 && f.Route&RouteVoice3 == 0 {
			continue
		}
		sum += (int32(f.Wave[i]) - 0x800) * int32(f.Env[i])
	}
	return (sum * int32(f.Volume)) >> 10
}

// zeroEnv stands in for the envelope of a voice that is left out.
var zeroEnv [blockLen]uint8

// MixBlock implements [Mixer].
func (LinearMixer) MixBlock(b *Block, out []int32) {
	n := len(out)
	vol := int32(b.Volume)
	w0, w1, w2 := b.Wave[0][:n], b.Wave[1][:n], b.Wave[2][:n]
	e0, e1, e2 := b.Env[0][:n], b.Env[1][:n], b.Env[2][:n]
	off3 := b.Mode&ModeVoice3Off != 0 && b.Route&RouteVoice3 == 0
	i := 0
	if v := n &^ 7; haveVec && v > 0 && (!off3 || v <= len(zeroEnv)) {
		e := e2
		if off3 {
			e = zeroEnv[:n]
		}
		mixVec(&out[0], &w0[0], &w1[0], &w2[0], &e0[0], &e1[0], &e[0], v, uint32(b.Volume))
		i = v
	}
	if off3 {
		for ; i < n; i++ {
			sum := (int32(w0[i])-0x800)*int32(e0[i]) + (int32(w1[i])-0x800)*int32(e1[i])
			out[i] = (sum * vol) >> 10
		}
		return
	}
	for ; i < n; i++ {
		sum := (int32(w0[i])-0x800)*int32(e0[i]) + (int32(w1[i])-0x800)*int32(e1[i]) +
			(int32(w2[i])-0x800)*int32(e2[i])
		out[i] = (sum * vol) >> 10
	}
}
