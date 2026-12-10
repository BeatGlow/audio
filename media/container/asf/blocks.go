package asf

import (
	"context"
	"io"
)

// dataHeader is the size of the Data Object's header, which precedes the
// data packets.
const dataHeader = 50

// point is where reading can resume: the data packet where a media object
// started, the number of objects of the stream that started in that packet
// before it, and the block of the object.
type point struct {
	pos    int64 // Samples before the first one a decoder started here emits.
	packet int64
	skip   int
	block  int
}

// blockReader splits the media objects of the stream into codec blocks.
type blockReader struct {
	ctx     context.Context
	packets *packetReader
	align   int
	object  []byte // The rest of the current object, borrowed from packets.
	taken   int    // Blocks of the current object already returned.
	drop    int    // Blocks to skip at the start of the first object.

	at point // Where the block returned last started.
}

// openBlocks opens the packets at a resume point, or at the first packet.
func openBlocks(ctx context.Context, file *io.SectionReader, h header, from point) (*blockReader, error) {
	packets, err := openPacketsAt(file, file.Size(), h, from.packet)
	if err != nil {
		return nil, errorf("%w", err)
	}
	b := &blockReader{ctx: ctx, packets: packets, align: packets.CodecBlockBytes(), drop: from.block}
	for range from.skip {
		if _, err := packets.Next(ctx); err != nil {
			return nil, b.wrap(err)
		}
	}
	return b, nil
}

func (b *blockReader) wrap(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return errorf("%w", err)
}

// next returns the next codec block, borrowed until the next call. An ASF
// audio object can carry several blocks, and the packet reader owns their
// storage, so the rest of an object is kept until it is used.
func (b *blockReader) next() ([]byte, error) {
	if len(b.object) == 0 {
		object, err := b.packets.Next(b.ctx)
		if err != nil {
			if err == io.EOF {
				return nil, io.EOF
			}
			return nil, errorf("%w", err)
		}
		if b.align == 0 || len(object) == 0 || len(object)%b.align != 0 {
			return nil, errorf("audio object of %d bytes is not aligned to %d", len(object), b.align)
		}
		if b.drop*b.align >= len(object) && b.drop != 0 {
			return nil, errorf("resume block %d is outside its object", b.drop)
		}
		b.object, b.taken = object[b.drop*b.align:], b.drop
		b.drop = 0
		b.at.packet, b.at.skip = b.packets.Origin()
	}
	b.at.block = b.taken
	block := b.object[:b.align]
	b.object = b.object[b.align:]
	b.taken++
	return block, nil
}
