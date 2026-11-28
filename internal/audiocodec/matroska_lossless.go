package audiocodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	matroskaFLAC      = "A_FLAC"
	matroskaPCMLittle = "A_PCM/INT/LIT"
	matroskaPCMBig    = "A_PCM/INT/BIG"
	matroskaPCMFloat  = "A_PCM/FLOAT/IEEE"
)

func newMatroskaLosslessDecoder(track matroskaPacketTrack) (packetPCMDecoder, error) {
	if track.codecID == matroskaFLAC {
		d, err := newMatroskaFLACDecoder(track.codecPrivate)
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	if track.rate < 1 || track.channels < 1 || track.channels > 8 {
		return nil, fmt.Errorf("%w: invalid Matroska PCM rate or channel count", ErrUnsupportedFormat)
	}
	encoding := pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: track.bits}
	var order binary.ByteOrder = binary.LittleEndian
	switch track.codecID {
	case matroskaPCMFloat:
		if track.bits != 32 && track.bits != 64 {
			return nil, fmt.Errorf("%w: Matroska float PCM bit depth %d", ErrUnsupportedFormat, track.bits)
		}
		encoding.Kind = pcmformat.FloatPCM
	case matroskaPCMLittle, matroskaPCMBig:
		switch track.bits {
		case 8:
			// The Matroska PCM mappings use unsigned sample codes at 8 bits.
			encoding.Kind = pcmformat.UnsignedPCM
		case 16, 24, 32:
		default:
			return nil, fmt.Errorf("%w: Matroska integer PCM bit depth %d", ErrUnsupportedFormat, track.bits)
		}
		if track.codecID == matroskaPCMBig {
			order = binary.BigEndian
		}
	default:
		return nil, ErrUnsupportedFormat
	}
	return &matroskaRawPCM{
		format: PCMFormat{RateHz: track.rate, Layout: codecpcm.Layout(track.channels, 0), Encoding: encoding},
		pcm:    planarPCM{channels: track.channels, encoding: encoding, order: order},
	}, nil
}

type matroskaRawPCM struct {
	format PCMFormat
	pcm    planarPCM
}

func (d *matroskaRawPCM) PCMFormat() PCMFormat { return d.format.Clone() }

func (d *matroskaRawPCM) Decode(packet []byte) (Block, error) {
	if len(packet) == 0 || len(packet)%d.pcm.frameBytes() != 0 {
		return Block{}, fmt.Errorf("matroska PCM packet contains a partial sample frame: %w", io.ErrUnexpectedEOF)
	}
	return d.pcm.unpack(packet), nil
}

type matroskaFLACDecoder struct {
	info   flac.StreamInfo
	input  bytes.Reader
	reader *flac.Reader
	frame  flac.Frame
	planes [8][]int32
}

func newMatroskaFLACDecoder(private []byte) (*matroskaFLACDecoder, error) {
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
	if header.SampleRate == 0 || header.BitDepth < 4 {
		return nil, fmt.Errorf("%w: Matroska FLAC STREAMINFO rate or bit depth", ErrUnsupportedFormat)
	}
	d := &matroskaFLACDecoder{info: header.StreamInfo}
	d.reader = flac.NewReaderSize(&d.input, 4<<10)
	return d, nil
}

func (d *matroskaFLACDecoder) PCMFormat() PCMFormat {
	return PCMFormat{
		RateHz: d.info.SampleRate, Layout: codecpcm.Layout(d.info.Channels, 0),
		Encoding: pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: d.info.BitDepth},
	}
}

func (d *matroskaFLACDecoder) Decode(packet []byte) (Block, error) {
	d.input.Reset(packet)
	defer d.input.Reset(nil)
	d.reader.Reset(&d.input)
	if err := flac.Decode(d.reader, d.info, &d.frame); err != nil {
		switch {
		case errors.Is(err, io.EOF):
			return Block{}, io.ErrUnexpectedEOF
		case errors.Is(err, flac.ErrUnsupported):
			return Block{}, fmt.Errorf("%w: %w", ErrUnsupportedFormat, err)
		default:
			return Block{}, err
		}
	}
	if _, err := d.reader.ReadBits(8); err != io.EOF {
		return Block{}, errors.New("matroska FLAC packet has bytes following the frame")
	}
	frame := &d.frame
	if frame.SampleRate != d.info.SampleRate || frame.BitsPerSample != d.info.BitDepth || len(frame.Channels) != d.info.Channels {
		return Block{}, errors.New("matroska FLAC frame format disagrees with STREAMINFO")
	}
	copy(d.planes[:], frame.Channels)
	return Block{Int32: d.planes[:d.info.Channels]}, nil
}
