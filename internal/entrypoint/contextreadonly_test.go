package entrypoint

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestContextMountGatePrecedesEveryBootEffect(t *testing.T) {
	body, err := os.ReadFile("boot.go")
	if err != nil {
		t.Fatal(err)
	}
	main := string(body[strings.Index(string(body), "func Main(args []string) error {"):])
	gate := strings.Index(main, "if err := checkReadOnlyContextMounts(")
	if gate < 0 {
		t.Fatal("Main must refuse unsafe context mounts")
	}
	gateBody, err := os.ReadFile("contextreadonly.go")
	if err != nil {
		t.Fatal(err)
	}
	check := string(gateBody[:strings.Index(string(gateBody), "func verifyReadOnlyContextMounts")])
	for _, call := range []string{"enforceReadOnlyContextMounts(roots, session", "makeContextMountReadOnly", `os.ReadFile("/proc/self/mountinfo")`} {
		if !strings.Contains(check, call) {
			t.Errorf("production gate lost %s", call)
		}
	}
	for _, effect := range []string{"EnvFromOS()", "runBootSteps("} {
		if idx := strings.Index(main, effect); idx < 0 || gate > idx {
			t.Errorf("context mount gate must precede %s", effect)
		}
	}
}

func TestContextMountGateRejectsMissingOrInvalidContract(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux kernel mount table")
	}
	for _, raw := range []string{"", "null", "{}", "[broken]", `["relative"]`} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv(paths.ReadOnlyContextMountsEnv, raw)
			if err := checkReadOnlyContextMounts(false); err == nil {
				t.Fatal("invalid contract did not refuse")
			}
		})
	}
	t.Setenv(paths.ReadOnlyContextMountsEnv, "[]")
	if err := checkReadOnlyContextMounts(false); err != nil {
		t.Fatalf("empty context contract: %v", err)
	}
}

func FuzzReadOnlyContextMountTable(f *testing.F) {
	f.Add("10 1 0:5 / /ctx/code ro - xfs /dev/vda rw\n12 10 0:5 / /ctx/code/child rw - xfs /dev/vda rw\n")
	f.Add("malformed")
	f.Fuzz(func(t *testing.T, table string) {
		if err := verifyReadOnlyContextMounts([]string{"/ctx/code"}, []byte(table), false); err == nil {
			mounts, err := contextMountTable([]byte(table))
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range mounts {
				if (m.dest == "/ctx/code" || strings.HasPrefix(m.dest, "/ctx/code/")) && !m.ro {
					t.Fatal("accepted writable descendant")
				}
			}
		}
	})
}

func TestContextMountSessionChecksCurrentLiveMounts(t *testing.T) {
	const workspace = "10 1 0:5 / /workspace rw - xfs /dev/vda rw\n"
	for _, table := range []string{
		workspace,
		workspace + "11 1 0:5 / /ctx/original rw - xfs /dev/vda rw\n",
		workspace + "11 1 0:5 / /ctx/added ro - xfs /dev/vda rw\n",
	} {
		if err := verifyReadOnlyContextMounts([]string{"/ctx/original"}, []byte(table), true); err != nil {
			t.Fatalf("removed/replaced live context: %v", err)
		}
	}
	unsafe := workspace + "11 1 0:5 / /ctx/added ro - xfs /dev/vda rw\n12 11 0:5 / /ctx/added/child rw - xfs /dev/vda rw\n"
	if err := verifyReadOnlyContextMounts([]string{"/ctx/original"}, []byte(unsafe), true); err == nil {
		t.Fatal("session accepted unsafe newly added context")
	}
	if err := verifyReadOnlyContextMounts([]string{"/custom"}, []byte(workspace), true); err == nil {
		t.Fatal("session lost custom destination contract")
	}
}

func TestReadOnlyContextRejectsWritableInheritedMounts(t *testing.T) {
	const parent = "10 1 0:5 / /ctx/code ro,relatime - xfs /dev/vda rw\n"
	const workspace = "11 1 0:5 /ws /workspace rw,relatime - xfs /dev/vda rw\n"
	for _, tc := range []struct {
		name, table string
		roots       []string
		want        string
	}{
		{"reported child", parent + workspace + "12 10 0:5 /tillr /ctx/code/tillr/.yolo rw,relatime - xfs /dev/vda rw\n", []string{"/ctx/code"}, "/ctx/code/tillr/.yolo"},
		{"deep child", parent + "12 10 0:5 / /ctx/code/a/b/c rw - xfs /dev/vda rw\n", []string{"/ctx/code"}, "/ctx/code/a/b/c"},
		{"read only child and writable workspace", parent + workspace + "12 10 0:5 /tillr /ctx/code/tillr/.yolo ro - xfs /dev/vda rw\n", []string{"/ctx/code"}, ""},
		{"writable sibling", parent + "12 1 0:5 / /ctx/code-other rw - xfs /dev/vda rw\n", []string{"/ctx/code"}, ""},
		{"escaped child", "10 1 0:5 / /ctx/my\\040code ro - xfs /dev/vda rw\n12 10 0:5 / /ctx/my\\040code/a\\134b rw - xfs /dev/vda rw\n", []string{"/ctx/my code"}, "/ctx/my code/a\\b"},
		{"missing root", workspace, []string{"/ctx/code"}, "/ctx/code"},
		{"writable root", strings.ReplaceAll(parent, " ro,", " rw,"), []string{"/ctx/code"}, "/ctx/code"},
		{"custom destination", "10 1 0:5 / /other/context ro - xfs /dev/vda rw\n12 10 0:5 / /other/context/child rw - xfs /dev/vda rw\n", []string{"/other/context"}, "/other/context/child"},
		{"malformed table", "not mountinfo\n", []string{"/ctx/code"}, "mount table"},
		{"empty table", "", []string{"/ctx/code"}, "mount table"},
		{"invalid root", parent, []string{"relative"}, "absolute"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyReadOnlyContextMounts(tc.roots, []byte(tc.table), false)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || (!strings.Contains(err.Error(), tc.want) && !strings.Contains(err.Error(), strconv.Quote(tc.want))) {
				t.Fatalf("error = %v, want refusal naming %q", err, tc.want)
			}
		})
	}
}
