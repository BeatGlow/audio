package codec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/BeatGlow/audio/internal/dolby"
)

const (
	matroskaAC3  = "A_AC3"
	matroskaEAC3 = "A_EAC3"
)

func openMatroskaAudio(ctx context.Context, input *io.SectionReader) (BlockDecoder, error) {
	decoder, err := openMatroska(ctx, input)
	if err == nil {
		return decoder, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	packets, packetErr := openMatroskaPackets(ctx, input, matroskaAC3, matroskaEAC3)
	if errors.Is(packetErr, ErrUnsupportedFormat) {
		return nil, err
	}
	if packetErr != nil {
		return nil, errors.Join(err, packetErr)
	}
	packet, err := packets.NextPacket()
	if err == io.EOF {
		return nil, io.ErrUnexpectedEOF
	}
	if err != nil {
		return nil, err
	}
	d, err := dolby.NewDecoder(packet.data, packets.track.codecID == matroskaEAC3)
	if err != nil {
		return nil, classifyDolbyError(err)
	}
	format := d.PCMFormat()
	return &matroskaDolby{ctx: ctx, packets: packets, decoder: d, rate: format.RateHz,
		first: &packet, skip: durationSamples(time.Duration(packets.track.codecDelayNs), format.RateHz)}, nil
}

type matroskaDolby struct {
	ctx     context.Context
	packets *matroskaPacketCursor
	decoder *dolby.Decoder
	first   *matroskaPacket
	rate    int
	skip    int64
	planes  [8][]float32
	closed  bool
}

func (d *matroskaDolby) PCMFormat() PCMFormat { return d.decoder.PCMFormat() }

func (d *matroskaDolby) Close() error {
	d.closed = true
	d.first = nil
	return nil
}

func (d *matroskaDolby) NextBlock() (Block, error) {
	if d.closed {
		return Block{}, io.ErrClosedPipe
	}
	for {
		if err := d.ctx.Err(); err != nil {
			return Block{}, err
		}
		packet, err := d.readPacket()
		if err != nil {
			return Block{}, err
		}
		block, err := d.decoder.Decode(packet.data)
		if err != nil {
			return Block{}, classifyDolbyError(err)
		}
		if err := d.ctx.Err(); err != nil {
			return Block{}, err
		}
		block, err = d.trim(block, packet.discardPaddingNs)
		if err != nil || block.Frames() > 0 {
			return block, err
		}
	}
}

func (d *matroskaDolby) readPacket() (matroskaPacket, error) {
	if d.first != nil {
		packet := *d.first
		d.first = nil
		return packet, nil
	}
	return d.packets.NextPacket()
}

func (d *matroskaDolby) trim(block Block, discardNS int64) (Block, error) {
	if discardNS == math.MinInt64 {
		return Block{}, errors.New("matroska discard padding exceeds the frame range")
	}
	duration := time.Duration(max(discardNS, -discardNS))
	padding := durationSamples(duration, d.rate)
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
	planes := d.planes[:len(block.Float32)]
	for ch, samples := range block.Float32 {
		planes[ch] = samples[start:end:end]
	}
	return Block{Float32: planes}, nil
}

func classifyDolbyError(err error) error {
	if errors.Is(err, dolby.ErrUnsupported) {
		return fmt.Errorf("%w: %w", ErrUnsupportedFormat, err)
	}
	return err
}
