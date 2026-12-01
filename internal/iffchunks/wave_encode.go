package iffchunks

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag/id3/encode"
)

// WAVEOptions selects the container, PCM width, or companding law.
type WAVEOptions struct {
	Container     string
	ContainerBits int
	ALaw, MuLaw   bool
}

// OpenWAVEEncoder opens a PCM or G.711 WAVE stream.
func OpenWAVEEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig, options WAVEOptions) (audio.EncodeBackend, error) {
	switch options.Container {
	case "", riffSignature, rf64Signature, bw64Signature:
	default:
		return nil, fmt.Errorf("%w: WAVE container %q", audio.ErrUnsupportedEncodeOption, options.Container)
	}
	pcm := config.PCMFormat()
	channels := len(pcm.Layout)
	if channels == 0 || channels > maxChannels || pcm.RateHz <= 0 || pcm.RateHz > math.MaxInt32 {
		return nil, fmt.Errorf("%w: WAVE channel count or rate out of range", audio.ErrFormat)
	}
	mask, permutation, err := waveChannelOrder(pcm.Layout)
	if err != nil {
		return nil, err
	}
	storage, format, err := waveStorage(pcm.Encoding, options)
	if err != nil {
		return nil, err
	}
	storage.ChannelOrder = permutation
	frameBytes := channels * storage.Bits / 8
	byteRate := uint64(pcm.RateHz) * uint64(frameBytes)
	if byteRate > math.MaxUint32 {
		return nil, fmt.Errorf("%w: WAVE byte rate out of range", audio.ErrFormat)
	}
	var body [fullFormat]byte
	order := binary.LittleEndian
	order.PutUint16(body[0:], format)
	order.PutUint16(body[2:], uint16(channels))
	order.PutUint32(body[4:], uint32(pcm.RateHz))
	order.PutUint32(body[8:], uint32(byteRate))
	order.PutUint16(body[12:], uint16(frameBytes))
	order.PutUint16(body[14:], uint16(storage.Bits))

	validBits := pcm.Encoding.Bits
	if storage.Compand != nil {
		validBits = storage.Bits
	}
	implicitLayout := slices.Equal(pcm.Layout, audio.MonoLayout) || slices.Equal(pcm.Layout, audio.StereoLayout)
	bodySize := baseFormat
	switch {
	case !implicitLayout || validBits != storage.Bits:
		bodySize = fullFormat
		order.PutUint16(body[0:], extensibleTag)
		order.PutUint16(body[16:], fullFormat-18)
		order.PutUint16(body[18:], uint16(validBits))
		order.PutUint32(body[20:], mask)
		order.PutUint16(body[24:], format)
		copy(body[26:], waveSubFormatGUIDSuffix)
	case format != pcmTag:
		bodySize = 18 // WAVEFORMATEX includes a zero cbSize.
	}

	chunks := AppendChunk(nil, order, "fmt ", body[:bodySize])
	factAt := 0
	if format != pcmTag && options.Container != bw64Signature {
		factAt = len(chunks) + chunkHeader
		chunks = AppendChunk(chunks, order, "fact", make([]byte, 4))
	}
	metadata, err := encode.Build(ctx, config)
	if err != nil {
		return nil, err
	}
	if len(metadata) != 0 {
		chunks = AppendChunk(chunks, order, riffID3, metadata)
	}
	frames, known := config.FrameCount()
	header := waveFileHeader(chunks, factAt, int64(frameBytes), frames, known, options.Container)
	return OpenPCMEncoder(w, config, storage, header)
}

func waveStorage(encoding audio.Encoding, options WAVEOptions) (PCMStorage, uint16, error) {
	storage := PCMStorage{Order: binary.LittleEndian, Bits: options.ContainerBits}
	if options.ALaw || options.MuLaw {
		if encoding.Kind != audio.SignedPCM || encoding.Bits != 16 {
			return storage, 0, fmt.Errorf("%w: G.711 requires signed 16-bit PCM input", audio.ErrFormat)
		}
		storage.Bits = 8
		if options.ALaw {
			storage.Compand = EncodeALaw
			return storage, aLawTag, nil
		}
		storage.Compand = EncodeMuLaw
		return storage, muLawTag, nil
	}
	if encoding.Kind == audio.FloatPCM {
		if storage.Bits == 0 {
			storage.Bits = encoding.Bits
		}
		if storage.Bits == encoding.Bits && (storage.Bits == 32 || storage.Bits == 64) {
			return storage, floatTag, nil
		}
		return storage, 0, fmt.Errorf("%w: WAVE float storage must match 32- or 64-bit input", audio.ErrFormat)
	}
	if storage.Bits == 0 {
		storage.Bits = (encoding.Bits + 7) &^ 7
		if encoding.Kind == audio.SignedPCM {
			storage.Bits = max(storage.Bits, 16)
		}
	}
	integerWidth := storage.Bits == 16 || storage.Bits == 24 || storage.Bits == 32
	if encoding.Bits > 0 && encoding.Bits <= storage.Bits &&
		(encoding.Kind == audio.UnsignedPCM && storage.Bits == 8 || encoding.Kind == audio.SignedPCM && integerWidth) {
		return storage, pcmTag, nil
	}
	return storage, 0, fmt.Errorf("%w: WAVE needs unsigned 8-bit or signed 16-, 24-, or 32-bit storage with enough valid bits", audio.ErrFormat)
}

// waveChannelOrder returns the WAVEFORMATEXTENSIBLE mask and the order in
// which samples must be stored. An unpositioned layout uses a zero mask.
func waveChannelOrder(layout audio.Layout) (uint32, []int, error) {
	if slices.Equal(layout, audio.MonoLayout) {
		return 0, nil, nil
	}
	speakers := audio.LayoutFromMask(18, 0x3ffff)
	order := make([]int, 0, len(layout))
	var mask uint32
	for i, speaker := range speakers {
		if index := slices.Index(layout, speaker); index >= 0 {
			mask |= 1 << i
			order = append(order, index)
		}
	}
	if len(order) == len(layout) {
		for i, index := range order {
			if index != i {
				return mask, order, nil
			}
		}
		return mask, nil, nil
	}
	if slices.Equal(layout, audio.LayoutFromMask(len(layout), 0)) {
		return 0, nil, nil
	}
	return 0, nil, fmt.Errorf("%w: WAVE cannot describe channel layout %v", audio.ErrFormat, layout)
}

func waveFileHeader(chunks []byte, factAt int, frameBytes, frames int64, known bool, container string) PCMHeader {
	const riffMaxLength = math.MaxUint32 + 8
	const unextendedOverhead = fileHeader + chunkHeader
	// Round the RIFF size cap down for the final word-alignment byte.
	maxRIFFFrames := (int64(riffMaxLength&^1) - int64(len(chunks)) - unextendedOverhead) / frameBytes
	reserve64 := container == rf64Signature || container == bw64Signature ||
		container == "" && (!known || frames > maxRIFFFrames)

	order := binary.LittleEndian
	header := []byte("RIFF\x00\x00\x00\x00WAVE")
	maxFileSize := int64(riffMaxLength)
	if reserve64 {
		header = AppendChunk(header, order, "JUNK", make([]byte, ds64Size))
		maxFileSize = maxDataSize
	}
	if factAt != 0 {
		factAt += len(header)
	}
	header = append(header, chunks...)
	dataAt := len(header) + 4
	header = append(header, "data\x00\x00\x00\x00"...)
	return PCMHeader{
		Bytes:       header,
		MaxFileSize: maxFileSize,
		SetSizes: func(b []byte, fileSize, dataSize, frames int64) {
			riffSize := fileSize - 8
			if factAt != 0 {
				order.PutUint32(b[factAt:], uint32(min(frames, math.MaxUint32)))
			}
			if reserve64 && (container != "" || riffSize >= riffSize64) {
				signature := container
				if signature == "" {
					signature = rf64Signature
				}
				copy(b, signature)
				copy(b[fileHeader:], riffDS64)
				ds64 := b[fileHeader+chunkHeader:]
				order.PutUint64(ds64[0:], uint64(riffSize))
				order.PutUint64(ds64[8:], uint64(dataSize))
				if signature == rf64Signature {
					order.PutUint64(ds64[16:], uint64(frames))
				}
				order.PutUint32(b[4:], riffSize64)
				order.PutUint32(b[dataAt:], riffSize64)
				return
			}
			order.PutUint32(b[4:], uint32(riffSize))
			order.PutUint32(b[dataAt:], uint32(dataSize))
		},
	}
}
