package apitest_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"boxfork/internal/apitest"
	"boxfork/internal/client"
)

// folder lists the files of dir with their sizes and times of change.
func folder(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		lines = append(lines, fmt.Sprintf("%s %d %d", rel, info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// A daemon that stops writes nothing more to its folder: each write of state
// that a session started is done when the stop returns, or never begins. The
// race is a client that closes a bridge and a stop right after it: the end
// of the bridge comes to the daemon after the client is gone. Many rounds,
// as a write that lands late lands late in some of them only.
func TestAStoppedDaemonWritesNothingMoreToItsFolder(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(conn, conn); conn.Close() }()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	ctx := context.Background()
	for round := 0; round < 40; round++ {
		dir := t.TempDir()
		d, err := apitest.New(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(d.Server.Handler())
		c, err := client.New(ts.URL, apitest.Key)
		if err != nil {
			t.Fatal(err)
		}
		sb, err := c.Create(ctx, client.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		b, err := c.Bridge(ctx, sb.ID, port)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(b, "hello"); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(b, make([]byte, 5)); err != nil {
			t.Fatal(err)
		}
		b.Close()
		d.Close()
		stopped := folder(t, dir)
		time.Sleep(50 * time.Millisecond)
		if now := folder(t, dir); now != stopped {
			t.Fatalf("round %d: the folder of the daemon changed after its stop:\n%s\nbecame\n%s", round, stopped, now)
		}
		ts.Close()
	}
}
