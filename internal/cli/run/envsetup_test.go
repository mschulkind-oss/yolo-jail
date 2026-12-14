package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestRunProfileChannelResolvesSelectedSetupEnv(t *testing.T) {
	o, stderr := zaiNativeLaunch(t, true)
	// The native dispatcher selects seatbelt-self. This public variable must be
	// resolved before the production call hands the channel to that backend.
	path := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "config.jsonc")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg *jsonx.OrderedMap
	v, err := jsonx.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg = v.(*jsonx.OrderedMap)
	env := jsonx.NewOrderedMap()
	guest := jsonx.NewOrderedMap()
	set := jsonx.NewOrderedMap()
	set.Set("REPAIR16_PUBLIC", "guest")
	guest.Set("set", set)
	env.Set("guest", guest)
	inactive := jsonx.NewOrderedMap()
	inactive.Set("files", []any{"inactive-container.env"})
	env.Set("container", inactive)
	cfg.Set("env", env)
	if err := os.WriteFile(path, []byte(jsonx.MustDumpsCompact(cfg)), 0600); err != nil {
		t.Fatal(err)
	}
	var got *jsonx.OrderedMap
	o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, _ string, _ macosuser.HomeOverlay, _ macosuser.HostContext, _ bool, packEnv *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		got = packEnv
		return 0
	}
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run=%d: %s", rc, stderr.String())
	}
	if envAt(got, "REPAIR16_PUBLIC") != "guest" {
		t.Fatalf("guest public env missing: %v", got)
	}
	if strings.Contains(stderr.String(), "inactive-container.env") {
		t.Fatalf("inactive file read: %s", stderr.String())
	}
}
