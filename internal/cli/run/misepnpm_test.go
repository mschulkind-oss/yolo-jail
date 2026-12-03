package run

// misepnpm_test.go pins the one name two delivery classes contend for: pnpm
// (docs/reference/program-delivery/evergreen-and-updates.md, the "pnpm is a project dependency" note, and the
// OQ-PD12a ruling that "a `mise_tools` pnpm keeps its name").
//
// TWO HALVES DECIDE WHO DELIVERS PNPM, AND THEY LIVE ON OPPOSITE SIDES OF THE CONTAINER.
// The HOST writes MISE_DISABLE_TOOLS into the channel (composeSessionInputs), and mise neither lists,
// installs nor shims a tool named there. The JAIL decides whether to write yolo's lazy
// `pnpm@latest` launcher (entrypoint.GeneratePackageManagerLaunchers), and withholds it for a
// declared mise tool. Each half was right on its own and the pair was wrong: the host hid
// pnpm from mise on every launch while the jail stood its launcher down, so a workspace that
// declared `mise_tools` pnpm got no pnpm at all.
//
// So each cell drives BOTH production call sites, the channel's own values crossing to the jail
// half the way the boot hydrates them, and asserts on the outcome neither half sees
// alone.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// pnpmDoors launches cfg and reports the two halves' answers: the tool keys the channel's
// MISE_DISABLE_TOOLS hides from mise, and whether the jail wrote yolo's pnpm launcher from
// the env that channel carries.
func pnpmDoors(t *testing.T, cfg *jsonx.OrderedMap) (miseHides []string, launcherWritten bool) {
	t.Helper()
	a := assembleWithConfigAssembled(t, cfg)
	jail := assembledJailEnv(t, a.o, a.in, a.argv)
	disabled, ok := jail["MISE_DISABLE_TOOLS"]
	if !ok {
		t.Fatal("the launch hands its jail no MISE_DISABLE_TOOLS")
	}
	miseTools, ok := jail["YOLO_MISE_TOOLS"]
	if !ok {
		t.Fatal("the launch hands its jail no YOLO_MISE_TOOLS")
	}

	home := t.TempDir()
	e := entrypoint.NewEnv(map[string]string{
		"JAIL_HOME":          home,
		"HOME":               home,
		"MISE_DATA_DIR":      filepath.Join(home, "mise"),
		"YOLO_MISE_TOOLS":    miseTools,
		"MISE_DISABLE_TOOLS": disabled,
	})
	// The generator switches this process to tolerant manifest reads, as the boot does.
	t.Cleanup(packload.OverrideSkewTolerance(false))
	// The image's bin dirs are an empty folder, not this machine's /bin and /usr/bin: a host
	// with pnpm installed system-wide would otherwise withhold the launcher for that reason.
	t.Cleanup(entrypoint.OverrideImageProbeBase(t.TempDir()))
	if err := entrypoint.GeneratePackageManagerLaunchers(e); err != nil {
		t.Fatalf("GeneratePackageManagerLaunchers: %v", err)
	}
	_, err := os.Stat(filepath.Join(e.LaunchDir(), "pnpm"))
	return strings.Split(disabled, ","), err == nil
}

// TestADeclaredMisePnpmIsDeliveredByMise pins OQ-PD12a + OQ-PD19: every spelling of a
// declared mise pnpm gets no yolo launcher, and MISE_DISABLE_TOOLS never names pnpm by
// default (OQ-PD19 dropped "pnpm" from defaultMiseDisabledTools).
func TestADeclaredMisePnpmIsDeliveredByMise(t *testing.T) {
	for _, key := range []string{"pnpm", "npm:pnpm", "aqua:pnpm/pnpm"} {
		t.Run(key, func(t *testing.T) {
			tools := jsonx.NewOrderedMap()
			tools.Set(key, "9.12.0")
			cfg := bareConfig()
			cfg.Set("mise_tools", tools)

			hides, launcher := pnpmDoors(t, cfg)
			if launcher {
				t.Errorf("yolo wrote its pnpm@latest launcher over a declared mise_tools %q: "+
					"an agent-class launcher shadowing a project dependency (OQ-PD12a)", key)
			}
			if slices.Contains(hides, key) {
				t.Errorf("the launch hides the declared mise_tools %q from mise "+
					"(MISE_DISABLE_TOOLS=%s) while the jail withholds yolo's launcher for it, "+
					"so the jail has no pnpm at all", key, strings.Join(hides, ","))
			}
			if slices.Contains(hides, "pnpm") {
				t.Errorf("for a declared mise_tools %q, MISE_DISABLE_TOOLS=%s names pnpm; "+
					"OQ-PD19 dropped pnpm from defaultMiseDisabledTools",
					key, strings.Join(hides, ","))
			}
		})
	}
}

// TestAnUndeclaredPnpmLeavesMiseFreeAndWritesFallbackLauncher pins OQ-PD19: with no
// mise_tools pnpm declaration, yolo still writes the fallback pnpm launcher (which delegates
// to mise when mise configures pnpm for $PWD and falls back to lazy npm pnpm@latest
// otherwise), and MISE_DISABLE_TOOLS does not hide pnpm from mise.
func TestAnUndeclaredPnpmLeavesMiseFreeAndWritesFallbackLauncher(t *testing.T) {
	tools := jsonx.NewOrderedMap()
	tools.Set("node", "24")
	cfg := bareConfig()
	cfg.Set("mise_tools", tools)

	hides, launcher := pnpmDoors(t, cfg)
	if !launcher {
		t.Error("no pnpm launcher in a jail that declares no mise pnpm: the fallback launcher " +
			"is how such a jail delegates to a project's mise.toml or falls back to npm")
	}
	if slices.Contains(hides, "pnpm") {
		t.Errorf("MISE_DISABLE_TOOLS=%s still names pnpm by default; OQ-PD19 dropped pnpm "+
			"from defaultMiseDisabledTools so mise sees project mise.toml pins",
			strings.Join(hides, ","))
	}
}
