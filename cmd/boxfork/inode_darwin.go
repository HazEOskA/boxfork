package main

import (
	"os"
	"syscall"
	"time"
)

// inodeChanged is when the inode of the file last changed, which a write
// sets and nothing can set back.
func inodeChanged(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctimespec.Unix())
	}
	return time.Time{}
}
