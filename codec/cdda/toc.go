package cdda

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/BeatGlow/audio"
)

const (
	tocFormatRaw       = 2
	tocSize            = 8192
	trackMax           = 99
	leadOutPoint       = 0xa2
	controlData        = 4
	controlFourChannel = 8
)

var errTOC = errors.New("cdda: invalid table of contents")

type tocEntry struct {
	session byte
	control byte
	start   int64
}

func (e tocEntry) stereo() bool { return e.control&(controlData|controlFourChannel) == 0 }

func openDevice(ctx context.Context, input io.Reader, config audio.DecodeConfig) (audio.DecodeBackend, error) {
	file, ok := input.(*os.File)
	if !ok {
		return audio.DecodeBackend{}, audio.ErrUnsupportedFormat
	}
	toc, err := readDeviceTOC(file)
	if err != nil {
		return audio.DecodeBackend{}, fmt.Errorf("cdda: read table of contents from %s: %w", file.Name(), err)
	}
	return openTOC(ctx, toc, func(dst []byte, sector int64) error {
		return readDeviceAudio(file, dst, sector)
	}, config)
}

func openTOC(ctx context.Context, toc []byte, read readSectors, config audio.DecodeConfig) (audio.DecodeBackend, error) {
	tracks, err := parseTOC(toc, read)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	return newBackend(ctx, tracks, func() error { return nil }, config)
}

func parseTOC(data []byte, read readSectors) ([]extent, error) {
	const descriptorSize = 11
	if len(data) < 4 {
		return nil, errTOC
	}
	end := 2 + int(binary.BigEndian.Uint16(data))
	if end < 4 || end > len(data) || (end-4)%descriptorSize != 0 {
		return nil, errTOC
	}

	// MMC raw TOC (format 2) reports binary MSF and one lead-out per session.
	var entries [trackMax + 1]tocEntry
	var leadOut [256]int64
	lastTrack := 0
	for i := 4; i < end; i += descriptorSize {
		desc := data[i : i+descriptorSize]
		session, adr, point := desc[0], desc[1]>>4, int(desc[3])
		isTrack := point >= 1 && point <= trackMax
		if adr != 1 || (!isTrack && point != leadOutPoint) {
			continue
		}
		minute, second, sector := int64(desc[8]), int64(desc[9]), int64(desc[10])
		start := (minute*60+second)*sectorsPerSecond + sector - 2*sectorsPerSecond
		if session == 0 || second >= 60 || sector >= sectorsPerSecond || start < 0 {
			return nil, errTOC
		}
		if point == leadOutPoint {
			if leadOut[session] != 0 && leadOut[session] != start {
				return nil, errTOC
			}
			leadOut[session] = start
			continue
		}
		entry := tocEntry{session: session, control: desc[1] & 0xf, start: start}
		if prior := entries[point]; prior.session != 0 && prior != entry {
			return nil, errTOC
		}
		entries[point] = entry
		lastTrack = max(lastTrack, point)
	}

	var tracks []extent
	for number := 1; number <= lastTrack; number++ {
		entry := entries[number]
		if entry.session == 0 || !entry.stereo() {
			continue
		}
		trackEnd := leadOut[entry.session]
		if number < lastTrack && entries[number+1].session == entry.session {
			trackEnd = min(trackEnd, entries[number+1].start)
		}
		if trackEnd <= entry.start {
			return nil, fmt.Errorf("%w: bounds of track %d", errTOC, number)
		}
		if number == 1 && entry.start > 0 {
			tracks = append(tracks, extent{sectors: entry.start, read: read})
		}
		tracks = append(tracks, extent{
			number:  number,
			start:   entry.start,
			sectors: trackEnd - entry.start,
			read:    read,
		})
	}
	return tracks, nil
}
