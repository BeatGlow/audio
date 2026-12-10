package tta

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the container name, CodecTTA the ID of the codec it holds and
// NativeID the stream's native codec name.
const (
	Name                   = "tta"
	CodecTTA media.CodecID = "tta"
	NativeID               = "TTA1"
)

const (
	headerSize = 22
	maxRate    = 0x7fffff
	maxFrame   = 1 << 28 // The most bytes of one frame.
)

// Container reads and writes TTA files.
type Container struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".tta"} }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool { return id == CodecTTA }

// Probe implements media.DemuxContainer. It accepts the signature with a
// header whose CRC is right, and a header cut short.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [headerSize]byte
	n, err := r.ReadAt(head[:min(size, headerSize)], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if n < 4 || string(head[:4]) != NativeID {
		return false, nil
	}
	if n < headerSize {
		return true, nil // Opening reports the truncation.
	}
	return crc32.ChecksumIEEE(head[:18]) == binary.LittleEndian.Uint32(head[18:]), nil
}

func errorf(format string, args ...any) error {
	err := fmt.Errorf("tta: "+format, args...)
	if errors.Is(err, media.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}

// header is the content of the TTA1 header.
type header struct {
	format   int
	channels int
	bits     int
	rate     int
	samples  uint32
}

func (h header) frameSamples() int64 { return int64(h.rate) * 256 / 245 }

// frames is the number of frames in the stream.
func (h header) frames() int64 {
	n := h.frameSamples()
	return (int64(h.samples) + n - 1) / n
}

// parseHeader checks the signature, the CRC and the fields the container
// needs to lay out the file. The codec checks the rest.
func parseHeader(b []byte) (header, error) {
	if len(b) < headerSize {
		return header{}, errorf("header of %d bytes: %w", len(b), io.ErrUnexpectedEOF)
	}
	if string(b[:4]) != NativeID {
		return header{}, errorf("%w: no TTA1 signature", audio.ErrFormat)
	}
	if crc32.ChecksumIEEE(b[:18]) != binary.LittleEndian.Uint32(b[18:]) {
		return header{}, errorf("%w: header CRC mismatch", audio.ErrFormat)
	}
	le := binary.LittleEndian
	h := header{
		format:   int(le.Uint16(b[4:])),
		channels: int(le.Uint16(b[6:])),
		bits:     int(le.Uint16(b[8:])),
		rate:     int(le.Uint32(b[10:])),
		samples:  le.Uint32(b[14:]),
	}
	switch {
	case h.format == 2:
		return header{}, errorf("%w: the file is password-protected", media.ErrUnsupported)
	case h.format != 1:
		return header{}, errorf("%w: header format %d", media.ErrUnsupported, h.format)
	case h.channels < 1 || h.rate < 1 || h.rate > maxRate:
		return header{}, errorf("%w: %d channels at %d Hz", audio.ErrFormat, h.channels, h.rate)
	}
	return h, nil
}
