// Package stm loads Scream Tracker 2 embedded-sample modules.
package stm

import (
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/tracker/internal/module"
)

const (
	channels    = 4
	rows        = 64
	instruments = 31
)

// Cell is one decoded STM note, volume and effect. Note 254 cuts the
// current voice. Note 255 and volume 65 stand for omitted fields.
type Cell struct {
	Note, Instrument, Volume, Command, Param uint8
}

// Pattern contains one STM pattern in playback order.
type Pattern [rows][channels]Cell

// Sample holds the signed mono sample and native loop boundaries.
// LoopEnd 65535 means the sample is a one-shot.
type Sample struct {
	Filename                                     string
	DataOffset, Length, LoopStart, LoopEnd, Rate int
	Volume                                       uint8
	PCM                                          []int8
}

// Module holds an STM score and its embedded instruments.
// Tempo stores the speed and tempo adjustment as a byte with two nibbles.
type Module struct {
	Title, Tracker      string
	Version             int
	Tempo, GlobalVolume uint8
	Orders              []uint8
	Patterns            []Pattern
	Samples             [instruments]Sample
}

// Load reads an STM module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	raw, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

// Parse validates and decodes the on-disk Scream Tracker 2 module.
func Parse(raw []byte) (*Module, error) {
	if len(raw) > module.MaxFileSize {
		return nil, errors.New("STM file exceeds 256 MiB")
	}
	const headerSize = 48
	const sampleHeaderSize = 32
	header, err := module.Span(raw, 0, headerSize)
	if err != nil {
		return nil, err
	}
	if header[29] != 2 || header[28] != 26 && header[28] != 2 {
		return nil, errors.New("invalid STM module type or DOS marker")
	}
	for _, b := range header[20:28] {
		if b < 32 || b >= 127 {
			return nil, errors.New("invalid STM tracker identifier")
		}
	}
	version := int(header[30])*100 + int(header[31])
	if version != 200 && version != 210 && version != 220 && version != 221 {
		return nil, fmt.Errorf("unsupported STM version %d.%02d", header[30], header[31])
	}
	count := int(header[33])
	if count == 0 || count > 64 {
		return nil, errors.New("invalid STM pattern count")
	}
	orderCount := 128
	if version == 200 {
		orderCount = 64
	}
	m := &Module{
		Title:        module.Name(header[:20]),
		Tracker:      module.Name(header[20:28]),
		Version:      version,
		Tempo:        decodeTempo(header[32], version),
		GlobalVolume: 64,
		Patterns:     make([]Pattern, count),
	}
	if m.Tempo == 0 {
		m.Tempo = 0x60
	}
	if version > 210 {
		m.GlobalVolume = min(header[34], 64)
	}
	orderStart := headerSize + instruments*sampleHeaderSize
	orderTable, err := module.Span(raw, int64(orderStart), int64(orderCount))
	if err != nil {
		return nil, err
	}
	for i, pattern := range orderTable {
		if orderEnd(pattern) {
			break
		}
		if int(pattern) >= count {
			// Some surviving STM files end with an undeclared pattern
			// directly before the terminator. There is no pattern data
			// to replay at that position.
			if pattern < 64 && (i+1 == len(orderTable) || orderEnd(orderTable[i+1])) {
				break
			}
			return nil, fmt.Errorf("STM order %d refers to missing pattern %d", len(m.Orders), pattern)
		}
		m.Orders = append(m.Orders, pattern)
	}
	if len(m.Orders) == 0 {
		return nil, errors.New("STM module has no playable orders")
	}
	position := orderStart + orderCount
	for pat := range m.Patterns {
		for row := range rows {
			for ch := range channels {
				cell, next, err := readCell(raw, position, version)
				if err != nil {
					return nil, fmt.Errorf("STM pattern %d row %d channel %d: %w", pat, row, ch, err)
				}
				m.Patterns[pat][row][ch], position = cell, next
			}
		}
	}
	for i := range m.Samples {
		offset := headerSize + i*sampleHeaderSize
		h := raw[offset : offset+sampleHeaderSize]
		sample, err := readSample(raw, h, position)
		if err != nil {
			return nil, fmt.Errorf("STM sample %d: %w", i+1, err)
		}
		m.Samples[i] = sample
	}
	return m, nil
}

func orderEnd(order uint8) bool { return order == 98 || order == 99 || order == 255 }

func decodeTempo(value uint8, version int) uint8 {
	if version < 221 {
		return value/10<<4 | value%10
	}
	return value
}

func readCell(raw []byte, offset, version int) (Cell, int, error) {
	if offset >= len(raw) {
		return Cell{}, offset, io.ErrUnexpectedEOF
	}
	note := raw[offset]
	switch note {
	case 251:
		return Cell{}, offset + 1, nil
	case 252:
		return Cell{
			Note:   255,
			Volume: 65,
		}, offset + 1, nil
	case 253:
		return Cell{
			Note:   254,
			Volume: 65,
		}, offset + 1, nil
	}
	if len(raw)-offset < 4 {
		return Cell{}, offset, io.ErrUnexpectedEOF
	}
	insVol, volCmd, parameter := raw[offset+1], raw[offset+2], raw[offset+3]
	if note != 254 && note != 255 && (note>>4 > 4 || note&15 > 11) {
		return Cell{}, offset, fmt.Errorf("invalid STM note %02x", note)
	}
	cmd := volCmd & 15
	if cmd == 1 {
		parameter = decodeTempo(parameter, version)
	}
	return Cell{
		note,
		insVol >> 3,
		(insVol & 7) | ((volCmd >> 1) & 0x78),
		cmd,
		parameter,
	}, offset + 4, nil
}

func readSample(raw, header []byte, patternEnd int) (Sample, error) {
	sample := Sample{
		Filename:   module.Name(header[:12]),
		DataOffset: module.U16(header[14:]) * 16,
		Length:     module.U16(header[16:]),
		LoopStart:  module.U16(header[18:]),
		LoopEnd:    module.U16(header[20:]),
		Volume:     min(header[22], 64),
		Rate:       module.U16(header[24:]),
	}
	if sample.LoopEnd == 0 || sample.LoopEnd == 65535 {
		sample.LoopStart, sample.LoopEnd = 65535, 65535
	} else {
		sample.LoopEnd = min(sample.LoopEnd, sample.Length)
		if sample.LoopStart >= sample.LoopEnd {
			sample.LoopStart, sample.LoopEnd = 65535, 65535
		}
	}
	if sample.Length == 0 || sample.Volume == 0 {
		return sample, nil
	}
	if sample.DataOffset < patternEnd {
		return sample, errors.New("sample data overlaps the STM header or patterns")
	}
	pcm, err := module.Span(raw, int64(sample.DataOffset), int64(sample.Length))
	if err != nil {
		return sample, err
	}
	sample.PCM = make([]int8, len(pcm))
	for i, value := range pcm {
		sample.PCM[i] = int8(value)
	}
	return sample, nil
}
