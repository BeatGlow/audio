package audio

import (
	"context"
	"encoding/binary"
	"io"
	"math"
)

func measureAIFF(ctx context.Context, stream io.ReaderAt, size int64, compressed bool, wave *fileWaveform) error {
	var common [22]byte
	n := mediaChunk(stream, size, "COMM", binary.BigEndian, common[:])
	if n < 18 || (compressed && n < len(common)) {
		return io.ErrUnexpectedEOF
	}
	channels := int(binary.BigEndian.Uint16(common[:]))
	if channels < 1 || channels > 32 {
		return ErrWaveformFormat
	}
	bits := int(binary.BigEndian.Uint16(common[6:]))
	var order binary.ByteOrder = binary.BigEndian
	floating := false
	if compressed {
		encodingOrder, floatBits, ok := aifcPCMEncoding(string(common[18:]))
		if !ok {
			return ErrWaveformFormat
		}
		order = encodingOrder
		if floatBits != 0 {
			bits, floating = floatBits, true
		}
	}
	offset, length := mediaChunkBounds(stream, size, "SSND", binary.BigEndian)
	var sound [8]byte
	if length < int64(len(sound)) {
		return io.ErrUnexpectedEOF
	}
	if _, err := stream.ReadAt(sound[:], offset); err != nil {
		return err
	}
	skip := int64(len(sound)) + int64(binary.BigEndian.Uint32(sound[:]))
	dataBytes := int64(binary.BigEndian.Uint32(common[2:])) * int64(channels) * int64(bits/8)
	if skip > length || dataBytes > length-skip {
		return io.ErrUnexpectedEOF
	}
	return measureAIFFPCM(ctx, io.NewSectionReader(stream, offset+skip, dataBytes), waveformMix(channels, 0, true), bits, order, floating, wave)
}

func measureAIFFPCM(ctx context.Context, reader *io.SectionReader, mix []StereoSample, bits int, order binary.ByteOrder, floating bool, wave *fileWaveform) error {
	if (floating && bits != 32 && bits != 64) ||
		(!floating && bits != 8 && bits != 16 && bits != 24 && bits != 32) {
		return ErrWaveformFormat
	}
	width := bits / 8
	stride := len(mix) * width
	remaining := reader.Size()
	if remaining%int64(stride) != 0 {
		return io.ErrUnexpectedEOF
	}
	var buffer [32 << 10]byte
	block := buffer[:len(buffer)/stride*stride]
	for remaining != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := block[:min(int64(len(block)), remaining)]
		if _, err := io.ReadFull(reader, target); err != nil {
			return err
		}
		remaining -= int64(len(target))
		for samples := target; len(samples) != 0; samples = samples[stride:] {
			var sample StereoSample
			for channel, weights := range mix {
				offset := channel * width
				value := aiffPCMSample(samples[offset:offset+width], order, floating)
				sample.Left += value * weights.Left
				sample.Right += value * weights.Right
			}
			wave.add(waveformStereoMagnitude(sample))
		}
	}
	return nil
}

func aiffPCMSample(data []byte, order binary.ByteOrder, floating bool) float32 {
	if floating {
		if len(data) == 4 {
			return math.Float32frombits(order.Uint32(data))
		}
		return float32(math.Float64frombits(order.Uint64(data)))
	}
	switch len(data) {
	case 1:
		return float32(int8(data[0])) / 128
	case 2:
		return float32(int16(order.Uint16(data))) / 32768
	case 3:
		var value uint32
		if order == binary.LittleEndian {
			value = uint32(order.Uint16(data))<<8 | uint32(data[2])<<24
		} else {
			value = uint32(order.Uint16(data))<<16 | uint32(data[2])<<8
		}
		return float32(int32(value)) / (1 << 31)
	default:
		return float32(int32(order.Uint32(data))) / (1 << 31)
	}
}
