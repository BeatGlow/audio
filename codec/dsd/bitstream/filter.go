package bitstream

import "math/bits"

// This 96-tap byte-lookup decimator is a Go port of Sebastian Gesemann's
// dsd2pcm. See dsd/LICENSE.md and dsd/UPSTREAM.md.
const (
	dsdFIRPreroll = 11 // Each output uses the current byte and 11 previous bytes.
	dsdSilence    = 0x69
)

var dsdLookup = makeDSDLookup()

func makeDSDLookup() [2][6][256]float32 {
	half := [...]float64{
		0.09950731974056658,
		0.09562845727714668,
		0.08819647126516944,
		0.07782552527068175,
		0.06534876523171299,
		0.05172629311427257,
		0.0379429484910187,
		0.02490921351762261,
		0.0133774746265897,
		0.003883043418804416,
		-0.003284703416210726,
		-0.008080250212687497,
		-0.01067241812471033,
		-0.01139427235000863,
		-0.0106813877974587,
		-0.009007905078766049,
		-0.006828859761015335,
		-0.004535184322001496,
		-0.002425035959059578,
		-0.0006922187080790708,
		0.0005700762133516592,
		0.001353838005269448,
		0.001713709169690937,
		0.001742046839472948,
		0.001545601648013235,
		0.001226696225277855,
		0.0008704322683580222,
		0.0005381636200535649,
		0.000266446345425276,
		7.002968738383528e-05,
		-5.279407053811266e-05,
		-0.0001140625650874684,
		-0.0001304796361231895,
		-0.0001189970287491285,
		-9.396247155265073e-05,
		-6.577634378272832e-05,
		-4.07492895872535e-05,
		-2.17407957554587e-05,
		-9.163058931391722e-06,
		-2.017460145032201e-06,
		1.249721855219005e-06,
		2.166655190537392e-06,
		1.930520892991082e-06,
		1.319400334374195e-06,
		7.410039764949091e-07,
		3.423230509967409e-07,
		1.244182214744588e-07,
		3.130441005359396e-08,
	}
	var tables [2][6][256]float32
	for i := range tables[0] {
		for value := range tables[0][i] {
			var sum float64
			for bit, tap := range half[(5-i)*8 : (6-i)*8] {
				sign := 2*((value>>(7-bit))&1) - 1
				sum += float64(sign) * tap
			}
			tables[0][i][value] = float32(sum)
			tables[1][i][bits.Reverse8(byte(value))] = float32(sum)
		}
	}
	return tables
}

type dsdFIR struct {
	recent, older uint64
}

func (f *dsdFIR) reset(lsbFirst bool) {
	// Both halves start with the upstream silence pattern.
	const silence = 0x010101010101 * dsdSilence
	const reversed = 0x010101010101 * 0x96
	f.recent, f.older = silence, reversed
	if lsbFirst {
		f.recent, f.older = reversed, silence
	}
}

func (f *dsdFIR) translate(dst []float64, src []byte, stride int, lsbFirst bool) {
	recent, older := f.recent, f.older
	recentTable, olderTable := &dsdLookup[0], &dsdLookup[1]
	if lsbFirst {
		recentTable, olderTable = olderTable, recentTable
	}
	for i := range dst {
		value := src[i*stride]
		// Pack each six-byte half in a register. The fixed shifts
		// replace the circular buffer addressing in the tap loop.
		older = older<<8 | uint64(byte(recent>>40))
		recent = recent<<8 | uint64(value)
		sum := float64(recentTable[0][byte(recent)] + olderTable[0][byte(older>>40)])
		sum += float64(recentTable[1][byte(recent>>8)] + olderTable[1][byte(older>>32)])
		sum += float64(recentTable[2][byte(recent>>16)] + olderTable[2][byte(older>>24)])
		sum += float64(recentTable[3][byte(recent>>24)] + olderTable[3][byte(older>>16)])
		sum += float64(recentTable[4][byte(recent>>32)] + olderTable[4][byte(older>>8)])
		sum += float64(recentTable[5][byte(recent>>40)] + olderTable[5][byte(older)])
		dst[i] = float64(float32(sum))
	}
	f.recent, f.older = recent, older
}
