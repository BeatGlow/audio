package wma

import (
	"encoding/binary"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
)

const (
	voiceFrameSamples = 160
	voiceSuperSamples = 3 * voiceFrameSamples
)

type Voice struct {
	format                                                                     audio.Format
	flags                                                                      uint32
	align, spillBits                                                           int
	order                                                                      int
	mean                                                                       []float64
	interp                                                                     []float32
	types                                                                      codebook
	carry                                                                      carryBits
	residual                                                                   bool
	excitation, synth                                                          []float32
	history                                                                    int
	lsf                                                                        [16]float64
	pitch, previousMode, frameNumber                                           int
	gainErrors                                                                 [6]float32
	minPitch, maxPitch, pitchBits, deltaHalf, deltaBits, blockRange, blockBits int
	pitchTable                                                                 [4]int
	filter                                                                     voicePostfilter
	output                                                                     [voiceSuperSamples]float32
	pcm                                                                        [1][]float32
}

func OpenVoice(config []byte) (*Voice, error) {
	le := binary.LittleEndian
	if len(config) < 64 || le.Uint16(config[16:]) != 46 {
		return nil, unsupported("Voice extradata size")
	}
	rate := int(le.Uint32(config[4:]))
	align := int(le.Uint16(config[12:]))
	flags := le.Uint32(config[36:])
	minPitch := ((rate<<8)/400 + 50) >> 8
	maxPitch := int(((int64(rate)<<8)*37/2000 + 50) >> 8)
	width := maxPitch - minPitch
	deltaHalf := (width >> 3) &^ 15
	if rate < 322 || rate > 22097 || deltaHalf == 0 || align < 4 || flags>>2&15 >= 12 {
		return nil, unsupported("Voice audio configuration")
	}
	mode := int(flags >> 14 & 1)
	d := &Voice{format: audio.Format{RateHz: rate, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}},
		flags: flags, align: align, spillBits: 3 + bits.Len(uint(align-1)), order: 10,
		mean: voiceMean10[10*mode : 10*(mode+1)], interp: voiceInterp10A[:],
		pitch: 40, minPitch: minPitch, maxPitch: maxPitch, pitchBits: bits.Len(uint(width - 1)),
		deltaHalf: deltaHalf, deltaBits: 1 + bits.Len(uint(deltaHalf-1)), history: maxPitch + 8,
		carry: carryBits{limit: 16 * align},
	}
	if flags&0x1000 != 0 {
		d.order = 16
		d.mean = voiceMean16[16*mode : 16*(mode+1)]
		d.interp = voiceInterp16A[:]
	}
	if flags&0x2000 != 0 {
		d.interp = voiceInterp10B[:]
		if d.order == 16 {
			d.interp = voiceInterp16B[:]
		}
	}
	d.pitchTable = [4]int{minPitch, width * 25 >> 6, width * 44 >> 6, maxPitch - 1}
	d.blockRange = d.pitchTable[2] + maxPitch + 2*(d.pitchTable[1]-2*minPitch)
	if d.blockRange <= 0 {
		return nil, unsupported("Voice pitch range")
	}
	d.blockBits = bits.Len(uint(d.blockRange - 1))
	d.synth = make([]float32, voiceSuperSamples+d.order)
	d.excitation = make([]float32, d.history+voiceSuperSamples+12)
	for i := range d.order {
		d.lsf[i] = math.Pi * float64(i+1) / float64(d.order+1)
	}
	d.filter.init(d.order, flags, d.minPitch, d.maxPitch)
	var used [8]int
	var tree [25]int
	for i := range tree {
		tree[i] = -1
	}
	treeBits := packetBits(config[40:64])
	for i := range 17 {
		class := treeBits.read(3)
		if used[class] == 3 {
			return nil, malformed("overfull Voice frame type class")
		}
		tree[3*class+used[class]] = i
		used[class]++
	}
	d.types = make(codebook, 22)
	var code uint32
	for i := range 22 {
		length := min(2*(i/3+1), 14)
		d.types[1<<length|code>>(32-length)] = tree[i]
		code += 1 << (32 - length)
	}
	return d, nil
}

func (d *Voice) PCMFormat() audio.Format { return d.format.Clone() }

func (d *Voice) Decode(packet []byte, emit func(audio.Buffer[float32]) error) error {
	if len(packet) != d.align {
		return malformed("Voice packet length %d, expected %d", len(packet), d.align)
	}
	r := packetBits(packet)
	r.read(4)
	d.residual = r.read(1) != 0
	count := 0
	for {
		if r.end-r.pos < 6+d.spillBits {
			return io.ErrUnexpectedEOF
		}
		part := r.read(6)
		count += part
		if part != 63 {
			break
		}
	}
	spill := r.read(d.spillBits)
	if count == 0 || spill > r.end-r.pos {
		return malformed("invalid Voice packet header")
	}
	if d.carry.size != 0 {
		if err := d.carry.append(&r, spill); err != nil {
			return err
		}
		if err := d.Drain(emit); err != nil {
			return err
		}
	} else {
		r.pos += spill
	}
	for i := 1; i < count; i++ {
		if err := d.superframe(&r, emit); err != nil {
			return err
		}
	}
	return d.carry.append(&r, r.end-r.pos)
}

func (d *Voice) Drain(emit func(audio.Buffer[float32]) error) error {
	if d.carry.size == 0 {
		return nil
	}
	r := bitReader{data: d.carry.data, end: d.carry.size}
	err := d.superframe(&r, emit)
	d.carry.clear()
	return err
}

func (d *Voice) superframe(r *bitReader, emit func(audio.Buffer[float32]) error) error {
	if r.read(1) == 0 {
		if r.err != nil {
			return r.err
		}
		return unsupported("Voice superframe carrying WMA Pro")
	}
	frames := voiceSuperSamples
	if r.read(1) != 0 {
		frames = r.read(12)
	}
	if frames > voiceSuperSamples {
		return malformed("Voice sample count %d", frames)
	}
	var sets [3][16]float64
	if d.residual {
		d.readResidualLSF(r, &sets)
	}
	clear(d.excitation[d.history:])
	for i := range sets {
		next := sets[i][:d.order]
		if !d.residual {
			d.readIndependentLSF(r, next)
			for j := range next {
				next[j] += d.mean[j]
			}
		}
		stabilizeVoiceLSF(next)
		if err := d.speechFrame(r, i, next); err != nil {
			return err
		}
		copy(d.lsf[:], next)
	}
	if r.read(1) != 0 {
		r.read(10 * (r.read(4) + 1))
	}
	if r.err != nil {
		return r.err
	}
	copy(d.excitation[:d.history], d.excitation[voiceSuperSamples:])
	copy(d.synth[:d.order], d.synth[voiceSuperSamples:])
	if frames == 0 {
		return nil
	}
	d.pcm[0] = d.output[:frames]
	return emit(d.pcm[:])
}
