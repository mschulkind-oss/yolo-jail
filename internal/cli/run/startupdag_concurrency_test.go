package run

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
)

func startupDAGOptions(t *testing.T) (*Options, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	workspace := evalGapTmpDir(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(os.Getenv("HOME"), ".config"))
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, workspace, "podman", &stdout, &stderr, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	answeringPodman(o, `{"host":{"arch":"amd64","security":{"rootless":true}}}`)
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		return image.LoadResult{OK: true, Ref: "localhost/yolo-jail:test"}
	}
	return o, &stdout, &stderr
}

func onceClose(ch chan struct{}) func() {
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

func TestStartupDAGRealRunRegionAOverlapAndSerialPackRefresh(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name":"gp","source":"git+file://`+repo+`?ref=main"}]`)
	o, _, stderr := startupDAGOptions(t)

	cfgStarted, setupStarted := make(chan struct{}), make(chan struct{})
	rgStarted, netStarted := make(chan struct{}), make(chan struct{})
	exclStarted, rtStarted := make(chan struct{}), make(chan struct{})
	closeSetup, closeCFG := onceClose(setupStarted), onceClose(cfgStarted)
	closeRG, closeNET := onceClose(rgStarted), onceClose(netStarted)
	closeEXCL, closeRT := onceClose(exclStarted), onceClose(rtStarted)
	var mu sync.Mutex
	var events []string
	o.Perf = perf.New(nil, func(e perf.Event) {
		if e.Kind != perf.KindStart && e.Kind != perf.KindEnd {
			return
		}
		kind := "start:"
		if e.Kind == perf.KindEnd {
			kind = "end:"
		}
		mu.Lock()
		events = append(events, kind+e.Name)
		mu.Unlock()
		if e.Kind != perf.KindStart {
			return
		}
		switch e.Name {
		case "launch.probe.config":
			closeCFG()
			<-setupStarted
		case "launch.probe.setup":
			closeSetup()
		case "launch.probe.resource_group":
			closeRG()
			<-netStarted
		case "launch.probe.network_refusal":
			closeNET()
			<-rgStarted
		case "launch.probe.host_import_exclusions":
			closeEXCL()
			<-rtStarted
		}
	})
	o.PodmanReadiness = yoloruntime.ReadySeams{Attempt: func([]string, time.Time, <-chan struct{}) yoloruntime.Attempt {
		closeRT()
		<-exclStarted
		return yoloruntime.Attempt{Exited: true, RC: 0, Stdout: `{"host":{"arch":"amd64","security":{"rootless":true}}}`}
	}}
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: false} }

	if rc := Run(*o); rc != 1 {
		t.Fatalf("Run rc=%d, want terminal Region B refusal; stderr:\n%s", rc, stderr.String())
	}

	mu.Lock()
	got := append([]string(nil), events...)
	mu.Unlock()
	positions := make(map[string]int)
	for i, name := range got {
		if _, ok := positions[name]; !ok {
			positions[name] = i
		}
	}
	for _, name := range []string{
		"launch.probe.config", "launch.probe.setup", "launch.probe.host_import_exclusions",
		"launch.probe.runtime", "launch.early_config_approval", "attach.fast_pack_path",
		"launch.refresh_configured_packs",
	} {
		if _, ok := positions["start:"+name]; !ok {
			t.Errorf("missing real-Run span %s; starts=%v", name, got)
		}
	}
	refresh := positions["start:launch.refresh_configured_packs"]
	if refresh < positions["end:launch.early_config_approval"] ||
		refresh < positions["end:attach.fast_pack_path"] {
		t.Errorf("pack refresh was not after early approval and the warm-attach check completed: %v", got)
	}
	if _, ok := positions["start:launch.refresh_configured_packs"]; !ok {
		t.Fatal("the real launch did not enter the configured-pack refresh")
	}
}

func TestStartupDAGRealRunRegionBOverlapAndFailureCommitBarrier(t *testing.T) {
	slotLaunchHome(t)
	ext := evalGapTmpDir(t)
	if err := os.MkdirAll(filepath.Join(ext, "mise"), 0o755); err != nil {
		t.Fatal(err)
	}
	o, _, stderr := startupDAGOptions(t)
	writeStartupDAGMiseConfig(t, filepath.Join(ext, "mise"))

	forkEntered, prefixEntered := make(chan struct{}), make(chan struct{})
	imgEntered, miseEntered := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	closeFork, closePrefix := onceClose(forkEntered), onceClose(prefixEntered)
	closeIMG, closeMise := onceClose(imgEntered), onceClose(miseEntered)
	var eventsMu sync.Mutex
	var starts []string
	o.Perf = perf.New(nil, func(e perf.Event) {
		if e.Kind != perf.KindStart {
			return
		}
		eventsMu.Lock()
		starts = append(starts, e.Name)
		eventsMu.Unlock()
		switch e.Name {
		case "launch.resolve_jail_prefix":
			closePrefix()
			<-release
		case "launch.resolve_mise_store":
			closeMise()
			<-release
		}
	})
	o.BuildSlot = func(BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
		closeFork()
		<-release
		return map[string]entrypoint.ForkDelivery{"tool": {Reason: "test"}},
			map[string]TreeDelivery{treeKey: {Reason: "test"}}
	}
	o.autoLoad = func(opts image.AutoLoadOptions) image.LoadResult {
		closeIMG()
		<-release
		return image.LoadResult{OK: false}
	}
	o.MiseStoreMountProbe = func(path string) (storage.MiseStoreMountIdentity, error) {
		return storage.MiseStoreMountIdentity{MountPoint: path, FSType: "ext4"}, nil
	}

	runDone := make(chan int, 1)
	go func() { runDone <- Run(*o) }()
	for name, entered := range map[string]<-chan struct{}{
		"FORK": forkEntered, "PREFIX": prefixEntered, "IMG": imgEntered, "MISE": miseEntered,
	} {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatalf("Region B node %s did not enter; stderr:\n%s", name, stderr.String())
		}
	}
	close(release)
	if rc := <-runDone; rc != 1 {
		t.Fatalf("Run rc=%d, want image-node refusal; stderr:\n%s", rc, stderr.String())
	}

	eventsMu.Lock()
	got := append([]string(nil), starts...)
	eventsMu.Unlock()
	joined := strings.Join(got, "\n")
	for _, name := range []string{
		"launch.fork_builds", "launch.resolve_jail_prefix", "launch.auto_load_image",
		"launch.resolve_mise_store",
	} {
		if !strings.Contains(joined, name) {
			t.Errorf("Region B did not run %s through Options.Run", name)
		}
	}
	for _, forbidden := range []string{"launch.prepare_ws_state", "launch.assemble_argv"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("Region B failure reached serial commit span %s", forbidden)
		}
	}
}

func TestStartupDAGRealRunConcurrentPrecedenceAndCanonicalOutput(t *testing.T) {
	t.Run("Region A lower order beats higher exit code", func(t *testing.T) {
		home := packHome(t)
		writeUserPacks(t, home, `[]`)
		o, _, stderr := startupDAGOptions(t)
		if err := os.WriteFile(filepath.Join(o.Workspace, "yolo-jail.toml"), []byte("format = 999\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		o.SetupName = "no-such-startup-dag-setup"
		setupStarted := make(chan struct{})
		closeSetup := onceClose(setupStarted)
		o.Perf = perf.New(nil, func(e perf.Event) {
			if e.Kind == perf.KindStart {
				switch e.Name {
				case "launch.probe.setup":
					closeSetup()
				case "launch.probe.config":
					<-setupStarted
				}
			}
		})
		if rc := Run(*o); rc != 1 {
			t.Fatalf("Run rc=%d, want CFG order 1 over SETUP code 2; stderr:\n%s", rc, stderr.String())
		}
		out := stderr.String()
		warning := strings.Index(out, "Deprecated config format")
		refusal := strings.Index(out, "format")
		if warning < 0 || refusal < 0 || warning > refusal {
			t.Errorf("canonical CFG warning/error order not preserved:\n%s", out)
		}
		if strings.Contains(out, "no-such-startup-dag-setup") {
			t.Errorf("later SETUP failure leaked after the CFG winner:\n%s", out)
		}
	})

	t.Run("Region B prefix order beats image failure", func(t *testing.T) {
		packHome(t)
		writeUserPacks(t, os.Getenv("HOME"), `[]`)
		o, _, stderr := startupDAGOptions(t)
		prefixStarted, imageStarted := make(chan struct{}), make(chan struct{})
		closePrefix, closeImage := onceClose(prefixStarted), onceClose(imageStarted)
		o.Perf = perf.New(nil, func(e perf.Event) {
			if e.Kind == perf.KindStart && e.Name == "launch.resolve_jail_prefix" {
				closePrefix()
				<-imageStarted
			}
		})
		o.PathExists = func(string) bool { return false }
		o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
			closeImage()
			<-prefixStarted
			return image.LoadResult{OK: false}
		}
		if rc := Run(*o); rc != 1 {
			t.Fatalf("Run rc=%d, want prefix/image refusal; stderr:\n%s", rc, stderr.String())
		}
		out := stderr.String()
		if !strings.Contains(out, "Jail binaries") || strings.Count(out, "Jail binaries") != 1 {
			t.Errorf("winning PREFIX refusal/output not canonical:\n%s", out)
		}
	})
}

func TestStartupDAGRealRunInterruptCancellationAndNoLeaks(t *testing.T) {
	t.Run("Region A injected interrupt", func(t *testing.T) {
		packHome(t)
		writeUserPacks(t, os.Getenv("HOME"), `[]`)
		o, _, _ := startupDAGOptions(t)
		interrupt := make(chan struct{})
		rtEntered, rtCancelled, exclRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
		exclDone := make(chan struct{})
		o.Perf = perf.New(nil, func(e perf.Event) {
			if e.Kind == perf.KindStart && e.Name == "launch.probe.host_import_exclusions" {
				<-rtEntered
				<-exclRelease
				close(exclDone)
			}
		})
		o.PodmanReadiness = yoloruntime.ReadySeams{
			Interrupt: interrupt,
			Attempt: func(_ []string, _ time.Time, stopped <-chan struct{}) yoloruntime.Attempt {
				close(rtEntered)
				<-stopped
				close(rtCancelled)
				return yoloruntime.Attempt{Exited: true, RC: 125}
			},
		}
		done := make(chan int, 1)
		go func() { done <- Run(*o) }()
		<-rtEntered
		close(interrupt)
		<-rtCancelled
		close(exclRelease)
		<-exclDone
		if rc := <-done; rc != 130 {
			t.Fatalf("Run rc=%d, want 130", rc)
		}
	})

	t.Run("Region B FORK and IMG see SIGINT", func(t *testing.T) {
		slotLaunchHome(t)
		o, _, _ := startupDAGOptions(t)
		forkCancelled, imageCancelled := make(chan struct{}), make(chan struct{})
		imageEntered := make(chan struct{})
		o.BuildSlot = func(req BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
			req.Forks.Interrupt.Scope(func(ctx context.Context) {
				<-imageEntered
				_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				<-ctx.Done()
				close(forkCancelled)
			})
			return nil, nil
		}
		o.autoLoad = func(opts image.AutoLoadOptions) image.LoadResult {
			close(imageEntered)
			<-opts.Context.Done()
			close(imageCancelled)
			return image.LoadResult{OK: false}
		}
		if rc := Run(*o); rc != 130 {
			t.Fatalf("Run rc=%d, want 130 after concurrent FORK/IMG cancellation", rc)
		}
		<-forkCancelled
		<-imageCancelled
	})
}

func TestStartupDAGRealRunPerfLogSpansOverlapCleanly(t *testing.T) {
	packHome(t)
	writeUserPacks(t, os.Getenv("HOME"), `[]`)
	o, _, _ := startupDAGOptions(t)
	logPath := filepath.Join(t.TempDir(), HostPerfLogName)
	base := time.Unix(1700000000, 0)
	var clock atomic.Int64
	fileSink := perf.FileSink(logPath, "startup-dag-test", io.Discard, base)

	cfg, setup := make(chan struct{}), make(chan struct{})
	excl, runtimeReady := make(chan struct{}), make(chan struct{})
	releaseA1, releaseA2 := make(chan struct{}), make(chan struct{})
	fork, prefix := make(chan struct{}), make(chan struct{})
	img, mise := make(chan struct{}), make(chan struct{})
	releaseB := make(chan struct{})
	closeCFG, closeSetup := onceClose(cfg), onceClose(setup)
	closeEXCL, closeRT := onceClose(excl), onceClose(runtimeReady)
	closeFork, closePrefix := onceClose(fork), onceClose(prefix)
	closeImage, closeMise := onceClose(img), onceClose(mise)

	var mu sync.Mutex
	var events []perf.Event
	barrierSink := func(e perf.Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
		if e.Kind != perf.KindStart {
			return
		}
		switch e.Name {
		case "launch.probe.config":
			closeCFG()
			<-releaseA1
		case "launch.probe.setup":
			closeSetup()
			<-releaseA1
		case "launch.probe.host_import_exclusions":
			closeEXCL()
			<-releaseA2
		case "launch.probe.runtime":
			closeRT()
			<-releaseA2
		case "launch.fork_builds":
			closeFork()
			<-releaseB
		case "launch.resolve_jail_prefix":
			closePrefix()
			<-releaseB
		case "launch.auto_load_image":
			closeImage()
			<-releaseB
		case "launch.resolve_mise_store":
			closeMise()
			<-releaseB
		}
	}
	o.Perf = perf.New(func() time.Time {
		return base.Add(time.Duration(clock.Add(1)) * time.Millisecond)
	}, fileSink, barrierSink)
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: false} }

	done := make(chan int, 1)
	go func() { done <- Run(*o) }()
	<-cfg
	<-setup
	close(releaseA1)
	<-excl
	<-runtimeReady
	close(releaseA2)
	<-fork
	<-prefix
	<-img
	<-mise
	close(releaseB)
	if rc := <-done; rc != 1 {
		t.Fatalf("Run rc=%d, want terminal image failure", rc)
	}

	mu.Lock()
	gotEvents := append([]perf.Event(nil), events...)
	mu.Unlock()
	starts, ends := map[string]time.Time{}, map[string]time.Time{}
	counts := map[string]int{}
	for _, e := range gotEvents {
		if e.Name == "" {
			continue
		}
		if e.Kind == perf.KindStart {
			starts[e.Name] = e.At
			counts["start:"+e.Name]++
		}
		if e.Kind == perf.KindEnd {
			ends[e.Name] = e.At
			counts["end:"+e.Name]++
		}
	}
	expected := []string{
		"launch.probe.config", "launch.probe.resource_group", "launch.probe.host_import_exclusions",
		"launch.probe.setup", "launch.probe.network_refusal", "launch.probe.runtime",
		"launch.fork_builds", "launch.resolve_jail_prefix", "launch.auto_load_image",
		"launch.resolve_mise_store",
	}
	for _, name := range expected {
		if counts["start:"+name] != 1 || counts["end:"+name] != 1 {
			t.Errorf("span %s starts=%d ends=%d, want 1/1", name, counts["start:"+name], counts["end:"+name])
		}
	}
	assertStartupDAGOverlap(t, starts, ends,
		[]string{"launch.probe.config", "launch.probe.setup"})
	assertStartupDAGOverlap(t, starts, ends,
		[]string{"launch.probe.host_import_exclusions", "launch.probe.runtime"})
	assertStartupDAGOverlap(t, starts, ends,
		[]string{"launch.fork_builds", "launch.resolve_jail_prefix", "launch.auto_load_image", "launch.resolve_mise_store"})

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	logText := string(data)
	for _, name := range expected {
		if !strings.Contains(logText, " start  "+name+"\n") || !strings.Contains(logText, " end    "+name+" ") {
			t.Errorf("host-perf.log lacks a clean start/end pair for %s:\n%s", name, logText)
		}
	}
}

func assertStartupDAGOverlap(t *testing.T, starts, ends map[string]time.Time, names []string) {
	t.Helper()
	latestStart := starts[names[0]]
	earliestEnd := ends[names[0]]
	for _, name := range names[1:] {
		if starts[name].After(latestStart) {
			latestStart = starts[name]
		}
		if ends[name].Before(earliestEnd) {
			earliestEnd = ends[name]
		}
	}
	if !latestStart.Before(earliestEnd) {
		t.Errorf("spans %v do not overlap: starts=%v ends=%v", names, starts, ends)
	}
}

func writeStartupDAGMiseConfig(t *testing.T, store string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.jsonc")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.TrimSpace(string(data))
	if !strings.HasSuffix(body, "}") {
		t.Fatalf("unexpected config body %q", body)
	}
	body = strings.TrimSpace(strings.TrimSuffix(body, "}"))
	if body != "" && !strings.HasSuffix(body, "{") && !strings.HasSuffix(body, ",") {
		body += ","
	}
	body += "\n  \"mise_store\": " + fmt.Sprintf("%q", store) + "\n}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
