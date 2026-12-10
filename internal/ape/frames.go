package ape

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"

	"github.com/BeatGlow/audio/media"
)

// Frames locates and reads the stored frames of an APE file through its seek
// table. It does no reconstruction. FrameDecoder turns what it reads into
// PCM.
type Frames struct {
	input  io.ReaderAt
	header Header
	wraps  []int64
}

// NewFrames reads the header and the seek table of the APE file in input,
// which holds size bytes. A header outside the supported profiles returns an
// error that matches media.ErrUnsupported.
func NewFrames(input io.ReaderAt, size int64) (*Frames, error) {
	info, err := Read(input, size)
	if errors.Is(err, ErrUnsupported) {
		return nil, fmt.Errorf("%w: %w", media.ErrUnsupported, err)
	}
	if err != nil {
		return nil, err
	}
	wraps, err := readAPESeekWraps(input, info)
	if err != nil {
		return nil, err
	}
	return &Frames{input: input, header: info, wraps: wraps}, nil
}

// Header returns the parsed file header.
func (f *Frames) Header() Header { return f.header }

// Len returns the number of stored frames.
func (f *Frames) Len() int64 { return f.header.Frames }

// FrameInfo describes one stored frame.
type FrameInfo struct {
	Start  int64 // Offset of the frame's first byte in the input.
	Bit    int   // Position of the frame's first bit in the data returned with it.
	Blocks int64 // Sample frames in the frame.
}

// AppendFrame appends the stored bytes of a frame to dst. The bytes begin at
// the 32-bit word that holds the frame's first byte and run through the end
// of the last word the decoder can read, which is the frame's end rounded up
// to whole words, plus one more word for range-coded archives. Bytes past the
// audio data are zeros. The result is exactly what FrameDecoder.Decode needs,
// with FrameInfo.Bit as its bit argument.
func (f *Frames) AppendFrame(dst []byte, frame int64) ([]byte, FrameInfo, error) {
	h := f.header
	if frame < 0 || frame >= h.Frames {
		return dst, FrameInfo{}, errors.New("frame outside Monkey's Audio source")
	}
	e, err := f.extent(frame)
	if err != nil {
		return dst, FrameInfo{}, err
	}
	size := e.length
	if h.Version < PredictorVersion {
		padded, err := e.paddedBytes(h)
		if err != nil {
			return dst, FrameInfo{}, err
		}
		size = padded
	} else {
		size = (size + 3) &^ 3
	}
	if size > math.MaxInt32 {
		return dst, FrameInfo{}, errors.New("invalid Monkey's Audio frame size")
	}
	start := len(dst)
	dst = slices.Grow(dst, int(size))[:start+int(size)]
	readSize := min(size, h.AudioEnd-e.alignedStart)
	if readSize > 0 {
		if err := ReadAt(f.input, dst[start:start+int(readSize)], e.alignedStart); err != nil {
			return dst[:start], FrameInfo{}, err
		}
	}
	clear(dst[start+int(max(readSize, 0)):])
	return dst, FrameInfo{
		Start:  e.start,
		Bit:    e.startByte*8 + int(e.seekBit),
		Blocks: e.blocks,
	}, nil
}

// frameExtent is where a frame lies in the file.
type frameExtent struct {
	start        int64 // First byte of the frame.
	alignedStart int64 // Start of the word that holds it.
	length       int64 // Bytes from alignedStart to the frame's end.
	startByte    int   // Bytes of the first word before the frame.
	seekBit      byte  // Bits to skip, in archives before version 3.81.
	blocks       int64
}

// paddedBytes is the number of bytes an archive frame can read.
func (e frameExtent) paddedBytes(h Header) (int64, error) {
	// Rice coding can expand a frame well beyond its uncompressed size.
	if e.length > math.MaxInt-7 {
		return 0, errors.New("invalid Monkey's Audio frame size")
	}
	padded := (e.length + 3) &^ 3
	if h.Version >= ArchiveRangeVersion {
		// Range normalization may look into the next word. An
		// unavailable terminal word is implicitly zero.
		padded += 4
	}
	return padded, nil
}

func (f *Frames) extent(frame int64) (frameExtent, error) {
	h := f.header
	end, blocks := h.AudioEnd, h.FinalBlocks
	var entries [8]byte
	count := 4
	if frame+1 < h.Frames {
		count = 8
		blocks = h.FrameBlocks
	}
	if err := ReadAt(f.input, entries[:count], h.SeekTable+4*frame); err != nil {
		return frameExtent{}, err
	}
	start := f.seekOffset(frame, binary.LittleEndian.Uint32(entries[:]))
	if count == 8 {
		end = f.seekOffset(frame+1, binary.LittleEndian.Uint32(entries[4:]))
	}
	var seekBit byte
	if h.SeekBits != 0 {
		var bits [2]byte
		entries := count / 4
		if err := ReadAt(f.input, bits[:entries], h.SeekBits+frame); err != nil {
			return frameExtent{}, err
		}
		if bits[0] >= 32 || bits[1] >= 32 {
			return frameExtent{}, errAPEFrame
		}
		seekBit = bits[0]
		// The next frame may start partway through the final word.
		end += int64((bits[1] + 7) / 8)
	}
	if start < h.AudioStart || end > h.AudioEnd || end-start < h.MinimumFrameBytes() {
		return frameExtent{}, errors.New("invalid Monkey's Audio frame extent")
	}
	// The words are aligned once for the whole audio region.
	startByte := int((start - h.AudioStart) & 3)
	alignedStart := start - int64(startByte)
	if h.Version >= PredictorVersion && end-start > 16*int64(h.Channels)*blocks+16 {
		return frameExtent{}, errors.New("invalid Monkey's Audio frame extent")
	}
	return frameExtent{
		start:        start,
		alignedStart: alignedStart,
		length:       end - alignedStart,
		startByte:    startByte,
		seekBit:      seekBit,
		blocks:       blocks,
	}, nil
}

func (f *Frames) seekOffset(frame int64, low uint32) int64 {
	wraps := sort.Search(len(f.wraps), func(i int) bool { return f.wraps[i] > frame })
	return (f.header.AudioStart &^ (1<<32 - 1)) + int64(wraps)<<32 + int64(low)
}

func readAPESeekWraps(file io.ReaderAt, h Header) ([]int64, error) {
	var raw [4096]byte
	if err := ReadAt(file, raw[:4], h.SeekTable); err != nil {
		return nil, err
	}
	prev := binary.LittleEndian.Uint32(raw[:])
	if prev != uint32(h.AudioStart) {
		return nil, errors.New("invalid first Monkey's Audio seek entry")
	}
	if h.AudioEnd <= 1<<32 {
		return nil, nil
	}

	// Large APE files retain 32-bit seek entries. Count each rollover
	// once, then use the wrap positions for both reading and random seeks.
	var wraps []int64
	high := h.AudioStart &^ (1<<32 - 1)
	for frame := int64(1); frame < h.Frames; {
		count := min(h.Frames-frame, int64(len(raw)/4))
		if err := ReadAt(file, raw[:count*4], h.SeekTable+4*frame); err != nil {
			return nil, err
		}
		for i := range count {
			low := binary.LittleEndian.Uint32(raw[i*4:])
			if low < prev {
				if h.AudioEnd-high < 1<<32 {
					return nil, errAPEFrame
				}
				high += 1 << 32
				wraps = append(wraps, frame+i)
			}
			if int64(low) >= h.AudioEnd-high {
				return nil, errAPEFrame
			}
			prev = low
		}
		frame += count
	}
	return wraps, nil
}
