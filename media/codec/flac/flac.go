package flac

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "flac"

// ConfigSize is the size of Stream.Config, the STREAMINFO body.
const ConfigSize = core.StreamInfoSize

func init() { media.RegisterCodec(Codec{}) }

// Codec decodes and encodes FLAC frames. The zero value is registered.
type Codec struct{}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// readSize is the room of the frame reader. The decoder reads packets in
// place, so the reader's own buffer stays unused.
const readSize = 16

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if s.Codec != ID {
		return nil, fmt.Errorf("flac: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	info, err := core.ParseStreamInfo(s.Config)
	if err != nil {
		return nil, fmt.Errorf("flac: %w", err)
	}
	if info.SampleRate == 0 || info.BitDepth < 4 {
		return nil, fmt.Errorf("flac: %w", core.ErrUnsupported)
	}
	layout := slices.Clone(s.Format.Layout)
	if len(layout) == 0 {
		layout = audio.LayoutFromMask(info.Channels, 0)
	}
	if len(layout) != info.Channels {
		return nil, fmt.Errorf("flac: %w: layout has %d channels, STREAMINFO has %d", audio.ErrFormat, len(layout), info.Channels)
	}
	d := &decoder{
		ctx:    ctx,
		info:   info.StreamInfo,
		layout: layout,
		order:  planeOrder(layout),
		reader: core.NewReaderSize(nil, readSize),
	}
	return d, nil
}

var errTrailing = errors.New("flac: bytes after the frame in the packet")

// planeOrder returns, for each plane of the layout, its plane in the frame,
// or nil when the two orders agree.
func planeOrder(layout audio.Layout) []int {
	file, _, err := core.FileChannelLayout(layout)
	if err != nil || len(file) != len(layout) {
		return nil
	}
	order := make([]int, len(layout))
	identity := true
	for i, label := range layout {
		order[i] = slices.Index(file, label)
		if order[i] != i {
			identity = false
		}
	}
	if identity {
		return nil
	}
	return order
}

type decoder struct {
	ctx    context.Context
	info   core.StreamInfo
	layout audio.Layout
	order  []int
	reader *core.Reader
	frame  core.Frame
	planes [8][]int32
}

func (d *decoder) PCMFormat() audio.Format {
	return audio.Format{
		RateHz:   d.info.SampleRate,
		Layout:   slices.Clone(d.layout),
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: d.info.BitDepth},
	}
}

// Decode decodes one frame and emits it as audio.Buffer[int32].
func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if p.Checked {
		d.reader.ResetChecked(p.Data)
	} else {
		d.reader.ResetBytes(p.Data)
	}
	err := core.Decode(d.reader, d.info, &d.frame)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return fmt.Errorf("flac: %w", err)
	}
	if d.reader.BufferedInput() != 0 {
		return errTrailing
	}
	f := &d.frame
	if len(f.Channels) != d.info.Channels || f.BitsPerSample != d.info.BitDepth || f.SampleRate != d.info.SampleRate {
		return errors.New("flac: frame format disagrees with STREAMINFO")
	}
	if d.order == nil {
		return emit(audio.Buffer[int32](f.Channels))
	}
	for ch, plane := range d.order {
		d.planes[ch] = f.Channels[plane]
	}
	return emit(audio.Buffer[int32](d.planes[:len(d.order)]))
}

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Reset() error                        { return nil }
func (d *decoder) Close() error                        { return nil }
