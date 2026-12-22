package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestAgyUsageCLI(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		const payload = `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`
		var out, errout bytes.Buffer
		rc := runAgyUsageWith(nil,
			func(string) (string, error) { return "/usr/local/bin/agy", nil },
			func(bin string) ([]byte, []byte, error) {
				if bin != "/usr/local/bin/agy" {
					t.Fatalf("bin = %q", bin)
				}
				return []byte(" " + payload + "\n"), nil, nil
			},
			&out, &errout,
		)
		if rc != 0 || out.String() != payload || errout.Len() != 0 {
			t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errout.String())
		}
	})

	t.Run("missing binary", func(t *testing.T) {
		var out, errout bytes.Buffer
		rc := runAgyUsageWith(nil,
			func(string) (string, error) { return "", errors.New("not found") },
			func(string) ([]byte, []byte, error) {
				t.Fatal("command should not run when agy is missing")
				return nil, nil, nil
			},
			&out, &errout,
		)
		if rc != 1 || out.Len() != 0 || !strings.Contains(errout.String(), "yolo pack add agy") {
			t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errout.String())
		}
	})

	t.Run("command failure", func(t *testing.T) {
		var out, errout bytes.Buffer
		rc := runAgyUsageWith(nil,
			func(string) (string, error) { return "agy", nil },
			func(string) ([]byte, []byte, error) { return nil, []byte("not logged in"), errors.New("exit 1") },
			&out, &errout,
		)
		if rc != 1 || out.Len() != 0 || !strings.Contains(errout.String(), "not logged in") {
			t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errout.String())
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		var out, errout bytes.Buffer
		rc := runAgyUsageWith(nil,
			func(string) (string, error) { return "agy", nil },
			func(string) ([]byte, []byte, error) { return []byte("not json"), nil, nil },
			&out, &errout,
		)
		if rc != 1 || out.Len() != 0 || !strings.Contains(errout.String(), "malformed JSON") {
			t.Fatalf("rc=%d out=%q err=%q", rc, out.String(), errout.String())
		}
	})
}

func TestAgyUsageHelpAndDispatch(t *testing.T) {
	for _, tc := range []struct {
		args []string
		rc   int
	}{{[]string{"--help"}, 0}, {[]string{"unexpected"}, 2}} {
		var out, errout bytes.Buffer
		if got := runAgyUsageWith(tc.args, nil, nil, &out, &errout); got != tc.rc {
			t.Fatalf("args=%v rc=%d, want %d", tc.args, got, tc.rc)
		}
	}
	if rc := runInternal([]string{"agy-usage", "--help"}); rc != 0 {
		t.Fatalf("dispatch --help rc=%d", rc)
	}
}
