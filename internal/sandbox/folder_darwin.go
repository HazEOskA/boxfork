package sandbox

import (
	"fmt"
	"syscall"
)

// folderID is as on Linux: the identity of the file system and the inode
// of the folder there.
func folderID(dir string) string {
	var st syscall.Stat_t
	var fs syscall.Statfs_t
	if syscall.Stat(dir, &st) != nil || syscall.Statfs(dir, &fs) != nil {
		return ""
	}
	return fmt.Sprintf("%08x%08x-%d", uint32(fs.Fsid.Val[0]), uint32(fs.Fsid.Val[1]), st.Ino)
}
