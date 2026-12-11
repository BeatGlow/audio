package mp3

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strconv"

	core "github.com/BeatGlow/audio/internal/mp3"
)

const (
	tailProbe     = 512     // The one read at the end of a random-access input.
	sampledFrames = 32      // The most frame headers an estimate looks at.
	id3v1Size     = 128     // ID3v1: "TAG" and 125 bytes, always last.
	apeBlock      = 32      // APEv2 footer and header size.
	seekBudget    = 4 << 10 // How far a seek searches for a frame start.
)

// audioEnd finds the end of the audio by stripping, from the end of the input,
// the trailers that sit after the frames, using one read of the last 512 bytes:
//
//   - ID3v1: 128 bytes that begin with "TAG", the last bytes of the file.
//   - Lyrics3v2: a block that ends with a 6-digit ASCII size and "LYRICS200".
//     The size counts the block from "LYRICSBEGIN" up to the size field
//     (Lyrics3 v2.00 specification, id3.org).
//   - APEv2: a 32-byte footer that begins with "APETAGEX". Its size field
//     counts the items and the footer, and bit 31 of its flags says that a
//     32-byte header precedes the items (APEv2 tag specification).
//
// The footer or block may sit before an ID3v1 tag. A tail that is not read, or
// a tag that claims more than the audio holds, ends the stripping.
func audioEnd(at io.ReaderAt, size, first int64) int64 {
	end := size
	win := min(size, tailProbe)
	if win < 1 {
		return end
	}
	tail := make([]byte, win)
	if n, _ := at.ReadAt(tail, size-win); n != len(tail) {
		return end
	}
	// view returns the n bytes that end at end, if they were read.
	view := func(n int64) []byte {
		if end-n < size-win || n > end {
			return nil
		}
		return tail[end-n-(size-win) : end-(size-win)]
	}
	if b := view(id3v1Size); b != nil && string(b[:3]) == "TAG" && end-id3v1Size >= first {
		end -= id3v1Size
	}
	for range 4 {
		if b := view(apeBlock); b != nil && string(b[:8]) == "APETAGEX" {
			total := int64(binary.LittleEndian.Uint32(b[12:16]))
			if binary.LittleEndian.Uint32(b[20:24])&(1<<31) != 0 {
				total += apeBlock
			}
			if total < apeBlock || end-total < first {
				break
			}
			end -= total
			continue
		}
		const idLen = 9
		if b := view(6 + idLen); b != nil && string(b[6:]) == "LYRICS200" {
			n, err := strconv.ParseUint(string(b[:6]), 10, 32)
			total := int64(n) + 6 + idLen
			if err != nil || end-total < first {
				break
			}
			end -= total
			continue
		}
		break
	}
	return max(end, first)
}

// sampleFrames reads up to sampledFrames frame headers that follow the first
// audio frame, walking from header to header in the frame reader's buffer. It
// does not consume the buffer and never reads the input. It reports the mean
// frame size in bytes and whether every sampled frame has the first frame's
// bitrate.
func (d *demuxer) sampleFrames(first core.Frame) (mean float64, constant bool) {
	buf, _ := d.fr.r.Peek(d.fr.r.Buffered())
	sum, n, constant := first.Bytes, 1, true
	for n < sampledFrames && len(buf) >= core.HeaderSize {
		if !core.IsLayerIIIHeader(buf) {
			break
		}
		info, _, err := core.Parse(buf, d.fr.free)
		if err != nil || info.SampleRate != first.SampleRate || info.Channels != first.Channels || info.Version != first.Version {
			break
		}
		if info.Bytes > len(buf) {
			break
		}
		buf = buf[info.Bytes:]
		sum += info.Bytes
		n++
		constant = constant && info.Bitrate == first.Bitrate
	}
	if (n == 1 || constant) && first.Bitrate > 0 {
		// Padding averages out: the mean size follows from the bitrate.
		return float64(first.Samples/8) * float64(first.Bitrate) / float64(first.SampleRate), constant
	}
	return float64(sum) / float64(n), false
}

// estimate sets the frame count of a stream whose tag gave none, from the size
// of the audio and the sampled frame sizes. A variable bitrate stream is
// estimated only when the demuxer may not scan the whole input.
func (d *demuxer) estimate(first core.Frame) {
	audio := d.end - d.firstAt
	if audio <= 0 {
		return
	}
	mean, constant := d.sampleFrames(first)
	if !constant && !d.noFull {
		return
	}
	if mean <= 0 {
		return
	}
	frames := min(int64(math.Round(float64(audio)/mean)), core.MaxFrames)
	if frames < 1 {
		return
	}
	d.total = frames * d.spf
	d.stream.Frames = d.total
	d.stream.FramesEstimated = true
}

// sameStream reports whether info describes a frame of this stream.
func (d *demuxer) sameStream(info core.Frame) bool {
	return info.SampleRate == d.info.SampleRate && info.Channels == d.info.Channels && info.Version == d.info.Version
}

// findFrame looks for a frame start in the first seekBudget bytes at or after
// off. A candidate is a Layer III header of this stream that is followed by
// another such header at its frame length, or that ends exactly at the end of
// the audio. It uses one read.
func (d *demuxer) findFrame(off int64) (int64, error) {
	want := min(seekBudget+2*core.MaxFrameBytes+core.HeaderSize, d.end-off)
	if want < core.HeaderSize {
		return 0, errorf("%w: no frame at the seek position", core.ErrCorruptStream)
	}
	buf := make([]byte, want)
	n, err := d.at.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	buf = buf[:n]
	for p := 0; p < min(seekBudget, len(buf)-core.HeaderSize+1); p++ {
		if buf[p] != 0xff || !core.IsLayerIIIHeader(buf[p:]) {
			continue
		}
		info, _, err := core.Parse(buf[p:], d.fr.free)
		if err != nil || !d.sameStream(info) {
			continue
		}
		next := p + info.Bytes
		if off+int64(next) == d.end {
			return off + int64(p), nil
		}
		if next+core.HeaderSize > len(buf) || !core.IsLayerIIIHeader(buf[next:]) {
			continue
		}
		if again, _, err := core.Parse(buf[next:], d.fr.free); err == nil && d.sameStream(again) {
			return off + int64(p), nil
		}
	}
	return 0, errorf("%w: no frame near the seek position", core.ErrCorruptStream)
}
