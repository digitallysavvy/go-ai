//go:build darwin

package proctest

import (
	"bytes"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPTY returns the master and the slave of a new pseudo-terminal.
func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(master.Fd())
	name := make([]byte, 128)
	if err = unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err == nil {
		if err = unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err == nil {
			// TIOCPTYGNAME takes a buffer pointer; x/sys has no wrapper for it on darwin.
			_, _, e := unix.Syscall( //nolint:staticcheck // no libSystem wrapper exists for this ioctl
				unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0])))
			if e != 0 {
				err = e
			} else {
				slave, err = os.OpenFile(string(name[:bytes.IndexByte(name, 0)]), os.O_RDWR|unix.O_NOCTTY, 0)
			}
		}
	}
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}
