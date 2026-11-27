/*
   Copyright Mycophonic.
   Portions Copyright (c) 2011 Apple Inc. All rights reserved.

   Ported from ALACDecoder.cpp of the Apple Lossless Audio Codec reference
   implementation, licensed under the Apache License, Version 2.0.

   Modified for BeatGlow.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package alac

import (
	"fmt"
	"slices"

	alacint "github.com/BeatGlow/audio/internal/alac"
)

//nolint:gochecknoglobals // the bit depths ALAC encodes, read-only
var alacBitDepths = []uint8{
	16,
	20,
	24,
	32,
}

// channelLayoutOffsets maps bitstream channel index to output channel position.
// This converts MPEG element order (used in ALAC bitstream) to SMPTE/standard
// PCM interleave order (L, R, C, LFE, Ls, Rs, ...).
//
// The entry at [numChannels-1][bitstreamChannelIdx] gives outputChannelIdx.
//
// Bitstream order (MPEG):     Output order (SMPTE):
//
//	1ch: C                      C
//	2ch: L, R                   L, R
//	3ch: C, L, R                L, R, C
//	4ch: C, L, R, Cs            L, R, C, Cs
//	5ch: C, L, R, Ls, Rs        L, R, C, Ls, Rs
//	6ch: C, L, R, Ls, Rs, LFE   L, R, C, LFE, Ls, Rs
//	7ch: C, L, R, Ls, Rs, Cs, LFE   L, R, C, LFE, Ls, Rs, Cs
//	8ch: C, Lc, Rc, L, R, Ls, Rs, LFE   L, R, C, LFE, Ls, Rs, Lc, Rc
//
// This matches FFmpeg's ff_alac_channel_layout_offsets.
//
//nolint:gochecknoglobals // the channel layout table, read-only
var channelLayoutOffsets = [8][8]int{
	{0},                      // 1ch: mono (no change)
	{0, 1},                   // 2ch: stereo (no change)
	{2, 0, 1},                // 3ch: C,L,R to L,R,C
	{2, 0, 1, 3},             // 4ch: C,L,R,Cs to L,R,C,Cs
	{2, 0, 1, 3, 4},          // 5ch: C,L,R,Ls,Rs to L,R,C,Ls,Rs
	{2, 0, 1, 4, 5, 3},       // 6ch: C,L,R,Ls,Rs,LFE to L,R,C,LFE,Ls,Rs
	{2, 0, 1, 4, 5, 6, 3},    // 7ch: C,L,R,Ls,Rs,Cs,LFE to L,R,C,LFE,Ls,Rs,Cs
	{2, 6, 7, 0, 1, 4, 5, 3}, // 8ch: C,Lc,Rc,L,R,Ls,Rs,LFE to L,R,C,LFE,Ls,Rs,Lc,Rc
}

// Bounds on the configuration a magic cookie may carry.
const (
	maxChannels = 8 // the channel layouts ALAC defines

	// maxFrameLength bounds the per-packet work and output buffers, which the
	// frame length sizes. Encoders write 4096 (Apple's default) and no stream
	// has been seen above it; 16 times that leaves room without letting a
	// cookie size the buffers in the gigabytes.
	maxFrameLength = 65536

	// minShiftedBitDepth is the first bit depth whose writers take the
	// shifted bytes a compressed element may carry.
	minShiftedBitDepth = 24
)

// Element type tags from the ALAC bitstream.
const (
	elemSCE = 0 // Single Channel Element
	elemCPE = 1 // Channel Pair Element
	elemCCE = 2 // Coupling Channel Element (unsupported)
	elemLFE = 3 // LFE Channel Element
	elemDSE = 4 // Data Stream Element
	elemPCE = 5 // Program PacketConfig Element (unsupported)
	elemFIL = 6 // Fill Element
	elemEND = 7 // End of Frame
)

// packetDecoder decodes ALAC packets into reusable planar PCM.
type packetDecoder struct {
	config      PacketConfig
	channels    [maxChannels][]int32
	mixBufferU  []int32
	mixBufferV  []int32
	predictor   []int32
	shiftBuffer []uint16
	bits        alacint.BitBuffer // reusable bit reader (avoids per-packet allocation)
}

// newPacketDecoder creates a new ALAC packet decoder from the given configuration.
func newPacketDecoder(config PacketConfig) (*packetDecoder, error) {
	if !slices.Contains(alacBitDepths, config.BitDepth) {
		return nil, fmt.Errorf("%w: %w: %d", ErrConfig, alacint.ErrBitDepth, config.BitDepth)
	}

	if config.NumChannels < 1 || config.NumChannels > maxChannels {
		return nil, fmt.Errorf("%w: %w: %d", ErrConfig, alacint.ErrChannels, config.NumChannels)
	}

	if config.FrameLength < 1 || config.FrameLength > maxFrameLength {
		return nil, fmt.Errorf("%w: %w: %d", ErrConfig, alacint.ErrFrameLength, config.FrameLength)
	}

	if config.SampleRate == 0 {
		return nil, fmt.Errorf("%w: %w", ErrConfig, alacint.ErrSampleRate)
	}

	frameLen := int(config.FrameLength)

	d := &packetDecoder{
		config:      config,
		predictor:   make([]int32, frameLen),
		shiftBuffer: make([]uint16, frameLen*2), // stereo worst case
	}
	samples := make([]int32, frameLen*int(config.NumChannels))
	for ch := range int(config.NumChannels) {
		start := ch * frameLen
		d.channels[ch] = samples[start : start+frameLen : start+frameLen]
	}
	return d, nil
}

// decode decodes one padded packet and returns its PCM frame count.
func (d *packetDecoder) decode(packet []byte, size int) (int, error) {
	d.bits.Reset(packet, size)
	bits := &d.bits
	numSamples := d.config.FrameLength
	numChan := int(d.config.NumChannels)
	chanIdx := 0
	var decoded uint8
	offsets := &channelLayoutOffsets[numChan-1]

	for {
		if bits.PastEnd() {
			return 0, fmt.Errorf("%w: %w", ErrDecode, alacint.ErrBitstreamOverrun)
		}

		tag := bits.ReadSmall(3)

		switch tag {
		case elemSCE, elemLFE:
			// Map bitstream channel to output position (MPEG to SMPTE order).
			outChanIdx := offsets[chanIdx]
			mask := uint8(1) << outChanIdx
			if decoded&mask != 0 {
				return 0, fmt.Errorf("%w: %w", ErrDecode, alacint.ErrElementLayout)
			}

			d.mixBufferU = d.channels[outChanIdx]
			ns, err := d.decodeSCE(bits, numSamples)
			if err != nil {
				return 0, fmt.Errorf("%w: SCE/LFE: %w", ErrDecode, err)
			}
			if chanIdx != 0 && ns != numSamples {
				return 0, fmt.Errorf("%w: inconsistent channel lengths", ErrDecode)
			}

			numSamples = ns
			chanIdx++
			decoded |= mask

		case elemCPE:
			if chanIdx+2 > numChan {
				goto done
			}

			// Map bitstream channel to output position (MPEG to SMPTE order).
			// CPE pairs always map to consecutive output positions; a pair the
			// layout places on the last channel would write past the output.
			outChanIdx := offsets[chanIdx]
			if outChanIdx+2 > numChan {
				return 0, fmt.Errorf("%w: %w: channel %d of %d",
					ErrDecode, alacint.ErrElementLayout, outChanIdx, numChan)
			}
			mask := uint8(3) << outChanIdx
			if decoded&mask != 0 {
				return 0, fmt.Errorf("%w: %w", ErrDecode, alacint.ErrElementLayout)
			}

			d.mixBufferU, d.mixBufferV = d.channels[outChanIdx], d.channels[outChanIdx+1]
			ns, err := d.decodeCPE(bits, numSamples)
			if err != nil {
				return 0, fmt.Errorf("%w: CPE: %w", ErrDecode, err)
			}
			if chanIdx != 0 && ns != numSamples {
				return 0, fmt.Errorf("%w: inconsistent channel lengths", ErrDecode)
			}

			numSamples = ns
			chanIdx += 2
			decoded |= mask

		case elemCCE, elemPCE:
			return 0, fmt.Errorf("%w: %w", ErrDecode, alacint.ErrUnsupportedElement)

		case elemDSE:
			if err := d.skipDSE(bits); err != nil {
				return 0, fmt.Errorf("%w: DSE: %w", ErrDecode, err)
			}

		case elemFIL:
			if err := d.skipFIL(bits); err != nil {
				return 0, fmt.Errorf("%w: FIL: %w", ErrDecode, err)
			}

		case elemEND:
			bits.ByteAlign()

			goto done

		default:
		}

		if chanIdx >= numChan {
			break
		}
	}

done:
	// Every declared channel must have been decoded: a packet that ends early
	// would otherwise come back as silence on the channels it left out.
	if chanIdx < numChan {
		return 0, fmt.Errorf("%w: %w: %d of %d", ErrDecode, alacint.ErrMissingChannels, chanIdx, numChan)
	}

	return int(numSamples), nil
}

// decodeSCE decodes a Single Channel Element (mono) or LFE element.
func (d *packetDecoder) decodeSCE(
	bits *alacint.BitBuffer, numSamples uint32,
) (uint32, error) {
	_ = bits.ReadSmall(4) // element instance tag

	// 12 unused header bits (must be 0).
	unusedHeader := bits.Read(alacint.UnusedHeaderBits)
	if unusedHeader != 0 {
		return 0, alacint.ErrInvalidHeader
	}

	headerByte := bits.Read(4)
	partialFrame := headerByte >> 3
	bytesShifted := int((headerByte >> 1) & 0x3)

	if bytesShifted == 3 {
		return 0, alacint.ErrInvalidShift
	}

	// The 16 and 20-bit writers take no shifted bytes, as the reference
	// decoder's unmix16 and unmix20 take none: a packet declaring them at
	// those depths would decode without them. No encoder writes one.
	if bytesShifted != 0 && d.config.BitDepth < minShiftedBitDepth {
		return 0, alacint.ErrInvalidShift
	}

	escapeFlag := headerByte & 0x1 //nolint:mnd // bit 0 of the element header, as ALACDecoder.cpp reads it
	chanBits := uint32(d.config.BitDepth) - uint32(bytesShifted)*8

	if partialFrame != 0 {
		numSamples = bits.Read(16) << 16
		numSamples |= bits.Read(16)

		// The work buffers and the output hold one frame.
		if numSamples > d.config.FrameLength {
			return 0, alacint.ErrSampleOverrun
		}
	}

	if escapeFlag == 0 {
		if err := d.decodeSCECompressed(bits, chanBits, bytesShifted, int(numSamples)); err != nil {
			return 0, err
		}
	} else {
		if err := d.decodeSCEEscape(bits, chanBits, int(numSamples)); err != nil {
			return 0, err
		}

		bytesShifted = 0
	}

	alacint.RestoreMono(d.mixBufferU[:numSamples], d.config.BitDepth, d.shiftBuffer, bytesShifted)

	return numSamples, nil
}

func (d *packetDecoder) decodeSCECompressed(
	bits *alacint.BitBuffer,
	chanBits uint32,
	bytesShifted, numSamples int,
) error {
	_ = bits.Read(8) // mixBits (unused for mono)
	_ = bits.Read(8) // mixRes (unused for mono)

	headerByte := bits.Read(8)
	modeU := headerByte >> 4
	denShiftU := headerByte & 0xf

	headerByte = bits.Read(8)
	pbFactorU := headerByte >> 5
	numU := headerByte & 0x1f

	var coefsU [alacint.MaxCoefs]int16
	for i := range numU {
		coefsU[i] = int16(bits.Read(16)) // #nosec G115 -- a 16-bit field; int16 keeps its sign (ALACDecoder.cpp)
	}

	// Save shift bits position, skip past them.
	var shiftBits alacint.BitBuffer
	if bytesShifted != 0 {
		shiftBits = bits.Copy()
		// #nosec G115 -- bytesShifted is 1 or 2 (decodeSCE); numSamples came in as a uint32
		bits.Advance(uint32(bytesShifted) * 8 * uint32(numSamples))
	}

	// Entropy decode.
	predBound := uint32(d.config.PB)

	var agP alacint.AGParams
	// #nosec G115 -- numSamples came in as a uint32 (decodeSCE)
	alacint.SetAGParams(&agP, uint32(d.config.MB), (predBound*pbFactorU)/4, uint32(d.config.KB),
		uint32(numSamples), uint32(numSamples), uint32(d.config.MaxRun))

	if err := alacint.DynDecomp(&agP, bits, d.predictor, numSamples, int(chanBits)); err != nil {
		return fmt.Errorf("entropy decode: %w", err)
	}

	// Predictor.
	if modeU != 0 {
		alacint.UnpcBlock(d.predictor, d.predictor, numSamples, nil, alacint.NumActiveDelta, chanBits, 0)
	}

	alacint.UnpcBlock(d.predictor, d.mixBufferU, numSamples, coefsU[:numU], int32(numU), chanBits, denShiftU)

	// Read shift buffer from saved position.
	if bytesShifted != 0 {
		shift := uint8(bytesShifted * 8) // #nosec G115 -- bytesShifted is 1 or 2: 8 or 16
		sb := d.shiftBuffer[:numSamples:numSamples]

		for i := range sb {
			sb[i] = uint16(shiftBits.Read(shift)) // #nosec G115 -- 8 or 16 bits read
		}
	}

	return nil
}

func (d *packetDecoder) decodeSCEEscape(bits *alacint.BitBuffer, chanBits uint32, numSamples int) error {
	// Uncompressed samples: the packet must hold numSamples of chanBits each.
	if int64(numSamples)*int64(chanBits) > bits.BitsLeft() {
		return alacint.ErrBitstreamOverrun
	}

	mixU := d.mixBufferU[:numSamples:numSamples]

	alacint.ReadVerbatim(bits, mixU, nil, chanBits)
	return nil
}

// decodeCPE decodes a Channel Pair Element (stereo).
func (d *packetDecoder) decodeCPE(
	bits *alacint.BitBuffer,
	numSamples uint32,
) (uint32, error) {
	_ = bits.ReadSmall(4) // element instance tag

	unusedHeader := bits.Read(alacint.UnusedHeaderBits)
	if unusedHeader != 0 {
		return 0, alacint.ErrInvalidHeader
	}

	headerByte := bits.Read(4)
	partialFrame := headerByte >> 3
	bytesShifted := int((headerByte >> 1) & 0x3)

	if bytesShifted == 3 {
		return 0, alacint.ErrInvalidShift
	}

	if bytesShifted != 0 && d.config.BitDepth < minShiftedBitDepth {
		return 0, alacint.ErrInvalidShift
	}

	escapeFlag := headerByte & 0x1 //nolint:mnd // bit 0 of the element header, as ALACDecoder.cpp reads it
	// CPE has +1 bit for decorrelation.
	chanBits := uint32(d.config.BitDepth) - uint32(bytesShifted)*8 + 1

	if partialFrame != 0 {
		numSamples = bits.Read(16) << 16
		numSamples |= bits.Read(16)

		// The work buffers and the output hold one frame.
		if numSamples > d.config.FrameLength {
			return 0, alacint.ErrSampleOverrun
		}
	}

	var mixBits, mixRes int32

	if escapeFlag == 0 {
		var err error

		mixBits, mixRes, err = d.decodeCPECompressed(bits, chanBits, bytesShifted, int(numSamples))
		if err != nil {
			return 0, err
		}
	} else {
		chanBits = uint32(d.config.BitDepth) // Reset for escape.

		if err := d.decodeCPEEscape(bits, chanBits, int(numSamples)); err != nil {
			return 0, err
		}

		bytesShifted = 0
	}

	alacint.RestoreStereo(d.mixBufferU[:numSamples], d.mixBufferV[:numSamples], d.config.BitDepth,
		mixBits, mixRes, d.shiftBuffer, bytesShifted)

	return numSamples, nil
}

func (d *packetDecoder) decodeCPECompressed(
	bits *alacint.BitBuffer,
	chanBits uint32,
	bytesShifted, numSamples int,
) (int32, int32, error) { //revive:disable-line:confusing-results
	mixBits := int32(bits.Read(8))      // #nosec G115 -- an 8-bit field
	mixRes := int32(int8(bits.Read(8))) // #nosec G115 -- an 8-bit field; int8 keeps mixRes's sign (ALACDecoder.cpp)

	// Read U channel predictor params.
	headerByte := bits.Read(8)
	modeU := headerByte >> 4
	denShiftU := headerByte & 0xf

	headerByte = bits.Read(8)
	pbFactorU := headerByte >> 5
	numU := headerByte & 0x1f

	var coefsU [alacint.MaxCoefs]int16
	for i := range numU {
		coefsU[i] = int16(bits.Read(16)) // #nosec G115 -- a 16-bit field; int16 keeps its sign (ALACDecoder.cpp)
	}

	// Read V channel predictor params.
	headerByte = bits.Read(8)
	modeV := headerByte >> 4
	denShiftV := headerByte & 0xf

	headerByte = bits.Read(8)
	pbFactorV := headerByte >> 5
	numV := headerByte & 0x1f

	var coefsV [alacint.MaxCoefs]int16
	for i := range numV {
		coefsV[i] = int16(bits.Read(16)) // #nosec G115 -- a 16-bit field; int16 keeps its sign (ALACDecoder.cpp)
	}

	// Save shift bits position, skip past interleaved shift data.
	var shiftBits alacint.BitBuffer
	if bytesShifted != 0 {
		shiftBits = bits.Copy()
		// #nosec G115 -- bytesShifted is 1 or 2 (decodeCPE); numSamples came in as a uint32
		bits.Advance(uint32(bytesShifted) * 8 * 2 * uint32(numSamples))
	}

	predBound := uint32(d.config.PB)

	var agP alacint.AGParams

	// Decompress and predict U channel.
	// #nosec G115 -- numSamples came in as a uint32 (decodeCPE)
	alacint.SetAGParams(&agP, uint32(d.config.MB), (predBound*pbFactorU)/4, uint32(d.config.KB),
		uint32(numSamples), uint32(numSamples), uint32(d.config.MaxRun))

	if err := alacint.DynDecomp(&agP, bits, d.predictor, numSamples, int(chanBits)); err != nil {
		return 0, 0, fmt.Errorf("entropy decode U: %w", err)
	}

	if modeU != 0 {
		alacint.UnpcBlock(d.predictor, d.predictor, numSamples, nil, alacint.NumActiveDelta, chanBits, 0)
	}

	alacint.UnpcBlock(d.predictor, d.mixBufferU, numSamples, coefsU[:numU], int32(numU), chanBits, denShiftU)

	// Decompress and predict V channel.
	// #nosec G115 -- numSamples came in as a uint32 (decodeCPE)
	alacint.SetAGParams(&agP, uint32(d.config.MB), (predBound*pbFactorV)/4, uint32(d.config.KB),
		uint32(numSamples), uint32(numSamples), uint32(d.config.MaxRun))

	if err := alacint.DynDecomp(&agP, bits, d.predictor, numSamples, int(chanBits)); err != nil {
		return 0, 0, fmt.Errorf("entropy decode V: %w", err)
	}

	if modeV != 0 {
		alacint.UnpcBlock(d.predictor, d.predictor, numSamples, nil, alacint.NumActiveDelta, chanBits, 0)
	}

	alacint.UnpcBlock(d.predictor, d.mixBufferV, numSamples, coefsV[:numV], int32(numV), chanBits, denShiftV)

	// Read shift buffer from saved position.
	if bytesShifted != 0 {
		shift := uint8(bytesShifted * 8)                   // #nosec G115 -- bytesShifted is 1 or 2: 8 or 16
		sb := d.shiftBuffer[: numSamples*2 : numSamples*2] //nolint:varnamelen // shift buffer sub-slice.

		for len(sb) >= 2 {
			pair := sb[:2:2]
			pair[0] = uint16(shiftBits.Read(shift)) // #nosec G115 -- 8 or 16 bits read
			pair[1] = uint16(shiftBits.Read(shift)) // #nosec G115 -- 8 or 16 bits read
			sb = sb[2:]
		}
	}

	return mixBits, mixRes, nil
}

func (d *packetDecoder) decodeCPEEscape(bits *alacint.BitBuffer, chanBits uint32, numSamples int) error {
	// Uncompressed sample pairs: the packet must hold 2*numSamples of chanBits each.
	if 2*int64(numSamples)*int64(chanBits) > bits.BitsLeft() {
		return alacint.ErrBitstreamOverrun
	}

	mixU := d.mixBufferU[:numSamples:numSamples]
	mixV := d.mixBufferV[:numSamples:numSamples]

	alacint.ReadVerbatim(bits, mixU, mixV, chanBits)
	return nil
}

// skipFIL skips a Fill Element.
func (*packetDecoder) skipFIL(bits *alacint.BitBuffer) error {
	count := int16(bits.ReadSmall(4))
	if count == 15 { //nolint:mnd // the 4-bit count's escape value: an 8-bit extension follows (ALACDecoder.cpp)
		count += int16(bits.ReadSmall(8)) - 1
	}

	bits.Advance(uint32(count) * 8) // #nosec G115 -- count is a 4-bit field plus at most an 8-bit extension: 0 to 269

	if bits.PastEnd() {
		return alacint.ErrBitstreamOverrun
	}

	return nil
}

// skipDSE skips a Data Stream Element.
func (*packetDecoder) skipDSE(bits *alacint.BitBuffer) error {
	_ = bits.ReadSmall(4) // element instance tag
	dataByteAlignFlag := bits.ReadOne()

	count := uint16(bits.ReadSmall(8))
	if count == 255 { //nolint:mnd // the 8-bit count's escape value: a second byte follows (ALACDecoder.cpp)
		count += uint16(bits.ReadSmall(8))
	}

	if dataByteAlignFlag != 0 {
		bits.ByteAlign()
	}

	bits.Advance(uint32(count) * 8)

	if bits.PastEnd() {
		return alacint.ErrBitstreamOverrun
	}

	return nil
}
