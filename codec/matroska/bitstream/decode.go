package bitstream

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/BeatGlow/audio"
	aacBitstream "github.com/BeatGlow/audio/codec/aac/bitstream"
	"github.com/BeatGlow/audio/codec/aac/config"
	dolbyHeader "github.com/BeatGlow/audio/codec/dolby/header"
	flacBitstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	flacHeader "github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/codec/pcm"
	truehdHeader "github.com/BeatGlow/audio/codec/truehd/header"
	vorbisBitstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/heaac"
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
	matroskaVorbis = "A_VORBIS"
)

func matroskaAudioTracks(ctx context.Context, input *io.SectionReader) (*matroskaPacketInput, []matroskaPacketTrack, error) {
	return openMatroskaPacketTracks(ctx, input, matroskaAudioCodecs()...)
}

func matroskaAudioCodecs() []string {
	return []string{
		matroskaFLAC, matroskaPCMLittle, matroskaPCMBig, matroskaPCMFloat, matroskaAAC, matroskaOpus, matroskaVorbis,
		matroskaAC3, matroskaEAC3, matroskaTrueHD, matroskaDTS,
	}
}

// OpenTrack selects a playable track and primes its PCM decoder.
func OpenTrack(ctx context.Context, input *io.SectionReader, source io.ReaderAt, packetLimit int) (*TrackDecoder, string, error) {
	input = matroskaFileReadWindow(ctx, input, source)
	packetInput, tracks, err := matroskaAudioTracks(ctx, input)
	if err != nil {
		return nil, Format, err
	}
	packetInput.packetLimit = packetLimit
	var firstCodecErr error
	var firstCodecFormat string
	for _, track := range tracks {
		format := Format + "/" + strings.TrimPrefix(track.codecID, "A_")
		if strings.HasPrefix(track.codecID, matroskaAAC+"/") {
			format = Format + "/AAC"
		}
		packets, err := newMatroskaPacketCursor(packetInput, track)
		if err != nil {
			return nil, format, err
		}
		packet, err := packets.nextPacket()
		if err == io.EOF && len(tracks) == 1 && matroskaEmptyLossless(track.codecID) {
			d, err := newMatroskaLosslessDecoder(packets.track)
			if err != nil {
				return nil, format, err
			}
			if flacDecoder, ok := d.(*flacBitstream.PacketDecoder); ok && flacDecoder.TotalSamples != 0 {
				return nil, format, io.ErrUnexpectedEOF
			}
			return &TrackDecoder{ctx: ctx, packets: packets, decoder: d, format: d.PCMFormat()}, format, nil
		}
		if err == io.EOF {
			return nil, format, io.ErrUnexpectedEOF
		}
		if err != nil {
			return nil, format, err
		}
		decoder, err := openMatroskaPacketPCM(ctx, packets, packet)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, format, ctxErr
		}
		if err == nil {
			return decoder, format, nil
		}
		if firstCodecErr == nil {
			firstCodecErr, firstCodecFormat = err, format
		}
	}
	return nil, firstCodecFormat, firstCodecErr
}

// openMatroskaPacketPCM primes a decoder from a packet already read from the
// container. Its errors describe the packet's codec data.
func openMatroskaPacketPCM(ctx context.Context, packets *matroskaPacketCursor, packet matroskaPacket) (*TrackDecoder, error) {
	d, err := newMatroskaNativeDecoder(packets.track, packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	first, err := pcm.DecodePacket(d, packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	format := d.PCMFormat()
	skip := durationSamples(time.Duration(packets.track.codecDelayNs), format.RateHz)
	if d, ok := d.(*opus.Decoder); ok && packets.track.codecDelayNs == 0 {
		skip = d.PreSkip()
	}
	return &TrackDecoder{
		ctx:          ctx,
		packets:      packets,
		decoder:      d,
		format:       format,
		first:        first,
		firstPadding: packet.discardPaddingNs,
		skip:         skip,
	}, nil
}

func newMatroskaNativeDecoder(track matroskaPacketTrack, firstPacket []byte) (packetPCMDecoder, error) {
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
	case track.codecID == matroskaVorbis:
		return vorbisBitstream.OpenMatroska(track.codecPrivate)
	case track.codecID == matroskaAAC || strings.HasPrefix(track.codecID, matroskaAAC+"/"):
		return newMatroskaAACDecoder(track)
	default:
		return newMatroskaLosslessDecoder(track)
	}
}

type packetPCMDecoder interface {
	PCMFormat() audio.Format
}

// TrackDecoder decodes native PCM from one Matroska audio track.
type TrackDecoder struct {
	ctx          context.Context
	packets      *matroskaPacketCursor
	decoder      packetPCMDecoder
	format       audio.Format
	first        any
	firstPadding int64
	skip         int64
	closed       bool
}

// TrackNumber identifies the selected audio track for metadata lookup.
func (d *TrackDecoder) TrackNumber() uint64 { return d.packets.track.id }

// PCMFormat returns the native PCM format.
func (d *TrackDecoder) PCMFormat() audio.Format { return d.format.Clone() }

// Close releases the decoder and leaves the input open.
func (d *TrackDecoder) Close() error {
	d.closed = true
	d.first = nil
	return nil
}

// NextBlock decodes the next block in its native PCM representation.
func (d *TrackDecoder) NextBlock() (any, error) {
	if d.closed {
		return nil, io.ErrClosedPipe
	}
	for {
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		block, padding, err := d.readBlock()
		if err != nil {
			return nil, err
		}
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		block, err = d.trim(block, padding)
		if err != nil || blockFrames(block) > 0 {
			return block, err
		}
	}
}

func (d *TrackDecoder) readBlock() (any, int64, error) {
	if blockFrames(d.first) != 0 {
		block := d.first
		d.first = nil
		return block, d.firstPadding, nil
	}
	packet, err := d.packets.NextPacket()
	if err != nil {
		return nil, 0, err
	}
	block, err := pcm.DecodePacket(d.decoder, packet.data)
	return block, packet.discardPaddingNs, classifyPacketPCMError(err)
}

func (d *TrackDecoder) trim(block any, discardNS int64) (any, error) {
	if discardNS == math.MinInt64 {
		return nil, errors.New("matroska discard padding exceeds the frame range")
	}
	duration := time.Duration(max(discardNS, -discardNS))
	padding := durationSamples(duration, d.format.RateHz)
	frames := int64(blockFrames(block))
	if padding > frames {
		return nil, errors.New("matroska discard padding exceeds the packet duration")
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
		return nil, nil
	}
	if start == 0 && end == frames {
		return block, nil
	}
	switch block := block.(type) {
	case audio.Buffer[int32]:
		trimPacketPlanes(block, start, end)
	case audio.Buffer[float32]:
		trimPacketPlanes(block, start, end)
	case audio.Buffer[float64]:
		trimPacketPlanes(block, start, end)
	}
	return block, nil
}

func trimPacketPlanes[T audio.Sample](block audio.Buffer[T], start, end int64) {
	for ch, samples := range block {
		block[ch] = samples[start:end:end]
	}
}

func classifyPacketPCMError(err error) error {
	if errors.Is(err, dolbyHeader.ErrUnsupported) || errors.Is(err, truehdHeader.ErrUnsupported) || errors.Is(err, dts.ErrUnsupported) || errors.Is(err, opus.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}

func newMatroskaAACDecoder(track matroskaPacketTrack) (packetPCMDecoder, error) {
	config, err := config.ParseASC(track.codecPrivate)
	if err != nil {
		return nil, aacBitstream.FormatError(err)
	}
	if config.SBR != 1 {
		decoder, err := heaac.NewCoreDecoder(config)
		if err != nil {
			return nil, aacBitstream.FormatError(err)
		}
		return &aacBitstream.LCDecoder{Decoder: decoder}, nil
	}
	// When the ASC leaves PS unspecified, Matroska's channel count declares
	// the presentation width. The PS tool may first appear after the lead-in.
	if config.AllowsImplicitPS() && track.channels == 2 {
		config.PS = 1
	}
	return aacBitstream.NewPacketDecoder(config, nil)
}

const (
	matroskaFLAC      = "A_FLAC"
	matroskaPCMLittle = "A_PCM/INT/LIT"
	matroskaPCMBig    = "A_PCM/INT/BIG"
	matroskaPCMFloat  = "A_PCM/FLOAT/IEEE"
)

func matroskaEmptyLossless(codecID string) bool {
	switch codecID {
	case matroskaFLAC, matroskaPCMLittle, matroskaPCMBig, matroskaPCMFloat:
		return true
	default:
		return false
	}
}

func newMatroskaLosslessDecoder(track matroskaPacketTrack) (packetPCMDecoder, error) {
	if track.codecID == matroskaFLAC {
		d, err := newMatroskaFLACDecoder(track.codecPrivate)
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	if track.rate < 1 || track.channels < 1 || track.channels > 8 {
		return nil, fmt.Errorf("%w: invalid Matroska PCM rate or channel count", audio.ErrUnsupportedFormat)
	}
	encoding := audio.Encoding{
		Kind: audio.SignedPCM,
		Bits: track.bits,
	}
	switch track.codecID {
	case matroskaPCMFloat:
		if track.bits != 32 && track.bits != 64 {
			return nil, fmt.Errorf("%w: Matroska float PCM bit depth %d", audio.ErrUnsupportedFormat, track.bits)
		}
		encoding.Kind = audio.FloatPCM
	case matroskaPCMLittle, matroskaPCMBig:
		switch track.bits {
		case 8:
			// The Matroska PCM mappings use unsigned sample codes at 8 bits.
			encoding.Kind = audio.UnsignedPCM
		case 16, 24, 32:
		default:
			return nil, fmt.Errorf("%w: Matroska integer PCM bit depth %d", audio.ErrUnsupportedFormat, track.bits)
		}
	default:
		return nil, audio.ErrUnsupportedFormat
	}
	format := audio.Format{
		RateHz:   track.rate,
		Layout:   audio.LayoutFromMask(track.channels, 0),
		Encoding: encoding,
	}
	if encoding.Kind == audio.FloatPCM {
		if track.bits == 32 {
			return &matroskaRawPCM[float32]{format: format, unpack: unpackMatroskaFloat32}, nil
		}
		return &matroskaRawPCM[float64]{format: format, unpack: unpackMatroskaFloat64}, nil
	}
	d := &matroskaRawPCM[int32]{
		format: format,
		unpack: unpackMatroskaInteger(track.bits/8, track.codecID == matroskaPCMBig),
	}
	if track.channels == 2 && track.codecID == matroskaPCMLittle {
		switch track.bits {
		case 16:
			d.unpackStereo = unpackMatroskaStereo16
		case 24:
			d.unpackStereo = unpackMatroskaStereo24
		}
	}
	return d, nil
}

type matroskaRawPCM[T int32 | float32 | float64] struct {
	format       audio.Format
	planes       audio.Buffer[T]
	block        any
	unpack       func([]T, []byte, int)
	unpackStereo func([]T, []T, []byte)
}

func (d *matroskaRawPCM[T]) PCMFormat() audio.Format { return d.format.Clone() }

func (d *matroskaRawPCM[T]) Decode(packet []byte) (any, error) {
	width := d.format.Encoding.Bits / 8
	channels := len(d.format.Layout)
	stride := channels * width
	if len(packet) == 0 || len(packet)%stride != 0 {
		return nil, fmt.Errorf("matroska PCM packet contains a partial sample frame: %w", io.ErrUnexpectedEOF)
	}
	d.planes = resizePlanes(d.planes, channels, len(packet)/stride)
	if d.block == nil {
		// resizePlanes retains the slice of channel headers across packets.
		d.block = d.planes
	}
	if d.unpackStereo != nil {
		d.unpackStereo(d.planes[0], d.planes[1], packet)
	} else {
		for ch, dst := range d.planes {
			d.unpack(dst, packet[ch*width:], stride)
		}
	}
	return d.block, nil
}

func unpackMatroskaFloat32(dst []float32, src []byte, stride int) {
	for i := range dst {
		dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(src[i*stride:]))
	}
}

func unpackMatroskaFloat64(dst []float64, src []byte, stride int) {
	for i := range dst {
		dst[i] = math.Float64frombits(binary.LittleEndian.Uint64(src[i*stride:]))
	}
}

// Matroska integer PCM uses whole-byte samples. Select a plane unpacker once
// to skip AIFF's per-sample width checks and shifts for valid bits.
func unpackMatroskaInteger(width int, bigEndian bool) func([]int32, []byte, int) {
	switch {
	case width == 1:
		return func(dst []int32, src []byte, stride int) {
			for i := range dst {
				dst[i] = int32(src[i*stride])
			}
		}
	case width == 2 && bigEndian:
		return func(dst []int32, src []byte, stride int) {
			for i := range dst {
				dst[i] = int32(int16(binary.BigEndian.Uint16(src[i*stride:])))
			}
		}
	case width == 2:
		return func(dst []int32, src []byte, stride int) {
			for i := range dst {
				dst[i] = int32(int16(binary.LittleEndian.Uint16(src[i*stride:])))
			}
		}
	case width == 3 && bigEndian:
		return func(dst []int32, src []byte, stride int) {
			for i := range dst {
				word := src[i*stride:][:3]
				dst[i] = (int32(binary.BigEndian.Uint16(word))<<16 | int32(word[2])<<8) >> 8
			}
		}
	case width == 3:
		return func(dst []int32, src []byte, stride int) {
			for i := range dst {
				word := src[i*stride:][:3]
				dst[i] = (int32(binary.LittleEndian.Uint16(word))<<8 | int32(word[2])<<24) >> 8
			}
		}
	case bigEndian:
		return func(dst []int32, src []byte, stride int) {
			for i := range dst {
				dst[i] = int32(binary.BigEndian.Uint32(src[i*stride:]))
			}
		}
	default:
		return func(dst []int32, src []byte, stride int) {
			for i := range dst {
				dst[i] = int32(binary.LittleEndian.Uint32(src[i*stride:]))
			}
		}
	}
}

func unpackMatroskaStereo16(left, right []int32, src []byte) {
	right = right[:len(left)]
	for i := range left {
		pair := binary.LittleEndian.Uint32(src)
		left[i] = int32(int16(pair))
		right[i] = int32(pair) >> 16
		src = src[4:]
	}
}

func unpackMatroskaStereo24(left, right []int32, src []byte) {
	right = right[:len(left)]
	for i := range left {
		_ = src[5]
		left[i] = int32(binary.LittleEndian.Uint32(src)<<8) >> 8
		right[i] = int32(binary.LittleEndian.Uint32(src[2:])) >> 8
		src = src[6:]
	}
}

func newMatroskaFLACDecoder(private []byte) (*flacBitstream.PacketDecoder, error) {
	// RFC 9639 section 10.2 stores the FLAC marker and metadata in CodecPrivate.
	// Older muxers also wrote just the first metadata block or its body.
	metadata, _ := bytes.CutPrefix(private, []byte(flacHeader.Signature))
	if len(metadata) != flacHeader.StreamInfoSize {
		if len(metadata) < 4+flacHeader.StreamInfoSize {
			return nil, fmt.Errorf("matroska FLAC CodecPrivate: %w", io.ErrUnexpectedEOF)
		}
		if binary.BigEndian.Uint32(metadata[:4])&0x7fffffff != flacHeader.StreamInfoSize {
			return nil, errors.New("matroska FLAC CodecPrivate must start with STREAMINFO")
		}
		metadata = metadata[4 : 4+flacHeader.StreamInfoSize]
	}
	header, err := flacHeader.ParseStreamInfo(metadata)
	if err != nil {
		return nil, err
	}
	d, err := flacBitstream.NewPacketDecoder(header.StreamInfo)
	if err != nil {
		return nil, err
	}
	d.TotalSamples = header.TotalSamples
	if bytes.HasPrefix(private, []byte(flacHeader.Signature)) && len(private) > 8+flacHeader.StreamInfoSize {
		tags, err := flacHeader.ReadTags(bytes.NewReader(private), int64(len(private)))
		if err == nil {
			d.SetChannelLayout(flac.ChannelLayoutFromTags(header.Channels, tags))
		}
	}
	return d, nil
}

func blockFrames(block any) int {
	if block, ok := block.(interface{ Frames() int }); ok {
		return block.Frames()
	}
	return 0
}
