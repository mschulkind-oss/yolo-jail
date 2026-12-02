package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestPrintBriefingParameterizedBySetup(t *testing.T) {
	cases := []struct {
		setupName string
		want      []string
		forbid    []string
	}{
		{
			setupName: "podman-self",
			want:      []string{"YOLO — podman-self", "bind-mounted at /workspace", "/home/agent"},
		},
		{
			setupName: "seatbelt-self",
			want:      []string{"YOLO — seatbelt-self", "native OS sandbox", "real host path (no /workspace mount)"},
			forbid:    []string{"YOLO JAIL — AGENT BRIEFING"},
		},
		{
			setupName: "host-self",
			want:      []string{"YOLO — host-self", "NO confinement", "real directory on disk"},
			forbid:    []string{"isolated container"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.setupName, func(t *testing.T) {
			var buf bytes.Buffer
			printBriefingForSetup(&buf, "/ws/yolo-jail.toml", false, setup.MustBuiltIn(tc.setupName))
			got := buf.String()
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("setup %s briefing missing %q:\n%s", tc.setupName, w, got)
				}
			}
			for _, f := range tc.forbid {
				if strings.Contains(got, f) {
					t.Errorf("setup %s briefing should not contain %q:\n%s", tc.setupName, f, got)
				}
			}
		})
	}
}
