package ebml

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
)

// PacketTrack describes a track selected by codec mapping and container flags.
type PacketTrack struct {
	Number                     uint64
	CodecID                    string
	CodecDelayNS               int64
	RateHz, Channels, BitDepth int
	CodecPrivate               []byte
	audio, private             Element
}

// Packet is one borrowed encoded frame and its block position and padding.
type Packet struct {
	Data             []byte
	BlockOffset      int64
	DiscardPaddingNS int64
}

// PacketCursor walks the packets of a single selected audio track.
type PacketCursor struct {
	input       *PacketInput
	segment     Element
	pos         int64
	cluster     Element
	lace        matroskaBlockFrames
	header      [12]byte // Shared by successive element and block prefix reads.
	track       PacketTrack
	packet      []byte
	blockOffset int64
	err         error
}

// OpenPacketTracks lists enabled matching audio tracks in preference
// order. The caller shares the packet scan budget across opening attempts.
func OpenPacketTracks(ctx context.Context, stream *io.SectionReader, codecs ...string) (*PacketInput, []PacketTrack, error) {
	input := &PacketInput{
		SectionReader: stream,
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

// NewPacketCursor starts scanning at the first cluster.
func NewPacketCursor(input *PacketInput, track PacketTrack) (*PacketCursor, error) {
	if !track.framedPCM() {
		budget := MaxElements
		if err := track.ReadMetadata(input, &budget); err != nil {
			return nil, err
		}
	}
	return &PacketCursor{
		input:   input,
		segment: input.segment,
		pos:     input.firstCluster,
		track:   track,
	}, nil
}

func readMatroskaPacketTracks(input *PacketInput, codecs []string) ([]PacketTrack, error) {
	// Inspect only the bounded track tables before scanning blocks.
	segment, cluster, tables, err := findMatroskaTracks(input, input.Size())
	if ctxErr := input.ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	input.segment, input.firstCluster = segment, cluster
	budget := MaxElements
	return readMatroskaTrackTables(input, tables, codecs, &budget)
}

func readMatroskaTrackTables(
	input io.ReaderAt,
	tables []Element,
	codecs []string,
	budget *int,
) ([]PacketTrack, error) {
	// Preserve the original codec group preference, and prefer the
	// default tracks within each group.
	var byPreference [4][]PacketTrack
	seen := make(map[uint64]bool)
	for _, table := range tables {
		for pos := table.body; pos < table.end; {
			entry, err := readMatroskaTrackElement(input, pos, table.end, budget)
			if err != nil {
				return nil, err
			}
			pos = entry.end
			if entry.id != IDTrack {
				continue
			}
			track, isDefault, err := readMatroskaPacketTrack(input, entry, budget, codecs)
			if err != nil {
				return nil, err
			}
			if track.Number == 0 || seen[track.Number] {
				return nil, fmt.Errorf("invalid or duplicate Matroska TrackNumber %d", track.Number)
			}
			seen[track.Number] = true
			if track.CodecID == "" {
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
		return nil, ErrUnsupported
	}
	return tracks, nil
}

func readMatroskaPacketTrack(input io.ReaderAt, entry Element, budget *int, codecs []string) (PacketTrack, bool, error) {
	var track PacketTrack
	var trackType, delay uint64
	enabled, isDefault, encoded := true, true, false
	seen := make(map[uint64]bool, 7)
	for pos := entry.body; pos < entry.end; {
		field, err := readMatroskaTrackElement(input, pos, entry.end, budget)
		if err != nil {
			return PacketTrack{}, false, err
		}
		pos = field.end
		switch field.id {
		case IDCodecID, matroskaContentEncodings, IDTrackNumber, IDTrackType, IDCodecDelay, matroskaFlagEnabled, IDFlagDefault, IDCodecPrivate, IDAudio:
			if seen[field.id] {
				return PacketTrack{}, false, fmt.Errorf("duplicate Matroska track field %#x", field.id)
			}
			seen[field.id] = true
		}
		switch field.id {
		case IDCodecID:
			var id [64]byte
			if size := field.end - field.body; size <= int64(len(id)) {
				if _, err = input.ReadAt(id[:size], field.body); err != nil {
					return PacketTrack{}, false, err
				}
				for _, codec := range codecs {
					if value := string(id[:size]); value == codec || codec == CodecAAC && strings.HasPrefix(value, codec+"/") {
						track.CodecID = value
						break
					}
				}
			}
		case matroskaContentEncodings:
			encoded = true
		case IDCodecPrivate:
			track.private = field
		case IDAudio:
			track.audio = field
		case IDTrackNumber, IDTrackType, IDCodecDelay, matroskaFlagEnabled, IDFlagDefault:
			value, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return PacketTrack{}, false, err
			}
			switch field.id {
			case IDTrackNumber:
				track.Number = value
			case IDTrackType:
				trackType = value
			case IDCodecDelay:
				delay = value
			case matroskaFlagEnabled:
				enabled = value == 1
			case IDFlagDefault:
				isDefault = value == 1
			}
		}
	}
	if !enabled || trackType != 2 || encoded {
		track.CodecID = ""
	}
	if track.CodecID != "" {
		if delay > math.MaxInt64 {
			return PacketTrack{}, false, fmt.Errorf("matroska codec delay exceeds the duration range")
		}
		track.CodecDelayNS = int64(delay)
	}
	return track, isDefault, nil
}

// framedPCM reports codecs whose packets identify the stream format.
func (t PacketTrack) framedPCM() bool {
	switch t.CodecID {
	case CodecAC3, CodecEAC3, CodecTrueHD, CodecDTS:
		return true
	default:
		return false
	}
}

// ReadMetadata reads the audio geometry and codec initialization data.
func (t *PacketTrack) ReadMetadata(input io.ReaderAt, budget *int) error {
	if size := t.private.end - t.private.body; size > 0 {
		if size > MaxHeader {
			return ErrReadLimit
		}
		t.CodecPrivate = make([]byte, size)
		if _, err := input.ReadAt(t.CodecPrivate, t.private.body); err != nil {
			return err
		}
	}
	return t.readAudioMetadata(input, budget)
}

func (t *PacketTrack) readAudioMetadata(input io.ReaderAt, budget *int) error {
	t.RateHz, t.Channels = 8000, 1 // Matroska defaults.
	for pos := t.audio.body; pos < t.audio.end; {
		field, err := readMatroskaTrackElement(input, pos, t.audio.end, budget)
		if err != nil {
			return err
		}
		pos = field.end
		switch field.id {
		case IDSamplingFrequency:
			value, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return err
			}
			rate := math.Float64frombits(value)
			if field.end-field.body == 4 {
				rate = float64(math.Float32frombits(uint32(value)))
			} else if field.end-field.body != 8 {
				return ErrUnsupported
			}
			if !(rate >= 1 && rate <= float64(math.MaxInt32)) || math.Trunc(rate) != rate {
				return ErrUnsupported
			}
			t.RateHz = int(rate)
		case IDChannels, IDBitDepth:
			value, err := readMatroskaPacketUint(input, field)
			if err != nil {
				return err
			}
			if value > math.MaxInt32 {
				return ErrUnsupported
			}
			if field.id == IDChannels {
				t.Channels = int(value)
			} else {
				t.BitDepth = int(value)
			}
		}
	}
	return nil
}

func readMatroskaPacketUint(input io.ReaderAt, field Element) (uint64, error) {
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
func (c *PacketCursor) NextPacket() (Packet, error) {
	c.input.resetBudget()
	return c.InitialPacket()
}

// InitialPacket spends the current scan budget without resetting it.
func (c *PacketCursor) InitialPacket() (packet Packet, err error) {
	if c.err != nil {
		return Packet{}, c.err
	}
	defer func() { c.err = err }()
	if err = c.input.ctx.Err(); err != nil {
		return Packet{}, err
	}
	if c.lace.next == c.lace.count {
		if err := c.nextBlock(); err != nil {
			if ctxErr := c.input.ctx.Err(); ctxErr != nil {
				return Packet{}, ctxErr
			}
			return Packet{}, err
		}
	}
	if c.input.packetLimit > 0 {
		if c.input.packetsRead == c.input.packetLimit {
			if err := c.input.ctx.Err(); err != nil {
				return Packet{}, err
			}
			return Packet{}, ErrPacketCount
		}
		c.input.packetsRead++
	}
	lace := &c.lace
	size := lace.sizes[lace.next]
	c.packet = slices.Grow(c.packet[:0], int(size))[:size]
	if _, err := c.input.ReadAt(c.packet, lace.pos); err != nil {
		if ctxErr := c.input.ctx.Err(); ctxErr != nil {
			return Packet{}, ctxErr
		}
		return Packet{}, shortRead(err)
	}
	if err := c.input.ctx.Err(); err != nil {
		return Packet{}, err
	}
	var padding int64
	if lace.next == 0 && lace.padding < 0 || lace.next == lace.count-1 && lace.padding > 0 {
		padding = lace.padding
	}
	lace.pos += size
	lace.next++
	return Packet{
		Data:             c.packet,
		BlockOffset:      c.blockOffset,
		DiscardPaddingNS: padding,
	}, nil
}

// A block scan can skip arbitrary interleaved media. Bound both bytes read and
// calls to the source so seeking past unrelated packets also consumes a budget.
// PacketInput shares the scan budget and packet count across track cursors.
type PacketInput struct {
	*io.SectionReader
	ctx          context.Context
	remaining    int64
	calls        int
	segment      Element
	firstCluster int64

	packetLimit int
	packetsRead int
}

func (r *PacketInput) resetBudget() {
	r.remaining, r.calls = maxMatroskaRead, MaxElements*4
}

func (r *PacketInput) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > r.remaining || r.calls == 0 {
		return 0, ErrReadLimit
	}
	r.remaining -= int64(len(p))
	r.calls--
	return r.SectionReader.ReadAt(p, off)
}

const (
	CodecAC3    = "A_AC3"
	CodecEAC3   = "A_EAC3"
	CodecTrueHD = "A_TRUEHD"
	CodecDTS    = "A_DTS"
	CodecAAC    = "A_AAC"
	CodecOpus   = "A_OPUS"
	CodecVorbis = "A_VORBIS"
)

// OpenAudioTracks lists playable audio mappings in selection order.
func OpenAudioTracks(ctx context.Context, input *io.SectionReader) (*PacketInput, []PacketTrack, error) {
	return OpenPacketTracks(ctx, input, AudioCodecs()...)
}

// AudioCodecs lists the supported Matroska audio mappings.
func AudioCodecs() []string {
	return []string{
		CodecFLAC, CodecPCMLittle, CodecPCMBig, CodecPCMFloat, CodecAAC, CodecOpus, CodecVorbis,
		CodecAC3, CodecEAC3, CodecTrueHD, CodecDTS,
	}
}

const (
	CodecFLAC      = "A_FLAC"
	CodecPCMLittle = "A_PCM/INT/LIT"
	CodecPCMBig    = "A_PCM/INT/BIG"
	CodecPCMFloat  = "A_PCM/FLOAT/IEEE"
)

// Track returns the selected track and its decoded container parameters.
func (c *PacketCursor) Track() PacketTrack { return c.track }

// SetPacketLimit sets the maximum number of selected packets across all cursors.
func (r *PacketInput) SetPacketLimit(limit int) { r.packetLimit = limit }
