package latm

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/internal/bits"
	"github.com/BeatGlow/audio/media"
)

const (
	// syncByte is the first 8 bits of the 11-bit syncword 0x2B7.
	syncByte = 0x56

	// headerSize is the AudioSyncStream header: the syncword and the 13-bit
	// audioMuxLengthBytes. ISO/IEC 14496-3 1.7.3.1.
	headerSize = 3

	maxMuxLength = 1<<13 - 1
)

// streamMux is what a StreamMuxConfig tells about the one supported stream.
type streamMux struct {
	asc           []byte
	numSubFrames  int // The syntax element, one less than the access units.
	otherDataBits int
}

// Decoder turns a LOAS byte stream into AAC access units.
//
// It follows ISO/IEC 14496-3 1.7.3: an AudioSyncStream of AudioMuxElements,
// each optionally led by a StreamMuxConfig. It supports one program and one
// layer with frameLengthType 0 and allStreamsSameTimeFraming 1, audioMuxVersion
// 0 and 1, and any numSubFrames. Anything else is reported as
// [media.ErrUnsupported].
//
// An element that reuses the previous StreamMuxConfig, with none seen yet, is
// skipped without an error, as when a stream is joined in the middle.
//
// The zero value is not ready. Use [NewDecoder].
type Decoder struct {
	buf     []byte
	off     int // Start of the unread bytes in buf.
	pending [][]byte
	mux     *streamMux
	changed bool
}

// NewDecoder returns a Decoder with no input.
func NewDecoder() *Decoder { return &Decoder{} }

// Feed appends LOAS bytes. It does not keep p.
func (d *Decoder) Feed(p []byte) {
	if d.off > 0 {
		d.buf = d.buf[:copy(d.buf, d.buf[d.off:])]
		d.off = 0
	}
	d.buf = append(d.buf, p...)
}

// Config returns the AudioSpecificConfig from the latest StreamMuxConfig, or
// nil before one is seen. The caller must not modify it.
func (d *Decoder) Config() []byte {
	if d.mux == nil {
		return nil
	}
	return d.mux.asc
}

// ConfigChanged reports whether the AudioSpecificConfig changed since the
// last call, and clears the report. The first configuration counts as a
// change. A repeated StreamMuxConfig with the same AudioSpecificConfig does
// not.
func (d *Decoder) ConfigChanged() bool {
	c := d.changed
	d.changed = false
	return c
}

// Next returns the next access unit, or nil and a nil error when it needs
// more bytes. Bytes before a sync word are skipped. An AudioMuxElement it
// cannot parse returns an error wrapping [media.ErrCorrupt], and the decoder
// resynchronizes on the next call. An element of an unsupported kind returns
// an error wrapping [media.ErrUnsupported] and is skipped.
//
// The access unit stays valid after later calls. A zero-length payload slot
// is skipped.
func (d *Decoder) Next() ([]byte, error) {
	for {
		if len(d.pending) > 0 {
			au := d.pending[0]
			d.pending = d.pending[1:]
			if len(au) == 0 {
				continue
			}
			return au, nil
		}
		more, err := d.element()
		if err != nil {
			return nil, err
		}
		if !more {
			return nil, nil
		}
	}
}

// buffered returns the bytes held back by Next: a frame that is not complete.
func (d *Decoder) buffered() int { return len(d.buf) - d.off }

// element parses the next AudioSyncStream frame into d.pending. It reports
// false when the frame is not complete yet.
func (d *Decoder) element() (bool, error) {
	data := d.buf[d.off:]
	i := 0
	for ; i+1 < len(data); i++ {
		if data[i] == syncByte && data[i+1]&0xe0 == 0xe0 {
			break
		}
	}
	if i+1 >= len(data) {
		// No sync word. A trailing first byte may start one.
		if n := len(data); n > 0 && data[n-1] == syncByte {
			d.off += n - 1
		} else {
			d.off += n
		}
		return false, nil
	}
	d.off += i
	data = data[i:]
	if len(data) < headerSize {
		return false, nil
	}
	length := int(data[1]&0x1f)<<8 | int(data[2])
	if len(data) < headerSize+length {
		return false, nil
	}
	aus, mux, err := d.parse(data[headerSize : headerSize+length])
	if err != nil {
		d.skip(data, length, errors.Is(err, media.ErrUnsupported))
		return false, err
	}
	d.off += headerSize + length
	if mux != nil {
		if d.mux == nil || !bytes.Equal(d.mux.asc, mux.asc) {
			d.changed = true
		}
		d.mux = mux
	}
	d.pending = aus
	return true, nil
}

// skip drops a frame that failed to parse. A frame followed by a sync word is
// dropped whole. Otherwise only its first byte goes, so that the search for
// the next sync word starts inside it.
func (d *Decoder) skip(data []byte, length int, whole bool) {
	end := headerSize + length
	if whole || len(data) >= end+2 && data[end] == syncByte && data[end+1]&0xe0 == 0xe0 {
		d.off += end
		return
	}
	d.off++
}

// parse reads one AudioMuxElement(1), ISO/IEC 14496-3 1.7.3.1. It returns the
// access units and the StreamMuxConfig the element carried, if any. A config
// takes effect only when the whole element parses.
func (d *Decoder) parse(body []byte) ([][]byte, *streamMux, error) {
	r := bits.New(body)
	var fresh *streamMux
	mux := d.mux
	if !r.Flag() { // useSameStreamMux.
		var err error
		if fresh, err = parseStreamMuxConfig(&r); err != nil {
			return nil, nil, err
		}
		mux = fresh
	}
	if mux == nil {
		return nil, nil, nil // Joined mid-stream, no configuration yet.
	}
	// PayloadLengthInfo and PayloadMux, 1.7.3.1, for frameLengthType 0: each
	// payload follows its length field. The payload need not be byte aligned.
	aus := make([][]byte, 0, mux.numSubFrames+1)
	for range mux.numSubFrames + 1 {
		n := 0
		for {
			b := r.Int(8)
			n += b
			if b != 255 || r.Err != nil {
				break
			}
		}
		if r.Err != nil || n > r.Remaining()/8 {
			return nil, nil, corruptf("payload of %d bytes in %d bits", n, r.Remaining())
		}
		au := make([]byte, n)
		for i := range au {
			au[i] = byte(r.Read(8))
		}
		aus = append(aus, au)
	}
	if mux.otherDataBits > r.Remaining() {
		return nil, nil, corruptf("other data of %d bits in %d", mux.otherDataBits, r.Remaining())
	}
	return aus, fresh, nil
}

func corruptf(format string, args ...any) error {
	return fmt.Errorf("latm: %w: "+format, append([]any{media.ErrCorrupt}, args...)...)
}

func unsupportedf(format string, args ...any) error {
	return fmt.Errorf("latm: %w: "+format, append([]any{media.ErrUnsupported}, args...)...)
}

// latmValue reads LatmGetValue, ISO/IEC 14496-3 1.7.3.2: a 2-bit byte count
// less one, then that many bytes, most significant first.
func latmValue(r *bits.Reader) uint32 {
	n := r.Int(2) + 1
	var v uint32
	for range n {
		v = v<<8 | r.Read(8)
	}
	return v
}

// parseStreamMuxConfig reads StreamMuxConfig, ISO/IEC 14496-3 1.7.3.1, up to
// the config of the one supported stream.
func parseStreamMuxConfig(r *bits.Reader) (*streamMux, error) {
	version := r.Int(1) // audioMuxVersion.
	if version == 1 {
		if r.Flag() { // audioMuxVersionA.
			return nil, unsupportedf("audioMuxVersionA 1")
		}
		latmValue(r) // taraBufferFullness.
	}
	if !r.Flag() { // allStreamsSameTimeFraming.
		return nil, unsupportedf("allStreamsSameTimeFraming 0")
	}
	m := &streamMux{numSubFrames: r.Int(6)}
	if programs := r.Int(4); programs != 0 && r.Err == nil {
		return nil, unsupportedf("%d programs", programs+1)
	}
	if layers := r.Int(3); layers != 0 && r.Err == nil {
		return nil, unsupportedf("%d layers", layers+1)
	}
	if r.Err != nil {
		return nil, corruptf("StreamMuxConfig: %v", r.Err)
	}
	// The first and only layer never reuses a config: useSameConfig is
	// implied 0 for program 0, layer 0.
	start := r.Pos
	if version == 0 {
		if err := skipASC(r, false); err != nil {
			return nil, wrapASC(err)
		}
		m.asc = copyBits(r.Data, start, r.Pos-start)
	} else {
		ascLen := latmValue(r)
		if r.Err != nil || uint64(ascLen) > uint64(r.Remaining()) {
			return nil, corruptf("ascLen %d in %d bits", ascLen, r.Remaining())
		}
		start = r.Pos
		sub, _ := r.Sub(int(ascLen))
		if err := skipASC(&sub, true); err != nil {
			return nil, wrapASC(err)
		}
		m.asc = copyBits(r.Data, start, sub.Pos-start)
	}
	if frameLengthType := r.Int(3); frameLengthType != 0 && r.Err == nil {
		return nil, unsupportedf("frameLengthType %d", frameLengthType)
	}
	r.Skip(8)     // latmBufferFullness.
	if r.Flag() { // otherDataPresent.
		if version == 1 {
			v := latmValue(r)
			if v > maxMuxLength*8 {
				return nil, corruptf("otherDataLenBits %d", v)
			}
			m.otherDataBits = int(v)
		} else {
			for esc := true; esc; {
				if m.otherDataBits > maxMuxLength*8 {
					return nil, corruptf("otherDataLenBits too long")
				}
				esc = r.Flag() // otherDataLenEsc.
				m.otherDataBits = m.otherDataBits<<8 + r.Int(8)
				if r.Err != nil {
					break
				}
			}
		}
	}
	if r.Flag() { // crcCheckPresent.
		r.Skip(8) // crcCheckSum.
	}
	if r.Err != nil {
		return nil, corruptf("StreamMuxConfig: %v", r.Err)
	}
	return m, nil
}

// wrapASC marks a failed AudioSpecificConfig parse as corrupt unless it was
// merely unsupported.
func wrapASC(err error) error {
	if errors.Is(err, media.ErrUnsupported) {
		return err
	}
	return fmt.Errorf("latm: %w: %w", media.ErrCorrupt, err)
}
