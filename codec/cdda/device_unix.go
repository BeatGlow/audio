//go:build (darwin && !ios) || (linux && !android)

package cdda

import (
	"os"
	"syscall"
	"unsafe"
)

func deviceIOCTL(file *os.File, request uintptr, arg unsafe.Pointer) error {
	conn, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var callErr syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		_, _, callErr = syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(arg))
	}); err != nil {
		return err
	}
	if callErr != 0 {
		return callErr
	}
	return nil
}
