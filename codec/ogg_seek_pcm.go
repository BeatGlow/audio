package codec

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/opus"
)

type seekableOggOpus struct {
	*oggOpusDecoder
	index   *ogg.SeekIndex
	pending audio.Buffer[float32]
}

func (d *seekableOggOpus) newDecoder(packets *ogg.Reader) (*oggOpusDecoder, error) {
	decoder, err := opus.NewDecoder(d.head)
	if err != nil {
		return nil, err
	}
	next := *d.oggOpusDecoder
	next.packets, next.terminal = packets, nil
	next.decoder = decoder
	next.pcm = make(audio.Buffer[float32], len(d.pcm))
	next.origin, next.granule, next.started = 0, 0, false
	next.skip = decoder.PreSkip()
	return &next, nil
}

func (d *seekableOggOpus) loadIndex() error {
	return d.index.Load(d.ctx, func(packets *ogg.Reader) (int64, error) {
		first, err := d.newDecoder(packets)
		if err != nil {
			return 0, err
		}
		if err := first.decodePage(); err != nil {
			return 0, err
		}
		return first.origin, nil
	})
}

func (d *seekableOggOpus) FrameCount() (int64, bool) {
	if err := d.loadIndex(); err != nil {
		return 0, false
	}
	return max(0, d.index.EndGranule()-d.index.StartGranule()-d.decoder.PreSkip()), true
}

func (d *seekableOggOpus) SeekFrame(frame int64) error {
	if d.terminal == io.ErrClosedPipe {
		return d.terminal
	}
	if err := d.loadIndex(); err != nil {
		return err
	}
	count := max(0, d.index.EndGranule()-d.index.StartGranule()-d.decoder.PreSkip())
	if frame < 0 || frame > count {
		return fmt.Errorf("invalid Ogg Opus seek frame %d", frame)
	}
	if frame == count {
		d.pending, d.terminal = nil, io.EOF
		return nil
	}
	target := d.index.StartGranule() + d.decoder.PreSkip() + frame
	packets, granule := d.index.ReaderAt(target - opusSeekPreRoll)
	next, err := d.newDecoder(packets)
	if err != nil {
		return err
	}
	next.granule, next.started = granule, true
	next.skip = target - granule
	block, err := next.NextBlock()
	if err != nil {
		return oggRequired(err)
	}
	d.oggOpusDecoder, d.pending = next, block
	return nil
}

func (d *seekableOggOpus) NextBlock() (audio.Buffer[float32], error) {
	if d.pending != nil && d.terminal != io.ErrClosedPipe {
		block := d.pending
		d.pending = nil
		return block, nil
	}
	return d.oggOpusDecoder.NextBlock()
}

type seekableOggFLAC struct {
	*oggFLACDecoder
	index   *ogg.SeekIndex
	pending audio.Buffer[int32]
}

func (d *seekableOggFLAC) loadIndex() error {
	return d.index.Load(d.ctx, func(packets *ogg.Reader) (int64, error) {
		decoder, err := newFLACPacketDecoder(d.info)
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

func (d *seekableOggFLAC) FrameCount() (int64, bool) {
	if err := d.loadIndex(); err != nil {
		return d.oggFLACDecoder.FrameCount()
	}
	return d.index.EndGranule() - d.index.StartGranule(), true
}

func (d *seekableOggFLAC) SeekFrame(frame int64) error {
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
	decoder, err := newFLACPacketDecoder(d.info)
	if err != nil {
		return err
	}
	next := *d.oggFLACDecoder
	next.packets, next.terminal = packets, nil
	next.flacPacketDecoder = decoder
	next.read, next.total = uint64(granule-d.index.StartGranule()), uint64(count)
	for skip := target - granule; ; {
		block, err := next.NextBlock()
		if err != nil {
			return oggRequired(err)
		}
		frames := int64(block.Frames())
		if skip < frames {
			trimPacketPlanes(block, skip, frames)
			d.oggFLACDecoder, d.pending = &next, block
			return nil
		}
		skip -= frames
	}
}

func (d *seekableOggFLAC) NextBlock() (audio.Buffer[int32], error) {
	if d.pending != nil && d.terminal != io.ErrClosedPipe {
		block := d.pending
		d.pending = nil
		return block, nil
	}
	return d.oggFLACDecoder.NextBlock()
}
