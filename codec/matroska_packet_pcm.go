package codec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/internal/truehd"
)

const (
	matroskaAC3    = "A_AC3"
	matroskaEAC3   = "A_EAC3"
	matroskaTrueHD = "A_TRUEHD"
	matroskaDTS    = "A_DTS"
	matroskaAAC    = "A_AAC"
	matroskaOpus   = "A_OPUS"
)

func matroskaAudioTracks(ctx context.Context, input *io.SectionReader) (*matroskaPacketInput, []matroskaPacketTrack, error) {
	return openMatroskaPacketTracks(ctx, input,
		matroskaFLAC, matroskaPCMLittle, matroskaPCMBig, matroskaPCMFloat, matroskaAAC, matroskaOpus,
		matroskaAC3, matroskaEAC3, matroskaTrueHD, matroskaDTS)
}

func openMatroskaAudio(ctx context.Context, input *io.SectionReader) (nativeBlockDecoder, error) {
	packetInput, tracks, err := matroskaAudioTracks(ctx, input)
	if err != nil {
		return nil, err
	}
	var firstCodecErr error
	for _, track := range tracks {
		packets, err := newMatroskaPacketCursor(packetInput, track)
		if err != nil {
			return nil, err
		}
		packet, err := packets.nextPacket()
		if err == io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		if err != nil {
			return nil, err
		}
		decoder, err := openMatroskaPacketPCM(ctx, packets, packet)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err == nil {
			return decoder, nil
		}
		if firstCodecErr == nil {
			firstCodecErr = err
		}
	}
	return nil, firstCodecErr
}

// openMatroskaPacketPCM primes a decoder from a packet already read from the
// container. Its errors describe the packet's codec data.
func openMatroskaPacketPCM(ctx context.Context, packets *matroskaPacketCursor, packet matroskaPacket) (*matroskaPacketPCM, error) {
	d, err := newMatroskaNativeDecoder(packets.track, packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	first, err := decodePacket(d, packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	format := d.PCMFormat()
	skip := durationSamples(time.Duration(packets.track.codecDelayNs), format.RateHz)
	if d, ok := d.(*opus.Decoder); ok && packets.track.codecDelayNs == 0 {
		skip = d.PreSkip()
	}
	return &matroskaPacketPCM{
		ctx:          ctx,
		packets:      packets,
		decoder:      d,
		format:       format,
		first:        first,
		firstPadding: packet.discardPaddingNs,
		skip:         skip,
	}, nil
}

func newMatroskaNativeDecoder(track matroskaPacketTrack, firstPacket []byte) (packetPCMDecoder, error) {
	switch {
	case track.codecID == matroskaTrueHD:
		// Each Matroska packet is one TrueHD access unit.
		return new(truehd.Decoder), nil
	case track.codecID == matroskaDTS:
		return dts.NewDecoder(firstPacket)
	case track.codecID == matroskaAC3 || track.codecID == matroskaEAC3:
		return dolby.NewDecoder(firstPacket, track.codecID == matroskaEAC3)
	case track.codecID == matroskaOpus:
		return opus.NewDecoder(track.codecPrivate)
	case track.codecID == matroskaAAC || strings.HasPrefix(track.codecID, matroskaAAC+"/"):
		return newMatroskaAACDecoder(track)
	default:
		return newMatroskaLosslessDecoder(track)
	}
}

type packetPCMDecoder interface {
	PCMFormat() audio.Format
}

type matroskaPacketPCM struct {
	ctx          context.Context
	packets      *matroskaPacketCursor
	decoder      packetPCMDecoder
	format       audio.Format
	first        any
	firstPadding int64
	skip         int64
	closed       bool
}

func decodePacket(d packetPCMDecoder, packet []byte) (any, error) {
	switch d := d.(type) {
	case interface {
		Decode([]byte) (audio.Block[int32], error)
	}:
		return d.Decode(packet)
	case interface {
		Decode([]byte) (audio.Block[float32], error)
	}:
		return d.Decode(packet)
	case interface{ Decode([]byte) (any, error) }:
		return d.Decode(packet)
	default:
		return nil, audio.ErrUnsupportedFormat
	}
}

func (d *matroskaPacketPCM) PCMFormat() audio.Format { return d.format.Clone() }

func (d *matroskaPacketPCM) Close() error {
	d.closed = true
	d.first = nil
	return nil
}

func (d *matroskaPacketPCM) NextBlock() (any, error) {
	if d.closed {
		return nil, io.ErrClosedPipe
	}
	for {
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		block, padding, err := d.readBlock()
		if err != nil {
			return nil, err
		}
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		block, err = d.trim(block, padding)
		if err != nil || blockFrames(block) > 0 {
			return block, err
		}
	}
}

func (d *matroskaPacketPCM) readBlock() (any, int64, error) {
	if blockFrames(d.first) != 0 {
		block := d.first
		d.first = nil
		return block, d.firstPadding, nil
	}
	packet, err := d.packets.NextPacket()
	if err != nil {
		return nil, 0, err
	}
	block, err := decodePacket(d.decoder, packet.data)
	return block, packet.discardPaddingNs, classifyPacketPCMError(err)
}

func (d *matroskaPacketPCM) trim(block any, discardNS int64) (any, error) {
	if discardNS == math.MinInt64 {
		return nil, errors.New("matroska discard padding exceeds the frame range")
	}
	duration := time.Duration(max(discardNS, -discardNS))
	padding := durationSamples(duration, d.format.RateHz)
	frames := int64(blockFrames(block))
	if padding > frames {
		return nil, errors.New("matroska discard padding exceeds the packet duration")
	}
	var start int64
	end := frames
	if discardNS < 0 {
		start = padding
	} else {
		end -= padding
	}
	skip := min(d.skip, end-start)
	d.skip -= skip
	start += skip
	if start == end {
		return nil, nil
	}
	if start == 0 && end == frames {
		return block, nil
	}
	switch block := block.(type) {
	case audio.Block[int32]:
		trimPacketPlanes(block, start, end)
	case audio.Block[float32]:
		trimPacketPlanes(block, start, end)
	case audio.Block[float64]:
		trimPacketPlanes(block, start, end)
	}
	return block, nil
}

func trimPacketPlanes[T audio.Sample](block audio.Block[T], start, end int64) {
	for ch, samples := range block {
		block[ch] = samples[start:end:end]
	}
}

func classifyPacketPCMError(err error) error {
	if errors.Is(err, dolby.ErrUnsupported) || errors.Is(err, truehd.ErrUnsupported) || errors.Is(err, dts.ErrUnsupported) || errors.Is(err, opus.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}
