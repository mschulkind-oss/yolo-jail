package macosuser

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two acts on one build with identical pack contents must not share a guest tree: the first
// one's may still be waiting on the background reaper (YOLO-JAIL-153).
func TestACaptureNeverReservesAnEarlierCapturesPackTree(t *testing.T) {
	a, b := testCaptureOptions(), testCaptureOptions()
	// Identical contents in two launches' host trees, as two builds of one fork have.
	trees := t.TempDir()
	a.HostPackRoot = filepath.Join(trees, "20261224T000000Z-1111111111")
	b.HostPackRoot = filepath.Join(trees, "20261224T000000Z-2222222222")
	for _, dir := range []string{a.HostPackRoot, b.HostPackRoot} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "run"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	first, second := BuildCapturePlan(a), BuildCapturePlan(b)
	if first.PackRoot == second.PackRoot {
		t.Fatalf("both acts reserve %s", first.PackRoot)
	}
	for _, p := range []CapturePlan{first, second} {
		if !stagesPackTreeAt(p.StageCommands, p.PackRoot) {
			t.Errorf("nothing stages %s", p.PackRoot)
		}
	}
}

func TestPackTreeStagingAsksSpotlightNotToIndexTheStagingRoot(t *testing.T) {
	cmds := StagePackCommands(writeFixturePackTree(t, "#!/bin/sh\n", "x"), "yolo-x", "/sd")
	for _, c := range cmds {
		if len(c) == 4 && c[0] == cpBin && c[2] == os.DevNull && c[3] == "/sd/.metadata_never_index" {
			return
		}
	}
	t.Errorf("no staging command creates the Spotlight marker: %v", cmds)
}

// A sandbox process keeps its tree whatever its command name: a name is public and a detached
// process could carry Spotlight's, so no name exempts a holder (YOLO-JAIL-153).
func TestNamedSpotlightWorkersStillHoldThePackTree(t *testing.T) {
	now := time.Now()
	procs := []GuestProc{
		{PID: 10, PPID: 1, Sandbox: true, Start: now, Name: "mdworker_shared"},
		{PID: 11, PPID: 1, Sandbox: true, Start: now, Name: "mdworker"},
		{PID: 12, PPID: 1, Sandbox: true, Start: now, Name: "sleep"},
		// Not launchd's child, so not Spotlight's worker whatever it calls itself.
		{PID: 13, PPID: 12, Sandbox: true, Start: now, Name: "mdworker_shared"},
	}
	var got []int
	for _, h := range packTreeHolders(procs, 0, nil, now.Add(-time.Second), "") {
		got = append(got, h.PID)
	}
	if len(got) != 4 || got[0] != 10 || got[1] != 11 || got[2] != 12 || got[3] != 13 {
		t.Errorf("holders = %v, want [10 11 12 13]", got)
	}
}

func TestReservationRefusalNamesWhatHoldsTheTree(t *testing.T) {
	root := filepath.Join(t.TempDir(), "yolo-x.tree")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	claims := t.TempDir()
	reaper, err := openPackTreeClaim(claims, root, 4321)
	if err != nil {
		t.Fatal(err)
	}
	defer reaper.close()
	for _, tc := range []struct {
		name    string
		claimed bool
		procs   []GuestProc
		procErr error
		want    []string
	}{
		{"reaper and process", true, []GuestProc{{PID: 812, PPID: 1, Sandbox: true, Start: time.Now().Add(time.Minute), Name: "sleep"}}, nil,
			[]string{"still being removed", "yolo process 4321", "sandbox process 812 (sleep)"}},
		{"unlisted", false, nil, errors.New("no table"), []string{"what holds it is unknown", "no table"}},
		{"nothing", false, nil, nil, []string{"`yolo prune --apply`"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			d := Deps{
				PackTreeClaimDir: func() string { return t.TempDir() },
				GuestProcesses:   func(Mode) ([]GuestProc, error) { return tc.procs, tc.procErr },
			}
			u := &packTreeUse{root: root}
			if tc.claimed {
				d.PackTreeClaimDir = func() string { return claims }
				u.priorClaimPID = heldPackTreeClaimPID(claims, root)
			}
			printPackTreeReservationFailure(d, printer{w: &out}, u)
			for _, want := range append(tc.want, "Could not reserve guest pack tree", root) {
				if !strings.Contains(out.String(), want) {
					t.Errorf("refusal lacks %q: %s", want, out.String())
				}
			}
			if strings.Contains(out.String(), "new tree identity") {
				t.Errorf("refusal still promises a new identity: %s", out.String())
			}
		})
	}
}

// The claim is read before this launch's own replaces it.
func TestBeginPackTreeRemembersTheEarlierClaimHolder(t *testing.T) {
	claims := t.TempDir()
	root := filepath.Join(t.TempDir(), "yolo-x.tree")
	earlier, err := openPackTreeClaim(claims, root, 4321)
	if err != nil {
		t.Fatal(err)
	}
	defer earlier.close()
	u := beginPackTree(Deps{PackTreeClaimDir: func() string { return claims }}, printer{w: &bytes.Buffer{}}, root, ModeAccount)
	defer u.claim.release()
	if u.priorClaimPID != 4321 {
		t.Errorf("priorClaimPID = %d, want 4321", u.priorClaimPID)
	}
}
