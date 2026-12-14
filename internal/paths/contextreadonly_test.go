package paths

import "testing"

func TestParseReadOnlyContextMounts(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", "[broken]", `[null]`, `["relative"]`, `["/"]`, `["/ctx/../other"]`, `["/ctx/code/"]`} {
		if _, err := ParseReadOnlyContextMounts(raw); err == nil {
			t.Errorf("accepted invalid contract %q", raw)
		}
	}
	for _, raw := range []string{`[]`, `["/ctx/code", "/custom path"]`} {
		if _, err := ParseReadOnlyContextMounts(raw); err != nil {
			t.Errorf("valid contract %q: %v", raw, err)
		}
	}
}

func FuzzReadOnlyContextMountContract(f *testing.F) {
	f.Add(`["/ctx/code"]`)
	f.Add(`["/ctx/../other"]`)
	f.Fuzz(func(t *testing.T, raw string) {
		roots, err := ParseReadOnlyContextMounts(raw)
		if err == nil && roots == nil {
			t.Fatal("accepted a missing contract")
		}
	})
}
