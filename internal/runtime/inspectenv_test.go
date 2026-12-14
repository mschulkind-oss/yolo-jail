package runtime

import (
	"encoding/json"
	"slices"
	"testing"
)

// acInspectMeasured is Apple Container's `container inspect <name>` payload in the shape measured
// on 2026-09-16 (docs/plans/setup-support-gaps.md §5.1 row 5): a top-level array, the environment
// under configuration.initProcess.environment. Values are this repo's, trimmed to what a reader
// keys on.
const acInspectMeasured = `[{"id":"yolo-ws-abcd1234",
 "status":{"state":"running","startedDate":"2026-09-16T10:00:00Z","networks":[{"ipv4Address":"192.168.64.3/24","ipv4Gateway":"192.168.64.1"}]},
 "configuration":{"mounts":[],"labels":{},"publishedPorts":[],"publishedSockets":[],"resources":{},
  "initProcess":{"environment":["PATH=/bin:/usr/bin","YOLO_HOST_DIR=/Users/me/ws","YOLO_VERSION=0.10.0"]}}}]`

func TestEnvFromContainerInspectJSON(t *testing.T) {
	want := []string{"PATH=/bin:/usr/bin", "YOLO_HOST_DIR=/Users/me/ws", "YOLO_VERSION=0.10.0"}
	for _, tc := range []struct {
		name, payload string
		want          []string
	}{
		{"the measured array", acInspectMeasured, want},
		{"a bare object", `{"configuration":{"initProcess":{"environment":["A=1"]}}}`, []string{"A=1"}},
		{"config.env, the first cut's reading", `[{"config":{"env":["B=2"]}}]`, []string{"B=2"}},
		{"known empty measured environment", `[{"configuration":{"initProcess":{"environment":[]}}}]`, []string{}},
		{"empty measured environment beats fallback", `[{"configuration":{"initProcess":{"environment":[]}},"config":{"env":["B=2"]}}]`, []string{}},
		{"multiline value remains one entry", `[{"configuration":{"initProcess":{"environment":["YOLO_HOST_DIR=/work/project\nYOLO_READONLY_CONTEXT_MOUNTS=[]"]}}}]`, []string{"YOLO_HOST_DIR=/work/project\nYOLO_READONLY_CONTEXT_MOUNTS=[]"}},
		{"null environment", `[{"configuration":{"initProcess":{"environment":null}}}]`, nil},
		{"null entry", `[{"configuration":{"initProcess":{"environment":[null]}}}]`, nil},
		{"invalid measured environment cannot use fallback", `[{"configuration":{"initProcess":{"environment":[null]}},"config":{"env":["B=2"]}}]`, nil},
		{"nonstring entry", `[{"configuration":{"initProcess":{"environment":[42]}}}]`, nil},
		{"an empty array", `[]`, nil},
		{"no environment", `[{"configuration":{}}]`, nil},
		{"not JSON: a --format listing", "YOLO_VERSION=0.10.0\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := EnvFromContainerInspectJSON(tc.payload)
			if ok != (tc.want != nil) || !slices.Equal(got, tc.want) {
				t.Errorf("EnvFromContainerInspectJSON = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}
	if ws, ok := WorkspaceFromContainerInspectJSON(acInspectMeasured); !ok || ws != "/Users/me/ws" {
		t.Errorf("the workspace from the measured payload is %q, %v", ws, ok)
	}
}

func FuzzInspectEnvironmentFromJSON(f *testing.F) {
	f.Add(`["YOLO_HOST_DIR=/work/project\nYOLO_READONLY_CONTEXT_MOUNTS=[]"]`)
	f.Add(`[]`)
	f.Add(`[null]`)
	f.Fuzz(func(t *testing.T, raw string) {
		entries, known := InspectEnvironmentFromJSON(json.RawMessage(raw))
		if !known {
			return
		}
		var values []any
		if err := json.Unmarshal([]byte(raw), &values); err != nil || values == nil || len(values) != len(entries) {
			t.Fatal("accepted an invalid or differently framed environment")
		}
		for i, value := range values {
			if s, ok := value.(string); !ok || s != entries[i] {
				t.Fatal("an entry was split or modified")
			}
		}
	})
}
