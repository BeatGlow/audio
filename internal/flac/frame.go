package flac

import (
	"errors"
	"fmt"
	"io"
)

// Frame holds one decoded FLAC frame. Channels and the decorrelation scratch
// buffers are reused across Decode calls.
type Frame struct {
	BlockSize     int
	SampleRate    int
	BitsPerSample int
	Channels      [][]int32 // len == number of channels; each len == BlockSize

	work32 [2][]int32 // reusable stereo-decorrelation scratch (common path)
	work64 [2][]int64 // reusable scratch for the wide (25-32 bps) int64 decode path

	crc frameCRC // reused per-frame CRC-8/CRC-16 tap state (no per-frame closure)
}

// frameCRC tracks both checksums during the header and folds the body into
// CRC-16 in ranges as the reader consumes its input buffer.
type frameCRC struct {
	c8  uint8
	c16 uint16
}

func (fc *frameCRC) TapByte(b byte) {
	fc.c8 = Update8(fc.c8, b)
	fc.c16 = Update16(fc.c16, b)
}

func (fc *frameCRC) TapBytes(p []byte) { fc.c16 = updateBlock(fc.c16, p) }

// header holds the parsed frame header.
type header struct {
	blockSize         int
	sampleRate        int
	channelAssignment int
	bitsPerSample     int
}

// channels returns the channel count implied by the channel assignment.
func (h *header) channels() int {
	switch h.channelAssignment {
	case 8, 9, 10: // left/side, right/side, mid/side
		return 2
	default:
		return h.channelAssignment + 1
	}
}

// Decode decodes exactly one frame from br into dst. dst.Channels is grown/reused
// to hold the frame's channels at its block size.
//
// A frame is accepted only when its header CRC-8 and frame CRC-16 match, every
// Rice residual is within the signed 32-bit range and every decoded sample fits
// the frame bit depth. The checks run in that order: a subframe or stereo channel
// found out of range, or a residual outside the 32-bit range, is remembered while
// the frame is read to its end, and ErrSampleOutOfRange is returned only
// after the stored CRC-16 has matched. A frame with a damaged CRC therefore reports
// ErrCRCMismatch whatever its samples decode to.
func Decode(br *Reader, si StreamInfo, dst *Frame) (err error) {
	dst.crc = frameCRC{}
	br.SetTapper(&dst.crc)
	defer br.SetTapper(nil)

	// The header feeds both checksums. EOF at the sync code ends the stream.
	var hdr header
	if err := readHeaderBody(br, si, &hdr, &dst.crc.c8); err != nil {
		return err
	}
	// Past the header we are committed to a frame, so an EOF in the body is a
	// truncated frame, not a clean end of stream.
	defer func() {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
	}()
	// The header CRC-8 is finalized. After this boundary, only CRC-16 is updated.
	br.SwitchTapToDeferred()

	nch := hdr.channels()
	ensureChannels(dst, nch, hdr.blockSize)

	// outOfRange is the deferred range verdict. It lives in this call only, so a
	// rejected frame leaves no state for the next Decode.
	outOfRange := false
	if hdr.channelAssignment <= 7 {
		bps := hdr.bitsPerSample
		if bps >= 25 {
			// Wide path: predictions and restored sums can exceed int32, so decode
			// each channel in int64 scratch then narrow to the int32 output (a valid
			// sample fits int32).
			if cap(dst.work64[0]) < hdr.blockSize {
				dst.work64[0] = make([]int64, hdr.blockSize)
			}
			scratch := dst.work64[0][:hdr.blockSize]
			for ch := range nch {
				if err := decodeSubframe64(br, scratch, bps); err != nil {
					if !errors.Is(err, errSubframeOutOfRange) {
						return err
					}
					outOfRange = true
					continue
				}
				out := dst.Channels[ch][:hdr.blockSize]
				for i, v := range scratch {
					out[i] = int32(v)
				}
			}
		} else {
			for ch := range nch {
				if err := decodeSubframe(br, dst.Channels[ch][:hdr.blockSize], bps); err != nil {
					if !errors.Is(err, errSubframeOutOfRange) {
						return err
					}
					outOfRange = true
				}
			}
		}
	} else if err := decodeStereoDecorrelated(br, &hdr, dst); err != nil {
		if !errors.Is(err, errSubframeOutOfRange) {
			return err
		}
		outOfRange = true
	}

	if err := br.SkipToByteBoundary(); err != nil {
		return err
	}
	// Include any alignment byte and exclude the stored checksum itself.
	br.FlushTap()
	computed := dst.crc.c16
	stored, err := br.ReadBits(16)
	if err != nil {
		return err
	}
	if stored != uint64(computed) {
		return fmt.Errorf("frame: CRC-16 %#x != %#x: %w", stored, computed, ErrCRCMismatch)
	}
	if outOfRange {
		return fmt.Errorf(
			"frame: sample or Rice residual out of range in a %d-bit frame: %w",
			hdr.bitsPerSample,
			ErrSampleOutOfRange,
		)
	}

	dst.BlockSize = hdr.blockSize
	dst.SampleRate = hdr.sampleRate
	dst.BitsPerSample = hdr.bitsPerSample
	return nil
}

func ensureChannels(dst *Frame, nch, blockSize int) {
	if cap(dst.Channels) < nch {
		dst.Channels = make([][]int32, nch)
	}
	dst.Channels = dst.Channels[:nch]
	for ch := range dst.Channels {
		if cap(dst.Channels[ch]) < blockSize {
			dst.Channels[ch] = make([]int32, blockSize)
		}
		dst.Channels[ch] = dst.Channels[ch][:blockSize]
	}
}

// decodeDeferred decodes one subframe of a stereo frame. bad reports that it
// restored to a sample outside its width (the subframe was still read to its
// end); err is any other failure.
func decodeDeferred[T Sample](br *Reader, dst []T, bps int) (bad bool, err error) {
	if err := decodeSubframeT(br, dst, bps); err != nil {
		if errors.Is(err, errSubframeOutOfRange) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// decodePair decodes a stereo frame's two subframes, a then b, at the effective
// widths wa and wb. Both are always read to their end, even when the first is
// out of range, so the reader finishes the frame body either way.
func decodePair[T Sample](br *Reader, a, b []T, wa, wb int) (bad bool, err error) {
	badA, err := decodeDeferred(br, a, wa)
	if err != nil {
		return false, err
	}
	badB, err := decodeDeferred(br, b, wb)
	if err != nil {
		return false, err
	}
	return badA || badB, nil
}

// decodeStereoDecorrelated decodes a left/side, right/side or mid/side frame into
// dst.Channels. It returns errSubframeOutOfRange when a subframe, or a channel the
// decorrelation computes from them, falls outside its bit depth. The channels
// that are subframes themselves (left in left/side, right in right/side) were
// checked at the frame depth already; the computed ones are checked here, once
// both subframes are known to be in range, because only then is the arithmetic
// exact.
func decodeStereoDecorrelated(br *Reader, hdr *header, dst *Frame) error {
	bs := hdr.blockSize
	bps := hdr.bitsPerSample
	out0, out1 := dst.Channels[0][:bs], dst.Channels[1][:bs]

	// The side channel carries one extra bit; it is the second subframe except in
	// right/side.
	wa, wb := bps, bps+1
	if hdr.channelAssignment == 9 {
		wa, wb = bps+1, bps
	}

	if bps >= 25 {
		if cap(dst.work64[0]) < bs {
			dst.work64[0] = make([]int64, bs)
		}
		if cap(dst.work64[1]) < bs {
			dst.work64[1] = make([]int64, bs)
		}
		a := dst.work64[0][:bs]
		b := dst.work64[1][:bs]
		bad, err := decodePair(br, a, b, wa, wb)
		if err != nil {
			return err
		}
		if bad {
			return errSubframeOutOfRange
		}
		ok := true
		switch hdr.channelAssignment {
		case 8: // left/side
			ok = decorrelateLeftSide64(a, b, out0, out1, bps)
		case 9: // right/side
			ok = decorrelateRightSide64(a, b, out0, out1, bps)
		case 10: // mid/side
			ok = decorrelateMidSide64(a, b, out0, out1, bps)
		}
		if !ok {
			return errSubframeOutOfRange
		}
		return nil
	}

	if cap(dst.work32[0]) < bs {
		dst.work32[0] = make([]int32, bs)
	}
	if cap(dst.work32[1]) < bs {
		dst.work32[1] = make([]int32, bs)
	}
	a := dst.work32[0][:bs]
	b := dst.work32[1][:bs]
	bad, err := decodePair(br, a, b, wa, wb)
	if err != nil {
		return err
	}
	if bad {
		return errSubframeOutOfRange
	}
	ok := true
	switch hdr.channelAssignment {
	case 8:
		decorrelateLeftSide(a, b, out0, out1)
		ok = inRange(out1, bps)
	case 9:
		decorrelateRightSide(a, b, out0, out1)
		ok = inRange(out0, bps)
	case 10:
		decorrelateMidSide(a, b, out0, out1)
		ok = inRange(out0, bps) && inRange(out1, bps)
	}
	if !ok {
		return errSubframeOutOfRange
	}
	return nil
}
