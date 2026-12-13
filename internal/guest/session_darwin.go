package guest

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// The requests of macOS for a new terminal, from its sys/ttycom.h.
const (
	tiocptygrant = 0x20007454
	tiocptyunlk  = 0x20007452
	tiocptygname = 0x40807453
)

// openPTY opens the two ends of a new terminal. A sandbox is Linux; this
// is for the tests of the daemon on a Mac.
func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	var name [128]byte
	err = control(master, func(fd uintptr) error {
		if err := ioctl(fd, tiocptygrant, nil); err != nil {
			return err
		}
		if err := ioctl(fd, tiocptyunlk, nil); err != nil {
			return err
		}
		return ioctl(fd, tiocptygname, unsafe.Pointer(&name))
	})
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	end := bytes.IndexByte(name[:], 0)
	if end < 0 {
		end = len(name)
	}
	slave, err = os.OpenFile(string(name[:end]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}
