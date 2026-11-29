package codec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// SACDOptions selects audio from the Scarlet Book table of contents.
// Zero selects the stereo area when present and reads the entire area.
type SACDOptions struct {
	Multichannel bool   // Select the multichannel area.
	Track        uint32 // One-based track number, or zero for the entire area.
}

// OpenSACD reads DSD from a Super Audio CD image or readable disc device.
// The input must expose the decrypted SACD sectors. The caller owns input.
func OpenSACD(ctx context.Context, input io.ReaderAt, size int64, options SACDOptions) (audio.DSDSource, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input == nil || size <= 0 {
		return nil, fmt.Errorf("%w: SACD requires a sized positional reader", audio.ErrFormat)
	}
	api, err := loadScarletBook()
	if err != nil {
		return nil, err
	}
	reader := &sacdCallbackInput{ctx: ctx, input: input}
	token := addDSDCallback(reader)
	var disc uintptr
	status := api.open(api.readAt, uint64(size), token, &disc)
	if status != 0 {
		dsdCallbacks.values.Delete(token)
		return nil, sacdStatusError(ctx, "open", status)
	}
	area, err := sacdArea(api, disc, options.Multichannel)
	if err != nil {
		api.freeDisc(disc)
		dsdCallbacks.values.Delete(token)
		return nil, err
	}
	frames := area.frames
	var stream uintptr
	if options.Track != 0 {
		var track scarletTrackInfo
		status = api.track(disc, area.slot, options.Track, &track)
		if status == 0 {
			status = api.openTrack(disc, area.slot, options.Track, &stream)
		}
		frames = track.frames
	} else {
		status = api.openRange(disc, area.slot, 0, frames, &stream)
	}
	if status != 0 {
		api.freeDisc(disc)
		dsdCallbacks.values.Delete(token)
		return nil, sacdStatusError(ctx, "open audio", status)
	}
	format := audio.DSDFormat{
		RateHz: sacdRate, SampleCount: int64(frames) * sacdFrameBytes * 8,
		Layout: audio.LayoutFromMask(int(area.channels), 0),
	}
	bytesPerFrame := int(area.channels) * sacdFrameBytes
	r := &sacdDSDReader{ctx: ctx, api: api, disc: disc, stream: stream, frame: make([]byte, bytesPerFrame)}
	return newDSDSource(ctx, r, format, int64(frames)*int64(bytesPerFrame), false, func() error {
		api.freeStream(stream)
		api.freeDisc(disc)
		dsdCallbacks.values.Delete(token)
		return nil
	}), nil
}

type scarletBookLibrary struct {
	version    func() uint32
	open       func(uintptr, uint64, uintptr, *uintptr) int32
	freeDisc   func(uintptr)
	discInfo   func(uintptr, *scarletDiscInfo) int32
	area       func(uintptr, uint32, *scarletAreaInfo) int32
	track      func(uintptr, uint32, uint32, *scarletTrackInfo) int32
	openTrack  func(uintptr, uint32, uint32, *uintptr) int32
	openRange  func(uintptr, uint32, uint32, uint32, *uintptr) int32
	read       func(uintptr, uintptr, *byte, uintptr, uintptr) int32
	freeStream func(uintptr)
	dstDecode  func(*byte, uintptr, uint32, *byte, uintptr, *uint32) int32
	readAt     uintptr
}

// These structs mirror ABI version 2's fixed-width layouts.
type scarletDiscInfo struct {
	_        [3]uint64
	areas, _ uint32
}

type scarletAreaInfo struct {
	slot                         uint32
	_, _, _                      uint32
	channels, _, sampleFrequency uint32
	_, _                         uint32
	frames                       uint32
	_, _, _                      uint32
}

type scarletTrackInfo struct {
	_, _, _, _, frames uint32
	_                  [8]byte
}

var loadScarletBook = sync.OnceValues(func() (*scarletBookLibrary, error) {
	api := &scarletBookLibrary{}
	err := loadDSDLibrary("BEATGLOW_SCARLETBOOK_LIBRARY", "libscarletbook_ffi.so.2", "libscarletbook_ffi.2.dylib", []dsdSymbol{
		{name: "sb_abi_version", dest: &api.version},
		{name: "sb_disc_open_callbacks_at", dest: &api.open},
		{name: "sb_disc_free", dest: &api.freeDisc},
		{name: "sb_disc_info", dest: &api.discInfo},
		{name: "sb_disc_area", dest: &api.area},
		{name: "sb_track_info", dest: &api.track},
		{name: "sb_track_audio_open", dest: &api.openTrack},
		{name: "sb_range_audio_open", dest: &api.openRange},
		{name: "sb_track_audio_read", dest: &api.read},
		{name: "sb_track_audio_free", dest: &api.freeStream},
		{name: "sb_dst_decode", dest: &api.dstDecode},
	})
	if err != nil {
		return nil, err
	}
	if version := api.version(); version != 2 {
		return nil, fmt.Errorf("%w: Scarletbook ABI %d, need ABI 2", ErrDSDLibraryUnavailable, version)
	}
	api.readAt = dsdNativeCallback(sacdReadAt)
	return api, nil
})

type sacdCallbackInput struct {
	ctx   context.Context
	input io.ReaderAt
}

func sacdReadAt(token uintptr, offset uint64, data *byte, size uintptr) int64 {
	source, ok := dsdCallbacks.values.Load(token)
	if !ok || offset > math.MaxInt64 || size > math.MaxInt {
		return -1
	}
	input := source.(*sacdCallbackInput)
	if input.ctx.Err() != nil {
		return -1
	}
	n, err := input.input.ReadAt(unsafe.Slice(data, int(size)), int64(offset))
	if err != nil && !errors.Is(err, io.EOF) {
		return -1
	}
	return int64(n)
}

func sacdArea(api *scarletBookLibrary, disc uintptr, multichannel bool) (scarletAreaInfo, error) {
	var info scarletDiscInfo
	if status := api.discInfo(disc, &info); status != 0 {
		return scarletAreaInfo{}, fmt.Errorf("SACD disc information: Scarletbook status %d", status)
	}
	var fallback scarletAreaInfo
	for i := range min(info.areas, 2) {
		var area scarletAreaInfo
		if status := api.area(disc, i, &area); status != 0 {
			return scarletAreaInfo{}, fmt.Errorf("SACD area information: Scarletbook status %d", status)
		}
		if area.channels < 1 || area.channels > 6 || area.sampleFrequency != 4 {
			continue
		}
		if (!multichannel && area.slot == 0) || (multichannel && area.slot == 1) {
			return area, nil
		}
		fallback = area
	}
	if !multichannel && fallback.channels != 0 {
		return fallback, nil
	}
	return scarletAreaInfo{}, fmt.Errorf("%w: requested SACD audio area unavailable", audio.ErrUnsupportedFormat)
}

func sacdStatusError(ctx context.Context, action string, status int32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%s SACD: Scarletbook status %d", action, status)
}

type sacdDSDReader struct {
	ctx            context.Context
	api            *scarletBookLibrary
	disc, stream   uintptr
	frame, pending []byte
}

func (r *sacdDSDReader) Read(p []byte) (int, error) {
	if len(r.pending) == 0 {
		switch status := r.api.read(r.stream, r.disc, &r.frame[0], uintptr(len(r.frame)), 0); status {
		case 0:
			r.pending = r.frame
		case 1:
			return 0, io.EOF
		default:
			return 0, sacdStatusError(r.ctx, "decode", status)
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
