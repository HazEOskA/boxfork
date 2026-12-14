//go:build linux

package guest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A copy out of a sandbox lists a directory and then reads each file it
// listed, in requests apart. A program in the sandbox swaps a file and a
// directory of the work for links to files outside it, without end, while
// the copy reads within the work. No answer holds a byte of a file outside
// the work, however many rounds the program has.
func TestAReadWithinTheWorkBringsNothingThroughALinkSwappedIn(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "etc")
	work := filepath.Join(base, "work")
	for _, d := range []string{outside, filepath.Join(work, "swap")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const secret = "root:x:0:0:outside the work\n"
	for path, body := range map[string]string{
		filepath.Join(outside, "passwd"):      secret,
		filepath.Join(work, "real"):           "of the work\n",
		filepath.Join(work, "swap", "passwd"): "of the work\n",
		filepath.Join(work, "inside"):         "of the work\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		file, dir := filepath.Join(work, "real"), filepath.Join(work, "swap")
		for {
			select {
			case <-stop:
				return
			default:
			}
			os.Rename(file, file+".away")
			os.Symlink(filepath.Join(outside, "passwd"), file)
			os.Rename(dir, dir+".away")
			os.Symlink(outside, dir)
			for i := 0; i < 50; i++ {
				runtime.Gosched()
			}
			os.Remove(file)
			os.Rename(file+".away", file)
			os.Remove(dir)
			os.Rename(dir+".away", dir)
		}
	}()
	defer func() { close(stop); <-done }()

	refused := 0
	for round := 0; round < 3000; round++ {
		for _, path := range []string{filepath.Join(work, "real"), filepath.Join(work, "swap", "passwd")} {
			h, body := fsOp(t, FSSpec{Op: "read", Path: path, Within: work}, nil)
			if strings.Contains(string(body), "outside the work") {
				t.Fatalf("round %d: a read of %s within the work brought %q from outside it", round, path, body)
			}
			if !h.OK {
				refused++
			}
		}
		h, _ := fsOp(t, FSSpec{Op: "list", Path: filepath.Join(work, "swap"), Within: work}, nil)
		for _, e := range h.Entries {
			if e.Name == "passwd" && e.Size == int64(len(secret)) {
				t.Fatalf("round %d: the listing of swap within the work is the listing of the directory outside it", round)
			}
		}
	}
	if refused == 0 {
		t.Fatal("no read met a link, so the program never swapped in the middle of one and this test proves nothing")
	}
}

// Within the work, a link is refused even where it points into the work.
// Without within, a read follows a link, as it always did: a client that
// reads /etc/os-release of an image gets the file that the link names.
func TestAReadFollowsALinkOnlyWhereItIsNotWithinADirectory(t *testing.T) {
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "real"), []byte("of the work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(work, "link")); err != nil {
		t.Fatal(err)
	}
	h, body := fsOp(t, FSSpec{Op: "read", Path: filepath.Join(work, "link"), Within: work}, nil)
	if h.OK || len(body) != 0 {
		t.Errorf("a read of a link within the work was answered: %+v, %q", h, body)
	}
	h, body = fsOp(t, FSSpec{Op: "read", Path: filepath.Join(work, "link")}, nil)
	if !h.OK || string(body) != "of the work\n" {
		t.Errorf("a read of a link with no within did not follow it: %+v, %q", h, body)
	}
	h, _ = fsOp(t, FSSpec{Op: "read", Path: filepath.Join(work, "..", "elsewhere"), Within: work}, nil)
	if h.OK || h.Code != CodeInvalid {
		t.Errorf("a read of a path that is not within the directory was answered: %+v", h)
	}
}
