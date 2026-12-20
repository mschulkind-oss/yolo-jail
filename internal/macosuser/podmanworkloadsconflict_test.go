package macosuser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPodmanWorkloadsStartConflict(t *testing.T) {
	for _, count := range []int{0, 2, -1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f := newFake(t, ok(pwInspect(t, "stopped", `[]`, "")))
			f.start.err = podmanExitError{errors.New("exit status 125: only one VM can be active at a time")}
			h := pwHost(t, f)
			h.runBounded = func(bound time.Duration, _ string, args ...string) ([]byte, error) {
				if bound > 3*time.Second {
					t.Fatalf("unbounded probe: %v", bound)
				}
				switch strings.Join(args, " ") {
				case "machine list --format json":
					return []byte(`[{"Name":"podman-machine-default","Running":true}]`), nil
				case "--connection podman-machine-default ps -q":
					if count < 0 {
						return nil, errors.New("connection unavailable")
					}
					return []byte(strings.Repeat("abc\n", count)), nil
				default:
					t.Fatalf("unexpected probe %v", args)
					return nil, nil
				}
			}
			_, err := ensurePodmanWorkloads(h)
			if err == nil {
				t.Fatal("conflict admitted")
			}
			for _, want := range []string{"only one VM can be active at a time", "podman-machine-default is currently running", "\npodman machine stop podman-machine-default\n", "Then retry the launch."} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q: %v", want, err)
				}
			}
			want := fmt.Sprintf("(%d running containers)", count)
			if count < 0 {
				want = "(running container count unavailable)"
			}
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("missing %q: %v", want, err)
			}
		})
	}
}

func TestPodmanWorkloadsStatusConflict(t *testing.T) {
	for _, state := range []string{"missing", "stopped"} {
		t.Run(state, func(t *testing.T) {
			f := newFake(t, exited())
			if state == "stopped" {
				f.inspects = []fakeResult{ok(pwInspect(t, "stopped", `[]`, ""))}
			}
			f.list = ok(`[{"Name":"podman-machine-default","Starting":true}]`)
			h := pwHost(t, f)
			h.runBounded = func(_ time.Duration, bin string, args ...string) ([]byte, error) {
				if args[0] == "machine" {
					return f.run(bin, args...)
				}
				return nil, errors.New("still starting")
			}
			st := podmanWorkloadsStatus(h)
			if st.Missing != (state == "missing") || st.Conflict == nil || st.Conflict.Name != "podman-machine-default" || st.Conflict.State != "starting" {
				t.Fatalf("bad status: %+v", st)
			}
			noLifecycle(t, f)
		})
	}
}

func TestRunPodmanBoundedPreservesStderr(t *testing.T) {
	bin := filepath.Join(pwTempDir(t), "podman")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'only one VM can be active at a time' >&2\nexit 125\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := runPodmanBounded(time.Second, bin)
	if !isPodmanExitFailure(err) || !strings.Contains(err.Error(), "only one VM can be active at a time") {
		t.Fatalf("stderr lost: %v", err)
	}
}
