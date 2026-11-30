package codec

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/BeatGlow/audio"
)

type matroskaPacketTrack struct {
	id                   uint64
	codecID              string
	codecDelayNs         int64
	rate, channels, bits int
	codecPrivate         []byte
	audio, private       matroskaElement
}

type matroskaPacket struct {
	data             []byte
	blockOffset      int64
	discardPaddingNs int64
}

type matroskaPacketCursor struct {
	input       *matroskaPacketInput
	segment     matroskaElement
	pos         int64
	cluster     matroskaElement
	lace        matroskaBlockFrames
	track       matroskaPacketTrack
	packet      []byte
	blockOffset int64
	err         error
}

// openMatroskaPacketTracks lists enabled matching audio tracks in preference
// order. The caller shares the packet scan budget across opening attempts.
func openMatroskaPacketTracks(ctx context.Context, stream *io.SectionReader, codecs ...string) (*matroskaPacketInput, []matroskaPacketTrack, error) {
	input := &matroskaPacketInput{
		SectionReader: io.NewSectionReader(stream, 0, stream.Size()),
		ctx:           ctx,
	}
	input.resetBudget()
	tracks, err := readMatroskaPacketTracks(input, codecs)
	if err != nil {
		return nil, nil, err
	}
	input.resetBudget()
	return input, tracks, nil
}

func newMatroskaPacketCursor(input *matroskaPacketInput, track matroskaPacketTrack) (*matroskaPacketCursor, error) {
	if !track.framedPCM() {
		budget := maxMatroskaElements
		if err := track.readMetadata(input, &budget); err != nil {
			return nil, err
		}
	}
	return &matroskaPacketCursor{
		input:   input,
		segment: input.segment,
		pos:     input.firstCluster,
		track:   track,
	}, nil
}

func readMatroskaPacketTracks(input *matroskaPacketInput, codecs []string) ([]matroskaPacketTrack, error) {
	// Inspect only the bounded track tables before scanning blocks.
	segment, cluster, tables, err := findMatroskaTracks(input, input.Size())
	if ctxErr := input.ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	input.segment, input.firstCluster = segment, cluster
	budget := maxMatroskaElements
	return readMatroskaTrackTables(input, tables, codecs, &budget)
}

func readMatroskaTrackTables(
	input io.ReaderAt,
	tables []matroskaElement,
	codecs []string,
	budget *int,
) ([]matroskaPacketTrack, error) {
	// Preserve the original codec group preference, and prefer the
	// default tracks within each group.
	var byPreference [4][]matroskaPacketTrack
	seen := make(map[uint64]bool)
	for _, table := range tables {
		for pos := table.body; pos < table.end; {
			entry, err := readMatroskaTrackElement(input, pos, table.end, budget)
			if err != nil {
				return nil, err
			}
			pos = entry.end
			if entry.id != matroskaTrack {
				continue
			}
			track, isDefault, err := readMatroskaPacketTrack(input, entry, budget, codecs)
			if err != nil {
				return nil, err
			}
			if track.id == 0 || seen[track.id] {
				return nil, fmt.Errorf("invalid or duplicate Matroska TrackNumber %d", track.id)
			}
			seen[track.id] = true
			if track.codecID == "" {
				continue
			}
			preference := 0
			if track.framedPCM() {
				preference = 2
			}
			if !isDefault {
				preference++
			}
			byPreference[preference] = append(byPreference[preference], track)
		}
	}
	tracks := slices.Concat(byPreference[:]...)
	if len(tracks) == 0 {
		return nil, audio.ErrUnsupportedFormat
	}
	return tracks, nil
}

func readMatroskaPacketTrack(input io.ReaderAt, entry matroskaElement, budget *int, codecs []string) (matroskaPacketTrack, bool, error) {
	var track matroskaPacketTrack
	var trackType, delay uint64
	enabled, isDefault, encoded := true, true, false
	seen := make(map[uint64]bool, 7)
	for pos := entry.body; pos < entry.end; {
		field, err := readMatroskaTrackElement(input, pos, entry.end, budget)
		if err != nil {
			return matroskaPacketTrack{}, false, err
		}
		pos = field.end
		switch field.id {
		case matroskaCodecID, matroskaContentEncodings, matroskaTrackNumber, matroskaTrackType, matroskaCodecDelay, matroskaFlagEnabled, matroskaFlagDefault, matroskaCodecPrivate, matroskaAudio:
			if seen[field.id] {
				return matroskaPacketTrack{}, false, fmt.Errorf("duplicate Matroska track field %#x", field.id)
			}
			seen[field.id] = true
		}
		switch field.id {
		case matroskaCodecID:
			var id [64]byte
			if size := field.end - field.body; size <= int64(len(id)) {
				if _, err = input.ReadAt(id[:size], field.body); err != nil {
					return matroskaPacketTrack{}, false, err
				}
				for _, codec := range codecs {
					if value := string(id[:size]); value == codec || codec == matroskaAAC && strings.HasPrefix(value, codec+"/") {
						track.codecID = value
						break
					}
				}
			}
		case matroskaContentEncodings:
			encoded = true
		case matroskaCodecPrivate:
			track.private = field
		case matroskaAudio:
			track.audio = field
		case matroskaTrackNumber, matroskaTrackType, matroskaCodecDelay, matroskaFlagEnabled, matroskaFlagDefault:
			value, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return matroskaPacketTrack{}, false, err
			}
			switch field.id {
			case matroskaTrackNumber:
				track.id = value
			case matroskaTrackType:
				trackType = value
			case matroskaCodecDelay:
				delay = value
			case matroskaFlagEnabled:
				enabled = value == 1
			case matroskaFlagDefault:
				isDefault = value == 1
			}
		}
	}
	if !enabled || trackType != 2 || encoded {
		track.codecID = ""
	}
	if track.codecID != "" {
		if delay > math.MaxInt64 {
			return matroskaPacketTrack{}, false, fmt.Errorf("matroska codec delay exceeds the duration range")
		}
		track.codecDelayNs = int64(delay)
	}
	return track, isDefault, nil
}

// framedPCM reports codecs whose packets identify the stream format.
func (t matroskaPacketTrack) framedPCM() bool {
	switch t.codecID {
	case matroskaAC3, matroskaEAC3, matroskaTrueHD, matroskaDTS:
		return true
	default:
		return false
	}
}

func (t *matroskaPacketTrack) readMetadata(input io.ReaderAt, budget *int) error {
	if size := t.private.end - t.private.body; size > 0 {
		if size > maxMatroskaHeader {
			return errPacketLimit
		}
		t.codecPrivate = make([]byte, size)
		if _, err := input.ReadAt(t.codecPrivate, t.private.body); err != nil {
			return err
		}
	}
	return t.readAudioMetadata(input, budget)
}

func (t *matroskaPacketTrack) readAudioMetadata(input io.ReaderAt, budget *int) error {
	t.rate, t.channels = 8000, 1 // Matroska defaults.
	for pos := t.audio.body; pos < t.audio.end; {
		field, err := readMatroskaTrackElement(input, pos, t.audio.end, budget)
		if err != nil {
			return err
		}
		pos = field.end
		switch field.id {
		case matroskaSamplingFrequency:
			value, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return err
			}
			rate := math.Float64frombits(value)
			if field.end-field.body == 4 {
				rate = float64(math.Float32frombits(uint32(value)))
			} else if field.end-field.body != 8 {
				return audio.ErrUnsupportedFormat
			}
			if !(rate >= 1 && rate <= float64(math.MaxInt32)) || math.Trunc(rate) != rate {
				return audio.ErrUnsupportedFormat
			}
			t.rate = int(rate)
		case matroskaChannels, matroskaBitDepth:
			value, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return err
			}
			if value > math.MaxInt32 {
				return audio.ErrUnsupportedFormat
			}
			if field.id == matroskaChannels {
				t.channels = int(value)
			} else {
				t.bits = int(value)
			}
		}
	}
	return nil
}

func readMatroskaPacketUint(input io.ReaderAt, field matroskaElement) (uint64, error) {
	var data [8]byte
	size := field.end - field.body
	if size > int64(len(data)) {
		return 0, fmt.Errorf("matroska element %#x exceeds the integer width", field.id)
	}
	if size > 0 {
		if _, err := input.ReadAt(data[int64(len(data))-size:], field.body); err != nil {
			return 0, err
		}
	}
	return binary.BigEndian.Uint64(data[:]), nil
}

// NextPacket returns one frame from the selected track. The payload is borrowed
// until the next call. Frames from a lace share blockOffset. Signed discard
// padding appears once per block, on the first frame for leading padding or the
// final frame for trailing padding.
func (c *matroskaPacketCursor) NextPacket() (matroskaPacket, error) {
	c.input.resetBudget()
	return c.nextPacket()
}

// nextPacket spends the current scan budget without resetting it.
func (c *matroskaPacketCursor) nextPacket() (packet matroskaPacket, err error) {
	if c.err != nil {
		return matroskaPacket{}, c.err
	}
	defer func() { c.err = err }()
	if err = c.input.ctx.Err(); err != nil {
		return matroskaPacket{}, err
	}
	if c.lace.next == c.lace.count {
		if err := c.nextBlock(); err != nil {
			if ctxErr := c.input.ctx.Err(); ctxErr != nil {
				return matroskaPacket{}, ctxErr
			}
			return matroskaPacket{}, err
		}
	}
	if err := c.input.ctx.Err(); err != nil {
		return matroskaPacket{}, err
	}
	if c.input.packetLimit > 0 {
		if c.input.packetsRead == c.input.packetLimit {
			return matroskaPacket{}, audio.ErrMatroskaPacketLimit
		}
		c.input.packetsRead++
	}
	lace := &c.lace
	size := lace.sizes[lace.next]
	c.packet = slices.Grow(c.packet[:0], int(size))[:size]
	if _, err := c.input.ReadAt(c.packet, lace.pos); err != nil {
		if ctxErr := c.input.ctx.Err(); ctxErr != nil {
			return matroskaPacket{}, ctxErr
		}
		return matroskaPacket{}, matroskaShortRead(err)
	}
	if err := c.input.ctx.Err(); err != nil {
		return matroskaPacket{}, err
	}
	var padding int64
	if lace.next == 0 && lace.padding < 0 || lace.next == lace.count-1 && lace.padding > 0 {
		padding = lace.padding
	}
	lace.pos += size
	lace.next++
	return matroskaPacket{
		data:             c.packet,
		blockOffset:      c.blockOffset,
		discardPaddingNs: padding,
	}, nil
}

// A block scan can skip arbitrary interleaved media. Bound both bytes read and
// calls to the source so seeking past unrelated packets also consumes a budget.
type matroskaPacketInput struct {
	*io.SectionReader
	ctx          context.Context
	remaining    int64
	calls        int
	segment      matroskaElement
	firstCluster int64

	packetLimit int
	packetsRead int
}

func (r *matroskaPacketInput) resetBudget() {
	r.remaining, r.calls = maxMatroskaRead, maxMatroskaElements*4
}

func (r *matroskaPacketInput) charge(size int) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if int64(size) > r.remaining || r.calls == 0 {
		return errPacketLimit
	}
	r.remaining -= int64(size)
	r.calls--
	return nil
}

func (r *matroskaPacketInput) ReadAt(p []byte, off int64) (int, error) {
	if err := r.charge(len(p)); err != nil {
		return 0, err
	}
	return r.SectionReader.ReadAt(p, off)
}
