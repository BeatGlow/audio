//go:build !android

package cdda

import (
	"encoding/binary"
	"io"
	"os"
	"syscall"
	"unsafe"
)

const (
	cdromReadAudio     = 0x530e // CDROMREADAUDIO
	cdromGetCapability = 0x5331 // CDROM_GET_CAPABILITY
	sgIO               = 0x2285 // SG_IO
)

// ABI types from linux/cdrom.h and scsi/sg.h.
type linuxAudio struct {
	sector        int32
	addressFormat byte
	sectors       int32
	buffer        *byte
}

type linuxSGIO struct {
	interfaceID   int32
	direction     int32
	commandLength byte
	senseLength   byte
	iovecCount    uint16
	dataLength    uint32
	data          *byte
	command       *byte
	sense         *byte
	timeout       uint32
	flags         uint32
	packID        int32
	userPointer   unsafe.Pointer
	status        byte
	maskedStatus  byte
	messageStatus byte
	senseWritten  byte
	hostStatus    uint16
	driverStatus  uint16
	residual      int32
	duration      uint32
	info          uint32
}

func openDrive(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func isCDDevice(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeDevice != 0 &&
		deviceIOCTL(file, cdromGetCapability, nil) == nil
}

func readDeviceTOC(file *os.File) ([]byte, error) {
	// MMC READ TOC/PMA/ATIP, raw TOC from the first session.
	var command [10]byte
	command[0], command[1], command[2] = 0x43, 2, tocFormatRaw
	binary.BigEndian.PutUint16(command[7:9], tocSize)
	buffer := make([]byte, tocSize)
	arg := linuxSGIO{
		interfaceID:   'S',
		direction:     -3, // SG_DXFER_FROM_DEV
		commandLength: byte(len(command)),
		dataLength:    uint32(len(buffer)),
		data:          &buffer[0],
		command:       &command[0],
		timeout:       30000, // Milliseconds.
	}
	if err := deviceIOCTL(file, sgIO, unsafe.Pointer(&arg)); err != nil {
		return nil, err
	}
	if arg.status != 0 || arg.hostStatus != 0 || arg.driverStatus != 0 {
		return nil, syscall.EIO
	}
	if arg.residual < 0 || arg.residual > int32(len(buffer)) {
		return nil, io.ErrUnexpectedEOF
	}
	return buffer[:len(buffer)-int(arg.residual)], nil
}

func readDeviceAudio(file *os.File, dst []byte, sector int64) error {
	arg := linuxAudio{
		sector:        int32(sector),
		addressFormat: 1, // CDROM_LBA
		sectors:       int32(len(dst) / sectorBytes),
		buffer:        &dst[0],
	}
	return deviceIOCTL(file, cdromReadAudio, unsafe.Pointer(&arg))
}
