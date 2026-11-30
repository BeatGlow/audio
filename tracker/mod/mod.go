// Package mod loads traditional Amiga and PC multichannel MOD files.
package mod

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/internal/module"
)

// Profile is the name of the supported playback profile.
const Profile = "four-channel M.K. and M!K! MOD (PAL CIA)"

const (
	channels   = 4
	rows       = 64
	slots      = 31
	headerSize = 1084
	paulaClock = 3546895.0
	ciaClock   = paulaClock / 5
)

// Cell preserves the native sample number, period, and effect bytes.
type Cell struct {
	Sample uint8
	Period uint16
	Effect uint8
	Param  uint8
}

// Pattern stores the first four channels of each row in native channel order.
type Pattern [rows][channels]Cell

// Sample describes a signed 8-bit PCM slot. Lengths and loop positions are
// measured in source frames, and FineTune uses eighths of a semitone.
type Sample struct {
	Name       string
	Length     int64
	FineTune   int8
	Volume     uint8
	LoopStart  int64
	LoopLength int64
	PCM        audio.Buffer[float64]
}

// Module contains the song header, patterns and one-based sample slots.
type Module struct {
	Title      string
	SongLength uint8
	Restart    uint8
	Orders     [128]uint8
	Patterns   []Pattern
	Samples    [slots]Sample

	pcChannels int
	extraCells []Cell
}

// ChannelCount reports how many channels the module stores in each pattern row.
func (m *Module) ChannelCount() int {
	if m.pcChannels == 0 {
		return channels
	}
	return m.pcChannels
}

// PatternCell returns a cell in native pattern, row, and channel order.
func (m *Module) PatternCell(pattern, row, channel int) (Cell, bool) {
	if pattern < 0 || pattern >= len(m.Patterns) || row < 0 || row >= rows ||
		channel < 0 || channel >= m.ChannelCount() {
		return Cell{}, false
	}
	if channel < channels {
		return m.Patterns[pattern][row][channel], true
	}
	index := m.extraCellIndex(pattern, row, channel)
	if index >= len(m.extraCells) {
		return Cell{}, false
	}
	return m.extraCells[index], true
}

func (m *Module) extraCellIndex(pattern, row, channel int) int {
	return (pattern*rows+row)*(m.ChannelCount()-channels) + channel - channels
}

// Load reads a module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	data, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

func matchesSignature(data []byte) bool {
	if len(data) < headerSize {
		return false
	}
	switch string(data[headerSize-4 : headerSize]) {
	case "M.K.", "M!K!", "N.T.":
		return true
	}
	return false
}

// Parse validates and decodes a tagged Amiga or PC multichannel module.
func Parse(data []byte) (*Module, error) {
	if len(data) > module.MaxFileSize {
		return nil, errors.New("MOD file exceeds 256 MiB")
	}
	header, err := module.Span(data, 0, headerSize)
	if err != nil {
		return nil, err
	}
	signature := header[headerSize-4:]
	var pcChannels int
	if !matchesSignature(header) {
		pcChannels = pcChannelCount(signature)
		if pcChannels == 0 {
			return nil, fmt.Errorf("MOD has unsupported signature %q", signature)
		}
	}
	m := &Module{
		Title:      module.Name(header[:20]),
		SongLength: header[950],
		Restart:    header[951],
		pcChannels: pcChannels,
	}
	copy(m.Orders[:], header[952:1080])
	if m.SongLength == 0 || m.SongLength > uint8(len(m.Orders)) {
		return nil, fmt.Errorf("MOD has invalid order count %d", m.SongLength)
	}
	var patternCount int
	for _, pattern := range m.Orders[:m.SongLength] {
		if pattern >= 128 {
			return nil, fmt.Errorf("MOD has invalid pattern index %d", pattern)
		}
		patternCount = max(patternCount, int(pattern)+1)
	}
	channelCount := m.ChannelCount()
	patternSize := rows * channelCount * 4
	patternCount = storedPatternCount(m.Orders[m.SongLength:], patternCount, header, len(data), patternSize)
	patternBytes, err := module.Span(data, headerSize, int64(patternCount*patternSize))
	if err != nil {
		return nil, err
	}
	m.Patterns = make([]Pattern, patternCount)
	if channelCount > channels {
		m.extraCells = make([]Cell, patternCount*rows*(channelCount-channels))
	}
	for p := range m.Patterns {
		for row := range m.Patterns[p] {
			for ch := range channelCount {
				b := patternBytes[:4]
				patternBytes = patternBytes[4:]
				cell := Cell{
					Sample: b[0]&0xf0 | b[2]>>4,
					Period: uint16(b[0]&0xf)<<8 | uint16(b[1]),
					Effect: b[2] & 0xf,
					Param:  b[3],
				}
				if cell.Sample > slots {
					return nil, fmt.Errorf("MOD pattern %d row %d channel %d has invalid sample %d", p, row, ch, cell.Sample)
				}
				if ch < channels {
					m.Patterns[p][row][ch] = cell
				} else {
					m.extraCells[m.extraCellIndex(p, row, ch)] = cell
				}
			}
		}
	}
	offset := int64(headerSize + patternCount*patternSize)
	for i := range m.Samples {
		h := header[20+i*30:][:30]
		fineTune := int8(h[24] & 15)
		if fineTune >= 8 {
			fineTune -= 16
		}
		s := Sample{
			Name:       module.Name(h[:22]),
			Length:     words(h[22:]),
			FineTune:   fineTune,
			Volume:     h[25],
			LoopStart:  words(h[26:]),
			LoopLength: words(h[28:]),
		}
		if s.Volume > 64 {
			return nil, fmt.Errorf("MOD sample %d has invalid volume %d", i+1, s.Volume)
		}
		if s.LoopLength > 2 && s.LoopStart+s.LoopLength > s.Length {
			return nil, fmt.Errorf("MOD sample %d loop exceeds its sample data", i+1)
		}
		if s.Length != 0 {
			s.PCM, err = module.PCM(data, offset, s.Length, 1, 1, true, false, false)
			if err != nil {
				return nil, fmt.Errorf("MOD sample %d: %w", i+1, err)
			}
		}
		m.Samples[i] = s
		offset += s.Length
	}
	return m, nil
}

func pcChannelCount(signature []byte) int {
	first := signature[0]
	if first < '1' || first > '9' {
		return 0
	}
	if string(signature[1:]) == "CHN" {
		return int(first - '0')
	}
	second := signature[1]
	if second < '0' || second > '9' {
		return 0
	}
	suffix := string(signature[2:])
	count := 10*int(first-'0') + int(second-'0')
	if count > 32 || (suffix != "CH" && suffix != "CN") {
		return 0
	}
	return count
}

func storedPatternCount(unusedOrders []uint8, activeCount int, header []byte, fileSize, patternSize int) int {
	storedCount := activeCount
	for _, pattern := range unusedOrders {
		if pattern < 128 {
			storedCount = max(storedCount, int(pattern)+1)
		}
	}
	if storedCount == activeCount {
		return activeCount
	}
	var sampleBytes int64
	for slot := range slots {
		sampleBytes += words(header[42+slot*30:])
	}
	// Unused orders can hold old values. Trust them if the extra patterns
	// account for all remaining bytes before the declared sample data.
	if int64(fileSize&^1) == int64(headerSize+storedCount*patternSize)+sampleBytes {
		return storedCount
	}
	return activeCount
}

func words(data []byte) int64 { return 2 * int64(binary.BigEndian.Uint16(data)) }

// Replay implements an Amiga or PC MOD playback profile.
type Replay[T audio.Sample] struct {
	module       *Module
	dialect      Dialect
	timing       Timing
	channels     [channels]channelState
	pendingTempo uint8
	speed, tempo uint8
	next         rowPosition
	mixer        *modMixer[T]
	pc           *pcReplay
}

// NewReplay builds a software replay with linear PCM interpolation. The
// module's signature selects the PC or ProTracker playback rules.
func NewReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	return newReplay[T](m, false, ReplayOptions{})
}

// NewPaulaReplay builds a ProTracker replay with Paula-style word DMA and
// band-limited sample stepping under the same PAL CIA timing.
// Use the returned config with its replay.
func NewPaulaReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	return NewPaulaReplayWithOptions[T](m, ReplayOptions{})
}

// NewPaulaReplayWithOptions builds a Paula replay with an explicit dialect and clock.
// Use it to select VBlank timing for a module with an ambiguous signature.
func NewPaulaReplayWithOptions[T audio.Sample](m *Module, options ReplayOptions) (*Replay[T], tracker.ReplayConfig[T], error) {
	return newReplay[T](m, true, options)
}

func newReplay[T audio.Sample](m *Module, amiga bool, options ReplayOptions) (*Replay[T], tracker.ReplayConfig[T], error) {
	var config tracker.ReplayConfig[T]
	if m == nil || m.SongLength == 0 || int(m.SongLength) > len(m.Orders) {
		return nil, config, errors.New("MOD replay requires a parsed song with playable orders")
	}
	if m.pcChannels != 0 {
		if amiga {
			return nil, config, errors.New("MOD: PC signatures require software replay")
		}
		return newPCReplay[T](m)
	}
	timing, err := options.timing()
	if err != nil {
		return nil, config, err
	}
	config.Channels, config.VoiceLimit = channels, channels
	config.InitialTiming = tracker.TickTiming{
		SecondsPerTick: timing.initialTickSeconds(),
		TicksPerRow:    6,
		TruncateFrames: amiga,
	}
	for _, order := range m.Orders[:m.SongLength] {
		if int(order) >= len(m.Patterns) {
			return nil, config, fmt.Errorf("MOD order points to missing pattern %d", order)
		}
		config.OrderRows = append(config.OrderRows, rows)
	}
	mixer, err := newMODMixer[T](m, amiga)
	if err != nil {
		return nil, config, err
	}
	config.Instruments = mixer.instruments()
	mixer.clockHz = timing.paulaClock()
	if options.Dialect == NoiseTracker {
		for i := 1; i < len(mixer.clips); i++ {
			clip := &mixer.clips[i]
			clear(clip.source[:min(4, len(clip.source))])
			clear(clip.data[:min(4, len(clip.data))])
		}
	}
	config.StopAtOrderLoop = options.Dialect == NoiseTracker
	return &Replay[T]{module: m, dialect: options.Dialect, timing: timing, mixer: mixer}, config, nil
}

func tickSeconds(bpm uint8) float64 {
	return (math.Floor(1773447/float64(bpm)) + 1) / ciaClock
}
