// Package cdda registers physical audio CDs and BIN/CUE images with audio.
package cdda

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// FormatName and CUEFormatName identify the registered CD-DA routes.
const (
	FormatName    = "CD-DA"
	CUEFormatName = "BIN/CUE"
)

const (
	rate             = 44100
	sectorsPerSecond = 75
	framesPerSector  = rate / sectorsPerSecond
	bytesPerFrame    = 4
	sectorBytes      = framesPerSector * bytesPerFrame
	blockSectors     = 8
)

func init() {
	audio.RegisterInputFormat(CUEFormatName, isCUEFile, openImage)
	audio.RegisterInputFormat(FormatName, isDevice, openDevice)
}

func isDevice(input io.Reader) bool {
	file, ok := input.(*os.File)
	return ok && file != nil && isCDDevice(file)
}

func isCUEFile(input io.Reader) bool {
	file, ok := input.(*os.File)
	return ok && file != nil && strings.EqualFold(filepath.Ext(file.Name()), ".cue")
}

// OpenDrive opens a whole optical device for use with audio.NewDecoder.
// Typical paths are /dev/sr0 on Linux and /dev/rdiskN on macOS.
// The caller must close the returned file.
func OpenDrive(path string) (*os.File, error) { return openDrive(path) }

type readSectors func(dst []byte, start int64) error

type extent struct {
	number         int
	start, sectors int64
	read           readSectors
}

type cursor struct {
	ctx    context.Context
	tracks []extent
	total  int64
	track  int
	frame  int64 // Position within the current track.

	block  [blockSectors * sectorBytes]byte
	planes [2][blockSectors * framesPerSector]int32
	view   audio.Buffer[int32]
}

func newBackend(ctx context.Context, tracks []extent, closeInput func() error, config audio.DecodeConfig) (audio.DecodeBackend, error) {
	if len(tracks) == 0 {
		return audio.DecodeBackend{}, fmt.Errorf("%w: disc has no stereo audio tracks", audio.ErrUnsupportedFormat)
	}
	count := len(tracks)
	if tracks[0].number == 0 {
		count--
	}
	fields := []tag.SourceTag{{
		Namespace: "CDDA",
		Name:      "TRACKCOUNT",
		Values:    []string{strconv.Itoa(count)},
		Scope:     tag.ScopeAlbum,
		Key:       tag.TrackCount,
	}}
	if number, selected := config.Track(); selected {
		var match bool
		for i, track := range tracks {
			if track.number == number {
				tracks = tracks[i : i+1]
				match = true
				break
			}
		}
		if !match {
			return audio.DecodeBackend{}, fmt.Errorf("%w: disc has no audio track %d", audio.ErrInvalidTrack, number)
		}
		fields = append(fields, tag.SourceTag{
			Namespace: "CDDA",
			Name:      "TRACKNUMBER",
			Values:    []string{strconv.Itoa(number)},
			Scope:     tag.ScopeTrack,
			Key:       tag.TrackNumber,
		})
	}
	metadata := tag.NewMetadata(fields, nil)
	d := &cursor{ctx: ctx, tracks: tracks, view: make(audio.Buffer[int32], 2)}
	for _, track := range tracks {
		if track.sectors > (math.MaxInt64-d.total)/framesPerSector {
			return audio.DecodeBackend{}, fmt.Errorf("%w: CD presentation is too long", audio.ErrFormat)
		}
		d.total += track.sectors * framesPerSector
	}
	return audio.DecodeBackend{
		Format: audio.Format{
			RateHz:   rate,
			Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		},
		Read:       d.read,
		Close:      closeInput,
		Metadata:   func() tag.Metadata { return metadata },
		FrameCount: func() (int64, bool) { return d.total, true },
		SeekFrame:  d.seek,
	}, nil
}

func (d *cursor) read() (any, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.track == len(d.tracks) {
		return nil, io.EOF
	}
	track := d.tracks[d.track]
	sector := d.frame / framesPerSector
	sectors := min(blockSectors, track.sectors-sector)
	size := int(sectors) * sectorBytes
	block := d.block[:size]
	if err := track.read(block, track.start+sector); err != nil {
		return nil, fmt.Errorf("cdda: track %d, sector %d: %w", track.number, sector, err)
	}
	offset := int(d.frame % framesPerSector)
	block = block[offset*bytesPerFrame:]
	frames := len(block) / bytesPerFrame
	for i := range frames {
		pcm := block[i*bytesPerFrame : (i+1)*bytesPerFrame]
		d.planes[0][i] = int32(int16(binary.LittleEndian.Uint16(pcm)))
		d.planes[1][i] = int32(int16(binary.LittleEndian.Uint16(pcm[2:])))
	}
	for channel := range d.view {
		d.view[channel] = d.planes[channel][:frames]
	}
	d.frame += int64(frames)
	if d.frame == track.sectors*framesPerSector {
		d.track++
		d.frame = 0
	}
	return d.view, nil
}

func (d *cursor) seek(frame int64) error {
	if frame < 0 || frame > d.total {
		return fmt.Errorf("cdda: seek outside presentation: %d", frame)
	}
	for i, track := range d.tracks {
		length := track.sectors * framesPerSector
		if frame < length {
			d.track, d.frame = i, frame
			return nil
		}
		frame -= length
	}
	d.track, d.frame = len(d.tracks), 0
	return nil
}
