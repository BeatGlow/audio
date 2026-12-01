package dsd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// CodecName is the canonical name for DSD audio.
const CodecName = "DSD"

const (
	sacdRate       = 2822400
	sacdFrameBytes = sacdRate / 75 / 8
)

// SACDOptions selects an audio area and an optional one-based track.
// Zero selects the stereo area when present and reads the entire area.
type SACDOptions struct {
	Multichannel bool   // Select the multichannel area.
	Track        uint32 // Legacy one-based selection. audio.WithTrack takes precedence.
}

// OpenSACD reads DSD from an image or a readable disc device. The input must
// expose decrypted SACD sectors. The caller owns input.
//
// Use [audio.WithTrack] for a numbered track or the first pregap. By default,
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
	return openSACD(ctx, input, size, options, selection)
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

type sacdSource struct {
	ctx       context.Context
	input     io.Reader
	format    audio.DSDFormat
	remaining int64
	close     func() error
	metadata  tag.Metadata
	closed    bool
}

func (s *sacdSource) DSDFormat() audio.DSDFormat {
	format := s.format
	format.Layout = append([]audio.Channel(nil), format.Layout...)
	return format
}

func (s *sacdSource) Metadata() tag.Metadata { return s.metadata }

func (s *sacdSource) Read(p []byte) (int, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if len(p) == 0 {
		return 0, nil
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.remaining == 0 {
		return 0, io.EOF
	}
	p = p[:min(len(p), int(s.remaining))]
	n, err := io.ReadFull(s.input, p)
	s.remaining -= int64(n)
	return n, err
}

func (s *sacdSource) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.close != nil {
		return s.close()
	}
	return nil
}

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
