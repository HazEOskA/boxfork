//go:build linux

package guest

import (
	"io"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// sessionTerm is the terminal of a session: the input of the command, when
// that input is a terminal.
type sessionTerm struct {
	fd    uintptr
	saved syscall.Termios

	once sync.Once
	err  error
}

// terminalOf gives the terminal that in is, or nil when in is a pipe or a
// file.
func terminalOf(in io.Reader) *sessionTerm {
	f, ok := in.(*os.File)
	if !ok {
		return nil
	}
	t := &sessionTerm{fd: f.Fd()}
	if ioctl(t.fd, syscall.TCGETS, unsafe.Pointer(&t.saved)) != nil {
		return nil
	}
	return t
}

// raw turns off what the terminal does to the bytes it is sent: the echo,
// the line editing, the keys that make signals, and the changes to the
// line ends. The frame of the spec is bytes, not keys.
func (t *sessionTerm) raw() error {
	r := t.saved
	r.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	r.Oflag &^= syscall.OPOST
	r.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	r.Cflag &^= syscall.CSIZE | syscall.PARENB
	r.Cflag |= syscall.CS8
	r.Cc[syscall.VMIN] = 1
	r.Cc[syscall.VTIME] = 0
	return ioctl(t.fd, syscall.TCSETS, unsafe.Pointer(&r))
}

// restore gives the terminal back as it was. Only the first call does it.
func (t *sessionTerm) restore() error {
	t.once.Do(func() {
		t.err = ioctl(t.fd, syscall.TCSETS, unsafe.Pointer(&t.saved))
	})
	return t.err
}

// sized says whether the terminal has a size yet.
func (t *sessionTerm) sized() bool {
	var ws struct{ Row, Col, X, Y uint16 }
	if ioctl(t.fd, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)) != nil {
		return false
	}
	return ws.Row > 0 && ws.Col > 0
}

func ioctl(fd, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}
