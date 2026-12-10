package alsa

import (
	"fmt"
	"reflect"
	"syscall"
)

const (
	cmdWrite = 1
	cmdRead  = 2

	cmdControlVersion       uintptr = 0x5500
	cmdControlCardInfo      uintptr = 0x5501
	cmdControlPCMNextDevice uintptr = 0x5530
	cmdControlPCMInfo       uintptr = 0x5531

	cmdControlRawMIDINextDevice      uintptr = 0x5540
	cmdControlRawMIDIInfo            uintptr = 0x5541
	cmdControlRawMIDIPreferSubdevice uintptr = 0x5542
)

type ioctlCommand uintptr

func (c ioctlCommand) String() string {
	var (
		mode = c >> 30 & 0x03
		size = c >> 16 & 0x3fff
		cmd  = c & 0xffff
		str  string
	)
	if mode&cmdWrite > 0 {
		str += " write"
	}
	if mode&cmdRead > 0 {
		str += " read "
	}
	return fmt.Sprintf("ioctl%s (%d bytes) 0x%04x", str, size, uintptr(cmd))
}

func ioctl(fd uintptr, command ioctlCommand, ptr any) error {
	var p uintptr

	if ptr != nil {
		v := reflect.ValueOf(ptr)
		p = v.Pointer()
	}

	//fmt.Printf("%s :: %d bytes\n", c, reflect.TypeOf(ptr).Elem().Size())
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(command), p)
	if e != 0 {
		return fmt.Errorf("ioctl %s failed: %v", command, e)
	}
	return nil
}

func ioctlEncode(mode byte, size uint16, cmd uintptr) ioctlCommand {
	return ioctlCommand(mode)<<30 | ioctlCommand(size)<<16 | ioctlCommand(cmd)
}

func ioctlPointer(mode byte, ref any, cmd uintptr) ioctlCommand {
	return ioctlEncode(mode, uint16(reflect.TypeOf(ref).Elem().Size()), cmd)
}
