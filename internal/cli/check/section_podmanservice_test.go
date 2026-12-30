package check

import (
	"bytes"
	"errors"
	goruntime "runtime"
	"strings"
	"testing"
)

func TestSectionPodmanService(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("Linux-only podman.socket check")
	}

	runSection := func(t *testing.T, mutate func(*Options), rt string) string {
		t.Helper()
		var out bytes.Buffer
		opts := baseOptions(t, &out)
		opts.Getenv = func(k string) string {
			if k == "XDG_RUNTIME_DIR" {
				return "/run/user/1000"
			}
			return ""
		}
		if mutate != nil {
			mutate(&opts)
		}
		r := newReporter(&out, false)
		opts.sectionPodmanService(r, rt)
		return out.String()
	}

	t.Run("active socket reports PASS", func(t *testing.T) {
		got := runSection(t, func(o *Options) {
			o.ProbePodmanSocket = func(p string) error {
				if p != "/run/user/1000/podman/podman.sock" {
					t.Fatalf("unexpected socket path: %q", p)
				}
				return nil
			}
		}, "podman")
		if !strings.Contains(got, "Podman Service") || !strings.Contains(got, "[PASS]") || !strings.Contains(got, "/run/user/1000/podman/podman.sock") {
			t.Fatalf("unexpected output:\n%s", got)
		}
	})

	t.Run("inactive socket reports WARN with happy-path setup", func(t *testing.T) {
		got := runSection(t, func(o *Options) {
			o.ProbePodmanSocket = func(string) error { return errors.New("connection refused") }
		}, "podman")
		for _, want := range []string{
			"Podman Service",
			"[WARN]",
			"systemctl --user enable --now podman.socket",
			"curl --unix-socket",
			recheckLine,
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in output:\n%s", want, got)
			}
		}
	})

	t.Run("silent when skipped", func(t *testing.T) {
		cases := []struct {
			name   string
			rt     string
			mutate func(*Options)
		}{
			{name: "macOS", rt: "podman", mutate: func(o *Options) { o.IsMacOS = true }},
			{name: "in-jail", rt: "podman", mutate: func(o *Options) {
				o.Getenv = func(k string) string {
					switch k {
					case "XDG_RUNTIME_DIR":
						return "/run/user/1000"
					case "YOLO_VERSION":
						return "0.25.0"
					}
					return ""
				}
			}},
			{name: "non-podman runtime", rt: "docker"},
			{name: "empty XDG_RUNTIME_DIR", rt: "podman", mutate: func(o *Options) {
				o.Getenv = func(string) string { return "" }
			}},
			{name: "CONTAINER_HOST set", rt: "podman", mutate: func(o *Options) {
				o.Getenv = func(k string) string {
					switch k {
					case "XDG_RUNTIME_DIR":
						return "/run/user/1000"
					case "CONTAINER_HOST":
						return "unix:///custom.sock"
					}
					return ""
				}
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := runSection(t, func(o *Options) {
					o.ProbePodmanSocket = func(string) error {
						t.Fatal("ProbePodmanSocket should not be called when skipped")
						return nil
					}
					if tc.mutate != nil {
						tc.mutate(o)
					}
				}, tc.rt)
				if got != "" {
					t.Fatalf("expected silent output, got:\n%s", got)
				}
			})
		}
	})
}
