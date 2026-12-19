package entrypoint

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/provision"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// readinessScheduler runs the complete generated bootstrap, not a template fragment. Fake
// launchers block on HTTP responses so tests can release any lane without sleeps or polling.
// The timeout only bounds a broken scheduler; successful execution is driven by start events.
type readinessScheduler struct {
	started chan string
	release map[string]chan struct{}
	mu      sync.Mutex
	active  int
	peak    int
	seen    map[string]bool
	before  map[string]string
	bad     []string
	output  bytes.Buffer
	done    chan struct{}
	err     error
}

func startReadinessScheduler(t *testing.T, bins, vias []string, darwin bool, failures map[string]int) *readinessScheduler {
	t.Helper()
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl not found")
	}
	s := &readinessScheduler{
		started: make(chan string, len(bins)), release: map[string]chan struct{}{},
		seen: map[string]bool{}, before: map[string]string{}, done: make(chan struct{}),
	}
	var declarations []string
	previous := map[string]string{}
	for i, bin := range bins {
		s.release[bin] = make(chan struct{})
		var declaration string
		switch vias[i] {
		case "npm":
			declaration = fmt.Sprintf(`{"kind":"program","bin":%q,"via":"npm","package":%q}`, bin, bin)
		case "installer":
			declaration = fmt.Sprintf(`{"kind":"program","bin":%q,"via":"installer","url":"https://example.invalid/install.sh"}`, bin)
		default:
			declaration = fmt.Sprintf(`{"kind":"program","bin":%q,"via":"brew","formula":%q}`, bin, "test/tools/"+bin)
		}
		declarations = append(declarations, declaration)
		if vias[i] == "npm" || vias[i] == "installer" {
			s.before[bin] = previous[vias[i]]
			previous[vias[i]] = bin
		}
	}
	h := newReadyHome(t, map[string]string{"scheduler": `{"name":"scheduler","contributes":[` + strings.Join(declarations, ",") + `]}`}, nil)
	if darwin {
		h.e.Vars[DarwinHomeSidecarEnv] = t.TempDir()
		h.e.Vars["YOLO_DARWIN_WORKSPACE"] = t.TempDir()
		h.e = DarwinEnvFrom(h.e.Vars, h.e.Home)
		if err := GenerateDarwinBootstrapScript(h.e); err != nil {
			t.Fatal(err)
		}
		h.scriptP = DarwinBootstrapScriptPath(h.e.DarwinSidecar())
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bin := strings.TrimPrefix(r.URL.Path, "/")
		s.mu.Lock()
		s.active++
		if s.active > s.peak {
			s.peak = s.active
		}
		if previous := s.before[bin]; previous != "" {
			select {
			case <-s.release[previous]:
			default:
				s.bad = append(s.bad, bin+" overlapped "+previous)
			}
		}
		s.mu.Unlock()
		s.started <- bin
		select {
		case <-s.release[bin]:
		case <-r.Context().Done():
		}
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
		_, _ = fmt.Fprintln(w, "released")
	}))
	for _, bin := range bins {
		body := "#!/bin/bash\nif { : >&9; } 2>/dev/null; then echo 'scheduler descriptor leaked'; exit 98; fi\n" + shquote.Quote(curl) + " -fsS " + shquote.Quote(srv.URL+"/"+bin) + " >/dev/null || exit 99\n" +
			"echo 'install output: " + bin + "'\necho 'install failed: " + bin + "' >&2\nexit " + fmt.Sprint(failures[bin]) + "\n"
		writeTestFile(t, filepath.Join(h.e.LaunchDir(), bin), body)
		if err := os.Chmod(filepath.Join(h.e.LaunchDir(), bin), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cmd := exec.CommandContext(ctx, "bash", h.scriptP)
	cmd.Env = []string{"HOME=" + h.e.Home, "PATH=" + h.fakeBin + ":" + h.yoloBin + ":/bin:/usr/bin", "TMPDIR=" + os.TempDir()}
	cmd.Stdout, cmd.Stderr = &s.output, &s.output
	if err := cmd.Start(); err != nil {
		cancel()
		srv.Close()
		t.Fatal(err)
	}
	go func() {
		s.err = cmd.Wait()
		close(s.done)
	}()
	t.Cleanup(func() {
		for _, bin := range bins {
			s.unblock(bin)
		}
		<-s.done
		cancel()
		srv.Close()
	})
	return s
}

func (s *readinessScheduler) unblock(bin string) {
	select {
	case <-s.release[bin]:
	default:
		close(s.release[bin])
	}
}

func (s *readinessScheduler) next(t *testing.T) string {
	t.Helper()
	select {
	case bin := <-s.started:
		if s.seen[bin] {
			t.Fatalf("launcher %s started twice", bin)
		}
		s.seen[bin] = true
		return bin
	case <-s.done:
		t.Fatalf("bootstrap stopped before the next launcher: %v\n%s", s.err, s.output.String())
	case <-time.After(10 * time.Second):
		t.Fatal("bootstrap stalled waiting for a launcher start")
	}
	return ""
}

func (s *readinessScheduler) finish(t *testing.T, status int) string {
	t.Helper()
	<-s.done
	got := 0
	if s.err != nil {
		if ee, ok := s.err.(*exec.ExitError); ok {
			got = ee.ExitCode()
		} else {
			t.Fatal(s.err)
		}
	}
	if got != status {
		t.Fatalf("bootstrap status = %d, want %d:\n%s", got, status, s.output.String())
	}
	return s.output.String()
}

func TestBootstrapReadinessReusesAnyCompletedSlotWithinTheCap(t *testing.T) {
	for _, backend := range []string{"container", "macos-user"} {
		t.Run(backend, func(t *testing.T) {
			testBootstrapReadinessReusesAnyCompletedSlotWithinTheCap(t, backend == "macos-user")
		})
	}
}

func testBootstrapReadinessReusesAnyCompletedSlotWithinTheCap(t *testing.T, darwin bool) {
	bins := []string{"schedalpha", "schedbeta", "schedgamma", "scheddelta", "schedepsilon", "schedzeta", "schedeta", "schedtheta"}
	vias := []string{"brew", "brew", "brew", "brew", "brew", "brew", "brew", "brew"}
	s := startReadinessScheduler(t, bins, vias, darwin, map[string]int{bins[0]: 11, bins[1]: 12})
	for range 4 {
		s.next(t)
	}
	for _, bin := range bins[:4] {
		if !s.seen[bin] {
			t.Fatalf("first four lanes = %v, missing %s", s.seen, bin)
		}
	}
	// Keep the oldest lane blocked. Every later completion must admit another lane,
	// even after cycling through more lanes than the cap.
	s.unblock(bins[1])
	for _, want := range bins[4:] {
		got := s.next(t)
		if got != want {
			t.Fatalf("next launcher = %s, want %s", got, want)
		}
		s.unblock(got)
	}
	for _, bin := range bins {
		s.unblock(bin)
	}
	out := s.finish(t, provision.RefusedStatus)
	if s.peak != 4 {
		t.Errorf("peak concurrent launchers = %d, want 4", s.peak)
	}
	last := -1
	for _, bin := range bins {
		at := strings.Index(out, "install output: "+bin+"\n")
		if at <= last {
			t.Errorf("output missing or out of declaration order for %s:\n%s", bin, out)
		}
		last = at
	}
	a, b := strings.Index(out, "program "+bins[0]), strings.Index(out, "program "+bins[1])
	if a < 0 || b <= a || !strings.Contains(out, "its install exited 11") || !strings.Contains(out, "its install exited 12") {
		t.Errorf("failures lost status or declaration order:\n%s", out)
	}
}

func TestBootstrapReadinessSerializesSharedPrefixes(t *testing.T) {
	bins := []string{"schednpmone", "schednpmtwo", "schednativeone", "schednativetwo", "schedbrewone", "schedbrewtwo", "schedbrewthree"}
	vias := []string{"npm", "npm", "installer", "installer", "brew", "brew", "brew"}
	s := startReadinessScheduler(t, bins, vias, false, nil)
	// Hold both shared prefixes while the independent lanes fill and reuse the other
	// slots. A dependent program admitted as its own lane changes this initial set.
	for range 4 {
		s.next(t)
	}
	for _, bin := range []string{bins[0], bins[2], bins[4], bins[5]} {
		if !s.seen[bin] {
			t.Fatalf("initial launchers = %v, missing %s", s.seen, bin)
		}
	}
	s.unblock(bins[4])
	if got := s.next(t); got != bins[6] {
		t.Fatalf("next independent launcher = %s, want %s", got, bins[6])
	}
	s.unblock(bins[0])
	if got := s.next(t); got != bins[1] {
		t.Fatalf("next npm launcher = %s, want %s", got, bins[1])
	}
	s.unblock(bins[2])
	if got := s.next(t); got != bins[3] {
		t.Fatalf("next native launcher = %s, want %s", got, bins[3])
	}
	for _, bin := range bins {
		s.unblock(bin)
	}
	s.finish(t, 0)
	if len(s.bad) != 0 || s.peak > 4 {
		t.Errorf("prefix conflicts = %v, peak concurrency = %d", s.bad, s.peak)
	}
}

func TestBootstrapReadinessFallsBackToSerialWhenCompletionFIFOIsUnavailable(t *testing.T) {
	h := newReadyHome(t, map[string]string{"lanes": twoLaneManifest}, nil)
	writeTestFile(t, filepath.Join(h.fakeBin, "mkfifo"), "#!/bin/bash\nexit 1\n")
	if err := os.Chmod(filepath.Join(h.fakeBin, "mkfifo"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bin := range []string{"alpha", "beta", "gamma"} {
		writeTestFile(t, filepath.Join(h.e.LaunchDir(), bin), "#!/bin/bash\necho 'output: "+bin+"'\nexit 7\n")
		if err := os.Chmod(filepath.Join(h.e.LaunchDir(), bin), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tmp := t.TempDir()
	rc, out, _ := h.run(t, "TMPDIR="+tmp)
	if rc != provision.RefusedStatus {
		t.Fatalf("fallback status = %d, want refusal:\n%s", rc, out)
	}
	last := -1
	for _, bin := range []string{"alpha", "beta", "gamma"} {
		at := strings.Index(out, "output: "+bin)
		if at <= last || !strings.Contains(out, "program "+bin+" (pack lanes): its install exited 7") {
			t.Errorf("serial fallback lost output or failure for %s:\n%s", bin, out)
		}
		last = at
	}
	entries, err := os.ReadDir(tmp)
	if err != nil || len(entries) != 0 {
		t.Errorf("fallback staging directory not cleaned up: %v, %v", entries, err)
	}
}
