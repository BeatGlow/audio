package codec

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/internal/truehd"
)

const (
	dolbyPrefixSize     = 6
	trueHDSyncSize      = 8
	trueHDTimestampSync = 0x0110
	trueHDTimestampSize = 16
	trueHDPrefixSize    = trueHDTimestampSize + trueHDSyncSize
	maxDolbySyncframe   = 4096 // E-AC-3 has an 11-bit count of 16-bit words minus one.
)

func dolbyStreamHeader(prefix []byte) audioFileHeader {
	const majorSync = 0xf8726fba
	if len(prefix) >= trueHDSyncSize && binary.BigEndian.Uint32(prefix[4:8]) == majorSync {
		return audioFileHeader{kind: audioFileTrueHD, format: SourceFormat{Codec: CodecTrueHD}}
	}
	// Dolby's TrueHD bitstream description, section 5, allows a timestamp
	// immediately before the first access unit.
	if len(prefix) >= trueHDPrefixSize && binary.BigEndian.Uint16(prefix) == trueHDTimestampSync &&
		binary.BigEndian.Uint32(prefix[20:24]) == majorSync {
		return audioFileHeader{kind: audioFileTrueHD, format: SourceFormat{Codec: CodecTrueHD}, offset: trueHDTimestampSize}
	}
	if len(prefix) >= dolbyPrefixSize && prefix[0] == 0x0b && prefix[1] == 0x77 {
		if dolby.IsEnhanced(prefix) {
			return audioFileHeader{kind: audioFileEAC3, format: SourceFormat{Codec: CodecEAC3}}
		}
		return audioFileHeader{kind: audioFileAC3, format: SourceFormat{Codec: CodecAC3}}
	}
	return audioFileHeader{}
}

func peekDolbyStream(input *bufio.Reader, prefix []byte) (audioFileHeader, error) {
	if binary.BigEndian.Uint16(prefix) == trueHDTimestampSync {
		var err error
		prefix, err = input.Peek(trueHDPrefixSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return audioFileHeader{}, err
		}
	}
	return dolbyStreamHeader(prefix), nil
}

func inspectDolbyStream(file io.ReaderAt, header audioFileHeader) SourceFormat {
	input := bufio.NewReader(io.NewSectionReader(file, header.offset, truehd.MaxAccessUnitSize))
	if header.kind == audioFileTrueHD {
		var storage [truehd.MaxAccessUnitSize]byte
		unit, err := readDolbyUnit(input, storage[:], 2, truehd.AccessUnitSize)
		if err != nil {
			return SourceFormat{}
		}
		var parser truehd.Parser
		parsed, err := parser.Parse(unit)
		if err != nil {
			return SourceFormat{}
		}
		return sourceFormat(CodecTrueHD, parsed.Format.SampleRate)
	}
	var storage [maxDolbySyncframe]byte
	unit, err := readDolbyUnit(input, storage[:], dolbyPrefixSize, dolby.SyncframeSize)
	if err != nil {
		return SourceFormat{}
	}
	rate, err := dolby.SyncframeRate(unit)
	if err != nil {
		return SourceFormat{}
	}
	return sourceFormat(header.format.Codec, rate)
}

type dolbyStreamDecoder struct {
	ctx          context.Context
	input        *bufio.Reader
	kind         audioFileFormat
	packet       []byte
	decoder      packetPCMDecoder
	first        any
	primedBytes  int
	failed       error
	lookaheadErr error
}

func openDolbyStream(ctx context.Context, input io.Reader, header audioFileHeader) (*dolbyStreamDecoder, error) {
	d := &dolbyStreamDecoder{ctx: ctx, input: bufio.NewReader(input), kind: header.kind}
	if _, err := d.input.Discard(int(header.offset)); err != nil {
		return nil, err
	}
	switch header.kind {
	case audioFileTrueHD:
		d.packet = make([]byte, truehd.MaxAccessUnitSize)
		d.decoder = new(truehd.Decoder)
	case audioFileEAC3:
		d.packet = make([]byte, 2*maxDolbySyncframe)
	default:
		d.packet = make([]byte, maxDolbySyncframe)
	}
	packet, err := d.readPacket()
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	if d.decoder == nil {
		d.decoder, err = dolby.NewDecoder(packet, header.kind == audioFileEAC3)
		if err != nil {
			return nil, classifyPacketPCMError(err)
		}
	}
	d.first, err = decodePacket(d.decoder, packet)
	if err != nil {
		return nil, classifyPacketPCMError(err)
	}
	d.primedBytes = len(packet)
	return d, nil
}

func (d *dolbyStreamDecoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }
func (d *dolbyStreamDecoder) Close() error            { return nil }

func (d *dolbyStreamDecoder) Buffered() int {
	return d.input.Buffered() + d.primedBytes
}

func (d *dolbyStreamDecoder) NextBlock() (any, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.first != nil {
		block := d.first
		d.first = nil
		d.primedBytes = 0
		return block, nil
	}
	if d.failed != nil {
		return nil, d.failed
	}
	packet, err := d.readPacket()
	if err != nil {
		d.failed = classifyPacketPCMError(err)
		return nil, d.failed
	}
	block, err := decodePacket(d.decoder, packet)
	d.failed = classifyPacketPCMError(err)
	return block, d.failed
}

func (d *dolbyStreamDecoder) readPacket() ([]byte, error) {
	if d.lookaheadErr != nil {
		return nil, d.lookaheadErr
	}
	if d.kind == audioFileTrueHD {
		return readDolbyUnit(d.input, d.packet, 2, truehd.AccessUnitSize)
	}
	packet, err := readDolbyUnit(d.input, d.packet[:maxDolbySyncframe], dolbyPrefixSize, dolby.SyncframeSize)
	if err != nil || d.kind != audioFileEAC3 || !dolby.IsEnhanced(packet) || dolby.IsDependent(packet) {
		return packet, err
	}
	// A dependent syncframe belongs to the preceding independent substream.
	// Leave other prefixes buffered for the next read.
	next, err := d.input.Peek(dolbyPrefixSize)
	if err != nil && !errors.Is(err, io.EOF) {
		d.lookaheadErr = err
	}
	if !dolby.IsDependent(next) {
		return packet, nil
	}
	dependent, err := readDolbyUnit(d.input, d.packet[len(packet):], dolbyPrefixSize, dolby.SyncframeSize)
	if err != nil {
		return nil, err
	}
	return d.packet[:len(packet)+len(dependent)], nil
}

func readDolbyUnit(input *bufio.Reader, dst []byte, prefixSize int, sizeOf func([]byte) (int, error)) ([]byte, error) {
	if _, err := io.ReadFull(input, dst[:prefixSize]); err != nil {
		return nil, err
	}
	size, err := sizeOf(dst[:prefixSize])
	if err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(input, dst[prefixSize:size]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return dst[:size], nil
}
