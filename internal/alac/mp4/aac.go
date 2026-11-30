package mp4

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
)

const (
	boxAAC             = "mp4a"
	boxESDescriptor    = "esds"
	boxMovieExtends    = "mvex"
	boxEdit            = "edts"
	boxEditList        = "elst"
	boxSampleGroupDesc = "sgpd"
	boxSampleGroup     = "sbgp"
	boxSoundExtension  = "wave"
	rollGroupType      = "roll"

	esDescriptorTag           = 0x03
	decoderConfigTag          = 0x04
	decoderSpecificInfoTag    = 0x05
	slConfigTag               = 0x06
	mpeg4AudioObjectType      = 0x40
	audioStreamType           = 0x05
	decoderConfigHeaderLength = 13
	maxAudioConfig            = 4096
)

// AACTrack describes a progressive MPEG-4 AAC track. MediaDuration and
// EditStart use Timescale. EditDuration uses MovieTimescale.
type AACTrack struct {
	Config         []byte
	Samples        []SampleInfo
	Timescale      uint32
	MediaDuration  uint64
	MovieTimescale uint32
	EditStart      uint64
	EditDuration   uint64
	HasEdit        bool
}

// FindAACTrack indexes a single, self-contained AAC sound track with at most
// one presentation edit. Other MP4 layouts return audio.ErrUnsupportedFormat.
func FindAACTrack(ctx context.Context, r io.ReadSeeker) (AACTrack, error) {
	movie, media, err := locateMovie(ctx, r)
	if errors.Is(err, ErrNoALACTrack) {
		return AACTrack{}, audio.ErrUnsupportedFormat
	}
	if err != nil {
		return AACTrack{}, err
	}
	if fragments, err := child(movie, boxMovieExtends); err != nil {
		return AACTrack{}, err
	} else if fragments != nil {
		return AACTrack{}, audio.ErrUnsupportedFormat
	}
	track, err := singleSoundTrack(movie)
	if err != nil {
		return AACTrack{}, err
	}
	table, err := sampleTable(track)
	if err != nil {
		return AACTrack{}, err
	}
	if table == nil || len(table.descriptions) < 8 ||
		binary.BigEndian.Uint32(table.descriptions[4:]) != 1 {
		return AACTrack{}, audio.ErrUnsupportedFormat
	}
	entry, index, err := table.sampleEntry(boxAAC)
	if err != nil {
		return AACTrack{}, err
	}
	if entry == nil {
		return AACTrack{}, audio.ErrUnsupportedFormat
	}
	config, err := aacSampleConfig(entry)
	if err != nil {
		return AACTrack{}, err
	}
	mdia, err := child(track, boxMedia)
	if err != nil {
		return AACTrack{}, err
	}
	if err := selfContainedMedia(mdia, binary.BigEndian.Uint16(entry[6:])); err != nil {
		return AACTrack{}, err
	}
	mediaScale, err := trackTimescale(mdia, boxMediaHeader)
	if err != nil {
		return AACTrack{}, err
	}
	movieScale, err := trackTimescale(movie, boxMovieHeader)
	if err != nil {
		return AACTrack{}, err
	}
	start, length, hasEdit, err := presentationEdit(track)
	if err != nil {
		return AACTrack{}, err
	}
	samples, err := table.index(ctx, index, media)
	if err != nil {
		return AACTrack{}, err
	}
	duration, err := table.aacDuration(uint32(len(samples)))
	if err != nil {
		return AACTrack{}, err
	}
	if hasEdit && (start > duration || (start == duration && length != 0)) {
		return AACTrack{}, fmt.Errorf("mp4: presentation starts beyond AAC media")
	}
	return AACTrack{
		Config: bytes.Clone(config), Samples: samples,
		Timescale: mediaScale, MediaDuration: duration, MovieTimescale: movieScale,
		EditStart: start, EditDuration: length, HasEdit: hasEdit,
	}, nil
}

func singleSoundTrack(movie []byte) ([]byte, error) {
	var selected []byte
	err := walkBoxes(movie, func(kind [4]byte, track []byte) error {
		if string(kind[:]) != boxTrack {
			return nil
		}
		media, err := child(track, boxMedia)
		if err != nil {
			return err
		}
		handler, err := child(media, boxHandler)
		if err != nil {
			return err
		}
		if len(handler) < 12 || string(handler[8:12]) != audioHandler {
			return nil
		}
		if selected != nil {
			return audio.ErrUnsupportedFormat
		}
		selected = track
		return nil
	})
	if err != nil {
		return nil, err
	}
	if selected == nil {
		return nil, audio.ErrUnsupportedFormat
	}
	return selected, nil
}

func selfContainedMedia(media []byte, index uint16) error {
	for _, name := range []string{boxMediaInfo, boxDataInfo, boxDataReference} {
		var err error
		media, err = child(media, name)
		if err != nil {
			return err
		}
	}
	if len(media) < 8 || index == 0 || uint32(index) > binary.BigEndian.Uint32(media[4:]) {
		return audio.ErrUnsupportedFormat
	}
	media = media[8:]
	for i := uint16(1); ; i++ {
		h, err := parseHeader(media, int64(len(media)))
		if err != nil {
			return err
		}
		if i == index {
			body := media[h.headerSize:h.size]
			if string(h.kind[:]) == boxDataURL && len(body) == 4 && binary.BigEndian.Uint32(body) == 1 {
				return nil
			}
			return audio.ErrUnsupportedFormat
		}
		media = media[h.size:]
	}
}

func trackTimescale(parent []byte, name string) (uint32, error) {
	entry, err := child(parent, name)
	if err != nil {
		return 0, err
	}
	offset := 12
	if len(entry) == 0 {
		return 0, errLayout
	}
	switch entry[0] {
	case 0:
	case 1:
		offset += 8
	default:
		return 0, audio.ErrUnsupportedFormat
	}
	if len(entry) < offset+4 {
		return 0, errLayout
	}
	scale := binary.BigEndian.Uint32(entry[offset:])
	if scale == 0 {
		return 0, errLayout
	}
	return scale, nil
}

func presentationEdit(track []byte) (start, duration uint64, present bool, err error) {
	container, err := child(track, boxEdit)
	if err != nil || container == nil {
		return 0, 0, false, err
	}
	edit, err := child(container, boxEditList)
	if err != nil {
		return 0, 0, false, err
	}
	if len(edit) < 8 {
		return 0, 0, false, errLayout
	}
	if binary.BigEndian.Uint32(edit[4:]) != 1 {
		return 0, 0, false, audio.ErrUnsupportedFormat
	}
	var rate uint32
	switch edit[0] {
	case 0:
		if len(edit) < 20 {
			return 0, 0, false, errLayout
		}
		duration = uint64(binary.BigEndian.Uint32(edit[8:]))
		start = uint64(int64(int32(binary.BigEndian.Uint32(edit[12:]))))
		rate = binary.BigEndian.Uint32(edit[16:])
	case 1:
		if len(edit) < 28 {
			return 0, 0, false, errLayout
		}
		duration = binary.BigEndian.Uint64(edit[8:])
		start = binary.BigEndian.Uint64(edit[16:])
		rate = binary.BigEndian.Uint32(edit[24:])
	default:
		return 0, 0, false, audio.ErrUnsupportedFormat
	}
	if start > math.MaxInt64 || rate != 1<<16 {
		return 0, 0, false, audio.ErrUnsupportedFormat
	}
	return start, duration, true, nil
}

func (t *tables) aacDuration(samples uint32) (uint64, error) {
	if t.timing == nil {
		return 0, audio.ErrUnsupportedFormat
	}
	if t.duplicateTiming {
		return 0, errLayout
	}
	rows, err := tableRows(t.timing, 8)
	if err != nil {
		return 0, err
	}
	var duration uint64
	for len(rows) != 0 {
		count := binary.BigEndian.Uint32(rows)
		ticks := binary.BigEndian.Uint32(rows[4:])
		if count > samples {
			return 0, errLayout
		}
		samples -= count
		duration += uint64(count) * uint64(ticks)
		rows = rows[8:]
	}
	if samples != 0 {
		return 0, errLayout
	}
	return duration, nil
}

func aacSampleConfig(entry []byte) ([]byte, error) {
	const audioEntrySize = 28
	if len(entry) < audioEntrySize {
		return nil, errLayout
	}
	offset := audioEntrySize
	switch binary.BigEndian.Uint16(entry[8:]) {
	case 0:
	case 1:
		offset += 16 // QuickTime sound sample description version 1.
	default:
		return nil, audio.ErrUnsupportedFormat
	}
	if len(entry) < offset {
		return nil, errLayout
	}
	esds, err := child(entry[offset:], boxESDescriptor)
	if err != nil {
		return nil, err
	}
	if esds == nil {
		wave, err := child(entry[offset:], boxSoundExtension)
		if err != nil {
			return nil, err
		}
		esds, err = child(wave, boxESDescriptor)
		if err != nil {
			return nil, err
		}
	}
	return parseESDescriptor(esds)
}

// ISO/IEC 14496-1 wraps the decoder configuration in nested descriptors with
// base-128 lengths. ES_Descriptor can include optional fields before its children.
func parseESDescriptor(esds []byte) ([]byte, error) {
	if len(esds) < 4 || binary.BigEndian.Uint32(esds) != 0 {
		return nil, errLayout
	}
	es, err := descriptor(esds[4:], esDescriptorTag)
	if err != nil || len(es) < 3 {
		return nil, errLayout
	}
	flags := es[2]
	offset := 3
	if flags&0x80 != 0 {
		offset += 2 // dependsOn_ES_ID
	}
	if flags&0x40 != 0 {
		if offset >= len(es) {
			return nil, errLayout
		}
		offset += 1 + int(es[offset]) // URLlength and URLstring
	}
	if flags&0x20 != 0 {
		offset += 2 // OCR_ES_Id
	}
	if offset > len(es) {
		return nil, errLayout
	}
	config, err := descriptor(es[offset:], decoderConfigTag)
	if err != nil || len(config) < decoderConfigHeaderLength {
		return nil, errLayout
	}
	if config[0] != mpeg4AudioObjectType || config[1]>>2 != audioStreamType {
		return nil, audio.ErrUnsupportedFormat
	}
	asc, err := descriptor(config[decoderConfigHeaderLength:], decoderSpecificInfoTag)
	if err != nil || len(asc) < 2 || len(asc) > maxAudioConfig {
		return nil, errLayout
	}
	return asc, nil
}

func descriptor(data []byte, tag byte) ([]byte, error) {
	for len(data) >= 2 {
		kind := data[0]
		data = data[1:]
		var size int
		for i := 0; ; i++ {
			if len(data) == 0 || i == 4 {
				return nil, errLayout
			}
			v := data[0]
			data = data[1:]
			size = size<<7 | int(v&0x7f)
			if v&0x80 == 0 {
				break
			}
		}
		if size > len(data) {
			return nil, errLayout
		}
		if kind == tag {
			return data[:size], nil
		}
		data = data[size:]
	}
	return nil, errLayout
}
