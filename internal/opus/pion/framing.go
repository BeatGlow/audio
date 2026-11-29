// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

package opus

import "fmt"

const (
	maxOpusFrameSize                = 1275
	maxOpusPacketFrames             = 48
	maxOpusPacketDurationNanosecond = 120000000
)

func parseFrameLength(in []byte) (frameLength int, bytesRead int, err error) {
	if len(in) < 1 {
		return 0, 0, fmt.Errorf("%w: missing frame length", errMalformedPacket)
	}
	if in[0] < 252 {
		return int(in[0]), 1, nil
	}
	if len(in) < 2 {
		return 0, 0, fmt.Errorf("%w: truncated two-byte frame length", errMalformedPacket)
	}
	return int(in[0]) + 4*int(in[1]), 2, nil
}

func parsePacketPadding(in []byte, offset int) (newOffset, payloadEnd int, err error) {
	remaining := len(in) - offset
	for {
		if remaining <= 0 {
			return 0, 0, fmt.Errorf("%w: truncated padding length", errMalformedPacket)
		}
		paddingByte := int(in[offset])
		offset++
		remaining--

		// RFC 8251 Section 4 uses subtraction to keep the padding sum bounded.
		paddingLength := min(paddingByte, 254)
		if paddingLength > remaining {
			return 0, 0, fmt.Errorf("%w: padding overruns packet", errMalformedPacket)
		}
		remaining -= paddingLength
		if paddingByte != 255 {
			return offset, offset + remaining, nil
		}
	}
}

// parsePacketFrames implements regular framing (RFC 6716 Section 3) and
// self-delimiting framing (Appendix B). In the latter, in may also contain
// the later streams in a multistream packet.
func parsePacketFrames(in []byte, selfDelimited bool, frames *[maxOpusPacketFrames][]byte) (count, consumed int, err error) {
	if len(in) == 0 {
		return 0, 0, errTooShortForTableOfContentsHeader
	}
	toc := tableOfContentsHeader(in[0])
	offset, payloadEnd := 1, len(in)
	count, vbr := 1, false
	switch toc.frameCode() {
	case frameCodeTwoEqualFrames:
		count = 2
	case frameCodeTwoDifferentFrames:
		count, vbr = 2, true
	case frameCodeArbitraryFrames:
		if len(in) < 2 {
			return 0, 0, fmt.Errorf("%w: missing frame count byte", errMalformedPacket)
		}
		isVBR, padded, frameCount := parseFrameCountByte(in[1])
		count, vbr, offset = int(frameCount), isVBR, 2
		if count == 0 || count > len(frames) ||
			count*toc.configuration().frameDuration().nanoseconds() > maxOpusPacketDurationNanosecond {
			return 0, 0, fmt.Errorf("%w: invalid frame count %d", errMalformedPacket, count)
		}
		if padded {
			offset, payloadEnd, err = parsePacketPadding(in, offset)
			if err != nil {
				return 0, 0, err
			}
		}
	}

	var sizes [maxOpusPacketFrames]int
	explicit := 0
	if vbr {
		explicit = count - 1
	}
	knownSize := 0
	for i := range explicit {
		size, read, err := parseFrameLength(in[offset:payloadEnd])
		if err != nil {
			return 0, 0, err
		}
		sizes[i] = size
		knownSize += size
		offset += read
	}

	// A self-delimited packet supplies the final VBR frame length or the
	// common CBR frame length. Otherwise infer it from the remaining bytes.
	var frameSize int
	implicit := count - explicit
	if selfDelimited {
		size, read, err := parseFrameLength(in[offset:payloadEnd])
		if err != nil {
			return 0, 0, err
		}
		frameSize = size
		offset += read
	} else {
		remaining := payloadEnd - offset - knownSize
		if remaining < 0 || remaining%implicit != 0 {
			return 0, 0, fmt.Errorf("%w: invalid frame lengths", errMalformedPacket)
		}
		frameSize = remaining / implicit
	}
	if frameSize > maxOpusFrameSize || knownSize+frameSize*implicit > payloadEnd-offset {
		return 0, 0, fmt.Errorf("%w: frame data overruns packet or frame size limit", errMalformedPacket)
	}
	for i := explicit; i < count; i++ {
		sizes[i] = frameSize
	}
	for i, size := range sizes[:count] {
		frames[i] = in[offset : offset+size : offset+size]
		offset += size
	}
	return count, offset + (len(in) - payloadEnd), nil
}
