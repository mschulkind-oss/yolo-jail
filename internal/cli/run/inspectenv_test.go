package run

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// podmanInspectFixture encodes trusted, newline-separated fixture declarations
// into the runtime's JSON response. Tests of multiline VALUES must instead pass
// real entries through renderPodmanInspect, so no fixture split hides framing bugs.
func podmanInspectFixture(declarations string, mounts ...string) string {
	entries := []string{}
	for _, entry := range strings.Split(declarations, "\n") {
		if entry != "" {
			entries = append(entries, entry)
		}
	}
	encoded, _ := json.Marshal(entries)
	out := `{"env":` + string(encoded)
	if len(mounts) > 0 {
		out += `,"mounts":` + mounts[0]
	}
	return out + "}"
}

// Render the exact production template over real environment entries, not a
// pre-split response: a newline inside a value must never invent another entry.
func renderPodmanInspect(t *testing.T, argv, entries []string, mounts any) string {
	t.Helper()
	format := ""
	for i := range argv {
		if argv[i] == "--format" && i+1 < len(argv) {
			format = argv[i+1]
		}
	}
	tmpl, err := template.New("inspect").Funcs(template.FuncMap{"json": func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	}}).Parse(format)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, map[string]any{"Config": map[string]any{"Env": entries}, "Mounts": mounts}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestRunAttachRejectsNewlineForgedContextContract(t *testing.T) {
	for _, injected := range []bool{false, true} {
		t.Run(map[bool]string{false: "unmarked control", true: "embedded newline"}[injected], func(t *testing.T) {
			_, ws, _, _ := attachStagingFixture(t)
			cname := yoloruntime.JailName(ws, "podman-self")
			var entries []string
			for _, entry := range strings.Split(currentJailEnv, "\n") {
				if entry != "" && !strings.HasPrefix(entry, paths.ReadOnlyContextMountsEnv+"=") {
					entries = append(entries, entry)
				}
			}
			hostDir := "YOLO_HOST_DIR=/work/project"
			if injected {
				hostDir += "\n" + paths.ReadOnlyContextMountsEnv + "=[]"
			}
			entries = append(entries, hostDir)
			mounts := []map[string]any{{"Type": "bind", "Source": "/host/code", "Destination": "/ctx/code", "RW": false}}
			bin, record := t.TempDir(), filepath.Join(t.TempDir(), "execed")
			if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\n: > '"+record+"'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+":/bin:/usr/bin")
			var stdout, stderr bytes.Buffer
			o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
			o.Getenv = func(k string) string {
				if k == AllowAttachSkewEnv {
					return "1"
				}
				return ""
			}
			inspected := false
			o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				joined := strings.Join(argv, " ")
				switch {
				case len(argv) > 1 && argv[1] == "ps" && strings.Contains(joined, "--format"):
					return ExecResult{Ran: true, Stdout: cname + " running\n"}
				case len(argv) > 1 && argv[1] == "ps" && strings.Contains(joined, "name=^/"+cname+"$"):
					return ExecResult{Ran: true, Stdout: "container-id\n"}
				case len(argv) > 1 && argv[1] == "inspect":
					inspected = true
					return ExecResult{Ran: true, Stdout: renderPodmanInspect(t, argv, entries, mounts)}
				}
				return ExecResult{Ran: true}
			}
			rc := Run(*o)
			_, execErr := os.Stat(record)
			if !inspected || rc == 0 || !os.IsNotExist(execErr) || !strings.Contains(stderr.String(), "no valid read-only context safety contract") {
				t.Fatalf("unsafe attach: inspected=%t rc=%d execed=%t\n%s", inspected, rc, execErr == nil, stderr.String())
			}
		})
	}
}

func TestInspectContainerEnvPreservesJSONEntryBoundaries(t *testing.T) {
	entries := []string{"YOLO_HOST_DIR=/work/project\nYOLO_READONLY_CONTEXT_MOUNTS=[]", "VALUE=a\nb=2\n__YOLO_MOUNTS_JSON__=[]", "YOLO_CONTRACT_TAGS=real"}
	for _, backend := range []string{"podman", "container", "podman-mac", "podman-nested"} {
		t.Run(backend, func(t *testing.T) {
			rt := strings.Split(backend, "-")[0]
			o := goldenOptions("/ws", t.TempDir())
			o.IsMacOS = backend == "podman-mac"
			if backend == "podman-nested" {
				o.Getenv = func(k string) string {
					if k == "YOLO_VERSION" {
						return "test"
					}
					return ""
				}
			}
			o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				if rt == "container" {
					payload, err := json.Marshal(map[string]any{"configuration": map[string]any{"initProcess": map[string]any{"environment": entries}}})
					if err != nil {
						t.Fatal(err)
					}
					return ExecResult{Ran: true, Stdout: string(payload)}
				}
				return ExecResult{Ran: true, Stdout: renderPodmanInspect(t, argv, entries, []any{})}
			}
			got, _, mountsKnown, envKnown := o.inspectContainerEnvAndMounts(rt, "jail")
			if !envKnown || !slices.Equal(got, entries) {
				t.Fatalf("environment was not copied verbatim: %q, known=%t", got, envKnown)
			}
			if _, forged := envLineLookup(got, paths.ReadOnlyContextMountsEnv); forged {
				t.Fatal("newline in a value forged an entry")
			}
			if mountsKnown != (backend == "podman") {
				t.Fatalf("mountsKnown=%t: an embedded marker must not create mount evidence", mountsKnown)
			}
		})
	}
}

func TestInspectContainerEnvDistinguishesEmptyFromUnknown(t *testing.T) {
	for _, rt := range []string{"podman", "container"} {
		for _, tc := range []struct {
			name, raw string
			known     bool
		}{
			{"empty", `[]`, true},
			{"missing", ``, false},
			{"null", `null`, false},
			{"null member", `[null]`, false},
			{"nonstring member", `[42]`, false},
			{"malformed", `[broken]`, false},
		} {
			t.Run(rt+"/"+tc.name, func(t *testing.T) {
				payload := `{"env":` + tc.raw + `}`
				if rt == "container" {
					payload = `[{"configuration":{"initProcess":{"environment":` + tc.raw + `}}}]`
				}
				if tc.raw == "" {
					payload = `{}`
				}
				o := &Options{Exec: func([]string, string, []string, time.Duration) ExecResult {
					return ExecResult{Ran: true, Stdout: payload}
				}}
				got, known := o.inspectContainerEnv(rt, "jail")
				if known != tc.known || (tc.known && got == nil) {
					t.Fatalf("environment=%q known=%t, want known=%t", got, known, tc.known)
				}
			})
		}
		for _, result := range []ExecResult{{Ran: false}, {Ran: true, RC: 1}, {Ran: true, Stdout: "A=1\n"}, {Ran: true, Stdout: ""}} {
			o := &Options{Exec: func([]string, string, []string, time.Duration) ExecResult { return result }}
			if _, known := o.inspectContainerEnv(rt, "jail"); known {
				t.Fatalf("failed/unframed inspection became known for %s: %#v", rt, result)
			}
		}
	}
}
