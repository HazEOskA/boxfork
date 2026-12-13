package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A snapshot starts a sandbox through the snapshot option only. Named as an
// image, by its id, a part of its id, a digest or a tag that somebody put on
// it, the files of a snapshot are refused for each level: a trusted sandbox
// would get files that code under gVisor wrote, and any sandbox would not
// count as a user of the snapshot, which could then be deleted under it.
func TestASnapshotIsNotTakenAsAnImageInAnyForm(t *testing.T) {
	ctx := context.Background()
	e := gvisorHost(t, true)
	gv := mustCreate(t, e.m, CreateRequest{Timeout: dur(time.Hour)})
	snap, err := e.m.Snapshot(ctx, gv.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	img, err := e.eng.LocalImage(ctx, snapshotRef(snap.ID))
	if err != nil {
		t.Fatal(err)
	}
	hex := strings.TrimPrefix(img.ID, "sha256:")
	if hex == img.ID || len(hex) < 12 {
		t.Fatalf("the test engine gave the snapshot's files the id %q, not one of sha256", img.ID)
	}
	// A tag that a person put on the snapshot's files, and the same files
	// tagged again without the labels that boxfork gave them.
	e.eng.SetImage("mine:planted", img)
	stripped := img
	stripped.Labels = nil
	e.eng.SetImage("mine:stripped", stripped)
	// An image built on the snapshot's files: a new id, the same labels.
	built := img
	built.ID = "sha256:" + strings.Repeat("e", 64)
	e.eng.SetImage("mine:built", built)

	before := len(e.eng.Containers())
	for _, ref := range []string{img.ID, hex, hex[:12], hex[:4], "boxfork-snapshot@" + img.ID, "mine:planted", "mine:stripped", "mine:built"} {
		for _, level := range []string{IsolationTrusted, ""} {
			_, err := e.m.Create(ctx, CreateRequest{Image: ref, Isolation: level})
			var inv *InvalidError
			if !errors.As(err, &inv) || !strings.Contains(inv.Msg, "snapshot") {
				t.Fatalf("image %q, isolation %q: err = %v, want a refusal that names the snapshot option", ref, level, err)
			}
		}
	}
	if n := len(e.eng.Containers()); n != before {
		t.Fatalf("%d containers were made", n-before)
	}
	// An image that is not a snapshot's still starts a sandbox.
	if sb := mustCreate(t, e.m, CreateRequest{Image: "python:3.12", Isolation: IsolationTrusted}); specOf(t, e, sb.ID).Runtime != "runc" {
		t.Fatal("a trusted sandbox of an ordinary image is not a plain container")
	}
	// After a restart the daemon still knows the snapshot's files.
	e.restart(t, true, nil)
	if _, err := e.m.Create(ctx, CreateRequest{Image: "mine:stripped"}); err == nil {
		t.Fatal("after a restart, the snapshot's files start a sandbox as an image")
	}
}
