package codec

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	dsdcodec "github.com/BeatGlow/audio/codec/dsd"
)

const wavPackHeaderSize = 32

func isWavPackDSD(prefix []byte) bool {
	return len(prefix) >= wavPackHeaderSize && string(prefix[:4]) == "wvpk" &&
		binary.LittleEndian.Uint32(prefix[24:])&0x80000000 != 0
}

func inspectWavPackDSD(input io.ReaderAt, header []byte, size int64) SourceFormat {
	rates := [...]uint32{6000, 8000, 9600, 11025, 12000, 16000, 22050, 24000, 32000,
		44100, 48000, 64000, 88200, 96000, 192000, 0}
	baseRate := rates[binary.LittleEndian.Uint32(header[24:])>>23&15]
	end := min(size, int64(binary.LittleEndian.Uint32(header[4:]))+8)
	var word [4]byte
	var multiplier uint8
	found := false
	for offset := int64(wavPackHeaderSize); offset <= end-2; {
		if _, err := input.ReadAt(word[:2], offset); err != nil {
			break
		}
		id, length := word[0], int64(word[1])*2
		offset += 2
		if id&0x80 != 0 {
			if offset > end-2 {
				break
			}
			if _, err := input.ReadAt(word[:2], offset); err != nil {
				break
			}
			length += int64(binary.LittleEndian.Uint16(word[:])) << 9
			offset += 2
		}
		if id&0x40 != 0 {
			length--
		}
		if length < 0 || length > end-offset {
			break
		}
		switch id & 0x3f {
		case 0x0e:
			if length >= 2 {
				_, err := input.ReadAt(word[:1], offset)
				multiplier, found = word[0], err == nil && word[0] <= 31
			}
		case 0x27:
			if length == 3 || length == 4 {
				if _, err := input.ReadAt(word[:4], offset); err == nil {
					baseRate = uint32(word[0]) | uint32(word[1])<<8 | uint32(word[2])<<16
					if length == 4 {
						baseRate |= uint32(word[3]&0x7f) << 24
					}
				}
			}
		}
		if found && baseRate != 0 {
			rate := uint64(baseRate) << (multiplier + 3)
			if rate <= math.MaxInt32 && supportedDSDRate(uint32(rate)) {
				return SourceFormat{Codec: CodecDSD, SampleRateHz: int(rate)}
			}
			break
		}
		offset += length + length&1
	}
	return SourceFormat{}
}

func openWavPackDSD(ctx context.Context, input io.Reader) (audio.DSDSource, error) {
	reader := &wavPackRecordingReader{source: input}
	source, err := dsdcodec.OpenWavPackDSD(ctx, reader)
	if err == nil || !errors.Is(err, audio.ErrUnsupportedFormat) {
		return source, err
	}
	return openWavPackDSDNative(ctx, io.MultiReader(bytes.NewReader(reader.data), input))
}

type wavPackRecordingReader struct {
	source io.Reader
	data   []byte
}

func (r *wavPackRecordingReader) Read(dst []byte) (int, error) {
	n, err := r.source.Read(dst)
	r.data = append(r.data, dst[:n]...)
	return n, err
}
