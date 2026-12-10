package heaac

import "github.com/BeatGlow/audio/media"

const (
	sbrTimeSlots = 16 // numTimeSlots for a 1024-sample frame
	sbrRate      = 2  // QMF slots per SBR time slot
	sbrSlots     = sbrTimeSlots * sbrRate
	sbrHFGen     = 8           // t_HFGen
	sbrHFAdj     = 2           // t_HFAdj
	sbrTailSlots = 3 * sbrRate // maximum shift of the two-bit trailing border
	sbrMaxEnv    = 5
	sbrMaxNoise  = 2
)

const (
	frameFIXFIX = 0
	frameFIXVAR = 1
	frameVARFIX = 2
	frameVARVAR = 3
)

// sbrHeader is sbr_header() from Table 4.55A of the bandwidth extension amendment.
type sbrHeader struct {
	ampRes, startFreq, stopFreq, xoverBand           int
	freqScale, alterScale, noiseBands                int
	limiterBands, limiterGains, interpolFreq, smooth int
}

// sbrGrid contains the time and frequency resolution of one frame.
type sbrGrid struct {
	numEnv   int
	numNoise int
	freqRes  [sbrMaxEnv]int
	tE       [sbrMaxEnv + 1]int
	tQ       [sbrMaxNoise + 1]int
	lA       int
	ampRes   int
}

type sbrHighBand [sbrSlots + sbrHFAdj + sbrTailSlots][64]complex128

// sbrChannel holds the frame controls and persistent filter state.
type sbrChannel struct {
	sbrGrid

	// sbr_dtdf, sbr_invf
	dfEnv   [sbrMaxEnv]int
	dfNoise [sbrMaxNoise]int
	invf    [5]int

	// envelope and noise floor, in the coded units (absolute after delta
	// decoding)
	env   [sbrMaxEnv][48]int
	noise [sbrMaxNoise][5]int

	// sinusoidal coding
	addHarmonic [48]int

	// Between frames.
	envPrev                                  [48]int
	freqResPrev                              int
	noisePrev                                [5]int
	invfPrev                                 [5]int
	bwPrev                                   [5]float64
	lAPrevIsEnd                              bool // the previous frame's l_A was its last envelope
	previousTones                            [64]bool
	previousStart, previousEnd, previousTail int
	indexNoise                               int
	indexSine                                int
	gTemp, qTemp                             [4][64]float64
	smoothIndex                              int
	smoothReset                              bool

	// Dequantised, for the current frame.
	eOrig [sbrMaxEnv][48]float64
	qOrig [sbrMaxNoise][5]float64

	// QMF state.
	anaX  [320]float64
	xLow  [sbrSlots + sbrHFGen][32]complex128 // X_Low; index 8 is this frame's first slot
	yBuf  *sbrHighBand                        // shared scratch consumed before the next channel
	yTail [sbrTailSlots][64]complex128
}

// sbrElement holds a channel element's SBR state.
type sbrElement struct {
	rate       int // the SBR (output) sampling rate
	haveHeader bool
	hdr        sbrHeader
	tablesOK   bool
	coupling   bool
	ch         []sbrChannel

	// frequency tables
	k0, k2, kx, m      int
	fMaster            []int
	fHigh, fLow        []int
	fNoise             []int
	fLim               []int
	patchNum, patchSrc []int
	nHigh, nLow, nQ    int

	// parametric stereo, carried in an SCE's extension
	ps    *psDecoder
	psHit bool // this frame carried PS data
}

func newSBRElement(rate, channels int, scratch *sbrHighBand) *sbrElement {
	e := &sbrElement{
		rate: rate,
		ch:   make([]sbrChannel, channels),
	}
	for i := range e.ch {
		e.ch[i].smoothReset = true
		e.ch[i].yBuf = scratch
	}
	return e
}

var errSBR = media.Corruptf("aac: invalid SBR data")

func (e *sbrElement) reset() {
	for i := range e.ch {
		c := &e.ch[i]
		c.smoothReset = true
		c.freqResPrev = -1
		c.envPrev = [48]int{}
		c.noisePrev = [5]int{}
	}
}
