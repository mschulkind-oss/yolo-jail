package run

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// spanRecorder records the start and end of every span, and calls onStart inside each start.
func spanRecorder(o *Options, onStart func(string)) func() []string {
	var mu sync.Mutex
	var events []string
	o.Perf = perf.New(nil, func(e perf.Event) {
		if e.Kind != perf.KindStart && e.Kind != perf.KindEnd {
			return
		}
		kind := map[bool]string{true: "start:", false: "end:"}[e.Kind == perf.KindStart]
		mu.Lock()
		events = append(events, kind+e.Name)
		mu.Unlock()
		if e.Kind == perf.KindStart && onStart != nil {
			onStart(e.Name)
		}
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(events)
	}
}

// The store probes overlap the installer captures: the capture phase is held open until both probes
// have started, so a launch that put them after it would not get past it.
func TestStartupDAGStoreProbesStartBeforeTheCaptures(t *testing.T) {
	packHome(t)
	o, _, stderr := startupDAGOptions(t)
	miseStarted := make(chan struct{})
	closeMise := onceClose(miseStarted)
	overlapped := true
	events := spanRecorder(o, func(name string) {
		switch name {
		case "launch.resolve_mise_store":
			closeMise()
		case "launch.auto_capture":
			select {
			case <-miseStarted:
			case <-time.After(10 * time.Second): // reached only when the probes wait for this phase
				overlapped = false
			}
		}
	})
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: false} }
	if rc := Run(*o); rc != 1 {
		t.Fatalf("Run rc=%d, want the image refusal; stderr:\n%s", rc, stderr.String())
	}
	got := events()
	if !overlapped || !slices.Contains(got, "start:launch.auto_capture") {
		t.Fatalf("the store probes did not start beside launch.auto_capture: %v", got)
	}
	// Every probe has ended by the time the launch returns, refusal or not.
	for _, name := range []string{"launch.probe_store_prune", "launch.resolve_mise_store"} {
		if !slices.Contains(got, "end:"+name) {
			t.Errorf("%s had not ended when the launch returned: %v", name, got)
		}
	}
}

// provedByParent runs a launch whose build slot asks for the proof as a build does, and returns it as
// the child receives it. The image is released only once the build is waiting.
func provedByParent(t *testing.T, loaded image.LoadResult) *ParentLaunch {
	t.Helper()
	o, _, stderr := startupDAGOptions(t)
	asking := make(chan struct{})
	var proof *ParentLaunch
	o.BuildSlot = func(req BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
		if req.Forks.ParentLaunch == nil || req.Trees.ParentLaunch == nil {
			t.Error("a build request carries no parent launch")
			close(asking)
			return nil, nil
		}
		close(asking)
		proof = req.Forks.ParentLaunch(context.Background())
		return nil, nil
	}
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		<-asking
		return loaded
	}
	Run(*o)
	if proof == nil {
		t.Fatalf("the build slot was given no proof; stderr:\n%s", stderr.String())
	}
	b, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	var crossed ParentLaunch
	if err := json.Unmarshal(b, &crossed); err != nil {
		t.Fatal(err)
	}
	return &crossed
}

func TestParentLaunchProvesItsStoreRuntimeAndImageToItsBuilds(t *testing.T) {
	slotLaunchHome(t)
	p := provedByParent(t, image.LoadResult{OK: true, Ref: "localhost/yolo-jail:test", StorePath: "/nix/store/x-image"})
	if p.Storage != paths.GlobalStorage() || p.Runtime != "podman" || p.PodmanInfo == "" {
		t.Errorf("proof = %+v, want this launch's store and runtime", p)
	}
	if p.Image == nil || p.Image.Ref != "localhost/yolo-jail:test" || p.Image.StorePath != "/nix/store/x-image" || p.Image.Inputs == "" {
		t.Errorf("image proof = %+v, want the loaded image", p.Image)
	}
}

// A launch whose image fails, or whose region ends, releases the builds waiting for it, with no image.
func TestParentLaunchWithNoImageReleasesItsBuilds(t *testing.T) {
	slotLaunchHome(t)
	if p := provedByParent(t, image.LoadResult{OK: false}); p.Image != nil {
		t.Errorf("image proof = %+v after a failed load, want none", p.Image)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if img := newParentImagePromise().wait(ctx); img != nil {
		t.Errorf("a cancelled wait answered %+v", img)
	}
}

// A sealed launch skips each step its parent proved, and runs it when the proof is missing, names
// something else, or is given to a launch that is not sealed.
func TestSealedLaunchSkipsOnlyWhatItsParentProved(t *testing.T) {
	const storage, probe = "start:launch.probe.ensure_storage", "start:launch.probe.runtime"
	valid := func() *ParentLaunch {
		return &ParentLaunch{Storage: paths.GlobalStorage(), Runtime: "podman",
			PodmanInfo: `{"host":{"arch":"amd64","security":{"rootless":true}}}`}
	}
	for _, c := range []struct {
		name                 string
		unsealed             bool
		proof                func() *ParentLaunch
		wantStorage, wantRun bool
	}{
		{name: "proved", proof: valid},
		{name: "unset", proof: func() *ParentLaunch { return nil }, wantStorage: true, wantRun: true},
		{name: "empty", proof: func() *ParentLaunch { return &ParentLaunch{} }, wantStorage: true, wantRun: true},
		{name: "another store", proof: func() *ParentLaunch { p := valid(); p.Storage += "-other"; return p }, wantStorage: true},
		{name: "another runtime", proof: func() *ParentLaunch { p := valid(); p.Runtime = "container"; return p }, wantRun: true},
		{name: "unreadable podman info", proof: func() *ParentLaunch { p := valid(); p.PodmanInfo = "{"; return p }, wantRun: true},
		{name: "not sealed", unsealed: true, proof: valid, wantStorage: true, wantRun: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			packHome(t)
			o, _, stderr := startupDAGOptions(t)
			if err := o.ensureStorage(); err != nil { // the parent's
				t.Fatal(err)
			}
			o.Sealed, o.ParentLaunch = !c.unsealed, c.proof()
			events := spanRecorder(o, nil)
			reachedImage := false
			o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { reachedImage = true; return image.LoadResult{} }
			if rc := Run(*o); rc != 1 || !reachedImage {
				t.Fatalf("Run rc=%d, reached image=%v; stderr:\n%s", rc, reachedImage, stderr.String())
			}
			got := events()
			if slices.Contains(got, storage) != c.wantStorage {
				t.Errorf("ran ensure_storage = %v, want %v", !c.wantStorage, c.wantStorage)
			}
			if slices.Contains(got, probe) != c.wantRun {
				t.Errorf("ran probe.runtime = %v, want %v", !c.wantRun, c.wantRun)
			}
		})
	}
}

// A sealed launch runs the parent's image without the loader, whose lock it would wait for, only when
// the image was loaded for its own inputs and the runtime still holds it.
func TestSealedLaunchUsesTheParentsLoadedImage(t *testing.T) {
	slotLaunchHome(t)
	o, _, _ := startupDAGOptions(t)
	loads := 0
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		loads++
		return image.LoadResult{OK: true, Ref: "own", StorePath: "/nix/store/own"}
	}
	o.Sealed = true
	// The parent's package table keeps its written key order; the child's arrives as a plain map.
	cfg := newConfig()
	repo, _ := o.RepoRoot()
	parent := *o
	parent.Sealed = false
	table := newConfig()
	table.Set("outputs", []any{"out"})
	table.Set("name", "gtk4")
	cfg.Set("packages", []any{"fzf", table})
	proof := parent.provenImage(cfg, "podman", repo.Root, storePackagesPlan{},
		image.LoadResult{OK: true, Ref: "parents", StorePath: "/nix/store/parents"})
	if proof == nil {
		t.Fatal("the parent proved no image")
	}
	o.SealedImagePackages = []any{"fzf", map[string]any{"name": "gtk4", "outputs": []any{"out"}}}
	held := 0
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: held} }

	load := func(p *ParentImage) string {
		o.ParentLaunch = &ParentLaunch{Image: p}
		return o.autoLoadImage(newConfig(), "podman", repo.Root, storePackagesPlan{}).Ref
	}
	if ref := load(proof); ref != "parents" || loads != 0 {
		t.Errorf("image = %q after %d loads, want the parent's and no load", ref, loads)
	}
	other := *proof
	other.Inputs += "x"
	if ref := load(&other); ref != "own" || loads != 1 {
		t.Errorf("mismatched inputs: image = %q after %d loads, want this launch's own load", ref, loads)
	}
	held = 1 // the runtime no longer has it
	if ref := load(proof); ref != "own" {
		t.Errorf("an image the runtime lost: image = %q, want this launch's own load", ref)
	}
	held = 0
	o.Sealed = false
	o.SealedImagePackages = nil
	o.ParentLaunch = &ParentLaunch{Image: proof}
	if ref := o.autoLoadImage(cfg, "podman", repo.Root, storePackagesPlan{}).Ref; ref != "own" {
		t.Errorf("an unsealed launch took the parent's image: %q", ref)
	}
}
