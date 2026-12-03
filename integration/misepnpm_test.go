package integration

import (
	"slices"
	"strings"
	"testing"
)

// misepnpm_test.go pins, on the IMAGE'S OWN mise, the fact OQ-PD19 rests on:
// the host no longer puts `pnpm` in MISE_DISABLE_TOOLS by default
// (config.MergeMiseDisabledTools, docs/reference/program-delivery/rulings.md OQ-PD19), so a project's
// own mise.toml pnpm pin (under any spelling) is visible to `mise ls --current` in a default
// launch and the fallback pnpm launcher delegates to it.
//
// Nothing is installed. `mise ls --current` lists a declared tool whether or not it is
// present, so the cell reads mise's verdict without a download.

// TestTheImageMiseSeesProjectPnpmPinsByDefault launches a jail declaring no mise pnpm and
// verifies that MISE_DISABLE_TOOLS does not hide pnpm and that `mise ls --current` lists all
// three spellings (`pnpm`, `npm:pnpm`, `aqua:pnpm/pnpm`).
func TestTheImageMiseSeesProjectPnpmPinsByDefault(t *testing.T) {
	requireJail(t)
	dir := writeProject(t, `{}`)

	script := strings.Join([]string{
		`echo "=== DISABLED ==="`,
		`echo "$MISE_DISABLE_TOOLS"`,
		`echo "=== LISTED ==="`,
		`d=$(mktemp -d)`,
		`printf '[tools]\npnpm = "9.12.0"\n"npm:pnpm" = "9.12.0"\n"aqua:pnpm/pnpm" = "9.12.0"\n' > "$d/config.toml"`,
		// The scratch dir is the cwd so no project mise.toml joins the answer.
		`(cd "$d" && MISE_GLOBAL_CONFIG_FILE="$d/config.toml" mise ls --current 2>/dev/null | awk '{print $1}')`,
		`echo "=== END ==="`,
	}, "; ")

	r := runYolo(t, dir, script)
	if r.rc != 0 {
		t.Fatalf("probe script failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}

	disabled := strings.Split(strings.TrimSpace(section(r.stdout, "=== DISABLED ===", "=== LISTED ===")), ",")
	if slices.Contains(disabled, "pnpm") {
		t.Fatalf("a jail declaring no mise pnpm has MISE_DISABLE_TOOLS=%q containing pnpm: "+
			"OQ-PD19 dropped pnpm from defaultMiseDisabledTools", strings.Join(disabled, ","))
	}

	listed := strings.Fields(section(r.stdout, "=== LISTED ===", "=== END ==="))
	for _, key := range []string{"pnpm", "npm:pnpm", "aqua:pnpm/pnpm"} {
		if !slices.Contains(listed, key) {
			t.Errorf("the image's mise hides %q under MISE_DISABLE_TOOLS=%s (listed: %v)",
				key, strings.Join(disabled, ","), listed)
		}
	}
}
