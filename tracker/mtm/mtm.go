// Package mtm loads MultiTracker modules with reusable tracks and PCM samples.
package mtm

import (
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/tracker/internal/module"
)

const (
	headerSize       = 66
	sampleHeaderSize = 37
	maxChannels      = 32
	trackRows        = 64
	trackSize        = trackRows * 3
	orderTableSize   = 128
)

// Cell holds a native pitch, one-based sample number, and effect command.
type Cell struct {
	Note, Sample, Effect, Param uint8
}

// Track stores the rows that a pattern can assign to a channel.
type Track [trackRows]Cell

// Pattern holds one-based track references. Zero selects an empty track.
type Pattern [maxChannels]uint16

// Sample describes unsigned PCM decoded into normalized mono frames.
// FineTune is signed and measured in eighths of a semitone. LoopStart and
// LoopEnd retain the byte offsets from the file header.
type Sample struct {
	Name               string
	FineTune           int8
	Volume             uint8
	Bits               int
	LoopStart, LoopEnd int64
	PCM                audio.Buffer[float64]
}

// Module contains the order list, reusable tracks, and sample bank.
type Module struct {
	Title          string
	Version        uint8
	Rows, Channels int
	Pan            [maxChannels]uint8
	Orders         []uint8
	Tracks         []Track
	Patterns       []Pattern
	Comments       string
	Samples        []Sample
}

// Load reads a module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	data, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse validates and decodes an MTM file.
func Parse(data []byte) (*Module, error) {
	if len(data) > module.MaxFileSize {
		return nil, errors.New("MTM file exceeds 256 MiB")
	}
	header, err := module.Span(data, 0, headerSize)
	if err != nil {
		return nil, err
	}
	if string(header[:3]) != "MTM" || header[3] >= 0x20 {
		return nil, errors.New("invalid MTM signature or version")
	}
	trackCount, patternCount := module.U16(header[24:]), int(header[26])+1
	orderCount, sampleCount := int(header[27])+1, int(header[30])
	rows, channels := int(header[32]), int(header[33])
	if orderCount > orderTableSize || rows > trackRows || channels == 0 || channels > maxChannels {
		return nil, fmt.Errorf("invalid MTM dimensions: %d orders, %d rows, %d channels", orderCount, rows, channels)
	}
	if rows == 0 {
		rows = trackRows
	}
	m := &Module{
		Title:    module.Name(header[4:24]),
		Version:  header[3],
		Rows:     rows,
		Channels: channels,
	}
	for ch := range channels {
		m.Pan[ch] = header[34+ch] & 15
	}

	descriptorBytes := sampleCount * sampleHeaderSize
	trackBytes := trackCount * trackSize
	patternBytes := patternCount * maxChannels * 2
	commentBytes := module.U16(header[28:])
	metadata, err := module.Span(
		data,
		headerSize,
		int64(descriptorBytes+orderTableSize+trackBytes+patternBytes+commentBytes),
	)
	if err != nil {
		return nil, fmt.Errorf("MTM metadata: %w", err)
	}
	descriptors := metadata[:descriptorBytes]
	metadata = metadata[descriptorBytes:]
	m.Orders = append([]uint8(nil), metadata[:orderCount]...)
	for i, pattern := range m.Orders {
		if int(pattern) >= patternCount {
			return nil, fmt.Errorf("MTM order %d refers to missing pattern %d", i, pattern)
		}
	}
	metadata = metadata[orderTableSize:]
	m.Tracks = make([]Track, trackCount)
	for i := range m.Tracks {
		for row := range trackRows {
			b := metadata[:3]
			metadata = metadata[3:]
			m.Tracks[i][row] = Cell{
				Note:   b[0] >> 2,
				Sample: (b[0]&3)<<4 | b[1]>>4,
				Effect: b[1] & 15,
				Param:  b[2],
			}
		}
	}
	m.Patterns = make([]Pattern, patternCount)
	for i := range m.Patterns {
		for ch := range maxChannels {
			ref := module.U16(metadata)
			metadata = metadata[2:]
			if ch >= m.Channels {
				continue
			}
			if ref > trackCount {
				return nil, fmt.Errorf("MTM pattern %d channel %d refers to missing track %d", i, ch, ref)
			}
			m.Patterns[i][ch] = uint16(ref)
		}
	}
	m.Comments = string(metadata)
	offset := int64(headerSize + descriptorBytes + orderTableSize + trackBytes + patternBytes + commentBytes)
	m.Samples, err = parseSamples(data, offset, descriptors)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func parseSamples(data []byte, offset int64, descriptors []byte) ([]Sample, error) {
	samples := make([]Sample, len(descriptors)/sampleHeaderSize)
	budget := module.MaxPCMValues
	for i := range samples {
		h := descriptors[i*sampleHeaderSize:][:sampleHeaderSize]
		length := module.U32(h[22:])
		width := 1 + int(h[36]&1)
		frames := length / int64(width)
		s := Sample{
			Name:      module.Name(h[:22]),
			FineTune:  int8(h[34]),
			Volume:    min(h[35], 64),
			Bits:      8 * width,
			LoopStart: module.U32(h[26:]),
			LoopEnd:   module.U32(h[30:]),
		}
		if _, err := module.Span(data, offset, length); err != nil {
			return nil, fmt.Errorf("MTM sample %d: %w", i+1, err)
		}
		if err := module.ReservePCM(&budget, frames); err != nil {
			return nil, fmt.Errorf("MTM sample %d: %w", i+1, err)
		}
		if frames > 0 {
			var err error
			s.PCM, err = module.PCM(data, offset, frames, 1, width, false, false, false)
			if err != nil {
				return nil, fmt.Errorf("MTM sample %d: %w", i+1, err)
			}
		}
		samples[i] = s
		offset += length
	}
	return samples, nil
}
