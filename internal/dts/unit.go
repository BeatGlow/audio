package dts

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Unit describes one access unit of an elementary stream: a Core frame, the
// extension substream that follows it if any, or an extension substream
// alone.
type Unit struct {
	Size    int  // Length in bytes.
	Samples int  // Duration in samples at the output rate.
	Sync    bool // A decoder can start here.
	XLL     bool // The unit carries a lossless extension.
}

// UnitSize returns the length of the access unit that starts data, for a
// reader that frames an elementary stream before it holds the whole unit.
// When data is too short to tell, it returns size zero and the number of
// bytes needed, counted from the start of data. At the end of the input,
// atEOF stops the search for an extension substream after a Core frame. A
// Core frame in a word packing other than 16-bit big-endian returns an
// unsupported error.
func UnitSize(data []byte, atEOF bool) (size, need int, err error) {
	if len(data) < 10 {
		if !atEOF {
			return 0, 10, nil
		}
		if len(data) < 8 {
			return 0, 0, io.ErrUnexpectedEOF
		}
	}
	switch binary.BigEndian.Uint32(data) {
	case coreSync:
		// Table 5-1: FSIZE is bits 46 to 59, after the sync word, FTYPE,
		// SHORT, CPF and NBLKS.
		size = int(binary.BigEndian.Uint32(data[4:])>>4&0x3fff) + 1
		if size < 96 {
			return 0, 0, fmt.Errorf("%w: Core frame size", ErrInvalid)
		}
		if len(data) < size+4 {
			if atEOF {
				return size, 0, nil
			}
			return 0, size + 10, nil
		}
		if binary.BigEndian.Uint32(data[size:]) != extensionSync {
			return size, 0, nil
		}
		if len(data) < size+10 {
			if atEOF {
				return 0, 0, io.ErrUnexpectedEOF
			}
			return 0, size + 10, nil
		}
		ext, err := extensionSize(data[size:])
		if err != nil {
			return 0, 0, err
		}
		return size + ext, 0, nil
	case extensionSync:
		if len(data) < 10 {
			return 0, 0, io.ErrUnexpectedEOF
		}
		size, err = extensionSize(data)
		return size, 0, err
	case 0xfe7f0180, 0x1fffe800, 0xff1f00e8:
		return 0, 0, fmt.Errorf("%w: alternate Core word packing", ErrUnsupported)
	}
	return 0, 0, fmt.Errorf("%w: missing Core or ExSS sync", ErrInvalid)
}

// extensionSize reads the frame size of an extension substream from its
// first ten bytes (table 7-2).
func extensionSize(data []byte) (int, error) {
	r := bitsIn(data[:10])
	r.Skip(40)
	r.Skip(2)
	hdrWidth, sizeWidth := 8, 16
	if r.Flag() {
		hdrWidth, sizeWidth = 12, 20
	}
	head := int(r.Read(hdrWidth)) + 1
	size := int(r.Read(sizeWidth)) + 1
	if r.Err != nil || head < 10 || head >= size {
		return 0, fmt.Errorf("%w: ExSS size", ErrInvalid)
	}
	return size, nil
}

// ScanUnit reads the headers of one whole access unit. It does not decode.
func ScanUnit(unit []byte) (Unit, error) {
	f, n, err := parseAccessUnit(unit)
	if err != nil {
		return Unit{}, err
	}
	if n != len(unit) {
		return Unit{}, fmt.Errorf("%w: extra bytes after access unit", ErrInvalid)
	}
	if len(f.XLL) == 0 {
		return Unit{Size: n, Samples: f.Samples, Sync: true}, nil
	}
	return Unit{Size: n, Samples: f.asset.samples, Sync: f.asset.syncAt >= 0, XLL: true}, nil
}
