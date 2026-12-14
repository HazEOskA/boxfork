//go:build linux

package guest

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// openWithin opens path, which is within, or below the directory within,
// and follows no link on the way: it opens within with O_NOFOLLOW, and each
// name below it through the descriptor of the directory above, with
// O_NOFOLLOW too. A name that is a link is refused, whatever it points at,
// so the file that is opened is in the tree of within. dir opens a
// directory; otherwise the last name is opened without waiting, as a pipe
// would make a plain open wait.
//
// A copy out of a sandbox reads this way. Its listing and its reads are
// requests apart, and a program in the sandbox can swap a name for a link
// between them.
func openWithin(within, path string, dir bool) (*os.File, error) {
	rel, err := filepath.Rel(within, path)
	if err != nil || (rel != "." && !filepath.IsLocal(rel)) {
		return nil, invalid("%s is not within %s", path, within)
	}
	fd, err := syscall.Open(within, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	// A link there gives ELOOP, or ENOTDIR where O_DIRECTORY is asked for.
	if (err == syscall.ELOOP || err == syscall.ENOTDIR) && rootsLink(within) {
		fd, err = syscall.Open(within, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	}
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: within, Err: err}
	}
	if rel != "." {
		names := strings.Split(rel, string(filepath.Separator))
		for i, name := range names {
			flag := syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
			if i < len(names)-1 || dir {
				flag |= syscall.O_DIRECTORY
			} else {
				flag |= syscall.O_NONBLOCK
			}
			next, err := syscall.Openat(fd, name, flag, 0)
			syscall.Close(fd)
			if err != nil {
				return nil, &fs.PathError{Op: "open", Path: path, Err: err}
			}
			fd = next
		}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// rootsLink reports whether within is a link that this sandbox cannot have
// made: the helper does not run as root, root owns the link, and root owns
// the folder of the link, which no other user may change. A volume of the
// process isolation mode is such a link, which the daemon makes at the path
// of the mount. The copy follows that one link, and no link below it.
func rootsLink(within string) bool {
	if os.Geteuid() == 0 {
		return false
	}
	var link, dir syscall.Stat_t
	if syscall.Lstat(within, &link) != nil || link.Mode&syscall.S_IFMT != syscall.S_IFLNK || link.Uid != 0 {
		return false
	}
	if syscall.Stat(filepath.Dir(within), &dir) != nil || dir.Uid != 0 {
		return false
	}
	return dir.Mode&0o022 == 0 || dir.Mode&syscall.S_ISVTX != 0
}

// listWithin lists a directory through openWithin. Each entry is described
// through the descriptor of that directory, with O_PATH and O_NOFOLLOW: by
// its path, the description of an entry would be of a file outside within
// where a program swapped a directory above it for a link.
func listWithin(within, path string) ([]fs.FileInfo, error) {
	dir, err := openWithin(within, path, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	infos := make([]fs.FileInfo, 0, len(names))
	for _, name := range names {
		fd, err := syscall.Openat(int(dir.Fd()), name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue // removed while listing
		}
		f := os.NewFile(uintptr(fd), filepath.Join(path, name))
		info, err := f.Stat()
		f.Close()
		if err == nil {
			infos = append(infos, info)
		}
	}
	return infos, nil
}
