package bitstream

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/opus"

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
	pending audio.Buffer[float32]
}

func (d *SeekableOggDecoder) newDecoder(packets *ogg.Reader) (*OggDecoder, error) {
	decoder, err := opus.NewDecoder(d.head)
	if err != nil {
		return nil, err
	}
	next := *d.OggDecoder
	next.packets, next.terminal = packets, nil
	next.decoder = decoder
	next.pcm = make(audio.Buffer[float32], len(d.pcm))
	next.origin, next.granule, next.started = 0, 0, false
	next.skip = decoder.PreSkip()
	return &next, nil
}

func (d *SeekableOggDecoder) loadIndex() error {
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

func (d *SeekableOggDecoder) FrameCount() (int64, bool) {
	if err := d.loadIndex(); err != nil {
		return 0, false
	}
	return max(0, d.index.EndGranule()-d.index.StartGranule()-d.decoder.PreSkip()), true
}

func (d *SeekableOggDecoder) SeekFrame(frame int64) error {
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
	packets, granule := d.index.ReaderAt(target - opus.SeekPreRoll)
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
	d.OggDecoder, d.pending = next, block
	return nil
}

func (d *SeekableOggDecoder) NextBlock() (audio.Buffer[float32], error) {
	if d.pending != nil && d.terminal != io.ErrClosedPipe {
		block := d.pending
		d.pending = nil
		return block, nil
	}
	return d.OggDecoder.NextBlock()
}
