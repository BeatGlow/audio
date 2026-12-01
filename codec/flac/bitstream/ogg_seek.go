package bitstream

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ogg"
)

// WithOggSeeking attaches a seek index to a decoder after reading its headers.
func (d *OggDecoder) WithOggSeeking(file *io.SectionReader) *SeekableOggDecoder {
	return &SeekableOggDecoder{OggDecoder: d, index: ogg.NewSeekIndex(file, d.packets)}
}

// SeekableOggDecoder adds frame seeking to the Ogg stream.
type SeekableOggDecoder struct {
	*OggDecoder
	index   *ogg.SeekIndex
	pending audio.Buffer[int32]
}

func (d *SeekableOggDecoder) loadIndex() error {
	return d.index.Load(d.ctx, func(packets *ogg.Reader) (int64, error) {
		decoder, err := NewPacketDecoder(d.info)
		if err != nil {
			return 0, err
		}
		var frames int64
		for {
			if err := d.ctx.Err(); err != nil {
				return 0, err
			}
			packet, err := packets.Next()
			if err != nil {
				return 0, err
			}
			if len(packet.Data) != 0 || !packet.StreamEnd {
				block, err := decoder.Decode(packet.Data)
				if err != nil {
					return 0, err
				}
				frames += int64(block.Frames())
			}
			if packet.PageEnd {
				if packet.Granule < frames {
					return 0, fmt.Errorf("invalid initial Ogg FLAC granule")
				}
				return packet.Granule - frames, nil
			}
		}
	})
}

func (d *SeekableOggDecoder) FrameCount() (int64, bool) {
	if err := d.loadIndex(); err != nil {
		return d.OggDecoder.FrameCount()
	}
	return d.index.EndGranule() - d.index.StartGranule(), true
}

func (d *SeekableOggDecoder) SeekFrame(frame int64) error {
	if d.terminal == io.ErrClosedPipe {
		return d.terminal
	}
	if err := d.loadIndex(); err != nil {
		return err
	}
	count := d.index.EndGranule() - d.index.StartGranule()
	if frame < 0 || frame > count {
		return fmt.Errorf("invalid Ogg FLAC seek frame %d", frame)
	}
	if frame == count {
		d.pending, d.terminal = nil, io.EOF
		return nil
	}
	target := d.index.StartGranule() + frame
	packets, granule := d.index.ReaderAt(target)
	decoder, err := NewPacketDecoder(d.info)
	if err != nil {
		return err
	}
	next := *d.OggDecoder
	next.packets, next.terminal = packets, nil
	next.PacketDecoder = decoder
	next.read, next.total = uint64(granule-d.index.StartGranule()), uint64(count)
	for skip := target - granule; ; {
		block, err := next.NextBlock()
		if err != nil {
			return oggRequired(err)
		}
		frames := int64(block.Frames())
		if skip < frames {
			for ch := range block {
				block[ch] = block[ch][skip:frames:frames]
			}
			d.OggDecoder, d.pending = &next, block
			return nil
		}
		skip -= frames
	}
}

func (d *SeekableOggDecoder) NextBlock() (audio.Buffer[int32], error) {
	if d.pending != nil && d.terminal != io.ErrClosedPipe {
		block := d.pending
		d.pending = nil
		return block, nil
	}
	return d.OggDecoder.NextBlock()
}
