// Package decode plays Windows Media Audio streams from ASF.
package decode

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio/codec/wma/asf"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/internal/wma"
)

type wmaPlayback[T audio.Sample] struct {
	decoder  wma.PacketDecoder[T]
	packets  *asf.PacketReader
	pcm      audio.Buffer[T]
	pending  audio.Buffer[T]
	coded    []byte
	terminal error
	frame    int64
}

func (s wmaPlayback[T]) clone() wmaPlayback[T] {
	s.decoder = s.decoder.Clone()
	s.packets = s.packets.Clone()
	s.pcm = make(audio.Buffer[T], len(s.pcm))
	s.pending = slices.Clone(s.pending)
	s.coded = slices.Clone(s.coded)
	return s
}

type wmaSeekHistory[T audio.Sample] struct {
	interval int64
	points   []wmaPlayback[T]
}

type asfWMADecoder[T audio.Sample] struct {
	wmaPlayback[T]
	ctx     context.Context
	source  *io.SectionReader
	info    asf.Header
	open    func([]byte) (wma.PacketDecoder[T], error)
	history *wmaSeekHistory[T]
}

// PCMDecoder supplies native PCM format, metadata, and lifecycle operations for a WMA stream.
type PCMDecoder interface {
	PCMFormat() audio.Format
	MetadataTags() tagdata.Result
	Close() error
}

// Open creates a PCM decoder for a seekable ASF file section.
func Open(ctx context.Context, source *io.SectionReader) (PCMDecoder, error) {
	info, err := asf.ReadHeader(source, source.Size(), true)
	if err != nil {
		return nil, classifyASFError(err)
	}
	if info.StreamNumber == 0 {
		return nil, audio.ErrUnsupportedFormat
	}
	switch binary.LittleEndian.Uint16(info.CodecConfig) {
	case 0x000a:
		return openTypedWMA[float32](ctx, source, info, wma.OpenVoice)
	case 0x0162:
		return openTypedWMA[float32](ctx, source, info, wma.OpenPro)
	case 0x0163:
		return openTypedWMA[int32](ctx, source, info, wma.OpenLossless)
	}
	return openTypedWMA[float32](ctx, source, info, wma.Open)
}

func openTypedWMA[T audio.Sample, D wma.PacketDecoder[T]](
	ctx context.Context,
	source *io.SectionReader,
	info asf.Header,
	open func([]byte) (D, error),
) (*asfWMADecoder[T], error) {
	d := &asfWMADecoder[T]{
		ctx:    ctx,
		source: source,
		info:   info,
		open: func(config []byte) (wma.PacketDecoder[T], error) {
			decoder, err := open(config)
			if err != nil {
				return nil, err
			}
			return decoder, nil
		},
	}
	playback, err := d.start()
	if err != nil {
		return nil, err
	}
	d.wmaPlayback = playback
	d.history = &wmaSeekHistory[T]{interval: int64(d.PCMFormat().RateHz) / 8}
	return d, nil
}

func (d *asfWMADecoder[T]) start() (wmaPlayback[T], error) {
	packets, err := asf.OpenPackets(d.source, d.source.Size(), d.info)
	if err != nil {
		return wmaPlayback[T]{}, classifyASFError(err)
	}
	decoder, err := d.open(d.info.CodecConfig)
	if err != nil {
		return wmaPlayback[T]{}, err
	}
	return wmaPlayback[T]{
		decoder: decoder, packets: packets, pcm: make(audio.Buffer[T], len(decoder.PCMFormat().Layout)),
	}, nil
}

func (d *asfWMADecoder[T]) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *asfWMADecoder[T]) MetadataTags() tagdata.Result { return d.info.Metadata }

func (d *asfWMADecoder[T]) Close() error {
	d.wmaPlayback = wmaPlayback[T]{}
	d.source, d.history = nil, nil
	return nil
}

// SeekFrame uses exact sample positions and commits a new decoder cursor only
// after it reaches the requested frame.
func (d *asfWMADecoder[T]) SeekFrame(frame int64) error {
	if d.decoder == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if frame < 0 {
		return fmt.Errorf("invalid WMA seek frame %d", frame)
	}
	if d.frame == frame && (d.terminal == nil || d.terminal == io.EOF) {
		return nil
	}
	playback, err := d.seekStart(frame)
	if err != nil {
		return err
	}
	next := *d
	next.wmaPlayback = playback
	next.skipCompressed(frame)
	if err := next.discardTo(frame); err != nil {
		return err
	}
	d.wmaPlayback = next.wmaPlayback
	return nil
}

func (d *asfWMADecoder[T]) seekStart(frame int64) (wmaPlayback[T], error) {
	var base wmaPlayback[T]
	for _, point := range d.history.points {
		if point.frame > frame {
			break
		}
		base = point
	}
	if d.terminal == nil && d.frame <= frame && d.frame > base.frame {
		base = d.wmaPlayback
	}
	if base.decoder == nil {
		return d.start()
	}
	return base.clone(), nil
}

func (d *asfWMADecoder[T]) discardTo(frame int64) error {
	for d.frame < frame {
		at := d.frame
		block, err := d.NextBlock()
		if err == io.EOF {
			return fmt.Errorf("WMA seek frame %d is beyond the end", frame)
		}
		if err != nil {
			return err
		}
		if frame < d.frame {
			for ch, samples := range block {
				block[ch] = samples[frame-at : d.frame-at : d.frame-at]
			}
			d.pending = block
			d.frame = frame
			break
		}
	}
	return d.ctx.Err()
}

// A block scanner advances frame counts and framing state without synthesizing
// PCM. A seek still decodes at least one complete frame before its target to
// rebuild the transform overlap. Codecs with other history use checkpoints.
type wmaBlockScanner interface {
	SkipBlock([]byte) (frames int, ok bool)
}

func (d *asfWMADecoder[T]) skipCompressed(target int64) {
	const maxBlocksBetweenPositions = 16
	if d.pending != nil && target-d.frame >= int64(d.pending.Frames()) {
		d.frame += int64(d.pending.Frames())
		d.pending = nil
	}
	if d.pending != nil || target-d.frame < int64(d.PCMFormat().RateHz)/4 {
		return
	}
	if _, ok := d.decoder.(wmaBlockScanner); !ok {
		return
	}
	scan := *d
	scan.wmaPlayback = d.clone()
	counter := scan.decoder.(wmaBlockScanner)
	for blocks := 2; scan.frame < target; blocks = min(2*blocks, maxBlocksBetweenPositions) {
		start := scan.clone()
		for range blocks {
			block, err := scan.nextCodecBlock()
			if err != nil {
				return
			}
			frames, ok := counter.SkipBlock(block)
			if !ok || int64(frames) > target-scan.frame {
				return
			}
			scan.frame += int64(frames)
			if frames != 0 {
				// This group contains a frame we can decode and discard in
				// full before the target, so the overlap will be ready.
				d.wmaPlayback = start
			}
		}
	}
}

func (d *asfWMADecoder[T]) rememberPosition() {
	const maxPoints = 16
	h := d.history
	i, _ := slices.BinarySearchFunc(h.points, d.frame, func(p wmaPlayback[T], f int64) int {
		return cmp.Compare(p.frame, f)
	})
	var previous int64
	if i > 0 {
		previous = h.points[i-1].frame
	}
	if d.frame-previous < h.interval || i < len(h.points) && h.points[i].frame-d.frame < h.interval {
		return
	}
	if len(h.points) == maxPoints {
		// Keep even spacing over the traversed range as playback gets longer.
		for i := range maxPoints / 2 {
			h.points[i] = h.points[2*i+1]
		}
		clear(h.points[maxPoints/2:])
		h.points = h.points[:maxPoints/2]
		h.interval *= 2
		return
	}
	h.points = slices.Insert(h.points, i, d.clone())
}

func (d *asfWMADecoder[T]) NextBlock() (audio.Buffer[T], error) {
	if d.decoder == nil {
		return nil, io.ErrClosedPipe
	}
	if d.pending != nil {
		block := d.pending
		d.pending = nil
		d.frame += int64(block.Frames())
		return block, nil
	}
	for i := range d.pcm {
		d.pcm[i] = d.pcm[i][:0]
	}
	for d.terminal == nil {
		data, err := d.nextCodecBlock()
		switch err {
		case io.EOF:
			d.terminal = io.EOF
			if err := d.decoder.Drain(d.appendPCM); err != nil {
				d.terminal = err
			}
		case nil:
			d.terminal = d.decoder.Decode(data, d.appendPCM)
		default:
			d.terminal = err
		}
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		if d.pcm.Frames() > 0 {
			d.frame += int64(d.pcm.Frames())
			if d.terminal == nil {
				d.rememberPosition()
			}
			return d.pcm, nil
		}
	}
	return nil, d.terminal
}

// ASF audio media objects can carry multiple WAVEFORMATEX blocks (ASF 9.1.2).
// Consume them before advancing the packet reader, which owns their storage.
func (d *asfWMADecoder[T]) nextCodecBlock() ([]byte, error) {
	align := d.packets.CodecBlockBytes()
	if len(d.coded) == 0 {
		object, err := d.packets.Next(d.ctx)
		if err != nil {
			return nil, classifyASFError(err)
		}
		if align == 0 || len(object) == 0 || len(object)%align != 0 {
			return nil, fmt.Errorf("ASF audio object of %d bytes is not aligned to %d", len(object), align)
		}
		d.coded = object
	}
	block := d.coded[:align]
	d.coded = d.coded[align:]
	return block, nil
}

func (d *asfWMADecoder[T]) appendPCM(block audio.Buffer[T]) error {
	const maxPCMPacketFrames = 1 << 18
	if block.Frames() > maxPCMPacketFrames-d.pcm.Frames() {
		return fmt.Errorf("WMA packet exceeds the decoded frame limit")
	}
	for i, plane := range block {
		d.pcm[i] = append(d.pcm[i], plane...)
	}
	return d.ctx.Err()
}

func classifyASFError(err error) error {
	if errors.Is(err, asf.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}
