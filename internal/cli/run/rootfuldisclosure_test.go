package run

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func rootfulFacts(t *testing.T, js string) *podmanFacts {
	t.Helper()
	f := &podmanFacts{json: js}
	if js != "" {
		if err := json.Unmarshal([]byte(js), &f.info); err != nil {
			t.Fatal(err)
		}
		f.parsed = true
	}
	return f
}

// CMS-D3: the launch line and the briefing entry, through the production launch path.
func TestRootfulPodmanLaunchDisclosureAndBriefing(t *testing.T) {
	cases := []struct {
		name   string
		facts  string
		nested bool
		want   bool
	}{
		{"rootful", `{"host":{"security":{"rootless":false}}}`, false, true},
		{"rootless", `{"host":{"security":{"rootless":true}}}`, false, false},
		{"nested", `{"host":{"security":{"rootless":false}}}`, true, false},
		{"unparsed", "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var elems string
			rwMountHome(t, func(src string) string { elems = `[]`; return elems })
			o := goldenOptions("/ws", os.Getenv("HOME"))
			o.podmanFacts = rootfulFacts(t, tc.facts)
			if tc.nested {
				o.PathExists = func(p string) bool { return p == "/run/.containerenv" }
			}
			_, stream := assembleUserMounts(t, o, "podman", mergedMounts(t, elems))
			n := strings.Count(stream, "Podman is rootful on this host")
			if tc.want && n != 1 || !tc.want && n != 0 {
				t.Errorf("launch line count = %d, want present=%v:\n%s", n, tc.want, stream)
			}

			home := t.TempDir()
			t.Setenv("HOME", home)
			emptyLoopholeDirs(t)
			ob := appliedOptions(t, t.TempDir(), home, false)
			ob.podmanFacts = o.podmanFacts
			ob.PathExists = o.PathExists
			brief := appliedBriefing(t, ob, "podman", appliedTestConfig())
			if got := strings.Contains(brief, "Podman is rootful on this host"); got != tc.want {
				t.Errorf("briefing entry present=%v, want %v:\n%s", got, tc.want, brief)
			}
		})
	}
}
