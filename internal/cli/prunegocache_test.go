package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

// TestPruneGoCacheFlagWiring pins the CLI call site for `--go-cache` and `--go-cache-max`:
// deleting the flag parsing or allowlist entries fails this test.
func TestPruneGoCacheFlagWiring(t *testing.T) {
	// Default: off (OQ-BF11).
	def := pruneOptions([]string{"prune"})
	if def.GoCache || def.GoCacheMaxBytes != 0 {
		t.Fatalf("default pruneOptions = {GoCache:%v, GoCacheMaxBytes:%d}, want off/0",
			def.GoCache, def.GoCacheMaxBytes)
	}

	// --go-cache enables with default ceiling (0 => GoCacheDefaultMaxBytes inside engine).
	optFlag := pruneOptions([]string{"prune", "--go-cache"})
	if !optFlag.GoCache {
		t.Error("`yolo prune --go-cache` did not set GoCache=true")
	}

	// --go-cache-max <size> and --go-cache-max=<size> both enable GoCache and set the byte ceiling.
	for _, tc := range []struct {
		args []string
		want int64
	}{
		{[]string{"prune", "--go-cache-max", "20G"}, 20 << 30},
		{[]string{"prune", "--go-cache-max=20GiB"}, 20 << 30},
		{[]string{"prune", "--go-cache-max", "15GB"}, 15_000_000_000},
		{[]string{"prune", "--apply", "--go-cache-max", "512MiB"}, 512 << 20},
	} {
		var errw bytes.Buffer
		if refuseUnknownFlags("prune", tc.args, pruneKnownFlags, &errw) {
			t.Errorf("refuseUnknownFlags rejected %q: %s", tc.args, errw.String())
		}
		if !validatePruneGoCacheFlag(tc.args, &errw) {
			t.Errorf("validatePruneGoCacheFlag rejected %q: %s", tc.args, errw.String())
		}
		opts := pruneOptions(tc.args)
		if !opts.GoCache {
			t.Errorf("pruneOptions(%q).GoCache = false, want true", tc.args)
		}
		if opts.GoCacheMaxBytes != tc.want {
			t.Errorf("pruneOptions(%q).GoCacheMaxBytes = %d, want %d", tc.args, opts.GoCacheMaxBytes, tc.want)
		}
	}

	// Invalid or missing --go-cache-max is refused before scanning the disk.
	for _, bad := range [][]string{
		{"prune", "--go-cache-max"},
		{"prune", "--go-cache-max="},
		{"prune", "--go-cache-max", "not-a-size"},
		{"prune", "--go-cache-max=-5G"},
	} {
		var errw bytes.Buffer
		if validatePruneGoCacheFlag(bad, &errw) {
			t.Errorf("validatePruneGoCacheFlag accepted invalid %q", bad)
		}
		if !strings.Contains(errw.String(), "--go-cache-max") {
			t.Errorf("refusal for %q should name --go-cache-max; got %q", bad, errw.String())
		}
	}

	// Sanity check default constant.
	if prune.GoCacheDefaultMaxBytes != 20<<30 {
		t.Errorf("GoCacheDefaultMaxBytes = %d, want 20 GiB", prune.GoCacheDefaultMaxBytes)
	}
}
