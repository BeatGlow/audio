package mpegts

import (
	"errors"

	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// errFormatChange reports a frame whose sampling rate or channel layout
// differs from the stream's first frame.
var errFormatChange = errors.New("audio format changed")

// unit is one access unit found by a framer.
type unit struct {
	// start is the offset of the unit among the bytes fed since the last
	// reset, or -1 when the framer cannot tell.
	start int64
	data  []byte // The access unit, borrowed until the next call.
	hdr   []byte // Bytes the mapping reads: a frame header or a configuration.
	dur   int64  // Samples of the stream's clock.
}

// framer splits the elementary stream bytes of one PID into access units.
type framer interface {
	feed(p []byte)

	// next returns the next unit, or a unit with nil data when it needs more
	// bytes. final says that no more bytes will come, so a unit held back for
	// a look-ahead is complete. An error that matches media.ErrUnsupported
	// or errFormatChange ends the stream.
	next(final bool) (unit, error)

	// reset drops the partial unit.
	reset()
}

// frameInfo describes a frame header found by a scanner.
type frameInfo struct {
	size    int    // Bytes of the frame, with its header.
	payload int    // Offset of the access unit within the frame.
	dur     int64  // Samples.
	key     uint32 // Stream parameters that must not change.
	bad     error  // A well-formed frame the demuxer cannot handle.
}

// syncFramer finds frames that start with a self-describing header. It
// accepts a frame without a following header only at the end of the stream,
// and confirms the first frame, and each one after the sync was lost, by the
// header that follows it, so a stray sync pattern in a payload does not pass.
type syncFramer struct {
	// scan reads the header at the start of b, which holds at least minHdr
	// bytes.
	scan   func(b []byte) (frameInfo, bool)
	minHdr int
	hdrLen int // Bytes of the header to give the mapping.

	// finish is optional. It sees the frame, whole, with the bytes that follow
	// it, and can complete the frame info or extend the frame. It reports
	// ok false for a frame to skip and wait true when it needs the bytes after
	// the frame to decide.
	finish func(b []byte, fi *frameInfo, final bool) (ok, wait bool)

	buf    []byte
	pos    int
	base   int64 // Bytes fed before buf[0].
	locked bool
	key    uint32
	hasKey bool
}

func (f *syncFramer) feed(p []byte) {
	if f.pos >= 4096 && f.pos >= len(f.buf)/2 {
		n := copy(f.buf, f.buf[f.pos:])
		f.buf, f.base, f.pos = f.buf[:n], f.base+int64(f.pos), 0
	}
	f.buf = append(f.buf, p...)
}

func (f *syncFramer) reset() {
	f.buf, f.pos, f.base, f.locked = f.buf[:0], 0, 0, false
}

func (f *syncFramer) next(final bool) (unit, error) {
	for {
		b := f.buf[f.pos:]
		if len(b) < f.minHdr {
			if final {
				f.pos = len(f.buf)
			}
			return unit{}, nil
		}
		fi, ok := f.scan(b)
		if !ok {
			f.locked = false
			f.pos++
			continue
		}
		if len(b) < fi.size {
			if final {
				f.pos = len(f.buf)
			}
			return unit{}, nil
		}
		if f.finish != nil {
			ok, wait := f.finish(b, &fi, final)
			if !ok {
				f.locked = false
				f.pos++
				continue
			}
			if wait && !final {
				return unit{}, nil
			}
		}
		if !f.locked {
			if len(b) >= fi.size+f.minHdr {
				if _, ok := f.scan(b[fi.size:]); !ok {
					f.pos++
					continue
				}
			} else if !final {
				return unit{}, nil
			}
			f.locked = true
		}
		u := unit{
			start: f.base + int64(f.pos),
			data:  b[fi.payload:fi.size:fi.size],
			hdr:   b[:min(f.hdrLen, fi.size)],
			dur:   fi.dur,
		}
		f.pos += fi.size
		switch {
		case fi.bad != nil:
			return unit{}, fi.bad
		case f.hasKey && fi.key != f.key:
			return unit{}, errFormatChange
		}
		f.key, f.hasKey = fi.key, true
		return u, nil
	}
}

// adtsFramer splits an ADTS stream, ISO/IEC 14496-3 annex 1.A. A frame's
// access unit is what follows its header and optional CRC field.
func adtsFramer() *syncFramer {
	return &syncFramer{scan: adtsScan, minHdr: mpeg4audio.ADTSHeaderSize, hdrLen: mpeg4audio.ADTSHeaderSize}
}

func adtsScan(b []byte) (frameInfo, bool) {
	h, err := mpeg4audio.ParseADTS(b)
	if err != nil {
		return frameInfo{}, false
	}
	fi := frameInfo{
		size:    h.FrameLength,
		payload: h.PayloadOffset(),
		dur:     samplesPerAACFrame,
		key:     uint32(h.SamplingFrequencyIndex)<<8 | uint32(h.ChannelConfiguration),
	}
	// Like the adts container, accept only AAC-LC, one raw data block per
	// frame and one to six channels.
	if h.Profile != 1 || h.NumRawDataBlocks != 0 || h.ChannelConfiguration < 1 || h.ChannelConfiguration > 6 {
		fi.bad = media.Unsupportedf("mpegts: ADTS profile %d, %d raw data blocks, channel configuration %d",
			h.Profile, h.NumRawDataBlocks+1, h.ChannelConfiguration)
	}
	return fi, true
}

// samplesPerAACFrame is the frame length of AAC-LC, in samples per channel.
const samplesPerAACFrame = 1024

// mpegFramer splits MPEG-1 and MPEG-2 audio, ISO/IEC 11172-3 and
// ISO/IEC 13818-3. Layer III frames are the codec's packets. Layer II is
// recognized and reported as unsupported.
func mpegFramer() *syncFramer {
	return &syncFramer{scan: mpegScan, minHdr: mp3.HeaderSize, hdrLen: mp3.HeaderSize}
}

// Layer II bit rates in kbit/s for MPEG-1 and for the lower sampling
// frequencies, ISO/IEC 11172-3 table 3-B.2 and ISO/IEC 13818-3 table 3-B.2.
var (
	layer2Rates1 = [...]int{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384}
	layer2Rates2 = [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
	mpegRates    = [...]int{44100, 48000, 32000}
)

func mpegScan(b []byte) (frameInfo, bool) {
	if b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return frameInfo{}, false
	}
	version, layer := b[1]>>3&3, b[1]>>1&3
	if version == 1 || layer == 0 || b[2]>>4 == 15 || b[2]>>4 == 0 || b[2]>>2&3 == 3 {
		return frameInfo{}, false
	}
	switch layer {
	case 1: // Layer III.
		info, sideStart, err := mp3.Parse(b[:mp3.HeaderSize], 0)
		if err != nil || info.Bytes < sideStart+info.SideInfoBytes() {
			return frameInfo{}, false
		}
		return frameInfo{
			size: info.Bytes,
			dur:  int64(info.Samples),
			key:  uint32(version)<<8 | uint32(b[2]>>2&3)<<4 | uint32(info.Channels),
		}, true
	case 2: // Layer II. Version 0 (MPEG-2.5) has no Layer II.
		if version == 0 {
			return frameInfo{}, false
		}
		rate, kbps := mpegRates[b[2]>>2&3], layer2Rates1[b[2]>>4]
		if version == 2 {
			rate, kbps = rate/2, layer2Rates2[b[2]>>4]
		}
		return frameInfo{
			size: 144*kbps*1000/rate + int(b[2]>>1&1),
			bad:  media.Unsupportedf("mpegts: MPEG audio Layer II"),
		}, true
	}
	return frameInfo{}, false // Layer I is not recognized.
}

// ac3Framer splits AC-3 and E-AC-3 syncframes, ATSC A/52. An E-AC-3 access
// unit is an independent syncframe with the dependent ones that follow it.
func ac3Framer() *syncFramer {
	return &syncFramer{scan: ac3Scan, minHdr: dolby.PrefixSize, finish: ac3Finish}
}

// maxUnitSyncframes bounds the syncframes of one E-AC-3 access unit.
const maxUnitSyncframes = 64

func ac3Scan(b []byte) (frameInfo, bool) {
	if b[0] != 0x0B || b[1] != 0x77 {
		return frameInfo{}, false
	}
	size, err := dolby.SyncframeSize(b[:dolby.PrefixSize])
	if err != nil {
		return frameInfo{}, false
	}
	return frameInfo{size: size}, true
}

func ac3Finish(b []byte, fi *frameInfo, final bool) (ok, wait bool) {
	enhanced := dolby.IsEnhanced(b)
	if enhanced && dolby.IsDependent(b) {
		return false, false // A dependent syncframe without its independent one.
	}
	h, _, err := dolby.ParseSyncframe(b[:fi.size], enhanced)
	if err != nil {
		if !errors.Is(err, dolby.ErrUnsupported) {
			return false, false
		}
		fi.bad = media.Unsupportedf("mpegts: %w", err)
	}
	fi.dur = int64(h.Blocks * dolby.BlockLength)
	if enhanced {
		fi.key = 1
	}
	if !enhanced {
		return true, false
	}
	for count := 1; count < maxUnitSyncframes; count++ {
		rest := b[fi.size:]
		if len(rest) < dolby.PrefixSize {
			return true, true
		}
		if !dolby.IsDependent(rest) {
			break
		}
		size, err := dolby.SyncframeSize(rest[:dolby.PrefixSize])
		if err != nil {
			break
		}
		if len(rest) < size {
			return true, true
		}
		fi.size += size
	}
	return true, false
}
