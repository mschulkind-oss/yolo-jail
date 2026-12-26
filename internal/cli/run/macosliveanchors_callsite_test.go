package run

import (
	"os"
	"strings"
	"testing"
)

func TestMacosUserLiveAnchorCallSites(t *testing.T) {
	for _, tc := range []struct {
		file                string
		required, forbidden []string
	}{
		{"run.go", []string{"macosuser.StagedLiveFilesDir(cname,", "liveDir, liveFilesDir, o.packTree)", "writeLivePackTree(cname, o.packTree)", "writeLiveLaunchID(cname,", "arm.SetLiveAnchors(rec.LaunchID, true)", "arm.SetLiveAnchors(o.launchID(), false)"}, nil},
		{"keeper.go", []string{"macosuser.StagedLiveFilesDir(p.Cname, p.LaunchID, \"\")", "macosuser.LiveDirsRemoveCommands(p.Cname, p.LaunchID, \"\")", "LaunchID: p.LaunchID"}, []string{"packTreeDir = \"\"", "liveFilesDir = \"\""}},
	} {
		body, err := os.ReadFile(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(body)
		for _, required := range tc.required {
			if !strings.Contains(src, required) {
				t.Errorf("%s missing %s", tc.file, required)
			}
		}
		for _, forbidden := range tc.forbidden {
			if strings.Contains(src, forbidden) {
				t.Errorf("%s contains %s", tc.file, forbidden)
			}
		}
	}
	arm := NewMacosUserArm()
	arm.SetLiveAnchors("L-keeper", true)
	id, kept := arm.LiveAnchors()
	if id != "L-keeper" || !kept {
		t.Fatalf("%s %v", id, kept)
	}
}
