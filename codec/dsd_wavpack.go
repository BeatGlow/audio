package codec

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/BeatGlow/audio"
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
		if length > end-offset {
			break
		}
		switch id & 0x3f {
		case 0x0e: // DSD block starts with the multiplier's base-two logarithm.
			if length >= 2 {
				_, err := input.ReadAt(word[:1], offset)
				multiplier, found = word[0], err == nil && word[0] < 16
			}
		case 0x27: // Optional explicit base rate.
			if length == 4 {
				if _, err := input.ReadAt(word[:4], offset); err == nil {
					baseRate = binary.LittleEndian.Uint32(word[:]) & 0x00ffffff
					if id&0x40 == 0 {
						baseRate = binary.LittleEndian.Uint32(word[:])
					}
				}
			}
		}
		if found && baseRate != 0 {
			rate := uint64(baseRate) << (multiplier + 3)
			if rate <= math.MaxUint32 && supportedDSDRate(uint32(rate)) {
				return SourceFormat{Codec: CodecDSD, SampleRateHz: int(rate)}
			}
			break
		}
		offset += length
	}
	return SourceFormat{}
}

// WavpackStreamReader64, in ABI field order. libwavpack retains its address.
type wavPackCallbacks struct {
	read, _, position, seekAbsolute, seekRelative uintptr
	pushBack, length, canSeek, _, _               uintptr
}

type wavPackDSDLibrary struct {
	open        func(*wavPackCallbacks, uintptr, uintptr, *byte, int32, int32) uintptr
	close       func(uintptr) uintptr
	unpack      func(uintptr, *int32, uint32) uint32
	rate        func(uintptr) uint32
	samples     func(uintptr) int64
	channels    func(uintptr) int32
	channelMask func(uintptr) int32
	qualify     func(uintptr) int32
	errors      func(uintptr) int32
	reader      wavPackCallbacks
	pin         runtime.Pinner
}

var loadWavPackDSD = sync.OnceValues(func() (*wavPackDSDLibrary, error) {
	api := &wavPackDSDLibrary{}
	err := loadDSDLibrary("BEATGLOW_WAVPACK_LIBRARY", "libwavpack.so.1", "libwavpack.1.dylib", []dsdSymbol{
		{name: "WavpackOpenFileInputEx64", dest: &api.open},
		{name: "WavpackCloseFile", dest: &api.close},
		{name: "WavpackUnpackSamples", dest: &api.unpack},
		{name: "WavpackGetNativeSampleRate", dest: &api.rate},
		{name: "WavpackGetNumSamples64", dest: &api.samples},
		{name: "WavpackGetNumChannels", dest: &api.channels},
		{name: "WavpackGetChannelMask", dest: &api.channelMask},
		{name: "WavpackGetQualifyMode", dest: &api.qualify},
		{name: "WavpackGetNumErrors", dest: &api.errors},
	})
	if err != nil {
		return nil, err
	}
	api.reader = wavPackCallbacks{
		read:         dsdNativeCallback(wavPackRead),
		position:     dsdNativeCallback(wavPackPosition),
		seekAbsolute: dsdNativeCallback(func(uintptr, int64) int32 { return -1 }),
		seekRelative: dsdNativeCallback(func(uintptr, int64, int32) int32 { return -1 }),
		pushBack:     dsdNativeCallback(wavPackPushBack),
		length:       dsdNativeCallback(func(uintptr) int64 { return 0 }),
		canSeek:      dsdNativeCallback(func(uintptr) int32 { return 0 }),
	}
	api.pin.Pin(&api.reader)
	return api, nil
})

type wavPackInput struct {
	reader *bufio.Reader
	offset int64
	err    error
}

func wavPackRead(id uintptr, data *byte, size int32) int32 {
	source, ok := dsdCallbacks.values.Load(id)
	if !ok || size <= 0 {
		return 0
	}
	input := source.(*wavPackInput)
	n, err := io.ReadFull(input.reader, unsafe.Slice(data, int(size)))
	input.offset += int64(n)
	input.err = err
	return int32(n)
}

func wavPackPosition(id uintptr) int64 {
	if source, ok := dsdCallbacks.values.Load(id); ok {
		return source.(*wavPackInput).offset
	}
	return -1
}

func wavPackPushBack(id uintptr, value int32) int32 {
	if source, ok := dsdCallbacks.values.Load(id); ok {
		input := source.(*wavPackInput)
		if err := input.reader.UnreadByte(); err == nil {
			input.offset--
			return value
		}
	}
	return -1
}

func openWavPackDSD(ctx context.Context, input io.Reader) (audio.DSDSource, error) {
	api, err := loadWavPackDSD()
	if err != nil {
		return nil, err
	}
	source := &wavPackInput{reader: bufio.NewReader(probeReader{ctx: ctx, reader: input})}
	token := addDSDCallback(source)
	const openNative = 0x100
	var diagnostic [80]byte
	handle := api.open(&api.reader, token, 0, &diagnostic[0], openNative, 0)
	if handle == 0 {
		dsdCallbacks.values.Delete(token)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: WavPack: %s", audio.ErrUnsupportedFormat, strings.TrimRight(string(diagnostic[:]), "\x00"))
	}
	closeInput := func() error {
		api.close(handle)
		dsdCallbacks.values.Delete(token)
		return nil
	}
	channels, samples := int(api.channels(handle)), api.samples(handle)
	// libwavpack returns MSB-first bytes even for files made from LSB-first DSF.
	const dsdQualifyMode = 0x30
	if api.qualify(handle)&dsdQualifyMode == 0 || channels < 1 || channels > maxDSDChannels ||
		samples < 0 || samples > math.MaxInt64/8 {
		_ = closeInput()
		return nil, fmt.Errorf("%w: WavPack DSD requires a known sample count and supported channel count", audio.ErrUnsupportedFormat)
	}
	format := audio.DSDFormat{
		RateHz: int(api.rate(handle)), SampleCount: samples * 8,
		Layout: audio.LayoutFromMask(channels, uint32(api.channelMask(handle))),
	}
	size, err := dsdByteSize(format)
	if err != nil {
		_ = closeInput()
		return nil, err
	}
	r := &wavPackDSDReader{
		api: api, handle: handle, input: source, channels: channels,
		words: make([]int32, channels*4096), bytes: make([]byte, channels*4096),
	}
	return newDSDSource(ctx, r, format, size, false, closeInput), nil
}

type wavPackDSDReader struct {
	api            *wavPackDSDLibrary
	handle         uintptr
	input          *wavPackInput
	channels       int
	words          []int32
	bytes, pending []byte
}

func (r *wavPackDSDReader) Read(p []byte) (int, error) {
	if len(r.pending) == 0 {
		frames := r.api.unpack(r.handle, &r.words[0], uint32(len(r.words)/r.channels))
		if r.api.errors(r.handle) != 0 || int(frames) > len(r.words)/r.channels {
			return 0, fmt.Errorf("WavPack DSD block could not be decoded")
		}
		if frames == 0 {
			if r.input.err != nil {
				return 0, r.input.err
			}
			return 0, io.EOF
		}
		r.pending = r.bytes[:int(frames)*r.channels]
		for i := range r.pending {
			r.pending[i] = byte(r.words[i])
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
