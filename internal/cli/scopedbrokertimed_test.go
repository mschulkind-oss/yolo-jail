package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestGitHubBuiltTimedRoles(t *testing.T) {
	setup := func(t *testing.T, withScopedRole bool) (*brokerstore.Store, brokerstore.Request) {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("YOLO_USER_LAYER", "")
		selectApprovePacks(t, home, "github")

		ws := filepath.Join(home, "workspace")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		sf := brokerscope.File{
			Source:    ghbroker.Source,
			LaunchID:  "gh-timed-roles",
			PID:       os.Getpid(),
			Container: "gh-timed-roles-jail",
			Workspace: ws,
			Repos:     []string{"o/r"},
			Grants:    []brokerscope.Grant{{Kind: brokerscope.KindRead, Repo: "*"}},
		}
		path, err := brokerscope.Write(sf)
		if err != nil {
			t.Fatal(err)
		}
		start := "gh-timed-start"
		_, lease, err := brokercore.BindLease(ghbroker.Source, path, sf, start)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = brokercore.CloseLease(ghbroker.Source, lease) })

		s := ghbroker.ApprovalStore()
		now := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
		s.Now = func() time.Time { return now }
		rawArgv := []string{"pr", "comment", "17", "--body=hi", "--repo=o/r"}
		d := ghbroker.Classify(rawArgv, "o/r", ghbroker.NewScope(sf.Repos))
		d = ghbroker.Classify(d.Argv, "o/r", ghbroker.NewScope(sf.Repos))
		argv := d.Argv
		q := brokerstore.Request{
			LaunchID:    sf.LaunchID,
			Start:       start,
			Workspace:   ws,
			Jail:        paths.JailShortHash(sf.Container),
			Argv:        argv,
			Repo:        "o/r",
			Set:         ghbroker.SetReadWrite,
			StdinDigest: "stdin-digest",
			Policy:      brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: 12 * time.Hour, Uses: 25},
		}
		if withScopedRole {
			q.CallWrites = []brokerstore.CallWrite{{
				Cell:  "comment_prs",
				Chain: []brokerstore.CallResource{{Type: "repo", ID: "github.com/o/r"}},
				Role:  brokerstore.RoleWithheldWrite,
			}}
		}
		q.Digest = brokerstore.CommandDigest(q)
		filed, err := s.File(q)
		if err != nil {
			t.Fatal(err)
		}
		return s, filed
	}

	t.Run("H18a", func(t *testing.T) {
		s, q := setup(t, true)
		var out, errs bytes.Buffer
		if rc := approveMain(context.Background(), []string{q.ID, "--for", "30m"}, false, s, &out, &errs); rc != approveExitPolicy || !strings.Contains(errs.String(), "15m") {
			t.Fatalf("H18a 30m: rc=%d out=%q errs=%q", rc, out.String(), errs.String())
		}
		out.Reset()
		errs.Reset()
		if rc := approveMain(context.Background(), []string{q.ID, "--for", "15m"}, false, s, &out, &errs); rc != 0 {
			t.Fatalf("H18a 15m: rc=%d out=%q errs=%q", rc, out.String(), errs.String())
		}
	})

	t.Run("H18b", func(t *testing.T) {
		s, q := setup(t, false)
		var out, errs bytes.Buffer
		if rc := approveMain(context.Background(), []string{q.ID, "--for", "13h"}, false, s, &out, &errs); rc != approveExitPolicy || !strings.Contains(errs.String(), "12h") {
			t.Fatalf("H18b 13h: rc=%d out=%q errs=%q", rc, out.String(), errs.String())
		}
		out.Reset()
		errs.Reset()
		if rc := approveMain(context.Background(), []string{q.ID, "--for", "12h"}, false, s, &out, &errs); rc != 0 {
			t.Fatalf("H18b 12h: rc=%d out=%q errs=%q", rc, out.String(), errs.String())
		}
	})
}
