package client

import (
	"bufio"
	"io"
)

// ShellOn is a session that reads its frames from r, for a test of what
// the client makes of the end of its connection.
func ShellOn(r io.ReadWriteCloser) *Shell { return &Shell{conn: r, br: bufio.NewReader(r)} }

// BridgeOn is a bridge over rw, for the same.
func BridgeOn(rw io.ReadWriteCloser) *Bridge { return &Bridge{body: rw} }
