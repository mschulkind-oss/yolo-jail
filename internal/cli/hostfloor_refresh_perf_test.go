package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestRefreshHostSharedProgramsOverlapAndKeepOrder pins two things about the launch refresh of
// shared-without-shim programs: they run side by side, and their output reaches stderr in program
// order. Each program's Status asks Outranked first, and Outranked holds every program at a barrier
// until all of them have arrived. A refresh that ran them one at a time would hold the first program
// there forever, so the coordinator's timeout marks the overlap as missed. Outranked answers a reason,
// so each program ends in ErrNoEntry with no install and no network.
func TestRefreshHostSharedProgramsOverlapAndKeepOrder(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv(NoAutoCaptureEnv, "")
	t.Chdir(t.TempDir())

	bins := []string{"sharea", "shareb", "sharec"}
	var contributes []string
	for _, bin := range bins {
		contributes = append(contributes, `{"kind":"program","bin":"`+bin+`","via":"npm","package":"`+bin+`-pkg","host_wrapper":false}`)
	}
	packDir := filepath.Join(floortest.ResolvedTemp(t), "sharepack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"),
		[]byte(`{"name":"sharepack","contributes":[`+strings.Join(contributes, ",")+`]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	userCfg(t, home, `{"host_management":"own","packs":["file://`+packDir+`"]}`)
	pack, probs := packload.LoadDir(packDir, "sharepack")
	if len(probs) > 0 {
		t.Fatalf("LoadDir: %v", probs)
	}

	arrived := make(chan struct{}, len(bins))
	gate := make(chan struct{})
	overlapped := make(chan bool, 1)
	go func() {
		timeout := time.After(time.Minute) // a failure guard only: a serial refresh never gets here
		for range bins {
			select {
			case <-arrived:
			case <-timeout:
				close(gate)
				overlapped <- false
				return
			}
		}
		close(gate)
		overlapped <- true
	}()
	onces := make(map[string]*sync.Once, len(bins))
	for _, bin := range bins {
		onces[bin] = &sync.Once{}
	}
	outranked := func(p hostfloor.Program) string {
		onces[p.Bin()].Do(func() {
			arrived <- struct{}{}
			<-gate
		})
		return "held for the overlap test"
	}

	origFloor := newHostFloor
	t.Cleanup(func() { newHostFloor = origFloor })
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		return &hostfloor.Floor{Dir: paths.HostFloorDir(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Out: out, Outranked: outranked}
	}

	var stderr bytes.Buffer
	refreshHostSharedProgramsForLaunch([]*packload.Pack{pack}, nil, &stderr)

	if !<-overlapped {
		t.Fatal("the shared programs' refreshes did not overlap: one never reached the barrier while another waited")
	}
	out := stderr.String()
	last := -1
	for _, bin := range bins {
		at := strings.Index(out, "host refresh for "+bin+" skipped")
		if at < 0 {
			t.Fatalf("no skip line for %s in stderr:\n%s", bin, out)
		}
		if at < last {
			t.Fatalf("skip line for %s is out of program order:\n%s", bin, out)
		}
		last = at
	}
}
