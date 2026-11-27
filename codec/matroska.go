package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"io"

	waxaudio "github.com/colespringer/waxflow/audio"
	waxcodec "github.com/colespringer/waxflow/codec"
	"github.com/colespringer/waxflow/codec/aac"
	"github.com/colespringer/waxflow/codec/flac"
	"github.com/colespringer/waxflow/codec/opus"
	"github.com/colespringer/waxflow/codec/pcm"
	"github.com/colespringer/waxflow/container"
	"github.com/colespringer/waxflow/container/mka"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	maxMatroskaRead   = 16 << 20
	maxMatroskaPacket = 1 << 20
)

// A packet read can traverse unrelated tracks. Bound the number of bytes read
// before the demuxer returns, including its initial metadata probe.
type matroskaInput struct {
	io.ReaderAt
	prefix    []byte
	remaining int64
}

func (r *matroskaInput) ReadAt(data []byte, offset int64) (int, error) {
	if int64(len(data)) > r.remaining {
		return 0, errors.New("matroska decoder read limit exceeded")
	}
	var cached int
	if offset < int64(len(r.prefix)) {
		cached = copy(data, r.prefix[offset:])
		data, offset = data[cached:], offset+int64(cached)
	}
	if len(data) == 0 {
		return cached, nil
	}
	n, err := r.ReaderAt.ReadAt(data, offset)
	r.remaining -= int64(n)
	return cached + n, err
}

type matroskaDecoder struct {
	ctx          context.Context
	input        *matroskaInput
	demuxer      *mka.Demuxer
	decoder      waxcodec.Decoder
	float64PCM   *planarPCM
	format       PCMFormat
	skip         int64
	count        int64
	countKnown   bool
	packets      int
	packet       container.Packet
	packetFrames int64
	block        Block
	drained      bool
	closed       bool
}

func openMatroska(ctx context.Context, stream *io.SectionReader) (*matroskaDecoder, error) {
	prefix, err := inspectMatroskaHeader(stream)
	if err != nil {
		return nil, err
	}
	input := &matroskaInput{ReaderAt: stream, prefix: prefix, remaining: maxMatroskaRead}
	demuxer, err := mka.NewDemuxer(io.NewSectionReader(input, 0, stream.Size()), &container.DemuxerOptions{Strict: true})
	if err != nil {
		return nil, err
	}
	tracks := demuxer.Tracks()
	if len(tracks) == 0 {
		return nil, ErrUnsupportedFormat
	}
	track := tracks[0]
	f := track.Fmt
	// A demuxed delay is used as a slice offset. Reject overflow before
	// converting it to a block-relative frame index.
	if track.Delay < 0 {
		return nil, errors.New("matroska codec delay exceeds the frame range")
	}
	kind := pcmformat.SignedPCM
	if f.Type == waxaudio.Float {
		kind = pcmformat.FloatPCM
	}
	// A Matroska track that only specifies its channel count uses the
	// demuxer's conventional layout. Publish a single channel as mono.
	mask := uint32(f.Layout)
	if f.Channels == 1 && f.Layout == waxaudio.FrontCenter {
		mask = 0
	}
	d := &matroskaDecoder{
		ctx: ctx, input: input, demuxer: demuxer, skip: track.Delay,
		format: PCMFormat{
			RateHz: f.Rate, Layout: codecpcm.Layout(f.Channels, mask),
			Encoding: pcmformat.Encoding{Kind: kind, Bits: f.BitDepth},
		},
		count: track.Samples, countKnown: track.SamplesExact && track.Samples >= 0,
	}
	if track.Codec == waxcodec.PCM {
		config, err := pcm.ParseConfig(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		if config.Encoding == pcm.Float && config.Bits == 64 {
			d.format.Encoding.Bits = 64
			var order binary.ByteOrder = binary.LittleEndian
			if config.BigEndian {
				order = binary.BigEndian
			}
			// WaxFlow's Float64 PCM path narrows to float32. Unpack these
			// packets directly so a block cursor retains every input bit.
			d.float64PCM = &planarPCM{channels: f.Channels, order: order, encoding: d.format.Encoding}
			return d, nil
		}
	}
	d.decoder, err = newMatroskaPacketDecoder(track)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (d *matroskaDecoder) PCMFormat() PCMFormat { return d.format.Clone() }

func (d *matroskaDecoder) FrameCount() (int64, bool) { return d.count, d.countKnown }

func (d *matroskaDecoder) Close() error {
	if !d.closed {
		if releaser, ok := d.decoder.(waxcodec.Releaser); ok {
			releaser.Release()
		}
		d.closed = true
	}
	return nil
}

func (d *matroskaDecoder) NextBlock() (Block, error) {
	if d.closed {
		return Block{}, io.ErrClosedPipe
	}
	d.clearBlock()
	for {
		if err := d.ctx.Err(); err != nil {
			return Block{}, err
		}
		if d.drained {
			return Block{}, io.EOF
		}
		if d.packets == maxPackets {
			return Block{}, errPacketLimit
		}
		d.input.remaining = maxMatroskaRead
		err := d.demuxer.ReadPacket(&d.packet)
		d.packetFrames = -1
		switch {
		case err == io.EOF:
			d.drained = true
			if d.decoder != nil {
				if err := d.decoder.Drain(d.consume); err != nil {
					return Block{}, err
				}
			}
		case err != nil:
			return Block{}, err
		default:
			d.packets++
			if len(d.packet.Data) > maxMatroskaPacket {
				return Block{}, errPacketLimit
			}
			if d.packet.Padding > 0 {
				d.packetFrames = max(0, d.packet.Dur-d.packet.Padding)
			}
			if d.float64PCM != nil {
				block, err := d.readFloat64()
				if err != nil || block.Frames() != 0 {
					return block, err
				}
			} else if err := d.decoder.Decode(d.packet.Data, d.consume); err != nil {
				return Block{}, err
			}
		}
		if d.block.Frames() != 0 {
			return d.block, nil
		}
	}
}

func (d *matroskaDecoder) readFloat64() (Block, error) {
	stride := d.float64PCM.frameBytes()
	if len(d.packet.Data)%stride != 0 {
		return Block{}, io.ErrUnexpectedEOF
	}
	start, end := d.presentationWindow(len(d.packet.Data) / stride)
	return d.float64PCM.unpack(d.packet.Data[start*stride : end*stride]), d.ctx.Err()
}

func (d *matroskaDecoder) presentationWindow(n int) (start, end int) {
	frames := int64(n)
	if d.packetFrames >= 0 {
		frames = min(frames, d.packetFrames)
		d.packetFrames -= frames
	}
	first := min(d.skip, frames)
	d.skip -= first
	return int(first), int(frames)
}

func (d *matroskaDecoder) consume(pcm *waxaudio.Buffer) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	f := d.format
	if pcm.Fmt.Rate != f.RateHz || pcm.Fmt.Channels != len(f.Layout) || pcm.Fmt.BitDepth != f.Encoding.Bits ||
		(pcm.Fmt.Type == waxaudio.Float) != (f.Encoding.Kind == pcmformat.FloatPCM) {
		return errors.New("matroska audio format changed")
	}
	start, end := d.presentationWindow(pcm.N)
	if start == end {
		return nil
	}
	channels := len(f.Layout)
	// A packet may emit several chunks backed by the same codec buffer.
	// Copy them into decoder-owned planes before the next emit reuses it.
	if pcm.Fmt.Type == waxaudio.Float {
		if d.block.Float32 == nil {
			d.block.Float32 = make([][]float32, channels)
		}
		for ch := range channels {
			d.block.Float32[ch] = append(d.block.Float32[ch], pcm.ChanF(ch)[start:end]...)
		}
	} else {
		if d.block.Int32 == nil {
			d.block.Int32 = make([][]int32, channels)
		}
		for ch := range channels {
			d.block.Int32[ch] = append(d.block.Int32[ch], pcm.ChanI(ch)[start:end]...)
		}
	}
	return nil
}

func (d *matroskaDecoder) clearBlock() {
	for ch := range d.block.Int32 {
		d.block.Int32[ch] = d.block.Int32[ch][:0]
	}
	for ch := range d.block.Float32 {
		d.block.Float32[ch] = d.block.Float32[ch][:0]
	}
}

func newMatroskaPacketDecoder(track container.Track) (waxcodec.Decoder, error) {
	switch track.Codec {
	case waxcodec.AACLC, waxcodec.HEAAC:
		config, err := aac.ParseASC(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		if config.Channels == 0 {
			config.Channels = track.Fmt.Channels
		}
		return aac.NewDecoder(config, track.Fmt)
	case waxcodec.FLAC:
		info, err := flac.ParseStreamInfo(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		return flac.NewDecoder(info, track.Fmt)
	case waxcodec.PCM:
		config, err := pcm.ParseConfig(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		return pcm.NewDecoder(config, track.Fmt)
	case waxcodec.Opus:
		config, err := opus.ParseOpusHead(track.CodecConfig)
		if err != nil {
			return nil, err
		}
		return opus.NewDecoder(config, track.Fmt)
	default:
		return nil, ErrUnsupportedFormat
	}
}
