package codec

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

func openMatroskaAudio(ctx context.Context, input *io.SectionReader, packetLimit int) (nativeBlockDecoder, string, error) {
	packetInput, tracks, err := matroskaAudioTracks(ctx, input)
	if err != nil {
		return nil, "Matroska", err
	}
	packetInput.packetLimit = packetLimit
	var firstCodecErr error
	var firstCodecFormat string
	for _, track := range tracks {
		format := "Matroska/" + strings.TrimPrefix(track.codecID, "A_")
		if strings.HasPrefix(track.codecID, matroskaAAC+"/") {
			format = "Matroska/AAC"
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
			return &matroskaPacketPCM{ctx: ctx, packets: packets, decoder: d, format: d.PCMFormat()}, format, nil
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
func openMatroskaPacketPCM(ctx context.Context, packets *matroskaPacketCursor, packet matroskaPacket) (*matroskaPacketPCM, error) {
	d, err := newMatroskaNativeDecoder(packets.track, packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	first, err := decodePacket(d, packet.data)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	format := d.PCMFormat()
	skip := durationSamples(time.Duration(packets.track.codecDelayNs), format.RateHz)
	if d, ok := d.(*opus.Decoder); ok && packets.track.codecDelayNs == 0 {
		skip = d.PreSkip()
	}
	return &matroskaPacketPCM{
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
		return newMatroskaVorbis(track.codecPrivate)
	case track.codecID == matroskaAAC || strings.HasPrefix(track.codecID, matroskaAAC+"/"):
		return newMatroskaAACDecoder(track)
	default:
		return newMatroskaLosslessDecoder(track)
	}
}

type packetPCMDecoder interface {
	PCMFormat() audio.Format
}

type matroskaPacketPCM struct {
	ctx          context.Context
	packets      *matroskaPacketCursor
	decoder      packetPCMDecoder
	format       audio.Format
	first        any
	firstPadding int64
	skip         int64
	closed       bool
}

func decodePacket(d packetPCMDecoder, packet []byte) (any, error) {
	switch d := d.(type) {
	case interface {
		Decode([]byte) (audio.Buffer[int32], error)
	}:
		return d.Decode(packet)
	case interface {
		Decode([]byte) (audio.Buffer[float32], error)
	}:
		return d.Decode(packet)
	case interface{ Decode([]byte) (any, error) }:
		return d.Decode(packet)
	default:
		return nil, audio.ErrUnsupportedFormat
	}
}

func (d *matroskaPacketPCM) PCMFormat() audio.Format { return d.format.Clone() }

func (d *matroskaPacketPCM) Close() error {
	d.closed = true
	d.first = nil
	return nil
}

func (d *matroskaPacketPCM) NextBlock() (any, error) {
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

func (d *matroskaPacketPCM) readBlock() (any, int64, error) {
	if blockFrames(d.first) != 0 {
		block := d.first
		d.first = nil
		return block, d.firstPadding, nil
	}
	packet, err := d.packets.NextPacket()
	if err != nil {
		return nil, 0, err
	}
	block, err := decodePacket(d.decoder, packet.data)
	return block, packet.discardPaddingNs, classifyPacketPCMError(err)
}

func (d *matroskaPacketPCM) trim(block any, discardNS int64) (any, error) {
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
	if errors.Is(err, dolby.ErrUnsupported) || errors.Is(err, truehd.ErrUnsupported) || errors.Is(err, dts.ErrUnsupported) || errors.Is(err, opus.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}

func newMatroskaAACDecoder(track matroskaPacketTrack) (packetPCMDecoder, error) {
	config, err := heaac.ParseASC(track.codecPrivate)
	if err != nil {
		return nil, aacFormatError(err)
	}
	if config.SBR != 1 {
		decoder, err := config.NewCoreDecoder()
		if err != nil {
			return nil, aacFormatError(err)
		}
		return &aacLCDecoder{Decoder: decoder}, nil
	}
	// When the ASC leaves PS unspecified, Matroska's channel count declares
	// the presentation width. The PS tool may first appear after the lead-in.
	if config.AllowsImplicitPS() && track.channels == 2 {
		config.PS = 1
	}
	return newAACPacketDecoder(config, nil)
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
	var order binary.ByteOrder = binary.LittleEndian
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
		if track.codecID == matroskaPCMBig {
			order = binary.BigEndian
		}
	default:
		return nil, audio.ErrUnsupportedFormat
	}
	return &matroskaRawPCM{
		format: audio.Format{
			RateHz:   track.rate,
			Layout:   audio.LayoutFromMask(track.channels, 0),
			Encoding: encoding,
		},
		pcm: planarPCM{
			channels: track.channels,
			encoding: encoding,
			order:    order,
		},
	}, nil
}

type matroskaRawPCM struct {
	format audio.Format
	pcm    planarPCM
}

func (d *matroskaRawPCM) PCMFormat() audio.Format { return d.format.Clone() }

func (d *matroskaRawPCM) Decode(packet []byte) (any, error) {
	if len(packet) == 0 || len(packet)%d.pcm.frameBytes() != 0 {
		return nil, fmt.Errorf("matroska PCM packet contains a partial sample frame: %w", io.ErrUnexpectedEOF)
	}
	return d.pcm.unpack(packet), nil
}

func newMatroskaFLACDecoder(private []byte) (*flacPacketDecoder, error) {
	// RFC 9639 section 10.2 stores the FLAC marker and metadata in CodecPrivate.
	// Older muxers also wrote just the first metadata block or its body.
	metadata, _ := bytes.CutPrefix(private, []byte(flac.Signature))
	if len(metadata) != flac.StreamInfoSize {
		if len(metadata) < 4+flac.StreamInfoSize {
			return nil, fmt.Errorf("matroska FLAC CodecPrivate: %w", io.ErrUnexpectedEOF)
		}
		if binary.BigEndian.Uint32(metadata[:4])&0x7fffffff != flac.StreamInfoSize {
			return nil, errors.New("matroska FLAC CodecPrivate must start with STREAMINFO")
		}
		metadata = metadata[4 : 4+flac.StreamInfoSize]
	}
	header, err := flac.ParseStreamInfo(metadata)
	if err != nil {
		return nil, err
	}
	d, err := newFLACPacketDecoder(header.StreamInfo)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(private, []byte(flac.Signature)) && len(private) > 8+flac.StreamInfoSize {
		tags, err := flac.ReadTags(bytes.NewReader(private), int64(len(private)))
		if err == nil {
			d.layout, d.order = flac.ChannelLayoutFromTags(header.Channels, tags)
		}
	}
	return d, nil
}
