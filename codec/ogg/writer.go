// Package ogg reads and writes Ogg pages and logical streams.
package ogg

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"github.com/BeatGlow/audio/internal/crc"
)

const (
	oggMaxSegments   = 255
	oggSegmentBytes  = 255
	oggPageBodyStart = oggHeaderSize + oggMaxSegments
	oggPageTarget    = 4096
)

// Writer writes the pages of a single Ogg logical stream. Its caller owns
// the destination and supplies granules in the units of the codec mapping.
type Writer struct {
	w           io.Writer
	page        [oggPageBodyStart + oggMaxSegments*oggSegmentBytes]byte
	laces       [oggMaxSegments]byte
	segments    int
	bodyBytes   int
	serial      uint32
	seq         uint32
	granule     int64
	lastGranule int64
	flags       byte
	finished    bool
	err         error
}

// NewWriter assigns a stream serial number and starts a new Ogg stream.
func NewWriter(w io.Writer) *Writer {
	var serial [4]byte
	rand.Read(serial[:])
	return &Writer{
		w: w, serial: binary.LittleEndian.Uint32(serial[:]), granule: -1, flags: oggBOS,
	}
}

// WritePacket copies a packet into the stream. Its granule marks the end of
// the packet on the codec timeline. The first packet goes on its own BOS page.
func (w *Writer) WritePacket(packet []byte, granule int64) error {
	return w.writePacket(packet, granule, -1)
}

// WriteHeaderPacket writes a header packet for a mapping that requires a zero
// granule on every header page, including pages on which no packet ends.
func (w *Writer) WriteHeaderPacket(packet []byte) error {
	return w.writePacket(packet, 0, 0)
}

func (w *Writer) writePacket(packet []byte, granule, continuationGranule int64) error {
	if w.err != nil {
		return w.err
	}
	if w.finished {
		return io.ErrClosedPipe
	}
	if granule < w.lastGranule {
		return errors.New("ogg: packet granule moved backwards")
	}
	bos := w.flags == oggBOS
	if bos && len(packet) >= oggMaxSegments*oggSegmentBytes {
		return errors.New("ogg: identification packet exceeds one page")
	}
	if w.bodyBytes >= oggPageTarget || w.segments >= 64 {
		if err := w.Flush(); err != nil {
			return err
		}
	}
	for {
		if w.segments == oggMaxSegments {
			w.granule = max(w.granule, continuationGranule)
			if err := w.flushPage(0); err != nil {
				return err
			}
			w.flags = oggContinued
		}
		n := min(oggSegmentBytes, len(packet))
		w.laces[w.segments] = byte(n)
		w.segments++
		copy(w.page[oggPageBodyStart+w.bodyBytes:], packet[:n])
		w.bodyBytes += n
		packet = packet[n:]
		if n < oggSegmentBytes {
			break
		}
	}
	w.granule, w.lastGranule = granule, granule
	if bos {
		return w.Flush()
	}
	return nil
}

// Flush ends the current page. Use it at a codec header boundary.
func (w *Writer) Flush() error {
	if w.err != nil || w.segments == 0 {
		return w.err
	}
	return w.flushPage(0)
}

// Finish writes the end-of-stream page. The destination stays open.
func (w *Writer) Finish() error {
	if w.err != nil || w.finished {
		return w.err
	}
	if w.flags == oggBOS {
		return errors.New("ogg: stream needs an identification packet")
	}
	w.finished = true
	return w.flushPage(oggEOS)
}

func (w *Writer) flushPage(flags byte) error {
	start := oggMaxSegments - w.segments
	header := w.page[start : start+oggHeaderSize]
	copy(header, Signature)
	header[4], header[5] = 0, w.flags|flags
	binary.LittleEndian.PutUint64(header[6:14], uint64(w.granule))
	binary.LittleEndian.PutUint32(header[14:18], w.serial)
	binary.LittleEndian.PutUint32(header[18:22], w.seq)
	clear(header[22:26])
	header[26] = byte(w.segments)
	copy(w.page[start+oggHeaderSize:], w.laces[:w.segments])
	page := w.page[start : oggPageBodyStart+w.bodyBytes]
	binary.LittleEndian.PutUint32(header[22:26], crc.ChecksumOgg(page))
	n, err := w.w.Write(page)
	if err == nil && n != len(page) {
		err = io.ErrShortWrite
	}
	w.err = err
	w.seq++
	w.segments, w.bodyBytes, w.flags, w.granule = 0, 0, 0, -1
	return err
}
