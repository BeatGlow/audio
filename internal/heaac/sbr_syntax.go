package heaac

import (
	"fmt"
	"math/bits"
	"sort"

	"github.com/BeatGlow/audio/codec/aac/config"
)

// parseExtension reads the SBR data following the AAC fill element's extension
// type. See ISO/IEC 14496-3:2001/Amd.1:2003, Tables 4.54A through 4.66A.
func (e *sbrElement) parseExtension(payload *config.BitWindow, crc bool) error {
	b := &config.Bits{Reader: payload}
	e.psHit = false
	if crc {
		want := b.Uint(10)
		if b.Err != nil {
			return b.Err
		}
		if sbrChecksum(*payload) != want {
			return fmt.Errorf("%w: SBR CRC mismatch", errSBR)
		}
	}
	if b.Uint(1) != 0 {
		header := readSBRHeader(b)
		if b.Err != nil {
			return b.Err
		}
		old := e.hdr
		e.hdr = header
		if !e.haveHeader || !e.tablesOK || old.frequencyParameters() != header.frequencyParameters() {
			e.tablesOK = false
			if err := e.makeTables(); err != nil {
				return err
			}
			e.reset()
			e.tablesOK = true
		} else if old.limiterBands != header.limiterBands {
			e.makeLimiterTable()
		}
		e.haveHeader = true
	}
	if b.Err != nil || !e.tablesOK {
		return b.Err
	}
	if err := e.parseSBRFrame(b); err != nil {
		return err
	}
	return e.parseSBRExtensions(b)
}

// The CRC covers the entire remaining SBR fill payload, including alignment
// bits, with an initially zero 10-bit register (4.5.2.8 of the SBR amendment).
func sbrChecksum(payload config.BitWindow) int {
	const polynomial, mask = 0x233, 0x3ff
	var crc int
	for payload.Remaining() != 0 {
		bit, _ := payload.ReadBits(1)
		feedback := int(bit) ^ (crc >> 9)
		crc = (crc << 1) & mask
		if feedback != 0 {
			crc ^= polynomial
		}
	}
	return crc
}

func (h sbrHeader) frequencyParameters() [6]int {
	return [6]int{h.startFreq, h.stopFreq, h.xoverBand, h.freqScale, h.alterScale, h.noiseBands}
}

func readSBRHeader(b *config.Bits) sbrHeader {
	h := sbrHeader{
		ampRes:       b.Uint(1),
		startFreq:    b.Uint(4),
		stopFreq:     b.Uint(4),
		xoverBand:    b.Uint(3),
		freqScale:    2,
		alterScale:   1,
		noiseBands:   2,
		limiterBands: 2,
		limiterGains: 2,
		interpolFreq: 1,
		smooth:       1,
	}
	b.Uint(2) // Reserved.
	hasFrequency, hasLimiter := b.Uint(1) != 0, b.Uint(1) != 0
	if hasFrequency {
		h.freqScale, h.alterScale, h.noiseBands = b.Uint(2), b.Uint(1), b.Uint(2)
	}
	if hasLimiter {
		h.limiterBands, h.limiterGains = b.Uint(2), b.Uint(2)
		h.interpolFreq, h.smooth = b.Uint(1), b.Uint(1)
	}
	return h
}

func (e *sbrElement) parseSBRFrame(b *config.Bits) error {
	channels := len(e.ch)
	if b.Uint(1) != 0 {
		b.Uint(4 * channels) // Reserved.
	}
	e.coupling = channels == 2 && b.Uint(1) != 0

	for i := range channels {
		c := &e.ch[i]
		if i == 1 && e.coupling {
			c.sbrGrid = e.ch[0].sbrGrid
		} else if err := c.readGrid(b, e.hdr.ampRes); err != nil {
			return err
		}
	}
	for i := range channels {
		c := &e.ch[i]
		for j := range c.numEnv {
			c.dfEnv[j] = b.Uint(1)
		}
		for j := range c.numNoise {
			c.dfNoise[j] = b.Uint(1)
		}
	}
	for i := range channels {
		if i == 1 && e.coupling {
			e.ch[i].invf = e.ch[0].invf
			break
		}
		invf := &e.ch[i].invf
		for k := range e.nQ {
			invf[k] = b.Uint(2)
		}
		clear(invf[e.nQ:])
	}

	// Coupled coding interleaves each channel's envelope and noise floor.
	// Uncoupled coding sends both envelopes first.
	for i := range channels {
		if err := e.readEnvelope(b, &e.ch[i], i == 1 && e.coupling); err != nil {
			return err
		}
		if e.coupling {
			if err := e.readNoise(b, &e.ch[i], i == 1); err != nil {
				return err
			}
		}
	}
	for i := range channels {
		c := &e.ch[i]
		if !e.coupling {
			if err := e.readNoise(b, c, false); err != nil {
				return err
			}
		}
	}
	for i := range channels {
		c := &e.ch[i]
		clear(c.addHarmonic[:])
		if b.Uint(1) != 0 {
			for k := range e.nHigh {
				c.addHarmonic[k] = b.Uint(1)
			}
		}
	}
	return b.Err
}

func (c *sbrChannel) readGrid(b *config.Bits, resolution int) error {
	frameClass := b.Uint(2)
	g := sbrGrid{ampRes: resolution, lA: -1}
	if frameClass == frameFIXFIX {
		g.numEnv = 1 << b.Uint(2)
		if g.numEnv > 4 {
			return fmt.Errorf("%w: too many fixed envelopes", errSBR)
		}
		if g.numEnv == 1 {
			g.ampRes = 0 // This frame uses 1.5 dB scalefactor steps.
		}
		high := b.Uint(1)
		for i := range g.numEnv {
			g.freqRes[i] = high
			g.tE[i] = i * (sbrTimeSlots / g.numEnv)
		}
		g.tE[g.numEnv] = sbrTimeSlots
		g.setNoiseGrid(g.numEnv / 2)
		c.sbrGrid = g
		return b.Err
	}

	lead, trail := 0, sbrTimeSlots
	var nLead, nTrail int
	switch frameClass {
	case frameFIXVAR:
		trail += b.Uint(2)
		nTrail = b.Uint(2)
	case frameVARFIX:
		lead = b.Uint(2)
		nLead = b.Uint(2)
	case frameVARVAR:
		lead = b.Uint(2)
		trail += b.Uint(2)
		nLead, nTrail = b.Uint(2), b.Uint(2)
	}
	g.numEnv = nLead + nTrail + 1
	if g.numEnv > sbrMaxEnv {
		return fmt.Errorf("%w: too many variable envelopes", errSBR)
	}
	g.tE[0], g.tE[g.numEnv] = lead, trail
	for i := 1; i <= nLead; i++ {
		g.tE[i] = g.tE[i-1] + 2 + 2*b.Uint(2)
	}
	for i := g.numEnv - 1; i >= g.numEnv-nTrail; i-- {
		g.tE[i] = g.tE[i+1] - 2 - 2*b.Uint(2)
	}
	pointer := b.Uint(bits.Len(uint(g.numEnv)))
	if pointer > g.numEnv {
		return fmt.Errorf("%w: envelope pointer %d exceeds %d", errSBR, pointer, g.numEnv)
	}
	for i := range g.numEnv {
		index := i
		if frameClass == frameFIXVAR {
			index = g.numEnv - 1 - i
		}
		g.freqRes[index] = b.Uint(1)
	}
	for i := range g.numEnv {
		if g.tE[i] >= g.tE[i+1] {
			return fmt.Errorf("%w: envelope time borders are not increasing", errSBR)
		}
	}

	noiseSplit := g.numEnv - 1
	if frameClass == frameVARFIX {
		switch pointer {
		case 0:
			noiseSplit = 1
		case 1:
		default:
			g.lA = pointer - 1
			noiseSplit = g.lA
		}
	} else if pointer > 0 {
		g.lA = g.numEnv + 1 - pointer
		noiseSplit = min(g.lA, g.numEnv-1)
	}
	g.setNoiseGrid(noiseSplit)
	c.sbrGrid = g
	return b.Err
}

func (g *sbrGrid) setNoiseGrid(split int) {
	g.numNoise = 1
	g.tQ[0], g.tQ[1] = g.tE[0], g.tE[g.numEnv]
	if g.numEnv > 1 {
		g.numNoise = 2
		g.tQ[1], g.tQ[2] = g.tE[split], g.tE[g.numEnv]
	}
}

func (e *sbrElement) bandEdges(res int) []int {
	if res == 0 {
		return e.fLow
	}
	return e.fHigh
}

func (e *sbrElement) numBands(res int) int { return len(e.bandEdges(res)) - 1 }

type sbrDeltaBooks struct {
	time, frequency *sbrHuffman
	absoluteBits    int
	step            int
}

var sbrEnvelopeBooks = [2][2]sbrDeltaBooks{
	{
		{time: &huffTEnv15, frequency: &huffFEnv15, absoluteBits: 7, step: 1},
		{time: &huffTEnvBal15, frequency: &huffFEnvBal15, absoluteBits: 6, step: 2},
	},
	{
		{time: &huffTEnv30, frequency: &huffFEnv30, absoluteBits: 6, step: 1},
		{time: &huffTEnvBal30, frequency: &huffFEnvBal30, absoluteBits: 5, step: 2},
	},
}

var sbrNoiseBooks = [2]sbrDeltaBooks{
	{time: &huffTNoise30, frequency: &huffFEnv30, absoluteBits: 5, step: 1},
	{time: &huffTNoiseBal30, frequency: &huffFEnvBal30, absoluteBits: 5, step: 2},
}

func (e *sbrElement) readEnvelope(b *config.Bits, c *sbrChannel, balance bool) error {
	book := sbrEnvelopeBooks[c.ampRes][0]
	if balance {
		book = sbrEnvelopeBooks[c.ampRes][1]
	}
	previous := &c.envPrev
	previousRes := c.freqResPrev
	for i := range c.numEnv {
		res := c.freqRes[i]
		edges := e.bandEdges(res)
		dst := c.env[i][:len(edges)-1]
		predictors := previous[:len(dst)]
		if c.dfEnv[i] != 0 && previousRes >= 0 && previousRes != res {
			prior := e.bandEdges(previousRes)
			var remapped [48]int
			for k := range dst {
				// For both changes of resolution, use the prior band
				// whose half-open range contains the new band's start.
				p := sort.Search(len(prior), func(j int) bool { return prior[j] > edges[k] })
				remapped[k] = previous[p-1]
			}
			predictors = remapped[:len(dst)]
		}
		if err := book.read(b, dst, predictors, c.dfEnv[i] != 0); err != nil {
			return err
		}
		previous, previousRes = &c.env[i], res
	}
	c.envPrev, c.freqResPrev = *previous, previousRes
	return nil
}

func (e *sbrElement) readNoise(b *config.Bits, c *sbrChannel, balance bool) error {
	book := sbrNoiseBooks[0]
	if balance {
		book = sbrNoiseBooks[1]
	}
	previous := &c.noisePrev
	for i := range c.numNoise {
		dst := c.noise[i][:e.nQ]
		if err := book.read(b, dst, previous[:e.nQ], c.dfNoise[i] != 0); err != nil {
			return err
		}
		previous = &c.noise[i]
	}
	c.noisePrev = *previous
	return nil
}

func (book sbrDeltaBooks) read(b *config.Bits, dst, previous []int, timeDifferential bool) error {
	if timeDifferential {
		for k := range dst {
			delta, err := book.time.decode(b)
			if err != nil {
				return err
			}
			dst[k] = previous[k] + delta*book.step
		}
		return nil
	}
	dst[0] = b.Uint(book.absoluteBits) * book.step
	for k := 1; k < len(dst); k++ {
		delta, err := book.frequency.decode(b)
		if err != nil {
			return err
		}
		dst[k] = dst[k-1] + delta*book.step
	}
	return b.Err
}

func (e *sbrElement) parseSBRExtensions(b *config.Bits) error {
	if b.Uint(1) == 0 {
		return b.Err
	}
	bytes := b.Uint(4)
	if bytes == 15 {
		bytes += b.Uint(8)
	}
	if b.Err != nil {
		return b.Err
	}
	payload, err := b.Reader.Take(8 * bytes)
	if err != nil {
		return err
	}
	if payload.Remaining() < 8 {
		return nil
	}
	extension := &config.Bits{Reader: payload}
	const parametricStereo = 2
	if extension.Uint(2) != parametricStereo || len(e.ch) == 2 {
		return extension.Err
	}
	if e.ps == nil {
		e.ps = newPSDecoder()
	}
	if err := e.ps.parse(extension, payload.Remaining()); err != nil {
		return err
	}
	e.psHit = true
	return extension.Err
}
