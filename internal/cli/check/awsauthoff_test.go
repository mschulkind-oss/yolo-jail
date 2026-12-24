package check

// awsauthoff_test.go pins `yolo check` treating an aws-auth off switch the way a launch does
// (docs/reference/config/rulings.md LC-D3): with `[allow.aws-auth] off = true` the loophole does
// not run, so the health section must neither run aws-auth's settings validator nor its self-check.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// argvField is key:argv as a manifest field, JSON-encoded (the argv carries temp paths).
func argvField(t *testing.T, key string, argv []string) string {
	t.Helper()
	b, err := json.Marshal(argv)
	if err != nil {
		t.Fatal(err)
	}
	return `"` + key + `":` + string(b)
}

func TestCheckSkipsAWSAuthValidationWhenOffSwitchIsOn(t *testing.T) {
	bundled := isolatedModuleDir(t) // resets HOME, so the user layer is written after it
	home := canonicalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_USER_LAYER", "")
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("packs = [\"aws-auth\"]\n\n[allow.aws-auth]\noff = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	validated := filepath.Join(home, "validated")
	selfChecked := filepath.Join(home, "selfchecked")
	writeLoopholeManifest(t, bundled, "aws-auth",
		`"name":"aws-auth","description":"d","transport":"none",`+
			argvField(t, "settings_check", touchAndSay(validated, "SETTINGS-VALIDATED"))+","+
			argvField(t, "doctor_cmd", touchAndSay(selfChecked, "SELF-CHECK-RAN")))

	_, out := runCheckLoopholes(t, canonicalTempDir(t))
	for _, sentinel := range []string{validated, selfChecked} {
		if _, err := os.Stat(sentinel); err == nil {
			t.Errorf("aws-auth ran host code (%s) although allow.aws-auth.off = true:\n%s", filepath.Base(sentinel), out)
		}
	}
	if strings.Contains(out, "SETTINGS-VALIDATED") || strings.Contains(out, "SELF-CHECK-RAN") {
		t.Errorf("aws-auth validation output reached the screen although it is switched off:\n%s", out)
	}
}

// The credential-bypass diagnostic is aws-auth's own report: with the off switch on, the launch
// hands over no credentials, so the warning must not show; with the switch off, it must.
func TestCheckAWSBypassWarningFollowsAWSAuthOffSwitch(t *testing.T) {
	const title = "aws with un-narrowed aws-auth: S3 and Cost Explorer mediation can be bypassed"
	for _, tc := range []struct {
		name, off string
		warn      bool
	}{
		{"off switch on hides the warning", "off = true\n", false},
		{"off switch off keeps the warning", "off = false\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			opts := warnChannelFixture(t, &out, `{}`)
			t.Setenv("PATH", t.TempDir())
			t.Setenv("YOLO_USER_LAYER", "")
			userDir := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail")
			body := "packs = [\"aws\", \"aws-auth\"]\n[allow.aws-auth]\nprofile = \"fixture\"\nunnarrowed = true\n" + tc.off
			writeCheckFile(t, filepath.Join(userDir, "config.toml"), body, 0o600)
			if exit := Check(opts); exit != 0 {
				t.Fatalf("fixture check exit = %d:\n%s", exit, out.String())
			}
			got := stripANSI(out.String())
			if has := strings.Contains(got, "[WARN] "+title); has != tc.warn {
				t.Fatalf("bypass warning present = %v, want %v:\n%s", has, tc.warn, got)
			}
		})
	}
}
