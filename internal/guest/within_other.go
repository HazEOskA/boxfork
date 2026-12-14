//go:build !linux

package guest

import (
	"io/fs"
	"os"
	"path/filepath"
)

// openWithin opens path below within through an os.Root, which refuses a
// link that leads out of within. The helper runs in a sandbox, which is
// Linux, and within_linux.go is the one that runs there: it follows no link
// at all. This one lets the package build and its tests run on a Mac.
func openWithin(within, path string, _ bool) (*os.File, error) {
	rel, err := filepath.Rel(within, path)
	if err != nil || (rel != "." && !filepath.IsLocal(rel)) {
		return nil, invalid("%s is not within %s", path, within)
	}
	root, err := os.OpenRoot(within)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(rel)
}

// listWithin lists a directory below within through an os.Root.
func listWithin(within, path string) ([]fs.FileInfo, error) {
	rel, err := filepath.Rel(within, path)
	if err != nil || (rel != "." && !filepath.IsLocal(rel)) {
		return nil, invalid("%s is not within %s", path, within)
	}
	root, err := os.OpenRoot(within)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return nil, err
	}
	infos := make([]fs.FileInfo, 0, len(names))
	for _, name := range names {
		if info, err := root.Lstat(filepath.Join(rel, name)); err == nil {
			infos = append(infos, info)
		}
	}
	return infos, nil
}
