//go:build !ios

package cdda

import (
	"io"
	"os"
	"strconv"
	"strings"
	"unsafe"
)

// ABI types from IOKit's IOCDMediaBSDClient.h.
type darwinTOC struct {
	format       byte
	formatAsTime byte
	_            [5]byte
	session      byte
	_            [6]byte
	bufferLength uint16
	buffer       *byte
}

type darwinAudio struct {
	offset       uint64
	sectorArea   byte
	sectorType   byte
	_            [10]byte
	bufferLength uint32
	buffer       *byte
}

const (
	cdReadAudio = 0xc0000000 | unsafe.Sizeof(darwinAudio{})<<16 | 'd'<<8 | 96
	cdReadTOC   = 0xc0000000 | unsafe.Sizeof(darwinTOC{})<<16 | 'd'<<8 | 100
)

func openDrive(path string) (*os.File, error) { return os.Open(path) }

func isCDDevice(file *os.File) bool {
	name, ok := strings.CutPrefix(file.Name(), "/dev/rdisk")
	if !ok {
		name, ok = strings.CutPrefix(file.Name(), "/dev/disk")
	}
	if !ok {
		return false
	}
	if _, err := strconv.ParseUint(name, 10, 32); err != nil {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeDevice != 0
}

func readDeviceTOC(file *os.File) ([]byte, error) {
	buffer := make([]byte, tocSize)
	arg := darwinTOC{
		format:       tocFormatRaw,
		formatAsTime: 1,
		bufferLength: uint16(len(buffer)),
		buffer:       &buffer[0],
	}
	if err := deviceIOCTL(file, cdReadTOC, unsafe.Pointer(&arg)); err != nil {
		return nil, err
	}
	if int(arg.bufferLength) > len(buffer) {
		return nil, io.ErrUnexpectedEOF
	}
	return buffer[:arg.bufferLength], nil
}

func readDeviceAudio(file *os.File, dst []byte, sector int64) error {
	arg := darwinAudio{
		offset:       uint64(sector) * sectorBytes,
		sectorArea:   0x10, // kCDSectorAreaUser
		sectorType:   1,    // kCDSectorTypeCDDA
		bufferLength: uint32(len(dst)),
		buffer:       &dst[0],
	}
	if err := deviceIOCTL(file, cdReadAudio, unsafe.Pointer(&arg)); err != nil {
		return err
	}
	if int(arg.bufferLength) != len(dst) {
		return io.ErrUnexpectedEOF
	}
	return nil
}
