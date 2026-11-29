package codec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"sync"
	"unsafe"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// SACDOptions selects audio from the Scarlet Book table of contents.
// Zero selects the stereo area when present and reads the entire area.
type SACDOptions struct {
	Multichannel bool   // Select the multichannel area.
	Track        uint32 // Legacy one-based selection. audio.WithTrack takes precedence.
}

// OpenSACD reads DSD from a Super Audio CD image or readable disc device.
// The input must expose the decrypted SACD sectors. The caller owns input.
// Use [audio.WithTrack] for a numbered track or the first pregap. By default
// the source presents the entire area.
func OpenSACD(ctx context.Context, input io.ReaderAt, size int64, options SACDOptions, decodeOptions ...audio.DecodeOption) (audio.DSDSource, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selection, err := sacdTrackFromOptions(options, decodeOptions)
	if err != nil {
		return nil, err
	}
	source, err := openSACD(ctx, input, size, options, selection)
	if err != nil {
		return nil, err
	}
	return source, nil
}

func openSACD(ctx context.Context, input io.ReaderAt, size int64, options SACDOptions, selection sacdTrackSelection) (*sacdSource, error) {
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
	first, end, err := sacdTrackRange(ctx, api, disc, area, selection)
	if err != nil {
		api.freeDisc(disc)
		dsdCallbacks.values.Delete(token)
		return nil, err
	}
	var stream uintptr
	status = api.openRange(disc, area.slot, first, end, &stream)
	if status != 0 {
		api.freeDisc(disc)
		dsdCallbacks.values.Delete(token)
		return nil, sacdStatusError(ctx, "open audio", status)
	}
	frames := end - first
	format := audio.DSDFormat{
		RateHz: sacdRate, SampleCount: int64(frames) * sacdFrameBytes * 8,
		Layout: audio.LayoutFromMask(int(area.channels), 0),
	}
	bytesPerFrame := int(area.channels) * sacdFrameBytes
	r := &sacdDSDReader{ctx: ctx, api: api, disc: disc, stream: stream, frame: make([]byte, bytesPerFrame)}
	source := newDSDSource(ctx, r, format, int64(frames)*int64(bytesPerFrame), false, func() error {
		api.freeStream(stream)
		api.freeDisc(disc)
		dsdCallbacks.values.Delete(token)
		return nil
	})
	return &sacdSource{packedDSDSource: source, metadata: sacdTrackMetadata(area.tracks, selection)}, nil
}

type sacdTrackSelection struct {
	number   uint32
	selected bool
}

func sacdTrackFromOptions(options SACDOptions, decodeOptions []audio.DecodeOption) (sacdTrackSelection, error) {
	var config audio.DecodeConfig
	for _, option := range decodeOptions {
		if option == nil {
			return sacdTrackSelection{}, errors.New("audio: nil decode option")
		}
		if err := option(&config); err != nil {
			return sacdTrackSelection{}, err
		}
	}
	if _, selected := config.Track(); selected {
		return sacdTrackFromConfig(config)
	}
	return sacdTrackSelection{number: options.Track, selected: options.Track != 0}, nil
}

func sacdTrackFromConfig(config audio.DecodeConfig) (sacdTrackSelection, error) {
	number, selected := config.Track()
	if uint64(number) > math.MaxUint32 {
		return sacdTrackSelection{}, fmt.Errorf("%w: SACD track %d", audio.ErrInvalidTrack, number)
	}
	return sacdTrackSelection{number: uint32(number), selected: selected}, nil
}

func sacdTrackRange(ctx context.Context, api *scarletBookLibrary, disc uintptr, area scarletAreaInfo, selection sacdTrackSelection) (uint32, uint32, error) {
	if !selection.selected {
		return 0, area.frames, nil
	}
	number := max(selection.number, 1)
	if number > area.tracks {
		return 0, 0, fmt.Errorf("%w: no SACD track %d", audio.ErrInvalidTrack, selection.number)
	}
	var track scarletTrackInfo
	if status := api.track(disc, area.slot, number, &track); status != 0 {
		return 0, 0, sacdStatusError(ctx, "read track", status)
	}
	if selection.number == 0 {
		if track.start == 0 || track.start > area.frames {
			return 0, 0, fmt.Errorf("%w: SACD area has no first pregap", audio.ErrInvalidTrack)
		}
		return 0, track.start, nil
	}
	if track.frames == 0 || track.start > area.frames || track.frames > area.frames-track.start {
		return 0, 0, fmt.Errorf("%w: SACD track %d has no playable extent", audio.ErrInvalidTrack, number)
	}
	return track.start, track.start + track.frames, nil
}

type sacdSource struct {
	*packedDSDSource
	metadata tag.Metadata
}

func (s *sacdSource) Metadata() tag.Metadata { return s.metadata }

func sacdTrackMetadata(count uint32, selection sacdTrackSelection) tag.Metadata {
	fields := []tag.SourceTag{{
		Namespace: "SACD",
		Name:      "TRACKCOUNT",
		Values:    []string{strconv.FormatUint(uint64(count), 10)},
		Scope:     tag.ScopeAlbum,
		Key:       tag.TrackCount,
	}}
	if selection.selected {
		fields = append(fields, tag.SourceTag{
			Namespace: "SACD",
			Name:      "TRACKNUMBER",
			Values:    []string{strconv.FormatUint(uint64(selection.number), 10)},
			Scope:     tag.ScopeTrack,
			Key:       tag.TrackNumber,
		})
	}
	return tag.NewMetadata(fields, nil)
}

type scarletBookLibrary struct {
	version    func() uint32
	open       func(uintptr, uint64, uintptr, *uintptr) int32
	freeDisc   func(uintptr)
	discInfo   func(uintptr, *scarletDiscInfo) int32
	area       func(uintptr, uint32, *scarletAreaInfo) int32
	track      func(uintptr, uint32, uint32, *scarletTrackInfo) int32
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
	_, _, tracks                 uint32
}

type scarletTrackInfo struct {
	_, _, _, start, frames uint32
	_                      [8]byte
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
