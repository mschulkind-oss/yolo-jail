package prune

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
)

// hostfloordeselect_test.go pins the `yolo prune` deselection pass (PruneHostFloorDeselected)
// at its call site: a launcher and record for a program no complete selection keeps are reported
// under dry run and removed under --apply; the floor is read only at GlobalStorage's leaf; an
// absent floor resolves no packs; and a declined selection removes nothing.

// stubDeselection swaps hostfloor.DeselectionDefault for the test and restores it on cleanup. The
// stub records every dir it was asked for, and answers with keep and err.
func stubDeselection(t *testing.T, keep []hostfloor.Program, err error) *[]string {
	t.Helper()
	var asked []string
	orig := hostfloor.DeselectionDefault
	hostfloor.DeselectionDefault = func(dir string) (*hostfloor.Floor, []hostfloor.Program, error) {
		asked = append(asked, dir)
		if err != nil {
			return nil, nil, err
		}
		return &hostfloor.Floor{Dir: dir}, keep, nil
	}
	t.Cleanup(func() { hostfloor.DeselectionDefault = orig })
	return &asked
}

// layDeselected writes the launcher and record a provisioned entry for bin leaves in dir.
func layDeselected(t *testing.T, dir, bin string) (launcher, record string) {
	t.Helper()
	launcher = filepath.Join(dir, "bin", bin)
	record = filepath.Join(dir, "records", bin+".json")
	must(t, os.MkdirAll(filepath.Dir(launcher), 0o700))
	must(t, os.MkdirAll(filepath.Dir(record), 0o700))
	must(t, os.WriteFile(launcher, []byte("#!/bin/sh\n"), 0o755))
	must(t, os.WriteFile(record, []byte(`{"version":"1"}`), 0o600))
	return launcher, record
}

func deselectExists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestPruneHostFloorDeselectedDryRunReportsAndApplyRemoves(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "host-floor")
	launcher, record := layDeselected(t, dir, "oldtool")
	stubDeselection(t, nil, nil)

	dry, err := PruneHostFloorDeselected(dir, false)
	if err != nil || len(dry) != 1 || dry[0].Bin != "oldtool" {
		t.Fatalf("dry run = %+v, %v; want one oldtool removal", dry, err)
	}
	if !deselectExists(launcher) || !deselectExists(record) {
		t.Fatal("dry run touched the floor")
	}
	applied, err := PruneHostFloorDeselected(dir, true)
	if err != nil || len(applied) != 1 {
		t.Fatalf("apply = %+v, %v", applied, err)
	}
	if deselectExists(launcher) || deselectExists(record) {
		t.Fatal("apply left the deselected launcher or record")
	}
}

// The `yolo prune` call site hands the floor at GlobalStorage's leaf, and nowhere else.
func TestYoloPruneDeselectionReadsTheFloorAtGlobalStorage(t *testing.T) {
	o, gs := baseOpts(t)
	launcher, _ := layDeselected(t, joinPath(gs, hostFloorLeaf), "oldtool")
	asked := stubDeselection(t, nil, nil)
	var buf bytes.Buffer
	o.Out = &buf
	Run(o)
	if len(*asked) == 0 || (*asked)[0] != joinPath(gs, hostFloorLeaf) {
		t.Fatalf("deselection read %v, want %s", *asked, joinPath(gs, hostFloorLeaf))
	}
	if !deselectExists(launcher) {
		t.Fatal("a dry run removed the deselected launcher")
	}
	if !bytes.Contains(buf.Bytes(), []byte("would remove")) {
		t.Errorf("dry run does not report the deselected entry:\n%s", buf.String())
	}
}

// An absent floor reports none and resolves no packs at all.
func TestPruneHostFloorDeselectedEmptyFloorResolvesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	asked := stubDeselection(t, nil, errors.New("must not be asked"))
	got, err := PruneHostFloorDeselected(dir, true)
	if err != nil || len(got) != 0 {
		t.Fatalf("absent floor = %+v, %v", got, err)
	}
	if len(*asked) != 0 {
		t.Fatalf("an absent floor resolved packs: %v", *asked)
	}
}

// A selection that did not resolve completely declines: the error comes back and nothing is removed.
func TestPruneHostFloorDeselectedDeclinesOnAnIncompleteSelection(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "host-floor")
	launcher, record := layDeselected(t, dir, "oldtool")
	stubDeselection(t, nil, errors.New("a selected pack did not resolve"))
	got, err := PruneHostFloorDeselected(dir, true)
	if err == nil || len(got) != 0 {
		t.Fatalf("decline = %+v, %v; want an error and no removals", got, err)
	}
	if !deselectExists(launcher) || !deselectExists(record) {
		t.Fatal("a declined selection removed the floor's entries")
	}
}

// `yolo prune --apply` through Run removes the deselected launcher and record, and the Run output
// names the removal (the apply verb, not "would remove").
func TestYoloPruneApplyRemovesTheDeselectedEntryThroughRun(t *testing.T) {
	o, gs := baseOpts(t)
	o.Apply = true
	launcher, record := layDeselected(t, joinPath(gs, hostFloorLeaf), "oldtool")
	stubDeselection(t, nil, nil)
	var buf bytes.Buffer
	o.Out = &buf
	Run(o)
	if deselectExists(launcher) || deselectExists(record) {
		t.Fatalf("yolo prune --apply left the deselected entry:\n%s", buf.String())
	}
	if !bytes.Contains(buf.Bytes(), []byte("removed")) || bytes.Contains(buf.Bytes(), []byte("would remove")) {
		t.Errorf("apply output does not name the removal:\n%s", buf.String())
	}
}

// An absent floor through Run resolves no packs and reports none, so a temp-root prune never reads
// the real user config.
func TestYoloPruneEmptyFloorThroughRunResolvesNothing(t *testing.T) {
	o, _ := baseOpts(t)
	asked := stubDeselection(t, nil, errors.New("must not be asked"))
	var buf bytes.Buffer
	o.Out = &buf
	Run(o)
	if len(*asked) != 0 {
		t.Fatalf("an absent floor resolved packs through yolo prune: %v", *asked)
	}
}
