package dolby

import (
	"fmt"

	"github.com/BeatGlow/audio/codec/dolby/header"
)

// The channels of a stream's state, by their index in it: its
// full-bandwidth channels in the order of the audio coding mode, then the
// LFE, then the coupling channel.
const (
	maxFull   = 5 // full-bandwidth channels
	lfeIndex  = 5
	cplIndex  = 6
	maxStates = 7
)

// maxBins is the transform coefficients of a block of a channel.
const maxBins = 256

// channel is the state of a channel of a stream: what the decoder read of
// it in the block, what it keeps for the next blocks of the frame, and
// what it keeps of the last block for the overlap.
type channel struct {
	// The exponents, and the bins they are of: start to end.
	exp        [maxBins]uint8
	start, end int

	// The bit allocation's parameters of the channel.
	fsnroffst, fgaincod int

	// The delta bit allocation: deltbae, as the block read it, whether
	// delta applies, and its segments.
	deltbae                    int
	delta                      bool
	deltnseg                   int
	deltoffst, deltlen, deltba [8]int

	// bap is the bit allocation of each bin.
	bap [maxBins]uint8

	// coef is the transform coefficients of the block.
	coef [maxBins]float32

	// overlap is the second half of the last block's window, which the
	// first half of this block's overlaps.
	overlap [maxBins]float32

	blksw, dithflag bool

	// aht is whether the channel is of AHT in the frame, and aht6 the
	// mantissas of its six blocks, which block 0 holds.
	aht  bool
	aht6 [6][maxBins]float32
}

// coreDecoder decodes an AC-3 stream. It is not safe for concurrent use.
type coreDecoder struct {
	r  header.Bits
	h  header.Frame
	ch [maxStates]channel

	// The dynamic range gains of the block: of the program, and of Ch2 of
	// a 1+1 stream.
	dynrng, dynrng2 float32
	frameGain       [6]float32

	// Coupling.
	cplinu    bool
	chincpl   [maxFull]bool
	phsflginu bool
	cplbegf   int
	cplendf   int

	// cplbndstrc tells, of each sub-band, whether it continues the band
	// of the one before it.
	cplbndstrc [18]bool

	// cplco is the coupling coordinate of each channel in each sub-band.
	cplco  [maxFull][18]float32
	phsflg [18]bool // of each sub-band

	// Rematrixing, of a 2/0 stream.
	rematflg [4]bool

	// E-AC-3's: the strategies of the frame, its spectral extension, and
	// the gains of a channel of AHT.
	frm      audioFrame
	spx      spectralExtension
	spxinu   bool
	chinspx  [maxFull]bool
	spxbegf  int // spxbegf, the code
	spxBegin int // spx_begin_subbnd
	gains    []uint8

	// The bit allocation's parameters of the block.
	sdcycod, fdcycod, sgaincod, dbpbcod, floorcod int
	csnroffst                                     int
	cplfleak, cplsleak                            int

	// random is the state of the generator of the dither.
	random uint32

	// Scratch of the bit allocation, and of the transform.
	psd    [maxBins]int
	bndpsd [50]int
	excite [50]int
	mask   [50]int
	tf     transform
	out    [BlockLength]float32
}

func newCoreDecoder() *coreDecoder {
	d := &coreDecoder{gains: make([]uint8, 0, maxBins)}
	d.tf.transformTables = sharedTransformTables()
	d.random = 1
	d.spx.noise = 1
	return d
}

// decodeFrame decodes the audio blocks of the syncframe whose bsi r read
// last, into pcm.
func (d *coreDecoder) decodeFrame(pcm []float32, programGain *[6]float32) error {
	h := &d.h
	if h.Enhanced {
		if err := d.parseAudioFrame(); err != nil {
			return err
		}
		d.cplbndstrc = defaultCplBands
		d.spx.bndstrc = defaultSpxBands
		f := &d.frm
		for c := range h.FullChannels {
			d.ch[c].aht = f.chahtinu[c]
		}
		d.ch[cplIndex].aht = f.cplahtinu
		d.ch[lfeIndex].aht = f.lfeahtinu
	} else {
		d.frm = audioFrame{}
		d.spx.inu = false
		d.spxinu = false
		d.chinspx = [maxFull]bool{}
		for c := range d.ch {
			d.ch[c].aht = false
		}
	}
	for blk := range h.Blocks {
		if err := d.parseBlock(blk); err != nil {
			return fmt.Errorf("block %d: %w", blk, err)
		}
		d.frameGain[blk] = d.dynrng
		gain := d.dynrng
		if programGain != nil {
			gain = programGain[blk]
		}
		d.compress(gain)
		d.decodeBlock(pcm[MaxChannels*BlockLength*blk:])
	}
	return nil
}

// outputOf is, for each audio coding mode, the channel of the output of
// each full-bandwidth channel of the stream, in their order; -1 for the
// single surround channel, which goes to both surround outputs.
var outputOf = [8][maxFull]int{
	{Left, Right},
	{Center},
	{Left, Right},
	{Left, Center, Right},
	{Left, Right, LeftSurround},
	{Left, Center, Right, LeftSurround},
	{Left, Right, LeftSurround, RightSurround},
	{Left, Center, Right, LeftSurround, RightSurround},
}

// decodeBlock turns the coefficients of the block parseBlock read into
// samples, in pcm.
func (d *coreDecoder) decodeBlock(pcm []float32) {
	pcm = pcm[:MaxChannels*BlockLength]
	clear(pcm)
	for c := range d.h.FullChannels {
		ch := &d.ch[c]
		d.tf.inverse(&ch.coef, &ch.overlap, ch.blksw, &d.out)
		d.put(pcm, outputOf[d.h.Mode][c])
	}
	if d.h.LFE {
		ch := &d.ch[lfeIndex]
		d.tf.inverse(&ch.coef, &ch.overlap, false, &d.out)
		d.put(pcm, LFE)
	}
}

// put writes the block of samples the transform made into channel c of
// pcm.
func (d *coreDecoder) put(pcm []float32, c int) {
	for i, v := range d.out {
		pcm[MaxChannels*i+c] = v
	}
}
