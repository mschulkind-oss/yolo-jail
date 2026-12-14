package entrypoint

import (
	"errors"
	"strings"
	"testing"
)

func TestContextMountEnforcesThenVerifiesKernelFlags(t *testing.T) {
	const unsafe = "10 1 0:5 / /custom ro - xfs /dev/vda rw\n11 10 0:5 / /custom/child rw - xfs /dev/vda rw\n"
	for _, tc := range []struct {
		name       string
		enforceErr error
		unchanged  bool
		want       string
	}{
		{name: "repaired"},
		{name: "API failure", enforceErr: errors.New("operation not permitted"), want: "operation not permitted"},
		{name: "verification failure", unchanged: true, want: "writable mount"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := []byte(unsafe)
			calls := 0
			reads := 0
			err := enforceReadOnlyContextMounts([]string{"/custom"}, false, func() ([]byte, error) { reads++; return table, nil }, func(root string, mounts []contextKernelMount) error {
				calls++
				if root != "/custom" {
					t.Fatalf("root = %q", root)
				}
				if tc.enforceErr != nil {
					return tc.enforceErr
				}
				if !tc.unchanged {
					table = []byte(strings.ReplaceAll(unsafe, "child rw", "child ro"))
				}
				return nil
			})
			if calls != 1 {
				t.Fatalf("enforcement calls = %d", calls)
			}
			if tc.want == "" {
				if err != nil || reads != 2 {
					t.Fatalf("err=%v reads=%d", err, reads)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
		})
	}
}

func TestContextMountSafeAndLiveRWNeedNoMutation(t *testing.T) {
	table := []byte("10 1 0:5 / /ctx/code ro - xfs /dev/vda rw\n11 1 0:5 / /ctx/rw rw - xfs /dev/vda rw\n")
	if err := enforceReadOnlyContextMounts([]string{"/ctx/removed"}, true, func() ([]byte, error) { return table, nil }, func(string, []contextKernelMount) error { t.Fatal("safe mounts must not be mutated"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestContextMountVerificationReadFailureRefuses(t *testing.T) {
	reads := 0
	err := enforceReadOnlyContextMounts([]string{"/custom"}, false, func() ([]byte, error) {
		reads++
		if reads == 2 {
			return nil, errors.New("kernel table disappeared")
		}
		return []byte("10 1 0:5 / /custom rw - xfs /dev/vda rw\n"), nil
	}, func(string, []contextKernelMount) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "kernel table disappeared") {
		t.Fatalf("error=%v", err)
	}
}
