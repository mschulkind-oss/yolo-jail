package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

func TestMacosUserRunForwardsEffectiveLaunchIDAndOwnership(t *testing.T) {
	old := runMacosUserBackend
	defer func() { runMacosUserBackend = old }()
	for _, kept := range []bool{false, true} {
		var got macosuser.Options
		runMacosUserBackend = func(_ macosuser.Deps, o macosuser.Options) int { got = o; return 0 }
		arm := run.NewMacosUserArm()
		// Public arm seam is shared with Run's keeper choice.
		arm.SetLiveAnchors("L-effective", kept)
		macosUserRun(jsonx.NewOrderedMap(), t.TempDir(), nil, nil, "", "", macosuser.HomeOverlay{}, macosuser.HostContext{}, true, jsonx.NewOrderedMap(), nil, macosuser.JailDaemons{}, arm, &perf.Log{}, macosUserIdentity{})
		if got.LaunchID != "L-effective" || got.KeeperOwnedLiveDirs != kept {
			t.Fatalf("launch=%s keeper=%v", got.LaunchID, got.KeeperOwnedLiveDirs)
		}
	}
}

func TestPackUpgradeMacosUserLiveAnchorCallSite(t *testing.T) {
	body, err := os.ReadFile("packupgrade.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	if !strings.Contains(src, `macosuser.StagedLiveFilesDir(cname, launchID, "")`) {
		t.Fatal("host upgrade lacks macos-user live files")
	}
	if strings.Contains(src, `packTreeDir = ""`) {
		t.Fatal("host upgrade discards booted pack tree")
	}
}
