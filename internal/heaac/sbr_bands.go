package heaac

import (
	"fmt"
	"math"
	"slices"
)

// Start-frequency offsets by sample-rate class, as specified in
// ISO/IEC 14496-3:2001/Amd.1:2003, 4.6.18.3.2.1.
var sbrStartOffsets = [6][16]int{
	{-8, -7, -6, -5, -4, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7},
	{-5, -4, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13},
	{-5, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16},
	{-6, -4, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16},
	{-4, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16, 20},
	{-2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16, 20, 24},
}

func (e *sbrElement) makeTables() error {
	var class int
	switch {
	case e.rate == 16000:
	case e.rate == 22050:
		class = 1
	case e.rate == 24000:
		class = 2
	case e.rate == 32000:
		class = 3
	case e.rate >= 44100 && e.rate <= 64000:
		class = 4
	case e.rate > 64000:
		class = 5
	default:
		return unsupportedf("SBR table rate %d Hz", e.rate)
	}

	minimumHz := 4000
	if e.rate < 32000 {
		minimumHz = 3000
	}
	if e.rate >= 64000 {
		minimumHz = 5000
	}
	base := float64(128*minimumHz) / float64(e.rate)
	first := int(math.Round(base)) + sbrStartOffsets[class][e.hdr.startFreq]
	last := min(64, first*(e.hdr.stopFreq-12))
	if e.hdr.stopFreq < 14 {
		last = int(math.Round(2 * base))
		widths := geometricWidths(last, 64, 13)
		slices.Sort(widths)
		for _, width := range widths[:e.hdr.stopFreq] {
			last += width
		}
	}
	limit := 48
	if e.rate == 44100 {
		limit = 35
	}
	if e.rate >= 48000 {
		limit = 32
	}
	if first <= 0 || last > 64 || last <= first || last-first > limit {
		return fmt.Errorf("%w: SBR band edges %d to %d", errSBR, first, last)
	}
	widths := masterWidths(first, last, e.hdr.freqScale, e.hdr.alterScale)
	if e.hdr.xoverBand >= len(widths) || slices.Contains(widths, 0) {
		return fmt.Errorf("%w: unusable master bands", errSBR)
	}
	master := make([]int, 1, len(widths)+1)
	master[0] = first
	for _, width := range widths {
		master = append(master, master[len(master)-1]+width)
	}
	high := master[e.hdr.xoverBand:]
	start := high[0]
	nHigh := len(high) - 1
	if start > 32 || nHigh > 48 || last-start > 48 {
		return fmt.Errorf("%w: unsupported crossover band %d", errSBR, start)
	}
	low := []int{start}
	for i := 2 - nHigh%2; i < len(high); i += 2 {
		low = append(low, high[i])
	}
	nQ := max(1, int(math.Round(float64(e.hdr.noiseBands)*math.Log2(float64(last)/float64(start)))))
	nLow := len(low) - 1
	if nQ > 5 || nQ > nLow {
		return fmt.Errorf("%w: %d SBR noise bands", errSBR, nQ)
	}
	noise := []int{start}
	index := 0
	for remaining := nQ; remaining > 0; remaining-- {
		index += (nLow - index) / remaining
		noise = append(noise, low[index])
	}

	e.k0, e.k2, e.kx, e.m = first, last, start, last-start
	e.fMaster, e.fHigh, e.fLow, e.fNoise = master, high, low, noise
	e.nHigh, e.nLow, e.nQ = nHigh, nLow, nQ
	if err := e.makePatches(); err != nil {
		return err
	}
	e.makeLimiterTable()
	return nil
}

func masterWidths(first, last, scale, alter int) []int {
	if scale == 0 {
		width := 1 + alter
		count := (last - first) / 2 * 2
		if alter != 0 {
			count = 2 * int(math.Round(float64(last-first)/4))
		}
		master := make([]int, count)
		for i := range master {
			master[i] = width
		}
		if count == 0 {
			return master
		}
		diff := last - first - width*count
		for i := range -diff {
			master[i]--
		}
		for i := range diff {
			master[count-1-i]++
		}
		return master
	}

	bandsPerOctave := float64(14 - 2*scale)
	middle := last
	if float64(last)/float64(first) > 2.2449 {
		middle = 2 * first
	}
	firstCount := 2 * int(math.Round(bandsPerOctave/2*math.Log2(float64(middle)/float64(first))))
	a := geometricWidths(first, middle, firstCount)
	slices.Sort(a)
	if middle == last || len(a) == 0 {
		return a
	}
	warp := 1 + 0.3*float64(alter)
	secondCount := 2 * int(math.Round(bandsPerOctave/(2*warp)*math.Log2(float64(last)/float64(middle))))
	b := geometricWidths(middle, last, secondCount)
	if len(b) == 0 {
		return nil
	}
	slices.Sort(b)
	delta := min(a[len(a)-1]-b[0], (b[len(b)-1]-b[0])/2)
	if delta > 0 {
		b[0] += delta
		b[len(b)-1] -= delta
		slices.Sort(b)
	}
	return append(a, b...)
}

func geometricWidths(first, last, count int) []int {
	widths := make([]int, count)
	ratio := float64(last) / float64(first)
	previous := first
	for i := range widths {
		next := int(math.Round(float64(first) * math.Pow(ratio, float64(i+1)/float64(count))))
		widths[i] = next - previous
		previous = next
	}
	return widths
}

// makePatches implements the corrected Figure 4.46. Each patch copies a
// phase-aligned range from the analysis bands into the synthesis bands.
func (e *sbrElement) makePatches() error {
	e.patchNum = e.patchNum[:0]
	e.patchSrc = e.patchSrc[:0]
	master := e.fMaster
	last := len(master) - 1
	end := e.k2
	goal := int(math.Round(2048000 / float64(e.rate)))
	i := last
	if goal < end {
		i, _ = slices.BinarySearch(master, goal)
	}
	msb, usb := e.k0, e.kx
	for {
		j := i
		for {
			if j < 0 {
				return fmt.Errorf("%w: SBR patch source", errSBR)
			}
			edge := master[j]
			parity := (edge - 2 + e.k0) & 1
			if edge <= e.k0-1+msb-parity {
				break
			}
			j--
		}
		edge := master[j]
		if edge > usb {
			width := edge - usb
			source := e.k0 - ((edge - 2 + e.k0) & 1) - width
			e.patchNum = append(e.patchNum, width)
			e.patchSrc = append(e.patchSrc, source)
			msb, usb = edge, edge
		} else {
			if msb == e.kx && (i == last || master[i]-edge >= 3) {
				return fmt.Errorf("%w: SBR patch cannot cover the target range", errSBR)
			}
			msb = e.kx
		}
		if edge == end {
			break
		}
		if master[i]-edge < 3 {
			i = last
		}
	}
	patches := len(e.patchNum)
	if patches > 1 && e.patchNum[patches-1] < 3 {
		patches--
		e.patchNum = e.patchNum[:patches]
		e.patchSrc = e.patchSrc[:patches]
	}
	if patches == 0 || patches > 5 {
		return fmt.Errorf("%w: %d SBR patches", errSBR, patches)
	}
	return nil
}

func (e *sbrElement) makeLimiterTable() {
	if e.hdr.limiterBands == 0 {
		e.fLim = []int{0, e.m}
		return
	}
	density := [...]float64{0, 1.2, 2, 3}[e.hdr.limiterBands]
	var patchEdge [65]bool
	patchEdge[e.kx], patchEdge[e.k2] = true, true
	candidates := slices.Clone(e.fLow)
	last := e.kx
	for _, width := range e.patchNum[:len(e.patchNum)-1] {
		last += width
		patchEdge[last] = true
		candidates = append(candidates, last)
	}
	slices.Sort(candidates)
	borders := slices.Compact(candidates)
	last = 0
	for _, edge := range borders[1:] {
		prev := borders[last]
		wide := density*math.Log2(float64(edge)/float64(prev)) >= 0.49
		switch {
		case wide || (patchEdge[edge] && patchEdge[prev]):
			last++
			borders[last] = edge
		case patchEdge[edge]:
			borders[last] = edge
		}
	}
	e.fLim = borders[:last+1]
	for i := range e.fLim {
		e.fLim[i] -= e.kx
	}
}
