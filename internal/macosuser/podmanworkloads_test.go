package macosuser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const (
	pwDeclSock = "/var/folders/ab/T/podman/yolo-workloads-api.sock"
	pwRealSock = "/private/var/folders/ab/T/podman/yolo-workloads-api.sock"
	pwHostMnt  = `[{"Source":"/Users/me/src","Target":"/Users/me/src","Tag":"v0","Type":"virtiofs"}]`
)

// fakeResult is one scripted podman answer. A non-zero exit is podmanExitError; a failure to run
// is any other error.
type fakeResult struct {
	out string
	err error
}

var pwExit = podmanExitError{errors.New("exit status 1")}

// fakePodman stands in for the host podman binary. It answers the verbs the lifecycle may invoke
// and records each one, so a test can assert which verbs ran and which must not.
type fakePodman struct {
	t        *testing.T
	mu       sync.Mutex
	inspects []fakeResult // consumed in order; the last one repeats
	list     fakeResult
	init     fakeResult
	start    fakeResult
	calls    []string
	initArgs []string
	links    map[string]string
	notSock  bool
}

func (f *fakePodman) run(_ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case len(args) == 3 && args[0] == "machine" && args[1] == "inspect" && args[2] == PodmanWorkloadsMachine:
		f.calls = append(f.calls, "inspect")
		r := f.inspects[0]
		if len(f.inspects) > 1 {
			f.inspects = f.inspects[1:]
		}
		return []byte(r.out), r.err
	case reflectEq(args, []string{"machine", "list", "--format", "json"}):
		f.calls = append(f.calls, "list")
		return []byte(f.list.out), f.list.err
	case len(args) >= 2 && args[0] == "machine" && args[1] == "init":
		f.calls = append(f.calls, "init")
		f.initArgs = append([]string(nil), args...)
		return nil, f.init.err
	case reflectEq(args, []string{"machine", "start", PodmanWorkloadsMachine}):
		f.calls = append(f.calls, "start")
		return nil, f.start.err
	}
	f.t.Errorf("unexpected podman call %q", strings.Join(args, " "))
	return nil, errors.New("unexpected podman call")
}

func reflectEq(a, b []string) bool { return reflect.DeepEqual(a, b) }

func (f *fakePodman) evalSymlinks(p string) (string, error) {
	if r, ok := f.links[p]; ok {
		return r, nil
	}
	return p, nil
}

func (f *fakePodman) verbs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// pwHost wires a podmanHost to the fake: the lock lives in a test temp dir, and the socket check and
// the rosetta probe are injected. Every other seam is the real one.
func pwHost(t *testing.T, f *fakePodman) podmanHost {
	t.Helper()
	return podmanHost{
		lookPath:     func(string) (string, error) { return "/opt/homebrew/bin/podman", nil },
		run:          f.run,
		readFile:     os.ReadFile,
		evalSymlinks: f.evalSymlinks,
		isSocket:     func(string) bool { return !f.notSock },
		stat:         os.Stat,
		goos:         "linux",
		goarch:       "amd64",
		lockPath:     filepath.Join(pwTempDir(t), "locks", podmanWorkloadsLockFile),
	}
}

func pwTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func newFake(t *testing.T, inspects ...fakeResult) *fakePodman {
	return &fakePodman{t: t, inspects: inspects, links: map[string]string{pwDeclSock: pwRealSock}}
}

// pwImage writes a 1234-byte disk image and returns its path.
func pwImage(t *testing.T) string {
	t.Helper()
	img := filepath.Join(pwTempDir(t), "disk.raw")
	if err := os.WriteFile(img, make([]byte, 1234), 0o644); err != nil {
		t.Fatal(err)
	}
	return img
}

// pwConfig writes a machine config file whose Mounts is the raw mounts value and whose ImagePath
// names a real image. It returns the file's path.
// pwAllocated is the allocated size of the fixture image at path, read the same way the probe
// reads it: the host blocks it occupies, checked against apparent size to catch a sparse fixture.
func pwAllocated(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return allocatedBytes(fi)
}

// pwSparseImage writes a sparse disk image whose apparent size is 1 GiB but which holds no data
// blocks, and returns its path. Its allocated size is far smaller than its apparent size.
func pwSparseImage(t *testing.T) string {
	t.Helper()
	img := filepath.Join(pwTempDir(t), "sparse.raw")
	f, err := os.Create(img)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(1 << 30); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return img
}

func pwConfig(t *testing.T, mounts string) string {
	t.Helper()
	p := filepath.Join(pwTempDir(t), PodmanWorkloadsMachine+".json")
	body := fmt.Sprintf(`{"Name":%q,"Mounts":%s,"ImagePath":{"Path":%q}}`, PodmanWorkloadsMachine, mounts, pwImage(t))
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// pwInspect is a well-formed one-object `podman machine inspect` stdout. inline is the raw Mounts
// value ("" omits the key); configPath, when set, is referenced as ConfigPath.
func pwInspect(t *testing.T, state, inline, configPath string) string {
	t.Helper()
	obj := map[string]any{
		"Name":           PodmanWorkloadsMachine,
		"State":          state,
		"ConnectionInfo": map[string]any{"PodmanSocket": map[string]any{"Path": pwDeclSock}},
		"Resources":      map[string]any{"CPUs": 4, "Memory": 4096, "DiskSize": 60},
	}
	if inline != "" {
		obj["Mounts"] = json.RawMessage(inline)
	}
	if configPath != "" {
		obj["ConfigPath"] = map[string]any{"Path": configPath}
	}
	b, err := json.Marshal([]any{obj})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func ok(out string) fakeResult { return fakeResult{out: out} }
func exited() fakeResult       { return fakeResult{err: pwExit} }

func verbsAre(t *testing.T, f *fakePodman, want ...string) {
	t.Helper()
	got := f.verbs()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("podman verbs = %v, want %v", got, want)
	}
}

// noLifecycle asserts a refusal never reached init or start. list is allowed: it is the absence
// question a non-zero inspect asks, and it cannot create or start anything.
func noLifecycle(t *testing.T, f *fakePodman) {
	t.Helper()
	for _, v := range f.verbs() {
		if v == "init" || v == "start" {
			t.Fatalf("podman %s ran, but the refusal must not reach it (verbs %v)", v, f.verbs())
		}
	}
}

func TestPodmanWorkloadsRefusesAnyHostMount(t *testing.T) {
	cases := []struct {
		name    string
		inline  string
		cfgRaw  string // when non-empty, the config file's Mounts value
		cfgBody string // when non-empty, the whole config file body (overrides cfgRaw)
		cfgMiss bool   // reference a config file that does not exist
		wantErr string // "" admits the machine
	}{
		{name: "inline empty mounts admitted", inline: `[]`},
		{name: "config empty mounts admitted", cfgRaw: `[]`},
		{name: "inline host mount refused", inline: pwHostMnt, wantErr: "/Users/me/src"},
		{name: "config host mount refused", cfgRaw: pwHostMnt, wantErr: "/Users/me/src"},
		{name: "inline null mounts refused", inline: `null`, wantErr: "malformed"},
		{name: "config null mounts refused", cfgRaw: `null`, wantErr: "malformed"},
		{name: "inline object mounts refused", inline: `{}`, wantErr: "malformed"},
		{name: "config without mounts refused", cfgBody: `{"Name":"yolo-workloads"}`, wantErr: "malformed"},
		{name: "malformed config refused despite inline proof", inline: `[]`, cfgBody: `{`, wantErr: "malformed"},
		{name: "null config refused", inline: `[]`, cfgBody: `null`, wantErr: "malformed"},
		{name: "array config refused", inline: `[]`, cfgBody: `[]`, wantErr: "malformed"},
		{name: "config host mount overrides inline proof", inline: `[]`, cfgRaw: pwHostMnt, wantErr: "/Users/me/src"},
		{name: "inline host mount overrides config proof", inline: pwHostMnt, cfgRaw: `[]`, wantErr: "/Users/me/src"},
		{name: "unknown mount entry refused", inline: `[{}]`, wantErr: "host mount"},
		{name: "config unreadable refused", cfgMiss: true, wantErr: "unreadable"},
		{name: "no proof refused", wantErr: "no positive zero-mount proof"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ""
			switch {
			case tc.cfgMiss:
				cfg = filepath.Join(pwTempDir(t), "missing.json")
			case tc.cfgBody != "":
				p := filepath.Join(pwTempDir(t), "cfg.json")
				if err := os.WriteFile(p, []byte(tc.cfgBody), 0o600); err != nil {
					t.Fatal(err)
				}
				cfg = p
			case tc.cfgRaw != "":
				cfg = pwConfig(t, tc.cfgRaw)
			}
			f := newFake(t, ok(pwInspect(t, "running", tc.inline, cfg)))
			_, err := ensurePodmanWorkloads(pwHost(t, f))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("admitted machine refused: %v", err)
				}
				verbsAre(t, f, "inspect")
				return
			}
			if err == nil {
				t.Fatalf("machine with %s admitted; want a refusal", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("refusal %q does not name %q", err, tc.wantErr)
			}
			if strings.Contains(tc.name, "host mount") && !strings.Contains(err.Error(), podmanWorkloadsRecovery) {
				t.Fatalf("host-mount refusal %q lacks the recovery command %q", err, podmanWorkloadsRecovery)
			}
			verbsAre(t, f, "inspect")
		})
	}
}

func TestPodmanWorkloadsRefusesMalformedInspectWithoutLifecycle(t *testing.T) {
	for name, out := range map[string]string{
		"not json":          `not json`,
		"empty array":       `[]`,
		"two objects":       `[{"Name":"yolo-workloads"},{"Name":"yolo-workloads"}]`,
		"wrong name":        `[{"Name":"other","State":"running"}]`,
		"bare object":       `{"Name":"yolo-workloads","State":"running"}`,
		"null":              `null`,
		"array of non-obj":  `[1]`,
		"config wrong type": `[{"Name":"yolo-workloads","State":"running","ConfigPath":"nope"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, ok(out))
			if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
				t.Fatal("malformed inspect admitted")
			}
			verbsAre(t, f, "inspect")
		})
	}
	t.Run("inspect cannot run", func(t *testing.T) {
		f := newFake(t, fakeResult{err: errors.New("exec: permission denied")})
		if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
			t.Fatal("inspect that cannot run was admitted")
		}
		verbsAre(t, f, "inspect")
	})
}

func TestPodmanWorkloadsAutoCreatesAndStartsOnFirstLaunch(t *testing.T) {
	t.Run("positively absent creates, proves, then starts", func(t *testing.T) {
		f := newFake(t,
			exited(),                              // first inspect: absent
			ok(pwInspect(t, "stopped", `[]`, "")), // inspect after init: clean, stopped
		)
		f.list = ok(`[{"Name":"other-vm"}]`)
		f.init = ok("")
		f.start = ok("")
		got, err := ensurePodmanWorkloads(pwHost(t, f))
		if err != nil {
			t.Fatalf("first launch: %v", err)
		}
		verbsAre(t, f, "inspect", "list", "init", "inspect", "start")
		wantArgs := []string{"machine", "init", "--volume", "", "--cpus", "4", "--memory", "4096", "--disk-size", "60", PodmanWorkloadsMachine}
		if !reflect.DeepEqual(f.initArgs, wantArgs) {
			t.Fatalf("init args = %q, want %q", f.initArgs, wantArgs)
		}
		if got.Socket != pwRealSock {
			t.Fatalf("socket = %q, want %q", got.Socket, pwRealSock)
		}
	})
	t.Run("list with an unnamed entry is not absence", func(t *testing.T) {
		f := newFake(t, exited())
		f.list = ok(`[{}]`)
		if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
			t.Fatal("unnamed list entry treated as absence")
		}
		noLifecycle(t, f)
	})
	t.Run("already running clean inspects only", func(t *testing.T) {
		f := newFake(t, ok(pwInspect(t, "running", `[]`, "")))
		if _, err := ensurePodmanWorkloads(pwHost(t, f)); err != nil {
			t.Fatal(err)
		}
		verbsAre(t, f, "inspect")
	})
	t.Run("stopped clean inspects then starts", func(t *testing.T) {
		f := newFake(t, ok(pwInspect(t, "stopped", `[]`, "")))
		f.start = ok("")
		if _, err := ensurePodmanWorkloads(pwHost(t, f)); err != nil {
			t.Fatal(err)
		}
		verbsAre(t, f, "inspect", "start")
	})
	t.Run("unexpected inspect failure refuses when list still names the machine", func(t *testing.T) {
		f := newFake(t, exited())
		f.list = ok(`[{"Name":"yolo-workloads"}]`)
		if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
			t.Fatal("listed machine with failed inspect was created over")
		}
		noLifecycle(t, f)
	})
	t.Run("unexpected inspect failure refuses when list fails", func(t *testing.T) {
		f := newFake(t, exited())
		f.list = exited()
		if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
			t.Fatal("failed list treated as absence")
		}
		noLifecycle(t, f)
	})
	for name, listOut := range map[string]string{
		"malformed list": `not json`,
		"null list":      `null`,
		"object list":    `{}`,
	} {
		t.Run("unexpected inspect failure refuses on "+name, func(t *testing.T) {
			f := newFake(t, exited())
			f.list = ok(listOut)
			if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
				t.Fatalf("%s treated as absence", name)
			}
			noLifecycle(t, f)
		})
	}
	for name, state := range map[string]string{"missing state": "", "unknown state": "starting"} {
		t.Run(name+" never starts", func(t *testing.T) {
			obj := fmt.Sprintf(`[{"Name":"yolo-workloads","State":%q,"Mounts":[],"ConnectionInfo":{"PodmanSocket":{"Path":%q}}}]`, state, pwDeclSock)
			f := newFake(t, ok(obj))
			if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
				t.Fatalf("%s admitted for start", name)
			}
			noLifecycle(t, f)
		})
	}
	t.Run("missing podman refuses with brew install", func(t *testing.T) {
		f := newFake(t)
		h := pwHost(t, f)
		h.lookPath = func(string) (string, error) { return "", errors.New("not found") }
		_, err := ensurePodmanWorkloads(h)
		if err == nil || !strings.Contains(err.Error(), "brew install podman") {
			t.Fatalf("missing podman: %v", err)
		}
		verbsAre(t, f)
	})
	t.Run("serializes under the podman-workloads lock", func(t *testing.T) {
		f := newFake(t, ok(pwInspect(t, "running", `[]`, "")))
		h := pwHost(t, f)
		held, err := pidlock.Acquire(h.lockPath, pidlock.NoWait, nil)
		if err != nil {
			t.Fatal(err)
		}
		waited := make(chan int, 1)
		h.onWait = func(pid int) { waited <- pid }
		done := make(chan error, 1)
		go func() {
			_, err := ensurePodmanWorkloads(h)
			done <- err
		}()
		<-waited       // the launch is now blocked on the held lock
		verbsAre(t, f) // no inspection, creation or start may run outside the lock
		held.Release()
		if err := <-done; err != nil {
			t.Fatalf("ensure after the lock was released: %v", err)
		}
		verbsAre(t, f, "inspect")
	})
}

func TestPodmanWorkloadsStatusIsReadOnly(t *testing.T) {
	t.Run("running reports resources, socket and image size", func(t *testing.T) {
		f := newFake(t, ok(pwInspect(t, "running", `[]`, pwConfig(t, `[]`))))
		st := podmanWorkloadsStatus(pwHost(t, f))
		if st.Err != nil || st.MountErr != nil {
			t.Fatalf("status errors: %v / %v", st.Err, st.MountErr)
		}
		if st.State != "running" || st.CPUs != 4 || st.MemoryMiB != 4096 || st.DiskGiB != 60 {
			t.Fatalf("status = %+v", st)
		}
		if st.Socket != pwRealSock || st.ImageBytes != pwAllocated(t, st.ImagePath) {
			t.Fatalf("socket %q image %d (path %q)", st.Socket, st.ImageBytes, st.ImagePath)
		}
		if !st.Present {
			t.Fatalf("a running VM the inspect named must report Present: %+v", st)
		}
		verbsAre(t, f, "inspect")
	})
	t.Run("positively absent reports missing", func(t *testing.T) {
		f := newFake(t, exited())
		f.list = ok(`[]`)
		if st := podmanWorkloadsStatus(pwHost(t, f)); !st.Missing || st.Err != nil {
			t.Fatalf("status = %+v, want Missing", st)
		}
		verbsAre(t, f, "inspect", "list", "list")
	})
	t.Run("unexpected inspect failure is an error, not missing", func(t *testing.T) {
		f := newFake(t, exited())
		f.list = exited()
		if st := podmanWorkloadsStatus(pwHost(t, f)); st.Missing || st.Err == nil {
			t.Fatalf("status = %+v, want an error", st)
		}
	})
	t.Run("host mount reports the recovery command", func(t *testing.T) {
		f := newFake(t, ok(pwInspect(t, "running", pwHostMnt, "")))
		st := podmanWorkloadsStatus(pwHost(t, f))
		if st.MountErr == nil || !strings.Contains(st.MountErr.Error(), podmanWorkloadsRecovery) {
			t.Fatalf("mount err = %v", st.MountErr)
		}
	})
}

// pwChangeInspect edits wire fixtures without bypassing the production JSON parser.
func pwChangeInspect(t *testing.T, raw string, change func(map[string]any)) string {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatal(err)
	}
	change(rows[0])
	out, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestPodmanWorkloadsVerifiesEveryConfigReference(t *testing.T) {
	for _, badSecondary := range []bool{false, true} {
		t.Run(fmt.Sprint(badSecondary), func(t *testing.T) {
			primary := pwConfig(t, `[]`)
			secondary := pwConfig(t, `[]`)
			if badSecondary {
				secondary = pwConfig(t, pwHostMnt)
			}
			raw := pwChangeInspect(t, pwInspect(t, "stopped", "", secondary), func(obj map[string]any) {
				obj["ConfigDir"] = map[string]string{"Path": filepath.Dir(primary)}
			})
			f := newFake(t, ok(raw))
			ready, err := ensurePodmanWorkloads(pwHost(t, f))
			if badSecondary {
				if err == nil || !strings.Contains(err.Error(), "/Users/me/src") || !strings.Contains(err.Error(), podmanWorkloadsRecovery) {
					t.Fatalf("mounted secondary config admitted: ready=%+v err=%v", ready, err)
				}
				verbsAre(t, f, "inspect")
			} else {
				if err != nil || ready.Socket != pwRealSock {
					t.Fatalf("zero ConfigDir/ConfigPath proof: ready=%+v err=%v", ready, err)
				}
				verbsAre(t, f, "inspect", "start")
			}
		})
	}
}

func TestPodmanWorkloadsLifecycleFailures(t *testing.T) {
	for _, tc := range []struct {
		name              string
		inspects          []fakeResult
		initErr, startErr error
		want              []string
	}{
		{"init fails", []fakeResult{exited()}, pwExit, nil, []string{"inspect", "list", "init"}},
		{"new inspect fails", []fakeResult{exited(), exited()}, nil, nil, []string{"inspect", "list", "init", "inspect"}},
		{"new inspect malformed", []fakeResult{exited(), ok(`null`)}, nil, nil, []string{"inspect", "list", "init", "inspect"}},
		{"new machine mounted", []fakeResult{exited(), ok(pwInspect(t, "stopped", pwHostMnt, ""))}, nil, nil, []string{"inspect", "list", "init", "inspect"}},
		{"start fails", []fakeResult{ok(pwInspect(t, "stopped", `[]`, ""))}, nil, pwExit, []string{"inspect", "start", "list"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.inspects...)
			f.list = ok(`[]`)
			f.init.err, f.start.err = tc.initErr, tc.startErr
			if ready, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil || ready.Socket != "" {
				t.Fatalf("failed lifecycle returned ready=%+v err=%v", ready, err)
			}
			verbsAre(t, f, tc.want...)
		})
	}
}

func TestPodmanWorkloadsRosettaSupport(t *testing.T) {
	for _, tc := range []struct {
		name, goos, goarch, help string
		helpErr                  error
		wantFlag, wantHelp       bool
	}{
		{"supported", "darwin", "arm64", "  --rosetta Enable Rosetta", nil, true, true},
		{"unsupported", "darwin", "arm64", "no flag", nil, false, true},
		{"help failure", "darwin", "arm64", "--rosetta", pwExit, false, true},
		{"intel mac", "darwin", "amd64", "--rosetta", nil, false, false},
		{"linux arm", "linux", "arm64", "--rosetta", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, exited(), ok(pwInspect(t, "stopped", `[]`, "")))
			f.list = ok(`[]`)
			h := pwHost(t, f)
			h.goos, h.goarch = tc.goos, tc.goarch
			helpCalled := false
			h.run = func(bin string, args ...string) ([]byte, error) {
				if reflect.DeepEqual(args, []string{"machine", "init", "--help"}) {
					helpCalled = true
					return []byte(tc.help), tc.helpErr
				}
				return f.run(bin, args...)
			}
			if _, err := ensurePodmanWorkloads(h); err != nil {
				t.Fatal(err)
			}
			flag := false
			for _, arg := range f.initArgs {
				flag = flag || arg == "--rosetta"
				if arg == "--now" {
					t.Fatal("init must never boot an unverified machine")
				}
			}
			if flag != tc.wantFlag || helpCalled != tc.wantHelp {
				t.Fatalf("rosetta flag=%v help=%v, want %v/%v", flag, helpCalled, tc.wantFlag, tc.wantHelp)
			}
		})
	}
}

func TestPodmanWorkloadsStatusRefusesUnprovenAbsence(t *testing.T) {
	for _, out := range []string{`null`, `{}`, `[null]`, `[{}]`, `[{"Name":1}]`, `[{"Name":""}]`, `[{"Name":"yolo-workloads"}]`, `[{"Name":"yolo-workloads*"}]`, `[] trailing`} {
		t.Run(out, func(t *testing.T) {
			f := newFake(t, exited())
			f.list = ok(out)
			st := podmanWorkloadsStatus(pwHost(t, f))
			if st.Missing || st.Err == nil {
				t.Fatalf("unexpected inspect failure hidden: %+v", st)
			}
			verbsAre(t, f, "inspect", "list")
			f = newFake(t, exited())
			f.list = ok(out)
			if _, err := ensurePodmanWorkloads(pwHost(t, f)); err == nil {
				t.Fatal("unproven absence allowed init")
			}
			verbsAre(t, f, "inspect", "list")
		})
	}
}

func TestPodmanWorkloadsSocketAndClientResolution(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*podmanHost, *fakePodman)
	}{
		{"socket cannot resolve", func(h *podmanHost, f *fakePodman) {
			h.evalSymlinks = func(p string) (string, error) {
				if p == pwDeclSock {
					return "", os.ErrNotExist
				}
				return p, nil
			}
		}},
		{"not a socket", func(h *podmanHost, f *fakePodman) { f.notSock = true }},
		{"client cannot resolve", func(h *podmanHost, f *fakePodman) {
			h.evalSymlinks = func(string) (string, error) { return "", os.ErrNotExist }
		}},
		{"relative client", func(h *podmanHost, f *fakePodman) {
			h.evalSymlinks = func(string) (string, error) { return "podman", nil }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, ok(pwInspect(t, "running", `[]`, "")))
			h := pwHost(t, f)
			tc.change(&h, f)
			if ready, err := ensurePodmanWorkloads(h); err == nil || ready.Socket != "" {
				t.Fatalf("unusable client/socket admitted: %+v err=%v", ready, err)
			}
			noLifecycle(t, f)
		})
	}
}

// Pin the exported entry points and real probes, not only the injected lifecycle. The fake
// executable accepts only inspect and the final lease-release stop; init/start/list would fail.
func TestEnsurePodmanWorkloadsProductionProbes(t *testing.T) {
	root := pwTempDir(t)
	t.Setenv("HOME", root)
	sockDir, err := os.MkdirTemp(testtmp.ShortDir(), "pw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sockDir, err = filepath.EvalSymlinks(sockDir)
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(sockDir, "s")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	link := filepath.Join(root, "socket-link")
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	out := pwChangeInspect(t, pwInspect(t, "running", `[]`, ""), func(obj map[string]any) {
		obj["ConnectionInfo"] = map[string]any{"PodmanSocket": map[string]string{"Path": link}}
	})
	bin := filepath.Join(root, "client")
	pathDir := filepath.Join(root, "path")
	if err := os.Mkdir(pathDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nif [ \"$#\" -eq 3 ] && [ \"$1\" = machine ] && [ \"$2\" = stop ] && [ \"$3\" = yolo-workloads ]; then exit 0; fi\nif [ \"$#\" -ne 3 ] || [ \"$1\" != machine ] || [ \"$2\" != inspect ] || [ \"$3\" != yolo-workloads ]; then exit 91; fi\n" + shquote.Join([]string{"printf", "%s", out}) + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bin, filepath.Join(pathDir, "podman")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathDir)
	ready, err := EnsurePodmanWorkloads()
	if err != nil || ready.Socket != sock || ready.PodmanBin != bin {
		t.Fatalf("production ensure = %+v, err=%v", ready, err)
	}
	lockPath := filepath.Join(paths.LocksDir(), "podman-workloads.lock")
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("production lock missing: %v", err)
	}
	if pidlock.Held(lockPath) {
		t.Fatal("ensure did not release the lifecycle lock")
	}
	st := PodmanWorkloadsStatus()
	if st.Err != nil || st.MountErr != nil || st.Socket != sock || st.State != "running" {
		t.Fatalf("production status = %+v", st)
	}
	if ready.Release == nil {
		t.Fatal("production ensure returned no lease")
	}
	if err := ready.Release(); err != nil {
		t.Fatalf("production release: %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsurePodmanWorkloads(); err == nil {
		t.Fatal("missing socket admitted by production probes")
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsurePodmanWorkloads(); err == nil {
		t.Fatal("regular file admitted as a unix socket")
	}
}

// Untrusted exit-0 stdout must never turn into positive absence, init, or an unproved start.
func FuzzPodmanWorkloadsInspect(f *testing.F) {
	f.Add([]byte(`null`))
	f.Add([]byte(`[{}]`))
	f.Add([]byte(`[{"Name":"yolo-workloads","State":"stopped","Mounts":[{"Source":"/Users/alice"}]}]`))
	root, err := filepath.EvalSymlinks(f.TempDir())
	if err != nil {
		f.Fatal(err)
	}
	lockPath := filepath.Join(root, "podman-workloads.lock")
	f.Fuzz(func(t *testing.T, raw []byte) {
		started := false
		h := podmanHost{
			lookPath:     func(string) (string, error) { return "/bin/podman", nil },
			evalSymlinks: func(p string) (string, error) { return p, nil },
			isSocket:     func(string) bool { return true },
			readFile:     func(string) ([]byte, error) { return nil, os.ErrNotExist },
			lockPath:     lockPath,
			run: func(_ string, args ...string) ([]byte, error) {
				switch {
				case reflect.DeepEqual(args, []string{"machine", "inspect", PodmanWorkloadsMachine}):
					return raw, nil
				case reflect.DeepEqual(args, []string{"machine", "start", PodmanWorkloadsMachine}):
					started = true
					return nil, nil
				default:
					t.Fatalf("exit-0 inspect must never trigger list/init: %q", args)
					return nil, errors.New("unexpected command")
				}
			},
		}
		ready, err := ensurePodmanWorkloads(h)
		if started || err == nil {
			var rows []struct {
				Name, State string
				Mounts      json.RawMessage
			}
			if json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || rows[0].Name != PodmanWorkloadsMachine {
				t.Fatalf("unproved machine admitted: %s", raw)
			}
			var mounts []json.RawMessage
			if !bytes.HasPrefix(bytes.TrimSpace(rows[0].Mounts), []byte("[")) || json.Unmarshal(rows[0].Mounts, &mounts) != nil || len(mounts) != 0 {
				t.Fatalf("non-empty or unknown mounts admitted: %s", raw)
			}
			if started && rows[0].State != "stopped" {
				t.Fatalf("unexpected state started: %s", raw)
			}
		}
		if err != nil && ready.Socket != "" {
			t.Fatal("refusal returned a usable socket")
		}
	})
}

func TestPodmanWorkloadsProductionExitClassification(t *testing.T) {
	h := defaultPodmanHost()
	_, err := h.run("/bin/sh", "-c", "exit 9")
	if !isPodmanExitFailure(err) {
		t.Fatalf("non-zero child exit not classified: %v", err)
	}
	_, err = h.run(filepath.Join(pwTempDir(t), "missing-podman"))
	if err == nil || isPodmanExitFailure(err) {
		t.Fatalf("failure to execute classified as process exit: %v", err)
	}
}

func TestPodmanWorkloadsStatusMalformedInspectNeverLists(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{}`, `[{"Name":"other"}]`, `invalid`} {
		t.Run(raw, func(t *testing.T) {
			f := newFake(t, ok(raw))
			st := podmanWorkloadsStatus(pwHost(t, f))
			if st.Err == nil || st.Missing {
				t.Fatalf("malformed inspect not reported as error: %+v", st)
			}
			verbsAre(t, f, "inspect")
		})
	}
}

func TestPodmanWorkloadsStatusConfigDirDiskUsage(t *testing.T) {
	cfg := pwConfig(t, `[]`)
	raw := pwChangeInspect(t, pwInspect(t, "stopped", "", ""), func(obj map[string]any) {
		obj["ConfigDir"] = map[string]string{"Path": filepath.Dir(cfg)}
	})
	f := newFake(t, ok(raw))
	h := pwHost(t, f)
	st := podmanWorkloadsStatus(h)
	if st.Err != nil || st.MountErr != nil || st.State != "stopped" || st.ImageBytes != pwAllocated(t, st.ImagePath) {
		t.Fatalf("config-backed disk status: %+v", st)
	}
	verbsAre(t, f, "inspect", "list")
	h.stat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
	st = podmanWorkloadsStatus(h)
	if st.Err != nil || st.MountErr != nil || st.ImageBytes != 0 {
		t.Fatalf("unreadable image should be best-effort: %+v", st)
	}
	verbsAre(t, f, "inspect", "list", "inspect", "list")
}

// TestPodmanWorkloadsImageBytesIsAllocatedNotApparent pins the disk figure to the blocks the
// image occupies. A sparse image's apparent size is its ceiling, so reporting that would
// overstate what the VM costs the host.
func TestPodmanWorkloadsImageBytesIsAllocatedNotApparent(t *testing.T) {
	sparse := pwSparseImage(t)
	fi, err := os.Stat(sparse)
	if err != nil {
		t.Fatal(err)
	}
	if got := allocatedBytes(fi); got >= fi.Size() {
		t.Skipf("filesystem does not sparse-allocate (allocated %d, apparent %d); nothing to pin", got, fi.Size())
	}
	raw := pwInspect(t, "stopped", "", "")
	raw = pwChangeInspect(t, raw, func(obj map[string]any) {
		obj["ImagePath"] = map[string]any{"Path": sparse}
	})
	f := newFake(t, ok(raw))
	st := podmanWorkloadsStatus(pwHost(t, f))
	if st.ImageBytes == fi.Size() {
		t.Fatalf("ImageBytes = apparent size %d; want allocated blocks", st.ImageBytes)
	}
	if st.ImageBytes != allocatedBytes(fi) {
		t.Fatalf("ImageBytes = %d, want allocated %d", st.ImageBytes, allocatedBytes(fi))
	}
}

// TestPodmanWorkloadsPresentInUnrecognizedStateStillSizesDisk pins presence against lifecycle
// state: an inspect that names the VM is Present whatever its State, and its disk is still
// measured, so a VM in a state yolo does not recognize is never reported as absent or zero.
func TestPodmanWorkloadsPresentInUnrecognizedStateStillSizesDisk(t *testing.T) {
	cfg := pwConfig(t, `[]`)
	raw := pwChangeInspect(t, pwInspect(t, "degraded", "", cfg), func(obj map[string]any) {})
	f := newFake(t, ok(raw))
	st := podmanWorkloadsStatus(pwHost(t, f))
	if !st.Present || st.Missing {
		t.Fatalf("a VM the inspect named must be Present and not Missing: %+v", st)
	}
	if st.Err == nil {
		t.Fatalf("an unrecognized state must still be reported as an error: %+v", st)
	}
	if st.ImageBytes != pwAllocated(t, st.ImagePath) || st.ImageBytes == 0 {
		t.Fatalf("disk of a present VM in an unrecognized state not measured: %+v", st)
	}
}
