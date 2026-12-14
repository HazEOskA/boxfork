package sandbox

import (
	"fmt"
	"syscall"
)

// folderID tells one data folder from every other: the identity that its
// file system gives itself, and the inode of the folder there. A rename on
// the same file system keeps both, and so do a restart and a remount: ext4
// and btrfs give the UUID of the file system, which a new device number
// does not change. A copy of the folder, here or on another machine, is a
// new folder with another inode, or on another file system. It is "" where
// the folder cannot be read.
func folderID(dir string) string {
	var st syscall.Stat_t
	var fs syscall.Statfs_t
	if syscall.Stat(dir, &st) != nil || syscall.Statfs(dir, &fs) != nil {
		return ""
	}
	return fmt.Sprintf("%08x%08x-%d", uint32(fs.Fsid.X__val[0]), uint32(fs.Fsid.X__val[1]), st.Ino)
}
