package tta

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "tta"

// headerSize is the size of the TTA1 header and of Stream.Config.
const headerSize = 22

// Limits of what the package handles.
const (
	maxChannels = 8
	maxRate     = 0x7fffff
)

// header formats.
const (
	formatSimple    = 1
	formatEncrypted = 2
)

// ErrEncrypted reports a password-protected stream. It matches
// media.ErrUnsupported.
var ErrEncrypted = media.Unsupportedf("tta: password-protected streams are not supported")

// header is the content of the TTA1 header.
type header struct {
	Channels int
	Bits     int // 8, 16 or 24.
	Rate     int
	Samples  uint32 // Sample frames in the stream, or zero if unknown.
}

// frameSamples is the number of sample frames in a full TTA frame.
func (h header) frameSamples() int { return frameSamples(h.Rate) }

// frameSamples returns the length of a full frame at a sampling rate, a
// frame time of 256/245 seconds.
func frameSamples(rate int) int { return int(int64(rate) * 256 / 245) }

// Append appends the 22-byte header.
func (h header) Append(dst []byte) []byte {
	start := len(dst)
	dst = append(dst, 'T', 'T', 'A', '1')
	dst = binary.LittleEndian.AppendUint16(dst, formatSimple)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(h.Channels))
	dst = binary.LittleEndian.AppendUint16(dst, uint16(h.Bits))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(h.Rate))
	dst = binary.LittleEndian.AppendUint32(dst, h.Samples)
	return binary.LittleEndian.AppendUint32(dst, crc32.ChecksumIEEE(dst[start:]))
}

// parseHeader parses and checks a TTA1 header. A longer slice is accepted
// and its tail ignored.
func parseHeader(b []byte) (header, error) {
	if len(b) < headerSize {
		return header{}, fmt.Errorf("tta: header of %d bytes: %w", len(b), errTruncated)
	}
	if string(b[:4]) != "TTA1" {
		return header{}, fmt.Errorf("tta: %w: no TTA1 signature", audio.ErrFormat)
	}
	if crc32.ChecksumIEEE(b[:18]) != binary.LittleEndian.Uint32(b[18:]) {
		return header{}, fmt.Errorf("tta: %w: header CRC mismatch", audio.ErrFormat)
	}
	le := binary.LittleEndian
	switch format := le.Uint16(b[4:]); format {
	case formatSimple:
	case formatEncrypted:
		return header{}, ErrEncrypted
	default:
		return header{}, media.Unsupportedf("tta: format %d", format)
	}
	h := header{
		Channels: int(le.Uint16(b[6:])),
		Bits:     int(le.Uint16(b[8:])),
		Rate:     int(le.Uint32(b[10:])),
		Samples:  le.Uint32(b[14:]),
	}
	if h.Channels < 1 || h.Rate < 1 || h.Rate > maxRate {
		return header{}, fmt.Errorf("tta: %w: %d channels at %d Hz", audio.ErrFormat, h.Channels, h.Rate)
	}
	if h.Channels > maxChannels {
		return header{}, media.Unsupportedf("tta: %d channels", h.Channels)
	}
	if h.Bits != 8 && h.Bits != 16 && h.Bits != 24 {
		return header{}, media.Unsupportedf("tta: %d-bit samples", h.Bits)
	}
	return h, nil
}

var errTruncated = media.Corruptf("unexpected end of data")

// layout is the channel layout of a stream with n channels.
func defaultLayout(n int) audio.Layout { return audio.LayoutFromMask(n, 0) }

// Codec decodes and encodes TTA1.
type Codec struct{}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

func pcmFormat(h header) audio.Format {
	return audio.Format{
		RateHz:   h.Rate,
		Layout:   defaultLayout(h.Channels),
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: h.Bits},
	}
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return audio.ErrNilContext
	}
	return ctx.Err()
}
