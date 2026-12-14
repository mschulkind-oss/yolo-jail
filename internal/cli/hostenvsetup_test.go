package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestHostLaunchResolvesSelectedSetupEnv(t *testing.T) {
	cfg := `{"setups":{"lab":{"confinement":"host","run_as":"self"}},"env":{"set":{"REPAIR16_PUBLIC":"root"},"host":{"set":{"REPAIR16_PUBLIC":"host"}},"container":{"files":["inactive-container.env"]},"for":{"lab":{"set":{"REPAIR16_PUBLIC":"exact"}}}}}`
	rc, env, stderr := hostGateRunIn(t, cfg, nil, []string{"--setup", "lab"}, "bash", nil)
	if rc != 0 || env["REPAIR16_PUBLIC"] != "exact" {
		t.Fatalf("host launch rc=%d value=%q stderr=%s", rc, env["REPAIR16_PUBLIC"], stderr)
	}
	if strings.Contains(stderr, "inactive-container.env") {
		t.Fatalf("read inactive file: %s", stderr)
	}
}

func TestHostEnvUsesHostSetupSelection(t *testing.T) {
	for _, tc := range []struct {
		name, envSetup string
		flags          []string
		session        bool
		want           string
		wantRC         int
	}{
		{name: "default", want: "self"},
		{name: "environment", envSetup: "lab", want: "custom"},
		{name: "in-session-environment", envSetup: "lab", session: true, want: "custom"},
		{name: "explicit-custom", flags: []string{"--setup", "lab"}, want: "custom"},
		{name: "explicit-wins", envSetup: "lab", flags: []string{"--setup=host-self"}, want: "self"},
		{name: "invalid-explicit-host-setup", flags: []string{"--setup", "podman-self"}, wantRC: 2},
		{name: "unknown-environment-follows-host-default", envSetup: "not-defined", want: "self"},
		{name: "unknown-explicit", flags: []string{"--setup", "not-defined"}, wantRC: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hostGateHome(t, `{"setups":{"lab":{"confinement":"host","run_as":"self"}},"env":{"host":{"set":{"REPAIR16_DIAGNOSTIC":"class"}},"container":{"files":["inactive-container.env"]},"for":{"host-self":{"set":{"REPAIR16_DIAGNOSTIC":"self"}},"lab":{"set":{"REPAIR16_DIAGNOSTIC":"custom"}}}}}`, nil)
			t.Setenv("YOLO_SETUP", tc.envSetup)
			if tc.session {
				t.Setenv("YOLO_VERSION", "test")
			}
			var out, errw bytes.Buffer
			args := append([]string{"env", "--agent", "bash", "--format", "json"}, tc.flags...)
			rc := hostMain(args, &out, &errw, false, nil)
			if rc != tc.wantRC {
				t.Fatalf("rc=%d want %d: %s", rc, tc.wantRC, errw.String())
			}
			if rc == 0 {
				v, err := jsonx.Decode([]byte(out.String()))
				if err != nil {
					t.Fatal(err)
				}
				got, _ := v.(*jsonx.OrderedMap).Get("REPAIR16_DIAGNOSTIC")
				if got != tc.want {
					t.Fatalf("host env marker=%v want %s, output=%s", got, tc.want, out.String())
				}
			}
			if strings.Contains(errw.String(), "inactive-container.env") {
				t.Fatalf("read inactive dotenv: %s", errw.String())
			}
			if rc != 0 && out.Len() != 0 {
				t.Fatalf("refused diagnostic printed env: %s", out.String())
			}
		})
	}
}
