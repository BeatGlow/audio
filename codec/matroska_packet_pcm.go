package codec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	mp4aac "github.com/Eyevinn/mp4ff/aac"
	"github.com/arabian9ts/aac-go/adts"

	"github.com/BeatGlow/audio/internal/aaclc"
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

func openMatroskaAudio(ctx context.Context, input *io.SectionReader) (BlockDecoder, error) {
	packetInput, tracks, err := openMatroskaPacketTracks(ctx, input,
		matroskaFLAC, matroskaPCMLittle, matroskaPCMBig, matroskaPCMFloat, matroskaAAC, matroskaOpus,
		matroskaAC3, matroskaEAC3, matroskaTrueHD, matroskaDTS)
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
	d, err := newMatroskaNativeDecoder(ctx, packets.track, packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	first, err := d.Decode(packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	format := d.PCMFormat()
	skip := durationSamples(time.Duration(packets.track.codecDelayNs), format.RateHz)
	if d, ok := d.(*opus.Decoder); ok && packets.track.codecDelayNs == 0 {
		skip = d.PreSkip()
	}
	return &matroskaPacketPCM{
		ctx: ctx, packets: packets, decoder: d, format: format,
		first: first, firstPadding: packet.discardPaddingNs,
		skip: skip,
	}, nil
}

func newMatroskaNativeDecoder(ctx context.Context, track matroskaPacketTrack, firstPacket []byte) (packetPCMDecoder, error) {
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
		return newMatroskaAACDecoder(ctx, track.codecPrivate)
	default:
		return newMatroskaLosslessDecoder(track)
	}
}

type matroskaAACDecoder struct {
	aac    *aacDecoder
	header adts.Header
}

func newMatroskaAACDecoder(ctx context.Context, asc []byte) (packetPCMDecoder, error) {
	header, err := aacLCTransportHeader(asc)
	if err != nil {
		return nil, err
	}
	rate := mp4aac.FrequencyTable[header.SamplingFrequencyIndex]
	if header.ChannelConfiguration == aac51Config {
		return aaclc.NewDecoder(rate)
	}
	decoder, err := newAACDecoder(ctx, rate, int(header.ChannelConfiguration))
	if err != nil {
		return nil, err
	}
	return &matroskaAACDecoder{aac: decoder, header: header}, nil
}

func (d *matroskaAACDecoder) PCMFormat() PCMFormat { return d.aac.PCMFormat() }

func (d *matroskaAACDecoder) Decode(packet []byte) (Block, error) {
	if len(packet) == 0 || len(packet) > maxADTSFrame-adts.HeaderSize {
		return Block{}, errPacketLimit
	}
	d.header.FrameLength = len(packet) + adts.HeaderSize
	header, err := adts.Build(d.header)
	if err != nil {
		return Block{}, err
	}
	copy(d.aac.packet[:], header)
	copy(d.aac.packet[adts.HeaderSize:], packet)
	return d.aac.decodeADTS(d.aac.packet[:d.header.FrameLength])
}

type packetPCMDecoder interface {
	PCMFormat() PCMFormat
	Decode([]byte) (Block, error)
}

type matroskaPacketPCM struct {
	ctx          context.Context
	packets      *matroskaPacketCursor
	decoder      packetPCMDecoder
	format       PCMFormat
	first        Block
	firstPadding int64
	skip         int64
	closed       bool
}

func (d *matroskaPacketPCM) PCMFormat() PCMFormat { return d.format.Clone() }

func (d *matroskaPacketPCM) Close() error {
	d.closed = true
	d.first = Block{}
	return nil
}

func (d *matroskaPacketPCM) NextBlock() (Block, error) {
	if d.closed {
		return Block{}, io.ErrClosedPipe
	}
	for {
		if err := d.ctx.Err(); err != nil {
			return Block{}, err
		}
		block, padding, err := d.readBlock()
		if err != nil {
			return Block{}, err
		}
		if err := d.ctx.Err(); err != nil {
			return Block{}, err
		}
		block, err = d.trim(block, padding)
		if err != nil || block.Frames() > 0 {
			return block, err
		}
	}
}

func (d *matroskaPacketPCM) readBlock() (Block, int64, error) {
	if d.first.Frames() != 0 {
		block := d.first
		d.first = Block{}
		return block, d.firstPadding, nil
	}
	packet, err := d.packets.NextPacket()
	if err != nil {
		return Block{}, 0, err
	}
	block, err := d.decoder.Decode(packet.data)
	return block, packet.discardPaddingNs, classifyPacketPCMError(err)
}

func (d *matroskaPacketPCM) trim(block Block, discardNS int64) (Block, error) {
	if discardNS == math.MinInt64 {
		return Block{}, errors.New("matroska discard padding exceeds the frame range")
	}
	duration := time.Duration(max(discardNS, -discardNS))
	padding := durationSamples(duration, d.format.RateHz)
	frames := int64(block.Frames())
	if padding > frames {
		return Block{}, errors.New("matroska discard padding exceeds the packet duration")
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
		return Block{}, nil
	}
	if start == 0 && end == frames {
		return block, nil
	}
	for ch, samples := range block.Int32 {
		block.Int32[ch] = samples[start:end:end]
	}
	for ch, samples := range block.Float32 {
		block.Float32[ch] = samples[start:end:end]
	}
	for ch, samples := range block.Float64 {
		block.Float64[ch] = samples[start:end:end]
	}
	return block, nil
}

func classifyPacketPCMError(err error) error {
	if errors.Is(err, dolby.ErrUnsupported) || errors.Is(err, truehd.ErrUnsupported) || errors.Is(err, dts.ErrUnsupported) || errors.Is(err, opus.ErrUnsupported) {
		return fmt.Errorf("%w: %w", ErrUnsupportedFormat, err)
	}
	return err
}
