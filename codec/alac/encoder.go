package alac

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/Eyevinn/mp4ff/mp4"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac"
	alacmp4 "github.com/BeatGlow/audio/internal/alac/mp4"
)

// MP4 writes a progressive MP4 (M4A) file containing Apple Lossless audio.
// The destination must implement io.WriteSeeker. Input is signed 16-, 20-,
// 24- or 32-bit PCM in one of the standard ALAC layouts, up to eight channels.
type MP4 struct{}

// OpenEncoder opens an ALAC stream with 4096-frame packets.
func (MP4) OpenEncoder(ctx context.Context, out io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
	pcm := cfg.PCMFormat()
	depth, channels := pcm.Encoding.Bits, len(pcm.Layout)
	if pcm.Encoding.Kind != audio.SignedPCM || !alac.ValidDepth(depth) ||
		channels < 1 || channels > 8 || uint64(pcm.RateHz) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: ALAC requires 16-, 20-, 24- or 32-bit signed PCM", audio.ErrFormat)
	}
	order, err := alacPlaneOrder(pcm.Layout)
	if err != nil {
		return nil, err
	}
	if frames, known := cfg.FrameCount(); known && frames > int64(alacmp4.MaxPackets)*alac.FramesPerPacket {
		return nil, fmt.Errorf("%w: ALAC packet limit exceeded", audio.ErrEncodeFrameCount)
	}
	writer, ok := out.(io.WriteSeeker)
	if !ok {
		return nil, audio.ErrEncodeSeekRequired
	}
	metadata, err := encodeMetadata(ctx, cfg.Metadata(), cfg.StrictMetadata())
	if err != nil {
		return nil, err
	}

	start, err := writer.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", audio.ErrEncodeSeekRequired, err)
	}
	ftyp := mp4.NewFtyp("M4A ", 0, []string{"M4A ", "isom", "mp42"})
	var mdat [16]byte
	binary.BigEndian.PutUint32(mdat[:4], 1) // Extended size allows files over 4 GiB.
	copy(mdat[4:8], "mdat")
	if err := ftyp.Encode(writer); err != nil {
		return nil, fmt.Errorf("write MP4 file type: %w", err)
	}
	if _, err := writer.Write(mdat[:]); err != nil {
		return nil, fmt.Errorf("write MP4 media header: %w", err)
	}
	pending := make(audio.Buffer[int32], channels)
	for ch := range pending {
		pending[ch] = make([]int32, alac.FramesPerPacket)
	}
	return &mp4Encoder{
		writer:      writer,
		mdat:        start + int64(ftyp.Size()),
		mdatSize:    uint64(len(mdat)),
		firstPacket: uint32(ftyp.Size() + uint64(len(mdat))),
		depth:       depth,
		rate:        uint32(pcm.RateHz),
		order:       order,
		pending:     pending,
		metadata:    metadata,
	}, nil
}

func alacPlaneOrder(layout audio.Layout) ([]int, error) {
	canonical := alac.PCMLayout(len(layout))
	order := make([]int, len(layout))
	for i, channel := range canonical {
		at := slices.Index(layout, channel)
		if channel == audio.Mono && layout[0] == audio.FrontCenter {
			at = 0
		}
		if at < 0 {
			return nil, fmt.Errorf("%w: ALAC requires channel layout %v, got %v", audio.ErrFormat, canonical, layout)
		}
		order[i] = at
	}
	return order, nil
}

type mp4Encoder struct {
	writer      io.WriteSeeker
	metadata    mp4.Box
	mdat        int64
	mdatSize    uint64
	firstPacket uint32
	depth       int
	rate        uint32
	order       []int
	pending     audio.Buffer[int32]
	buffered    int
	packet      alac.PacketEncoder
	packetSizes []uint32
	largest     uint32
}

func (e *mp4Encoder) WriteFrames(pcm audio.Buffer[int32]) (int, error) {
	written := 0
	for written < pcm.Frames() {
		if len(e.packetSizes) == alacmp4.MaxPackets {
			return written, fmt.Errorf("%w: ALAC packet limit exceeded", audio.ErrEncodeFrameCount)
		}
		count := min(alac.FramesPerPacket-e.buffered, pcm.Frames()-written)
		for ch, input := range e.order {
			copy(e.pending[ch][e.buffered:], pcm[input][written:written+count])
		}
		e.buffered += count
		written += count
		if e.buffered == alac.FramesPerPacket {
			if err := e.flushPacket(); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (e *mp4Encoder) flushPacket() error {
	var planes [8][]int32
	for ch := range e.pending {
		planes[ch] = e.pending[ch][:e.buffered]
	}
	packet := e.packet.Encode(planes[:len(e.pending)], e.depth)
	if _, err := e.writer.Write(packet); err != nil {
		return fmt.Errorf("write ALAC packet %d: %w", len(e.packetSizes), err)
	}
	size := uint32(len(packet))
	e.packetSizes = append(e.packetSizes, size)
	e.largest = max(e.largest, size)
	e.mdatSize += uint64(size)
	e.buffered = 0
	return nil
}

func (e *mp4Encoder) Finish() error {
	tail := e.buffered
	if tail != 0 {
		if err := e.flushPacket(); err != nil {
			return err
		}
	}
	movie, err := e.movie(tail)
	if err != nil {
		return err
	}
	if _, err := e.writer.Seek(e.mdat+8, io.SeekStart); err != nil {
		return fmt.Errorf("seek MP4 media size: %w", err)
	}
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], e.mdatSize)
	if _, err := e.writer.Write(size[:]); err != nil {
		return fmt.Errorf("write MP4 media size: %w", err)
	}
	if _, err := e.writer.Seek(e.mdat+int64(e.mdatSize), io.SeekStart); err != nil {
		return fmt.Errorf("seek MP4 movie: %w", err)
	}
	if err := movie.Encode(e.writer); err != nil {
		return fmt.Errorf("write MP4 movie: %w", err)
	}
	return nil
}

func (e *mp4Encoder) Release() error {
	*e = mp4Encoder{}
	return nil
}

func (e *mp4Encoder) movie(tail int) (*mp4.MoovBox, error) {
	count := uint32(len(e.packetSizes))
	full := count
	if tail != 0 {
		full--
	}
	frames := uint64(full)*alac.FramesPerPacket + uint64(tail)
	movie := mp4.NewMoovBox()
	header := mp4.CreateMvhd()
	header.Timescale, header.Duration = e.rate, frames
	track := mp4.CreateEmptyTrak(1, e.rate, "audio", "und")
	track.Tkhd.Duration, track.Mdia.Mdhd.Duration = frames, frames
	if frames > math.MaxUint32 {
		header.Version, track.Tkhd.Version, track.Mdia.Mdhd.Version = 1, 1, 1
	}
	movie.AddChild(header)
	movie.AddChild(track)
	if e.metadata != nil {
		movie.AddChild(e.metadata)
	}

	table := track.Mdia.Minf.Stbl
	if full != 0 {
		table.Stts.SampleCount = append(table.Stts.SampleCount, full)
		table.Stts.SampleTimeDelta = append(table.Stts.SampleTimeDelta, alac.FramesPerPacket)
	}
	if tail != 0 {
		table.Stts.SampleCount = append(table.Stts.SampleCount, 1)
		table.Stts.SampleTimeDelta = append(table.Stts.SampleTimeDelta, uint32(tail))
	}
	if count != 0 {
		// All packets are contiguous, so the track needs only one chunk.
		if err := table.Stsc.AddEntry(1, count, 1); err != nil {
			return nil, err
		}
		table.Stco.ChunkOffset = []uint32{e.firstPacket}
	}
	table.Stsz.SampleNumber, table.Stsz.SampleSize = count, e.packetSizes

	entry, err := e.sampleEntry()
	if err != nil {
		return nil, err
	}
	table.Stsd.AddChild(entry)
	return movie, nil
}

func (e *mp4Encoder) sampleEntry() (*mp4.AudioSampleEntryBox, error) {
	channels := len(e.order)
	cookie := append(make([]byte, 4), alac.MagicCookie(e.depth, channels, int(e.rate), e.largest)...)
	config, err := rawBox("alac", cookie)
	if err != nil {
		return nil, err
	}
	var rate uint16
	if e.rate <= math.MaxUint16 {
		rate = uint16(e.rate)
	}
	entry := mp4.CreateAudioSampleEntryBox("alac", uint16(channels), uint16(e.depth), rate, config)
	if channels > 2 {
		var layout [16]byte
		binary.BigEndian.PutUint32(layout[4:], alac.ChannelLayoutTag(channels))
		channelBox, err := rawBox("chan", layout[:])
		if err != nil {
			return nil, err
		}
		entry.AddChild(channelBox)
	}
	return entry, nil
}
