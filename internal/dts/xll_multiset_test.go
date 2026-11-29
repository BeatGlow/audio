package dts_test

import (
	"errors"
	"math/bits"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dts"
)

func TestHybridXLLRestoresIsolatedPeaks(t *testing.T) {
	var pcm [6][]int32
	for ch := range pcm {
		pcm[ch] = make([]int32, 512)
		for i := range pcm[ch] {
			pcm[ch][i] = int32(i * (ch + 1))
		}
	}
	for seg := range 4 {
		start := seg * 128
		pcm[2][start+3] += 207
		pcm[2][start+100] -= 173
	}
	for _, tc := range []struct {
		name      string
		locations []int
		invalid   bool
	}{
		{
			"isolated positive and negative residuals",
			[]int{3, 4, 100, 101},
			false,
		},
		{
			"duplicate location",
			[]int{3, 3, 100, 101},
			true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := xllLinearSet{
				mask:            0x3f,
				channels:        []int{2, 0, 1, 4, 5, 3},
				bits:            24,
				storage:         24,
				entropy:         13,
				hybridLocations: tc.locations,
			}
			packet := xllLinearVector(pcm, []xllLinearSet{set}, 0)
			decoder, err := dts.NewDecoder(packet)
			if err != nil {
				t.Fatal(err)
			}
			block, err := decoder.Decode(packet)
			if tc.invalid {
				if !errors.Is(err, dts.ErrInvalid) || decodedFrames(block) != 0 {
					t.Fatalf("duplicate position returned %d frames and %v, want ErrInvalid", decodedFrames(block), err)
				}
				return
			}
			if err != nil || decodedFrames(block) != len(pcm[0]) || len(planesAs[int32](block)) != len(pcm) {
				t.Fatalf(
					"decoded %d frames in %d planes, %v",
					decodedFrames(block),
					len(planesAs[int32](block)),
					err,
				)
			}
			for ch, plane := range planesAs[int32](block) {
				for i, got := range plane {
					if want := pcm[ch][i]; got != want {
						t.Fatalf("channel %d sample %d = %d, want %d", ch, i, got, want)
					}
				}
			}
		})
	}
}

func TestIndependentXLLSetsReconstructEverySpeakerAtAssetPrecision(t *testing.T) {
	for _, tc := range []struct {
		name          string
		bits, storage int
	}{
		{
			"16-bit set in 16-bit storage",
			16,
			16,
		},
		{
			"20-bit set in 24-bit storage",
			20,
			24,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// §8.6.2.1 permits two primary sets with different precisions.
			// The source planes are specified independently in PCM order.
			var source [6][]int32
			for ch := range source {
				source[ch] = make([]int32, 512)
				for i := range source[ch] {
					source[ch][i] = int32((ch+1)*(i%17-8)*19 + (i/128+1)*(31+ch))
				}
			}
			packet := xllMultiSetVector(source, tc.bits, tc.storage)
			decoder, err := dts.NewDecoder(packet)
			if err != nil {
				t.Fatalf("open mixed-precision XLL: %v", err)
			}
			wantFormat := audio.Format{
				RateHz: 48000,
				Encoding: audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 24,
				},
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
					audio.FrontCenter,
					audio.Subwoofer,
					audio.SideLeft,
					audio.SideRight,
				},
			}
			if got := decoder.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}
			for range 2 {
				block, err := decoder.Decode(packet)
				if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != len(source) {
					t.Fatalf(
						"decoded %d frames in %d planes, %v",
						decodedFrames(block),
						len(planesAs[int32](block)),
						err,
					)
				}
				for ch, plane := range planesAs[int32](block) {
					shift := 0
					if ch >= 2 {
						shift = 24 - tc.bits
					}
					for i, got := range plane {
						if want := source[ch][i] << shift; got != want {
							t.Fatalf("speaker %s, sample %d = %d, want %d", wantFormat.Layout[ch], i, got, want)
						}
					}
				}
			}
		})
	}
}

func TestIndependentXLLSetsKeepReferenceSurroundSilence(t *testing.T) {
	// The second public-domain 7.1 access unit has all-independent
	// residual flags, scalable LSBs, and an applied hierarchical downmix.
	packet := readFixture(t, "xll-71-residual.dts")[1140:2280]
	frame, err := dts.ParsePacket(packet)
	if err != nil || frame.CoreDependent {
		t.Fatalf("expected an independent multi-set frame, got %+v, %v", frame.XLLPrecision(), err)
	}
	decoder, err := dts.NewDecoder(packet)
	if err != nil {
		t.Fatal(err)
	}
	block, err := decoder.Decode(packet)
	if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != 8 {
		t.Fatalf(
			"surround PCM has %d frames in %d channels: %v",
			decodedFrames(block),
			len(planesAs[int32](block)),
			err,
		)
	}
	for ch, plane := range planesAs[int32](block) {
		for i, sample := range plane {
			if sample != 0 {
				t.Fatalf("silence on channel %d, frame %d decoded as %d", ch, i, sample)
			}
		}
	}
}

// xllMultiSetVector encodes a synthetic 5.1 source using only the ETSI
// header syntax and linear coding. The sets carry L/R and C/Ls/Rs/LFE.
func xllMultiSetVector(pcm [6][]int32, bits, storage int) []byte {
	front := xllLinearSet{
		mask:     0x06,
		channels: []int{0, 1},
		bits:     24,
		storage:  24,
		entropy:  13,
		common:   true,
	}
	restEntropy := 12
	if storage > 16 {
		restEntropy = 17
	}
	rest := xllLinearSet{
		mask:     0x39,
		channels: []int{2, 4, 5, 3},
		bits:     bits,
		storage:  storage,
		entropy:  restEntropy,
	}
	return xllLinearVector(pcm, []xllLinearSet{front, rest}, 0)
}

func xllLinearVector(pcm [6][]int32, channelSets []xllLinearSet, fixedLSB int) []byte {
	scalable := channelSets[0].lsbs != nil
	var navi xllVectorBits
	var headers, payload []byte
	for _, set := range channelSets {
		headers = append(headers, set.header()...)
	}
	for seg := range 4 {
		for i, set := range channelSets {
			// Refresh the two sets' parameters in different segments so the
			// reuse bit cannot correctly carry state between sets.
			entry := set.segment(pcm, seg, seg != 0 && seg != i+1)
			navi.put(12, len(entry)-1)
			payload = append(payload, entry...)
		}
	}
	var common xllVectorBits
	common.put(32, 0x41a29547)
	common.put(4, 0)  // XLL version 1.
	common.put(8, 0)  // Common header length, filled below.
	common.put(5, 15) // Frame size uses 16 bits.
	common.put(16, 0) // Frame length, filled below.
	common.put(4, len(channelSets)-1)
	common.put(4, 2)  // Four segments.
	common.put(4, 7)  // 128 samples per segment.
	common.put(5, 11) // Twelve bits per NAVI entry.
	common.put(2, 0)  // No band data CRCs.
	if scalable {
		common.put(1, 1)
	} else {
		common.put(1, 0)
	}
	common.put(5, 5) // Six speaker-mask bits.
	if scalable {
		common.put(4, fixedLSB)
	}
	headers = append(headers, navi.checksum(0)...)
	xllSize := len(common.data) + 2 + len(headers) + len(payload)
	padding := (4 - xllSize%4) % 4
	xllTestSetBits(common.data, 36, 8, len(common.data)+2-1)
	xllTestSetBits(common.data, 49, 16, xllSize+padding-1)
	xll := append(append(common.checksum(4), headers...), payload...)
	return xllVectorExSS(append(xll, make([]byte, padding)...))
}

type xllLinearSet struct {
	mask, bits, storage, entropy int
	channels                     []int
	common                       bool
	permutation                  []int
	hybridLocations              []int
	pairwise                     []int
	residual                     int
	lsbs                         []xllVectorLSB
	badExtent                    bool
	hierarchical                 bool
	downmixApplied               bool
	primaryMatrix                bool
	downmix                      []int
}

func (set xllLinearSet) header() []byte {
	var data xllVectorBits
	data.put(10, 0) // Channel-set header length, filled below.
	data.put(4, len(set.channels)-1)
	independent := (1 << len(set.channels)) - 1
	data.put(len(set.channels), independent&^set.residual)
	data.put(5, set.bits-1)
	data.put(5, set.storage-1)
	data.put(4, 12) // 48 kHz.
	data.put(4, 0)  // No interpolation or replacement.
	if len(set.downmix) == 0 {
		data.put(2, 2) // Primary set without a downmix matrix.
	} else {
		flags := 1
		if set.primaryMatrix {
			flags = 3
		}
		data.put(2, flags)
		if set.downmixApplied {
			data.put(1, 1)
		} else {
			data.put(1, 0)
		}
		if set.primaryMatrix {
			data.put(3, 1) // Primary compatibility output is Lo/Ro.
		}
	}
	if set.hierarchical {
		data.put(1, 1)
	} else {
		data.put(1, 0)
	}
	for _, coefficient := range set.downmix {
		data.put(9, coefficient)
	}
	data.put(1, 1) // Use the predefined speaker mask.
	data.put(6, set.mask)
	if set.permutation == nil {
		data.put(1, 0)
	} else {
		data.put(1, 1)
		for _, channel := range set.permutation {
			data.put(bits.Len(uint(len(set.channels)-1)), channel)
		}
		for i := range len(set.channels) / 2 {
			if i >= len(set.pairwise) || set.pairwise[i] == 0 {
				data.put(1, 0)
				continue
			}
			code := set.pairwise[i] * 2
			if code < 0 {
				code = -code - 1
			}
			data.put(1, 1)
			data.put(7, code)
		}
	}
	data.put(4*len(set.channels), 0)     // No adaptive prediction.
	data.put(2, 1)                       // First channel uses first-order prediction.
	data.put(2*(len(set.channels)-1), 0) // Remaining channels have no prediction.
	if set.lsbs != nil {
		size := 0
		for _, lsb := range set.lsbs {
			size += 128 * lsb.width / 8
		}
		if set.badExtent {
			size++
		}
		data.put(12, size)
		for _, lsb := range set.lsbs {
			data.put(4, lsb.width)
		}
		for _, lsb := range set.lsbs {
			data.put(4, lsb.adjust)
		}
	}
	xllTestSetBits(data.data, 0, 10, len(data.data)+2-1)
	return data.checksum(0)
}

func (set xllLinearSet) segment(pcm [6][]int32, seg int, reuse bool) []byte {
	var data xllVectorBits
	var reuseFlag int
	if reuse {
		reuseFlag = 1
	}
	if seg != 0 {
		data.put(1, reuseFlag)
	}
	if !reuse {
		parameters := len(set.channels)
		if set.common {
			data.put(1, 1)
			parameters = 1
		} else {
			data.put(1, 0)
		}
		for i := range parameters {
			if i == 0 && set.hybridLocations != nil {
				data.put(2, 3) // Rice and hybrid flags.
				data.put(5, 8) // Nine bits for isolated signed codes.
			} else {
				data.put(1, 0) // Linear code.
			}
		}
		for i := range parameters {
			// Table 8-4 specifies five ABIT bits for multi-set 16- or
			// 24-bit storage. No adaptive predictor warm-up is needed.
			if seg == 0 {
				data.put(5, 0)
			}
			if i == 0 && set.hybridLocations != nil {
				data.put(5, 0) // k=0, so the regular code has no binary remainder.
			} else {
				data.put(5, set.entropy+i-1)
			}
		}
	}
	for i, ch := range set.channels {
		if set.permutation != nil {
			ch = set.channels[set.permutation[i]]
		}
		width := set.entropy
		if !set.common {
			width += i
		}
		hybrid := i == 0 && set.hybridLocations != nil
		if hybrid {
			data.put(7, len(set.hybridLocations))
			for _, position := range set.hybridLocations {
				data.put(7, position)
			}
		}
		for n := seg * 128; n < (seg+1)*128; n++ {
			value := pcm[ch][n]
			if i == 0 && n != 0 {
				value -= pcm[ch][n-1]
			}
			if set.lsbs == nil {
				value <<= set.storage - set.bits
			}
			code := int(value) * 2
			if value < 0 {
				code = -code - 1
			}
			if !hybrid {
				data.put(width, code)
			} else if slices.Contains(set.hybridLocations, n-seg*128) {
				data.put(9, code)
			} else {
				for range code {
					data.put(1, 0)
				}
				data.put(1, 1)
			}
		}
	}
	var tail xllVectorBits
	for _, lsb := range set.lsbs {
		for n := seg * 128; n < (seg+1)*128; n++ {
			tail.put(lsb.width, lsb.code(n))
		}
	}
	return append(data.data, tail.data...)
}

func xllVectorExSS(xll []byte) []byte {
	return xllVectorExSSWithSync(xll, 0, 0)
}

func xllVectorExSSWithSync(xll []byte, syncOffset, delay int) []byte {
	var asset xllVectorBits
	asset.put(9, 0)  // Descriptor size, filled below.
	asset.put(6, 0)  // Asset index 0; no asset type, language, or text.
	asset.put(5, 23) // 24-bit maximum PCM precision.
	asset.put(4, 12) // 48 kHz.
	asset.put(8, 5)  // Six channels.
	asset.put(1, 1)  // Channels map directly to speakers.
	asset.put(1, 0)  // No embedded stereo downmix.
	asset.put(1, 1)  // Explicit speaker activity mask.
	asset.put(2, 0)  // Four bits in the mask.
	asset.put(4, 15) // C, L/R, Ls/Rs and LFE.
	asset.put(5, 0)  // No remaps, DRC or dialnorm.
	asset.put(2, 1)  // XLL-only coding mode.
	asset.put(16, len(xll)-1)
	if syncOffset < 0 {
		asset.put(1, 0)
	} else {
		asset.put(1, 1)
		asset.put(4, 1) // 16 KiB smoothing buffer.
		delayWidth := max(1, bits.Len(uint(delay)))
		asset.put(5, delayWidth-1)
		asset.put(delayWidth, delay)
		asset.put(16, syncOffset)
	}
	asset.put(5, 0) // Stream ID, secondary decoder, DRC rev2.
	xllTestSetBits(asset.data, 0, 9, len(asset.data)-1)
	var exss xllVectorBits
	exss.put(32, 0x64582025)
	exss.put(11, 0) // User bits, substream index 0, short header.
	exss.put(8, 0)  // Header length, filled below.
	exss.put(16, 0) // ExSS length, filled below.
	exss.put(1, 1)  // Static fields present.
	exss.put(2, 2)  // 48 kHz reference clock.
	exss.put(10, 0) // 512-sample duration, no timestamp, one presentation and asset.
	exss.put(1, 1)  // Substream 0 active.
	exss.put(8, 1)  // Asset 0 active.
	exss.put(1, 0)  // No mixing metadata.
	exss.put(16, len(xll)-1)
	for _, b := range asset.data {
		exss.put(8, int(b))
	}
	exss.put(1, 0) // No backward-compatible Core.
	exss.data = append(exss.data, make([]byte, (4-(len(exss.data)+2)%4)%4)...)
	head := len(exss.data) + 2
	xllTestSetBits(exss.data, 43, 8, head-1)
	xllTestSetBits(exss.data, 51, 16, head+len(xll)-1)
	return append(exss.checksum(5), xll...)
}

type xllVectorBits struct {
	data []byte
	bits int
}

func (b *xllVectorBits) put(width, value int) {
	if value < 0 || uint64(value) >= 1<<width {
		panic("test vector value exceeds its declared width")
	}
	size := (b.bits+width+7)/8 - len(b.data)
	b.data = append(b.data, make([]byte, size)...)
	xllTestSetBits(b.data, b.bits, width, value)
	b.bits += width
}

func (b *xllVectorBits) checksum(skip int) []byte {
	data := append(b.data, 0, 0)
	xllTestWriteCRC(data[skip:])
	return data
}
