package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/gravity-zero/mkvgo/mkv"
	"github.com/gravity-zero/mkvgo/mkv/reader"
)

const matroskaFlagEnabled = 0xB9

type matroskaPacketTrack struct {
	id           uint64
	codecID      string
	codecDelayNs int64
}

type matroskaPacket struct {
	data             []byte
	blockOffset      int64
	discardPaddingNs int64
}

type matroskaPacketCursor struct {
	input       *matroskaPacketInput
	blocks      *reader.BlockReader
	track       matroskaPacketTrack
	packet      []byte
	blockOffset int64
	packets     int
	err         error
}

// openMatroskaPackets selects the first enabled default audio track with a
// supported CodecID, falling back to the first enabled matching track.
func openMatroskaPackets(ctx context.Context, stream *io.SectionReader, codecs ...string) (*matroskaPacketCursor, error) {
	input := &matroskaPacketInput{SectionReader: io.NewSectionReader(stream, 0, stream.Size()), ctx: ctx}
	input.resetBudget()
	track, err := selectMatroskaPacketTrack(input, codecs)
	if err != nil {
		return nil, err
	}
	blocks, err := reader.NewBlockReader(input, 0)
	if err != nil {
		return nil, err
	}
	blocks.KeepTracks(track.id)
	// Header-only mode also parses lacing without allocating the complete
	// block. Read a selected frame directly once its length is checked.
	blocks.SetHeaderOnly(true)
	blocks.SetSparse(true)
	blocks.SetDamageScan(1)
	return &matroskaPacketCursor{input: input, blocks: blocks, track: track, blockOffset: -1}, nil
}

func selectMatroskaPacketTrack(input *matroskaPacketInput, codecs []string) (matroskaPacketTrack, error) {
	// Inspect only the bounded track headers. General metadata readers can
	// inflate CodecPrivate or read unrelated metadata before returning Tracks.
	_, tables, err := findMatroskaTracks(input, input.Size())
	if err != nil {
		if input.ctx.Err() != nil {
			return matroskaPacketTrack{}, input.ctx.Err()
		}
		return matroskaPacketTrack{}, err
	}
	budget := maxMatroskaElements
	var selected matroskaPacketTrack
	selectedDefault := false
	seen := make(map[uint64]bool)
	for _, table := range tables {
		for pos := table.body; pos < table.end; {
			entry, err := readMatroskaTrackElement(input, pos, table.end, &budget)
			if err != nil {
				return matroskaPacketTrack{}, err
			}
			pos = entry.end
			if entry.id != matroskaTrack {
				continue
			}
			track, isDefault, err := readMatroskaPacketTrack(input, entry, &budget, codecs)
			if err != nil {
				return matroskaPacketTrack{}, err
			}
			if track.id == 0 || seen[track.id] {
				return matroskaPacketTrack{}, fmt.Errorf("invalid or duplicate Matroska TrackNumber %d", track.id)
			}
			seen[track.id] = true
			if track.codecID != "" && (selected.id == 0 || isDefault && !selectedDefault) {
				selected, selectedDefault = track, isDefault
			}
		}
	}
	if selected.id == 0 {
		return matroskaPacketTrack{}, ErrUnsupportedFormat
	}
	return selected, nil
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
		case matroskaCodecID, mkv.IDContentEncodings, mkv.IDTrackNumber, mkv.IDTrackType, mkv.IDCodecDelay, matroskaFlagEnabled, mkv.IDFlagDefault:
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
					if string(id[:size]) == codec {
						track.codecID = codec
						break
					}
				}
			}
		case mkv.IDContentEncodings:
			encoded = true
		case mkv.IDTrackNumber, mkv.IDTrackType, mkv.IDCodecDelay, matroskaFlagEnabled, mkv.IDFlagDefault:
			value, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return matroskaPacketTrack{}, false, err
			}
			switch field.id {
			case mkv.IDTrackNumber:
				track.id = value
			case mkv.IDTrackType:
				trackType = value
			case mkv.IDCodecDelay:
				delay = value
			case matroskaFlagEnabled:
				enabled = value == 1
			case mkv.IDFlagDefault:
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
func (c *matroskaPacketCursor) NextPacket() (packet matroskaPacket, err error) {
	if c.err != nil {
		return matroskaPacket{}, c.err
	}
	defer func() { c.err = err }()
	if err = c.input.ctx.Err(); err != nil {
		return matroskaPacket{}, err
	}
	if c.packets == maxPackets {
		return matroskaPacket{}, errPacketLimit
	}
	c.input.resetBudget()
	block, err := c.blocks.Next()
	if ctxErr := c.input.ctx.Err(); ctxErr != nil {
		return matroskaPacket{}, ctxErr
	}
	if c.input.exhausted {
		return matroskaPacket{}, errPacketLimit
	}
	if c.blocks.StoppedShort() || err != io.EOF && errors.Is(err, io.EOF) {
		return matroskaPacket{}, io.ErrUnexpectedEOF
	}
	if err != nil {
		return matroskaPacket{}, err
	}
	if block.Size > maxMatroskaPacket {
		return matroskaPacket{}, errPacketLimit
	}
	if block.Size <= 0 || block.DataOffset < 0 || block.DataOffset > c.input.Size()-block.Size {
		return matroskaPacket{}, io.ErrUnexpectedEOF
	}
	offset := c.blocks.Pos().Off
	padding := block.DiscardPaddingNs
	if block.Laced {
		// mkvgo attaches either sign to the last frame. Read the signed
		// BlockGroup metadata upon entering the lace to put leading padding
		// on the first frame, while returning trailing padding only once.
		padding = max(0, padding)
		if offset != c.blockOffset {
			padding, err = matroskaLeadingLacePadding(c.input, offset)
			if err != nil {
				return matroskaPacket{}, err
			}
		}
	}
	c.packet = slices.Grow(c.packet[:0], int(block.Size))[:block.Size]
	if _, err := c.input.ReadAt(c.packet, block.DataOffset); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return matroskaPacket{}, err
	}
	if err := c.input.ctx.Err(); err != nil {
		return matroskaPacket{}, err
	}
	c.packets++
	c.blockOffset = offset
	return matroskaPacket{data: c.packet, blockOffset: offset, discardPaddingNs: padding}, nil
}

func matroskaLeadingLacePadding(input *matroskaPacketInput, offset int64) (int64, error) {
	group, err := readMatroskaElement(input, offset, input.Size())
	if err != nil || group.id != mkv.IDBlockGroup {
		return 0, err
	}
	budget := maxMatroskaElements
	for pos := group.body; pos < group.end; {
		field, err := readMatroskaTrackElement(input, pos, group.end, &budget)
		if err != nil {
			return 0, err
		}
		pos = field.end
		if field.id == mkv.IDDiscardPadding {
			raw, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return 0, err
			}
			shift := 64 - 8*(field.end-field.body)
			return min(0, int64(raw<<shift)>>shift), nil
		}
	}
	return 0, nil
}

// A block scan can skip arbitrary interleaved media. Bound both bytes read and
// calls to the source so seeking past unrelated packets also consumes a budget.
type matroskaPacketInput struct {
	*io.SectionReader
	ctx       context.Context
	remaining int64
	calls     int
	exhausted bool
}

func (r *matroskaPacketInput) resetBudget() {
	r.remaining, r.calls = maxMatroskaRead, maxMatroskaElements*4
}

func (r *matroskaPacketInput) charge(size int) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if int64(size) > r.remaining || r.calls == 0 {
		r.exhausted = true
		return errPacketLimit
	}
	r.remaining -= int64(size)
	r.calls--
	return nil
}

func (r *matroskaPacketInput) Read(p []byte) (int, error) {
	if err := r.charge(len(p)); err != nil {
		return 0, err
	}
	return r.SectionReader.Read(p)
}

func (r *matroskaPacketInput) ReadAt(p []byte, off int64) (int, error) {
	if err := r.charge(len(p)); err != nil {
		return 0, err
	}
	return r.SectionReader.ReadAt(p, off)
}

func (r *matroskaPacketInput) Seek(off int64, whence int) (int64, error) {
	if err := r.charge(0); err != nil {
		return 0, err
	}
	return r.SectionReader.Seek(off, whence)
}
