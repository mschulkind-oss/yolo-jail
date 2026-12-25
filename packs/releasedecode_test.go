package packs_test

// releasedecode_test.go decodes the packs this tree SHIPS with the LAST RELEASE's in-jail
// reader, exactly as a jail that release launched would read them at boot, and fails on any
// break it does not already know about.
//
// WHY. A running jail keeps the binaries it launched with, and its boot reads whatever pack
// tree it is handed: packdecl.DecodeTolerant under packload.TolerateSkew, and then
// LoadJailPacks treats ANY problem LoadDir reports as fatal (internal/entrypoint/packsurfaces.go).
// Its surface render goes on to decode each pack's config surfaces strictly and to collect the
// whole set's config-overlays, and a problem in either stops the boot too (genStep, then
// genFailuresError). So the probe runs all three passes, the way that boot does.
// Tolerance covers an unknown kind or field. It does not cover a known field whose TYPE grew —
// claude's `api_key_env_name` became a list (providers.md, OQ-CN1) — or a new
// value in a closed set, such as a hook name. Either one stops an older jail's boot. So a manifest
// change the current tree reads happily can still stop every jail an older yolo launched from
// booting, the moment that jail is handed the new tree
// (docs/reference/attach-skew.md, "Pack-contract skew, and the release-decode check"). This test is the
// place such a change is noticed: it compiles the last release's reader from git and runs it
// over the embed a binary built from this tree carries.
//
// A KNOWN BREAK IS LISTED WITH ITS GUARD: what keeps an old jail from ever reading the new
// manifest. An unlisted break fails. So does a listed one that no longer breaks, since its guard
// line is then describing nothing. Entries are keyed by release, so the next release tag
// retires them without an edit: they become inert and are logged as removable. A break listed
// under release R says readers up to and including R lack the kind, so it applies to every
// baseline <= R: a clone whose newest local tag lags the tree (say v0.19.0 while the table
// names v0.20.0) still excuses it, while an entry under an OLDER release never excuses a newer
// baseline. Only an entry for the baseline itself must still occur.
//
// A BREAK THAT STOPS THE DECODE CARRIES A REPAIR. The old reader returns at the first
// encoding/json refusal (a field whose type grew, a surface field it does not know), so every
// other line of that document goes unread, and an allowlist entry for the one break it reports
// would stand in for everything behind it. So an entry for such a break says how to put the field
// back in the shape the release reads, and the probe runs again over a copy repaired that way,
// until no decode stops: the rest of the manifest is checked like any other.
//
// WHERE IT RUNS. In the short suite, so `just check-ci` and CI's check-go job both run it;
// both CI checkouts fetch full history and tags (fetch-depth: 0). Outside CI, a clone without
// tags or git skips it, saying so. Under GitHub Actions a missing tag is a failure, because a
// silent skip there would retire the check with every run green.

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/json5"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport/releasebaseline"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
	"github.com/mschulkind-oss/yolo-jail/packs"
)

// Release readers are immutable and shared; the pack trees they read stay per-test.
var releaseReaderProbes = struct {
	sync.Mutex
	binaries map[string]string
	dirs     []string
}{binaries: make(map[string]string)}

func TestMain(m *testing.M) {
	// The probe directories are made under TMPDIR, so a helper child of this binary that
	// leaves one behind would leak into the machine's /tmp. Isolate gives the binary a private
	// TMPDIR that its children inherit and that is removed on exit.
	releaseTmp := testtmp.Isolate()
	code := func() (code int) {
		// A per-test cleanup would remove a probe before later tests can reuse it.
		// Remove every process-wide directory before os.Exit, including failed builds.
		defer func() {
			for _, dir := range releaseReaderProbes.dirs {
				if err := os.RemoveAll(dir); err != nil {
					fmt.Fprintf(os.Stderr, "remove release reader probe: %v\n", err)
					code = 1
				}
			}
		}()
		return m.Run()
	}()
	os.Exit(releaseTmp(code))
}

// TestThisPackageIsolatesTMPDIR fails if TestMain stops calling testtmp.Isolate, which would
// put the release reader probes of a helper child back in the machine's TMPDIR.
func TestThisPackageIsolatesTMPDIR(t *testing.T) { testtmp.RequireIsolated(t) }

// knownReleaseBreak is one problem the last release's reader reports for a pack this tree
// ships, and why shipping it is safe anyway.
type knownReleaseBreak struct {
	// release is the tag whose reader reports it. An entry for any other release is inert.
	release string
	// pack is the shipped pack's directory name, which is the name an old jail's boot gives it.
	pack string
	// problem is a substring of the reader's problem line: stable across index shifts
	// (contributes[11] moves when an entry is added above it), specific enough to name one
	// break.
	problem string
	// guard says what keeps a jail that release launched from ever reading this manifest.
	guard string
	// pinnedBy names the test that fails if the guard stops holding, when one exists. It is
	// checked to exist, so a pin cannot be cited and then renamed away.
	pinnedBy string
	// repair rewrites the pack's decoded manifest into the shape the release reads, for a break
	// that stops the release's reader from decoding the rest (stopsDecode). Required for such a
	// break: without it the rest of the pack goes unchecked.
	repair func(manifest any) any
}

// stopsDecode reports whether the old reader's problem prevents it from reading the rest of the
// manifest: encoding/json refusals, or the v0.16.1 TOML reader misclassifying the new root
// mcp_remote_transports list as a contribution group. Nothing behind either refusal was read.
var stopsDecode = regexp.MustCompile(`json: (cannot unmarshal|unknown field)|\(mcp_remote_transports\[\d+\]\): contribution entry must be a table`).MatchString

// firstOfList is a repair: every value of key that is a list becomes the list's first element,
// the one-value shape a release that declared the field a string reads.
func firstOfList(key string) func(any) any {
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				if l, ok := e.([]any); ok && k == key && len(l) > 0 {
					x[k] = l[0]
					continue
				}
				x[k] = walk(e)
			}
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
		}
		return v
	}
	return walk
}

func dropContributionKind(kind string) func(any) any {
	return func(v any) any {
		manifest, ok := v.(map[string]any)
		if !ok {
			return v
		}
		contributions, ok := manifest["contributes"].([]any)
		if !ok {
			return v
		}
		kept := make([]any, 0, len(contributions))
		for _, raw := range contributions {
			contribution, ok := raw.(map[string]any)
			if ok && contribution["kind"] == kind {
				continue
			}
			kept = append(kept, raw)
		}
		manifest["contributes"] = kept
		return manifest
	}
}

// dropKey is a repair: every object member named key is removed, the shape of a release that
// never had the field. For a surface field that release's strict decoder refuses by name.
func dropKey(key string) func(any) any {
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			delete(x, key)
			for k, e := range x {
				x[k] = walk(e)
			}
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
		}
		return v
	}
	return walk
}

// guardNoRestageOnAttach is the guard for every pack-contract break an old jail could meet:
// OQ-PK2's per-launch pack trees (docs/reference/pack-system.md#oq-pk2), built. Every launch
// stages a tree of its own and an attach writes into none, so a jail keeps the tree it booted
// with; a jail launched before the change binds the one shared tree every launch used to
// re-stage, and nothing writes that tree any more (internal/cli/run/packtree.go). Nor does an
// attach compose from this tree's packs in that jail's place: where this build cannot read the
// jail's tree it takes the attach-skew disposition instead.
// pinAttachLeavesAnOlderJailsTree pins exactly that case, on the last release's real packs, the
// case a jail a release launched is in; TestAnAttachWritesNothingIntoTheRunningJailsPackTree pins
// the first half for a jail this tree launched.
const guardNoRestageOnAttach = "an attach never re-stages (one immutable pack tree per launch, " +
	"pack-system.md OQ-PK2), so a jail an older yolo launched never reads this tree's packs; " +
	"only a fresh launch does, and a fresh launch mounts this tree's binaries"

// pinAttachLeavesAnOlderJailsTree is the test that fails if the guard stops holding: an attach by
// this tree to a jail the last release launched, its shared tree holding that release's own
// packs, must leave that tree byte-identical and never compose from this tree's packs instead.
const pinAttachLeavesAnOlderJailsTree = "TestAnAttachToAJailTheLastReleaseLaunchedNeverRidesAlong"

// knownReleaseBreaks is the allowlist. Measured against v0.10.0 on 2026-09-26: claude's bedrock
// provider declares api_key_env_name as a list where v0.10.0's packdecl declares a string, and pi
// declares two hooks v0.10.0 does not know.
var knownReleaseBreaks = []knownReleaseBreak{
	// Measured against v0.20.1 on 2026-12-02: the eight shipped agent packs migrated to
	// pack-scope `agent`, `[[exposes]]` slots, and `to` slot addressing (SC-D4,
	// docs/reference/pack-system.md#SC-D4). v0.20.1's reader does not know top-level `agent`,
	// `[[exposes]]`, or `to` (skipping them), and its older `instructions`/surface/autonomy
	// decoders require per-entry `agent`. An old jail keeps its staged pack tree on attach, and
	// a fresh launch mounts this tree's binaries.
	{release: "v0.20.1", pack: "agy", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "agy", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "agy", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "agy", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	{release: "v0.20.1", pack: "claude", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "claude", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "claude", problem: `unknown field "to"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("to")},
	{release: "v0.20.1", pack: "claude", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "claude", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	{release: "v0.20.1", pack: "codex", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "codex", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "codex", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "codex", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	{release: "v0.20.1", pack: "copilot", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "copilot", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "copilot", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "copilot", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	{release: "v0.20.1", pack: "muse-code", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "muse-code", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "muse-code", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "muse-code", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	{release: "v0.20.1", pack: "omp", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "omp", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "omp", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "omp", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	{release: "v0.20.1", pack: "opencode", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "opencode", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "opencode", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "opencode", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	{release: "v0.20.1", pack: "pi", problem: `unknown field "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("agent")},
	{release: "v0.20.1", pack: "pi", problem: `unknown kind "exposes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("exposes")},
	{release: "v0.20.1", pack: "pi", problem: `unknown field "to"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("to")},
	{release: "v0.20.1", pack: "pi", problem: `needs "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "pi", problem: `missing "agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},

	// Measured against v0.20.1 on 2026-11-26: omp's program declares `herdr_agent`, the name herdr
	// knows it by. v0.20.1's strict program decoder skips a program carrying a field it does not
	// know, so an older jail handed this tree would lose oh-omp. An old jail keeps its staged tree
	// on attach, and a fresh launch uses this tree's binaries, which read the key.
	{release: "v0.20.1", pack: "omp", problem: `unknown field "herdr_agent"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("herdr_agent")},
	// Measured against v0.20.1 on 2026-12-02: claude, codex, and pi declare `resume_args` on their
	// program contribution for host-built herdr resume commands (HR-D11). v0.20.1's strict program
	// decoder skips a program carrying a field it does not know; an old jail keeps its staged tree
	// on attach, and a fresh launch uses this tree's binaries, which read the key.
	{release: "v0.20.1", pack: "claude", problem: `unknown field "resume_args"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("resume_args")},
	{release: "v0.20.1", pack: "codex", problem: `unknown field "resume_args"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("resume_args")},
	{release: "v0.20.1", pack: "pi", problem: `unknown field "resume_args"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("resume_args")},
	// Measured against v0.20.1 on 2026-12-02/03: herdr declares `when_pack` (G3), `provenance`
	// (G4), `host_only` (G6), `remove_matching` (G2), and `jail_only` on `config-list`
	// (docs/reference/herdr-agent-integration.md). v0.20.1 did not ship the `herdr` pack and its
	// decoder skips contributions with unknown fields; an old jail keeps its staged tree on
	// attach, and a fresh launch uses this tree's binaries.
	{release: "v0.20.1", pack: "herdr", problem: `unknown field "provenance"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("provenance")},
	{release: "v0.20.1", pack: "herdr", problem: `unknown field "when_pack"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("when_pack")},
	{release: "v0.20.1", pack: "herdr", problem: `unknown field "host_only"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("host_only")},
	{release: "v0.20.1", pack: "herdr", problem: `unknown field "remove_matching"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("remove_matching")},
	{release: "v0.20.1", pack: "herdr", problem: `kind "config-list" does not take "jail_only"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("jail_only")},
	{release: "v0.20.1", pack: "herdr", problem: `kind "config-list" needs "add" or "remove"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("config-list")},
	// Measured against v0.20.1 on 2026-11-26: claude declares the pack-wide `update_probes`, the host a
	// failed `claude install` is probed at (internal/packdecl/updateprobe.go). Top-level, so v0.20.1 ignores
	// it and keeps Claude's program; an old jail handed the tree probes the installer's URL, as it did before
	// the key. An old jail keeps its staged tree on attach, and a fresh launch uses this tree's binaries.
	{release: "v0.20.1", pack: "claude", problem: `unknown field "update_probes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("update_probes")},
	// Measured against v0.20.1 on 2026-12-02: pi declares `host_view` on its
	// `shared_credentials` hook (docs/reference/agent-credentials.md, ULS-D1) and
	// `[[directory]]` entries for its agent directory map (docs/reference/agent-directory-map.md
	// AM-D29). v0.20.1's reader skips the hook with an unknown field and skips the unknown
	// `directory` kind; an old jail keeps its staged tree on attach, and a fresh launch uses
	// this tree's binaries.
	{release: "v0.20.1", pack: "pi", problem: `unknown field "host_view"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("host_view")},
	{release: "v0.20.1", pack: "pi", problem: `unknown kind "directory"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("directory")},
	// Measured against v0.20.1 on 2026-12-02: bedrock declares the `agentcore-web-search`
	// `[[mcp]]` preset with `platform = "aws-bedrock"` and `config.env_vars`
	// (docs/reference/mcp-configuration.md BWS-D1..BWS-D3), both unknown to v0.20.1's validator.
	// An old jail keeps its staged tree on attach, and a fresh launch uses this tree's binaries.
	{release: "v0.20.1", pack: "bedrock", problem: `[[mcp]] does not take "platform"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.20.1", pack: "bedrock", problem: `"config" has "env_vars"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	// Measured against v0.20.1 on 2026-12-02: pi declares the pack-wide `advisory_min_versions`,
	// read only by host-side `yolo check` (docs/reference/mcp-configuration.md MC-D1). Top-level,
	// so v0.20.1 ignores it and keeps pi's program intact; an old jail keeps its staged tree on
	// attach, and a fresh launch uses this tree's binaries.
	{release: "v0.20.1", pack: "pi", problem: `unknown field "advisory_min_versions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("advisory_min_versions")},
	// Measured against v0.20.1: claude, copilot, and pi declare the pack-wide
	// `workspace_mcp_sources` (docs/design/workspace-mcp-sources.md WM-D1), read only by host-side
	// launch preparation. An old jail keeps its staged tree on attach, and a fresh launch uses
	// this tree's binaries.
	{release: "v0.21.0", pack: "claude", problem: `unknown kind "workspace-mcp-sources"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("workspace_mcp_sources")},
	{release: "v0.21.0", pack: "copilot", problem: `unknown kind "workspace-mcp-sources"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("workspace_mcp_sources")},
	{release: "v0.21.0", pack: "pi", problem: `unknown kind "workspace-mcp-sources"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("workspace_mcp_sources")},
	// Measured against v0.24.0 on 2026-12-25: claude declares the pack-wide `worktree_roots`
	// (docs/design/pack-worktree-visibility-and-pruning.md PW-D1), read only by `yolo stores`.
	// v0.24.0's grouped-kind TOML reader takes the array-valued root key for a contribution kind
	// and skips it as unknown; the claude program itself is kept. An old jail keeps its staged
	// tree on attach, and a fresh launch uses this tree's binaries.
	{release: "v0.24.0", pack: "claude", problem: `does not know the kind "worktree-roots"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("worktree_roots")},
	// Measured against v0.20.0 on 2026-11-24: pi, copilot and omp declare the pack-wide
	// `per_setup_state` carve-outs (docs/design/unified-workspace-home.md §6.3). The older
	// grouped-kind TOML reader takes any array-valued root key for a contribution kind and skips
	// it as unknown, so an old jail handed the tree shares and composes nothing, which is what it
	// did before the key. An old jail keeps its staged tree on attach, and a fresh launch uses
	// this tree's binaries.
	{release: "v0.20.0", pack: "pi", problem: `unknown kind "per-setup-state"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("per_setup_state")},
	{release: "v0.20.0", pack: "copilot", problem: `unknown kind "per-setup-state"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("per_setup_state")},
	{release: "v0.20.0", pack: "omp", problem: `unknown kind "per-setup-state"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("per_setup_state")},
	// Measured against v0.19.0 on 2026-11-24: every agent pack declares which repository
	// instruction files its agent reads (docs/reference/workspace-instruction-files.md, IF-D7), a
	// kind v0.19.0 skips. Skipping it only leaves repo_instructions unrendered in an older jail,
	// which keeps its staged tree on attach; a fresh launch uses this tree's binaries.
	{release: "v0.19.0", pack: "claude", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},
	{release: "v0.19.0", pack: "codex", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},
	{release: "v0.19.0", pack: "copilot", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},
	{release: "v0.19.0", pack: "opencode", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},
	{release: "v0.19.0", pack: "agy", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},
	{release: "v0.19.0", pack: "muse-code", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},
	{release: "v0.19.0", pack: "omp", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},
	{release: "v0.19.0", pack: "pi", problem: `unknown kind "instructions"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("instructions")},

	// Measured against v0.18.0: these are harmless unknown metadata/kind skips,
	// not fatal list-shape exceptions. The real reader retains Claude's program.
	{release: "v0.18.0", pack: "claude", problem: `unknown field "native_sign_in"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("native_sign_in")},
	{release: "v0.18.0", pack: "claude", problem: `unknown field "mcp_header_form"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("mcp_header_form")},
	{release: "v0.18.0", pack: "claude", problem: `unknown field "mcp_sign_in_paste"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("mcp_sign_in_paste")},
	{release: "v0.18.0", pack: "pi", problem: `unknown field "mcp_header_form"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("mcp_header_form")},

	{release: "v0.10.0", pack: "claude", problem: "api_key_env_name",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: firstOfList("api_key_env_name")},
	{release: "v0.10.0", pack: "pi", problem: `unknown hook "shared_directory"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	{release: "v0.10.0", pack: "pi", problem: `unknown hook "unshare_directory"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	// Measured against v0.11.0 on 2026-09-28: pi's surfaces carry the three surface fields of
	// the maintainer's two MCP rulings (docs/reference/agent-directory-map.md AM-R1, AM-R2), which
	// v0.11.0's strict surface decoder refuses by name, one per decode.
	{release: "v0.11.0", pack: "pi", problem: `unknown field "retireIfMatchesRender"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("retireIfMatchesRender")},
	{release: "v0.11.0", pack: "pi", problem: `unknown field "notAtHost"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("notAtHost")},
	{release: "v0.11.0", pack: "pi", problem: `unknown field "whenListed"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("whenListed")},
	// Measured against v0.11.0 on 2026-09-30: codex's model-list surface, the list its launcher
	// writes codex's model menu from (docs/design/model-lists-and-pickers.md MM-D22), carries
	// notAtHost, which v0.11.0's strict surface decoder refuses by name, as it does pi's.
	{release: "v0.11.0", pack: "codex", problem: `unknown field "notAtHost"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("notAtHost")},
	// Measured against v0.15.1 on 2026-10-23: chrome-devtools declares the boot_check hook
	// (docs/reference/mcp-configuration.md OQ-MP9, MP-D11), which v0.15.1's hook set lacks, as pi's
	// two hooks were unknown to v0.10.0.
	{release: "v0.15.1", pack: "chrome-devtools", problem: `unknown hook "boot_check"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	// Measured against v0.15.1: Claude's program now declares `sandbox_tmpdir_env`, which that
	// reader does not know. Its fresh program loses only this native temp adaptation; an existing
	// v0.15.1 jail keeps its own staged pack tree because attach never re-stages it.
	{release: "v0.15.1", pack: "claude", problem: `unknown field "sandbox_tmpdir_env"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("sandbox_tmpdir_env")},
	// Measured against v0.15.1 on 2026-10-23: guardrails' two `requires` entries became
	// `program` with no recipe (docs/reference/provisioner-sets.md OQ-PS11, ruled with no
	// transition), which v0.15.1's reader refuses as a program missing its "via". It is a
	// validation problem, not an encoding/json refusal, so the rest of the manifest is read.
	{release: "v0.15.1", pack: "guardrails", problem: `program needs "via"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	// Measured against v0.15.1 on 2026-10-29: the provider packs of
	// docs/reference/providers.md declare `formerly` (PE-D7, the renamed packs' old names)
	// and `pinned_endpoint` on their provider (PE-D4), which that reader does not know. It skips
	// the field (`formerly`, pack-wide) or the provider contribution; neither stops the decode.
	// The repair drops the field, so the rest is decoded. Those pack directories did not exist under
	// these names in v0.15.1, so none of its jails
	// staged them, and a fresh launch mounts this tree's binaries.
	{release: "v0.15.1", pack: "codex-auth", problem: `unknown field "formerly"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("formerly")},
	{release: "v0.15.1", pack: "copilot-auth", problem: `unknown field "formerly"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("formerly")},
	{release: "v0.15.1", pack: "codex-auth", problem: `unknown field "pinned_endpoint"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("pinned_endpoint")},
	{release: "v0.15.1", pack: "copilot-auth", problem: `unknown field "pinned_endpoint"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("pinned_endpoint")},
	{release: "v0.15.1", pack: "claude-auth", problem: `unknown field "pinned_endpoint"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("pinned_endpoint")},
	// Measured against v0.15.1 on 2026-11-02: cgroup-delegate declares `selected_by_default`
	// (docs/reference/loophole-grants.md PD-13), a pack-wide field that reader skips
	// without failing its boot. The field is read on the host, by config.LoadPacks, and never by
	// a jail's boot, so an old jail handed the tree loses nothing.
	{release: "v0.15.1", pack: "cgroup-delegate", problem: `unknown field "selected_by_default"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("selected_by_default")},
	// Measured against v0.16.1 on 2026-11-04: the older grouped-kind TOML reader tolerates
	// the new host-only declaration by skipping its unknown kind. An old jail keeps its staged
	// pack tree on attach, and a fresh launch uses this tree's binaries.
	{release: "v0.16.1", pack: "codex", problem: `unknown kind "mcp-auth"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropContributionKind("mcp-auth")},
	// Measured against v0.16.1 on 2026-11-04: the older grouped-kind TOML reader treats the
	// new pack-wide transport list as a contribution array and refuses each string child. A
	// running older jail keeps its staged pack tree on attach and never reads this manifest.
	{release: "v0.16.1", pack: "claude", problem: "mcp_remote_transports",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("mcp_remote_transports")},
	{release: "v0.16.1", pack: "codex", problem: "mcp_remote_transports",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("mcp_remote_transports")},
	{release: "v0.16.1", pack: "opencode", problem: "mcp_remote_transports",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("mcp_remote_transports")},
	// Measured against v0.16.0 on 2026-11-03: copilot declares `host_keychain_env`
	// (docs/design/keychain-from-a-jail.md OQ-KC5), a pack-wide field that reader skips without
	// failing its boot. It is read on the host, by a macos-user launch, and never by a jail's
	// boot, so an old jail handed the tree loses nothing.
	{release: "v0.16.0", pack: "copilot", problem: `unknown field "host_keychain_env"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("host_keychain_env")},
	// Measured against v0.17.0 on 2026-11-06: the provider packs write every provider keyed,
	// `[providers.<id>]` (docs/reference/config/rulings.md#RC-D69). That reader reads a keyed
	// table's `models` as model rows, so a pack still listing its models as the legacy flat map
	// stops its decode; it does not know a variant's `name` (bedrock-bridge, now a variant of
	// bedrock), so it skips the bedrock provider; and it does not know `formerly.providers`. The
	// repairs' own pack.json conversion writes each provider back as the legacy contribution that
	// reader reads; copilot-auth's also drops the former provider name.
	{release: "v0.17.0", pack: "cerebras", problem: "cannot unmarshal string into Go value of type packdecl.ProviderModel",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: asLegacyJSON},
	{release: "v0.17.0", pack: "codex-auth", problem: "cannot unmarshal string into Go value of type packdecl.ProviderModel",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: asLegacyJSON},
	{release: "v0.17.0", pack: "llamacpp", problem: "cannot unmarshal string into Go value of type packdecl.ProviderModel",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: asLegacyJSON},
	{release: "v0.17.0", pack: "zai", problem: "cannot unmarshal string into Go value of type packdecl.ProviderModel",
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: asLegacyJSON},
	{release: "v0.17.0", pack: "bedrock", problem: `unknown provider model field "variants.bridge.name"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: asLegacyJSON},
	{release: "v0.17.0", pack: "copilot-auth", problem: `"formerly" is read without its unknown field "providers"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: dropKey("providers")},
	// Measured against v0.17.0 on 2026-11-07: muse-code's autonomy launch rows declare
	// `subcommands` (packdecl.AutonomyLaunch.Subcommands), which that reader keeps the autonomy
	// contribution without. An old jail handed the tree prefixes `--yolo` to every `muse`
	// invocation, subcommands included — the prefix behavior this field exists to end, and the
	// one every release before it already had.
	{release: "v0.17.0", pack: "muse-code", problem: `unknown field "subcommands"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: dropKey("subcommands")},
	// Measured against v0.17.0 on 2026-11-08: guardrails' mv and rm entries declare `guard`
	// (packdecl.Contribution.Guard), which that reader keeps each blocked-tool contribution
	// without, so an old jail handed the tree would block mv and rm outright. The guard below is
	// what keeps one from ever being handed it.
	{release: "v0.17.0", pack: "guardrails", problem: `contribution "mv" without its unknown field "guard"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: dropKey("guard")},
	{release: "v0.17.0", pack: "guardrails", problem: `contribution "rm" without its unknown field "guard"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree, repair: dropKey("guard")},
	// Measured against v0.17.0 (PR #71): Pi's confinement-only clipboard env uses
	// jail_only, so that reader skips the contribution. An attach never replaces an
	// older jail's pack tree; a fresh launch pairs the new tree with the new binaries.
	{release: "v0.17.0", pack: "pi", problem: `unknown field "jail_only"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("jail_only")},
	// Measured against v0.17.1 on 2026-11-10: bedrock-key declares `inherits = "bedrock"`
	// (docs/reference/providers.md#a-provider-may-inherit-anothers-settings) in place of its own platform and region block, and that
	// reader skips the bedrock-key provider contribution for the unknown field. An old jail keeps
	// its staged pack tree on attach, and a fresh launch pairs the new tree with the new binaries.
	{release: "v0.17.1", pack: "bedrock", problem: `unknown field "inherits"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("inherits")},
	// Measured against v0.17.1: guardrails' git entry declares `guard` (packdecl.Contribution.Guard),
	// which that reader's guard set (mv and rm only) refuses as a problem line. It is not a skipped
	// field: the reader keeps the rest of the manifest, so no repair is needed. An old jail keeps its
	// staged pack tree on attach, and a fresh launch pairs the new tree with the new binaries.
	{release: "v0.17.1", pack: "guardrails", problem: `knows those of mv and rm only, not "git"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree},
	// Measured against v0.17.1 on 2026-11-13: the git and github packs declare `describes` on
	// their `skills` contribution (docs/reference/agent-briefings.md BD-D3), which that reader refuses
	// off `briefing`. An old jail keeps its staged pack tree on attach, and a fresh launch pairs
	// the new tree with the new binaries.
	{release: "v0.17.1", pack: "git", problem: `kind "skills" does not take "describes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("describes")},
	{release: "v0.17.1", pack: "github", problem: `kind "skills" does not take "describes"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("describes")},
	// Measured against v0.17.1 on 2026-11-13: claude's ~/.claude/CLAUDE.md destination declares
	// `warns_above_chars` (docs/reference/agent-briefings.md BD-D9), which that reader does not know,
	// so it skips the whole destination contribution, as v0.15.1 skipped claude's program for
	// `sandbox_tmpdir_env`. An old jail handed the tree would write no CLAUDE.md; the guard below
	// is what keeps one from ever being handed it, and a fresh launch pairs the new tree with the
	// new binaries.
	{release: "v0.17.1", pack: "claude", problem: `unknown field "warns_above_chars"`,
		guard: guardNoRestageOnAttach, pinnedBy: pinAttachLeavesAnOlderJailsTree,
		repair: dropKey("warns_above_chars")},
}

// asLegacyJSON is a repair that changes nothing itself: repairManifest first replaces a
// pack.toml with the pack.json the same manifest means, which writes each keyed provider as the
// legacy provider contribution every release reads.
func asLegacyJSON(v any) any { return v }

// releaseDecodeProbe is the program compiled INSIDE the last release's tree: that release's
// reader, called the way its jail boot calls it — LoadDir under TolerateSkew, then each pack's
// surfaces under both postures (SurfacesForReport, which the boot's ConfigurePackSurfaces
// calls), then the whole set's config-overlays (packoverlay.Collect). It may use only what every
// release since v0.9.0 exports with these signatures; TestReleaseDecodeProbeAPIIsStable, in
// internal/packload and in internal/packoverlay, keeps this tree's copy of them fixed, since
// this tree is the next release.
const releaseDecodeProbe = `package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
)

func main() {
	packload.TolerateSkew()
	entries, err := os.ReadDir(os.Args[1])
	if err != nil {
		panic(err)
	}
	out := map[string]map[string][]string{}
	add := func(name, problem string) {
		res := out[name]
		if res == nil {
			res = map[string][]string{}
			out[name] = res
		}
		for _, have := range res["problems"] {
			if have == problem {
				return
			}
		}
		res["problems"] = append(res["problems"], problem)
	}
	names := []string{}
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var loaded []*packload.Pack
	for _, name := range names {
		p, problems := packload.LoadDir(filepath.Join(os.Args[1], name), name)
		out[name] = map[string][]string{"problems": {}, "skipped": {}}
		for _, prob := range problems {
			add(name, prob)
		}
		if p == nil {
			continue
		}
		out[name]["skipped"] = append(out[name]["skipped"], p.SkewNotes...)
		for _, install := range p.Decl.InstallContributions() {
			out[name]["programs"] = append(out[name]["programs"], install.Bin)
		}
		// The boot's surface pass, under both postures a render can select.
		for _, autonomy := range []bool{true, false} {
			_, surfaceProblems, _ := p.SurfacesForReport(autonomy)
			for _, prob := range surfaceProblems {
				add(name, prob)
			}
		}
		loaded = append(loaded, p)
	}
	// The boot's config-overlay pass, over the whole set, as the boot collects it. Each problem
	// is "pack <name>: ...", and is filed under that pack.
	for _, autonomy := range []bool{true, false} {
		for _, prob := range packoverlay.Collect(loaded, autonomy, nil).Problems {
			name := ""
			if rest, ok := strings.CutPrefix(prob, "pack "); ok {
				name, _, _ = strings.Cut(rest, ": ")
			}
			add(name, prob)
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
`

func TestNativeSignInTablePreservesLastReleaseClaudeProgram(t *testing.T) {
	root, release := lastRelease(t)
	commit := releaseReaderCommit(t, root, release)
	t.Logf("release reader probe: %s %s", release, commit)
	probe := releaseReaderProbe(t, root, release)
	shipped := filepath.Join(t.TempDir(), "packs")
	materialize(t, shipped)
	isolateClaudeNativeSignInFixture(t, shipped)
	claude := runReleaseProbe(t, probe, shipped, release)["claude"]
	if len(claude["problems"]) != 0 || strings.Join(claude["programs"], ",") != "claude" {
		t.Fatalf("%s lost the shipped Claude program or contributions: %v", release, claude)
	}
	if release == "v0.19.0" && strings.Contains(strings.Join(claude["skipped"], "\n"),
		`unknown field "native_sign_in" is ignored`) {
		t.Fatalf("%s reported its recognized native_sign_in table as unknown: %v", release, claude["skipped"])
	}
}

func releaseReaderCommit(t *testing.T, root, release string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "rev-parse", release+"^{commit}").Output()
	if err != nil {
		t.Fatalf("resolve %s reader commit: %v", release, err)
	}
	return strings.TrimSpace(string(out))
}

func TestV018NativeSignInMetadataIsHarmlesslyIgnoredWithoutLosingClaude(t *testing.T) {
	root, _ := lastRelease(t)
	const release = "v0.18.0"
	t.Logf("release reader probe: %s %s", release, releaseReaderCommit(t, root, release))
	probe := releaseReaderProbe(t, root, release)
	shipped := filepath.Join(t.TempDir(), "packs")
	materialize(t, shipped)
	isolateClaudeNativeSignInFixture(t, shipped)
	claude := runReleaseProbe(t, probe, shipped, release)["claude"]
	if len(claude["problems"]) != 0 || strings.Join(claude["programs"], ",") != "claude" {
		t.Fatalf("%s lost the shipped Claude program or contributions: %v", release, claude)
	}
	if !strings.Contains(strings.Join(claude["skipped"], "\n"), `unknown field "native_sign_in" is ignored`) {
		t.Fatalf("%s did not harmlessly ignore the new metadata table: %v", release, claude["skipped"])
	}
}

// isolateClaudeNativeSignInFixture rewrites the materialized claude pack copy so unrelated
// post-v0.20.1 schema additions (pack-scope `agent`, `exposes`, `to`, `resume_args`) do not mask
// the `native_sign_in` compatibility assertion against v0.18.0 and v0.20.1.
func isolateClaudeNativeSignInFixture(t *testing.T, shipped string) {
	t.Helper()
	manifest := shippedManifest(t, "claude")
	repairManifest(t, filepath.Join(shipped, "claude"), func(v any) any {
		top, ok := v.(map[string]any)
		if !ok {
			return v
		}
		delete(top, "agent")
		delete(top, "exposes")
		if len(manifest.MCPSignInFormats) > 0 {
			top["native_sign_in"] = map[string]any{"formats": manifest.MCPSignInFormats}
		}
		contributes, _ := top["contributes"].([]any)
		kept := make([]any, 0, len(contributes))
		for _, raw := range contributes {
			c, ok := raw.(map[string]any)
			if !ok {
				kept = append(kept, raw)
				continue
			}
			switch c["kind"] {
			case "exposes":
				continue
			case "program":
				delete(c, "resume_args")
			case "briefing", "skills":
				delete(c, "to")
			case "instructions":
				c["agent"] = "claude"
			case "config":
				if list, ok := c["config"].([]any); ok {
					for _, item := range list {
						if m, ok := item.(map[string]any); ok {
							m["agent"] = "claude"
						}
					}
				}
			case "autonomy":
				for _, posture := range []string{"autonomous", "guarded"} {
					if p, ok := c[posture].(map[string]any); ok {
						if list, ok := p["config"].([]any); ok {
							for _, item := range list {
								if m, ok := item.(map[string]any); ok {
									m["agent"] = "claude"
								}
							}
						}
					}
				}
			}
			kept = append(kept, c)
		}
		top["contributes"] = kept
		return top
	})
}

func TestCurrentClaudeNativeSignInFormatIsRecognized(t *testing.T) {
	manifest := shippedManifest(t, "claude")
	if got := strings.Join(manifest.MCPSignInFormats, ","); got != "claude-plugin" {
		t.Fatalf("Claude native_sign_in formats = %q, want recognized claude-plugin metadata", got)
	}
}

// TestShippedPacksDecodeUnderTheLastRelease is the check.
func TestShippedPacksDecodeUnderTheLastRelease(t *testing.T) {
	root, release := lastRelease(t)
	for _, b := range knownReleaseBreaks {
		if b.guard == "" {
			t.Errorf("the known break %s/%q names no guard; an allowlist entry is a claim that it is "+
				"safe, and the guard is the claim", b.pack, b.problem)
		}
		if b.pinnedBy != "" && !testFuncExists(t, root, b.pinnedBy) {
			t.Errorf("the known break %s/%q cites %s as its pin, and no test of that name exists",
				b.pack, b.problem, b.pinnedBy)
		}
	}

	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("no go toolchain on PATH to build %s's reader with", release)
	}
	probe := releaseReaderProbe(t, root, release)
	shipped := filepath.Join(t.TempDir(), "packs")
	materialize(t, shipped)

	// Every problem each pack produced, over the shipped tree and then over each repaired copy.
	seen := map[string]map[string]bool{}
	var order []string
	skipped := map[string]bool{}
	repaired := map[int]bool{}
	for round := 0; ; round++ {
		got := runReleaseProbe(t, probe, shipped, release)
		var repairs []int
		scheduled := map[int]bool{}
		for pack, res := range got {

			for _, note := range res["skipped"] {
				if !skipped[note] {
					skipped[note] = true
					t.Logf("%s skips, without failing its boot: %s", release, note)
				}
				i := knownSkippedBreakFor(release, pack, note)
				if i < 0 {
					t.Errorf("%s skipped an unlisted contribution in pack %q: %s", release, pack, note)
					continue
				}
				if seen[pack] == nil {
					seen[pack] = map[string]bool{}
				}
				if !seen[pack][note] {
					seen[pack][note] = true
					order = append(order, pack+"\x00"+note)
				}
				b := knownReleaseBreaks[i]
				switch {
				case scheduled[i]:
					continue // grouped list entries (e.g. multiple [[exposes]] or to entries) can share one repair
				case repaired[i]:
					t.Errorf("the repair for the known skipped field %s/%q did not take: %s's reader still skips it",
						b.pack, b.problem, release)
				case b.repair == nil:
					t.Errorf("the known skipped field %s/%q has no repair for %s's reader", b.pack, b.problem, release)
				default:
					repaired[i] = true
					scheduled[i] = true
					repairs = append(repairs, i)
				}
			}
			for _, problem := range res["problems"] {
				if seen[pack] == nil {
					seen[pack] = map[string]bool{}
				}
				if !seen[pack][problem] {
					seen[pack][problem] = true
					order = append(order, pack+"\x00"+problem)
				}
				i := knownBreakFor(release, pack, problem)
				if i < 0 || !stopsDecode(problem) {
					continue
				}
				b := knownReleaseBreaks[i]
				switch {
				case scheduled[i]:
					continue // grouped list entries can repeat one root-key decode failure
				case repaired[i]:
					t.Errorf("the repair for the known break %s/%q did not take: %s's reader still "+
						"stops there, so the rest of pack %s is unchecked", b.pack, b.problem, release, pack)
				case b.repair == nil:
					t.Errorf("the known break %s/%q stops %s's reader from decoding the rest of pack "+
						"%s, so nothing behind it is checked: give the entry a repair that puts the "+
						"field back in the shape %s reads", b.pack, b.problem, release, pack, release)
				default:
					repaired[i] = true
					scheduled[i] = true
					repairs = append(repairs, i)
				}
			}
		}
		if len(repairs) == 0 {
			break
		}
		for _, i := range repairs {
			repairManifest(t, filepath.Join(shipped, knownReleaseBreaks[i].pack), knownReleaseBreaks[i].repair)
		}
		t.Logf("round %d: repaired %d decode-stopping break(s) and decoding again", round+1, len(repairs))
	}

	used := make([]bool, len(knownReleaseBreaks))
	for _, key := range order {
		pack, problem, _ := strings.Cut(key, "\x00")
		matched := false
		for i, b := range knownReleaseBreaks {
			if breakApplies(b.release, release) && b.pack == pack && strings.Contains(problem, b.problem) {
				used[i], matched = true, true
			}
		}
		if !matched {
			t.Errorf("a jail %s launched cannot boot on pack %q as this tree ships it:\n\t%s\n"+
				"Its boot treats any decode problem as fatal. Either keep the manifest readable by "+
				"%s's reader, or add a knownReleaseBreaks entry whose guard says what keeps such "+
				"a jail from ever reading it.%s", release, pack, problem, release, staleBaselineHint(knownReleaseBreaks, release))
		}
	}
	for i, b := range knownReleaseBreaks {
		switch {
		case !breakApplies(b.release, release):
			t.Logf("inert: the known break %s/%q is for %s, not the last release %s — removable",
				b.pack, b.problem, b.release, release)
		case b.release == release && !used[i]:
			t.Errorf("the known break %s/%q no longer occurs under %s's reader; remove the entry, "+
				"whose guard now describes nothing", b.pack, b.problem, release)
		}
	}
	// Check the new metadata against the same real reader without it. A successful
	// boot can still have silently lost a program, so compare identities explicitly.
	withMetadata := runReleaseProbe(t, probe, shipped, release)
	manifests := map[string]*packdecl.Manifest{}
	for pack := range withMetadata {
		manifest := shippedManifest(t, pack)
		manifests[pack] = manifest
		if manifest.ModelListChecks != nil {
			repairManifest(t, filepath.Join(shipped, pack), func(v any) any {
				delete(v.(map[string]any), "model_list_check")
				return v
			})
		}
	}
	baseline := runReleaseProbe(t, probe, shipped, release)
	piBaselineGap := false
	for pack, manifest := range manifests {
		before, after := baseline[pack]["programs"], withMetadata[pack]["programs"]
		if strings.Join(before, "\x00") != strings.Join(after, "\x00") {
			t.Errorf("%s's program identities changed with metadata for %s: before=%v after=%v", release, pack, before, after)
		}
		for _, install := range manifest.InstallContributions() {
			retained := false
			for _, bin := range after {
				retained = retained || bin == install.Bin
			}
			if retained {
				continue
			}
			// Pi already carried a nested flag requirement the v0.12.1 reader
			// cannot read. This is not a compatibility green for that program.
			if release == "v0.12.1" && pack == "pi" && install.Bin == "pi" &&
				strings.Contains(strings.Join(baseline[pack]["skipped"], "\n"), `unknown field "requires"`) {
				piBaselineGap = true
				t.Log("baseline residual: v0.12.1 drops Pi's unchanged launch_selection.requires both before and after metadata; five changed programs retained directly")
			} else {
				t.Errorf("%s lost pack %q's program %q (skips: %v)", release, pack, install.Bin, withMetadata[pack]["skipped"])
			}
		}
	}
	// Restore only the metadata we removed. Isolate Pi's existing requires
	// incompatibility in this fixture, not its production manifest or flag policy.
	for pack, manifest := range manifests {
		if manifest.ModelListChecks != nil {
			checks := manifest.ModelListChecks
			repairManifest(t, filepath.Join(shipped, pack), func(v any) any {
				v.(map[string]any)["model_list_check"] = checks
				return v
			})
		}
	}
	if piBaselineGap {
		repairManifest(t, filepath.Join(shipped, "pi"), func(v any) any {
			top := v.(map[string]any)
			for _, c := range top["contributes"].([]any) {
				entry := c.(map[string]any)
				if entry["kind"] != "program" || entry["bin"] != "pi" {
					continue
				}
				selection := entry["launch_selection"].(map[string]any)
				for _, flag := range selection["flags"].([]any) {
					delete(flag.(map[string]any), "requires")
				}
			}
			return v
		})
	}
	isolated := runReleaseProbe(t, probe, shipped, release)
	for pack, manifest := range manifests {
		for _, install := range manifest.InstallContributions() {
			retained := false
			for _, bin := range isolated[pack]["programs"] {
				retained = retained || bin == install.Bin
			}
			if !retained {
				t.Errorf("isolated %s metadata fixture lost %s/%s: %v", release, pack, install.Bin, isolated[pack])
			}
		}
	}
	if piBaselineGap {
		t.Log("fixture isolation: all six changed program identities retained with metadata after removing only Pi's unsupported nested flag requires")
	}
}

// TestModelListCheckPackWideMetadataPreservesTheLastReleasesProgram contrasts the safe
// location with the original unsafe program field, using the REAL last-release reader.
func TestModelListCheckPackWideMetadataPreservesTheLastReleasesProgram(t *testing.T) {
	root, release := lastRelease(t)
	probe := releaseReaderProbe(t, root, release)
	tree := t.TempDir()
	fixtures := map[string]string{
		"safe":   `{"model_list_check":{"synthetic":{}},"contributes":[{"kind":"program","bin":"synthetic","via":"npm","package":"example/synthetic"}]}`,
		"unsafe": `{"contributes":[{"kind":"program","bin":"synthetic","via":"npm","package":"example/synthetic","model_list_check":{}}]}`,
	}
	for name, raw := range fixtures {
		dir := filepath.Join(tree, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := runReleaseProbe(t, probe, tree, release)
	for name, res := range got {
		if len(res["problems"]) != 0 {
			t.Errorf("%s refused %s: %v", release, name, res["problems"])
		}
	}
	if programs := got["safe"]["programs"]; len(programs) != 1 || programs[0] != "synthetic" {
		t.Fatalf("%s lost the safe fixture's program: %v", release, got["safe"])
	}
	if release == "v0.12.1" && !strings.Contains(strings.Join(got["safe"]["skipped"], "\n"), `unknown field "model_list_check" is ignored`) {
		t.Fatalf("%s did not ignore the pack-wide metadata: %v", release, got["safe"])
	}
	if programs := got["unsafe"]["programs"]; len(programs) != 0 {
		t.Fatalf("%s unexpectedly retained the unsafe program-field control: %v", release, got["unsafe"])
	}
	t.Logf("%s retained synthetic under pack-wide metadata; unsafe program field dropped it", release)
}

// releaseReaderProbe extracts and builds once per resolved commit, even when callers
// use different tags for the same tree. The lock also covers concurrent first callers.
func releaseReaderProbe(t *testing.T, root, release string) string {
	t.Helper()
	commit := releaseReaderCommit(t, root, release)
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	releaseReaderProbes.Lock()
	defer releaseReaderProbes.Unlock()
	if bin, ok := releaseReaderProbes.binaries[commit]; ok {
		return bin
	}
	old, err := os.MkdirTemp("", "yolo-release-reader-*")
	if err != nil {
		t.Fatal(err)
	}
	releaseReaderProbes.dirs = append(releaseReaderProbes.dirs, old)
	extractRelease(t, root, commit, old)
	probeDir := filepath.Join(old, "cmd", "yolo-release-decode-probe")
	if err := os.MkdirAll(probeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(probeDir, "main.go"), []byte(releaseDecodeProbe), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := buildReleaseProbe(t, goBin, old, release)
	releaseReaderProbes.binaries[commit] = bin
	return bin
}

func TestReleaseReaderProbeReusesResolvedCommit(t *testing.T) {
	root, release := lastRelease(t)
	var probe string
	t.Run("first caller", func(t *testing.T) {
		probe = releaseReaderProbe(t, root, release)
	})
	commit := releaseReaderCommit(t, root, release)
	for i := 0; i < 4; i++ {
		t.Run(fmt.Sprintf("reuse-%d", i), func(t *testing.T) {
			t.Parallel()
			if got := releaseReaderProbe(t, root, commit); got != probe {
				t.Fatalf("probe for %s = %q, want shared binary %q", commit, got, probe)
			}
			if _, err := os.Stat(probe); err != nil {
				t.Fatalf("probe did not survive the first caller's cleanup: %v", err)
			}
		})
	}
}

// buildReleaseProbe compiles releaseDecodeProbe inside the release tree at old and returns the
// binary. Hermetic: the release's own vendor tree, this machine's toolchain, no network, and no
// workspace file or GOFLAGS from the environment steering the build.
func buildReleaseProbe(t *testing.T, goBin, old, release string) string {
	t.Helper()
	bin := filepath.Join(old, "yolo-release-decode-probe")
	args := []string{"build", "-trimpath"}
	if info, err := os.Stat(filepath.Join(old, "vendor")); err == nil && info.IsDir() {
		args = append(args, "-mod=vendor")
	}
	args = append(args, "-o", bin, "./cmd/yolo-release-decode-probe")
	cmd := exec.Command(goBin, args...)
	cmd.Dir = old
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOTOOLCHAIN=local", "GOWORK=off",
		"GOPROXY=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building %s's pack reader failed: %v\n%s\n"+
			"If %s no longer exports packload.TolerateSkew(), packload.LoadDir(root, name) (*Pack, "+
			"[]string), Pack.SkewNotes, (*Pack).SurfacesForReport(bool) and packoverlay.Collect "+
			"with OverlaySet.Problems, update releaseDecodeProbe to that release's in-jail entry "+
			"points.", release, err, out, release)
	}
	return bin
}

// runReleaseProbe runs the release's reader over a pack tree: pack name to its problems and the
// contributions it skipped.
func runReleaseProbe(t *testing.T, probe, tree, release string) map[string]map[string][]string {
	t.Helper()
	cmd := exec.Command(probe, tree)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("running %s's pack reader failed: %v\n%s", release, err, stderr.String())
	}
	var got map[string]map[string][]string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("the probe's output is not JSON: %v\n%s", err, raw)
	}
	if len(got) == 0 {
		t.Fatalf("%s's reader decoded no packs from %s, so this test checked nothing", release, tree)
	}
	return got
}

// knownBreakFor returns the index of the allowlist entry that covers problem, or -1.
func knownBreakFor(release, pack, problem string) int {
	return breakIn(knownReleaseBreaks, release, pack, problem)
}

// breakApplies reports whether an entry listed under entryRelease excuses a decode by the
// baseline release's reader. A break listed under R says readers up to and including R lack the
// kind, so it applies to every baseline <= R: a clone whose newest tag lags the tree still sees
// the break listed under the newer release. An entry under an older release never excuses a
// newer baseline.
func breakApplies(entryRelease, baseline string) bool {
	if entryRelease == baseline {
		return true
	}
	c, ok := releasebaseline.Compare(baseline, entryRelease)
	return ok && c <= 0
}

// breakIn is knownBreakFor over a given table: the exact release's entry wins, else the first
// entry listed under a newer release that still applies.
func breakIn(table []knownReleaseBreak, release, pack, problem string) int {
	found := -1
	for i, b := range table {
		if b.pack != pack || !strings.Contains(problem, b.problem) || !breakApplies(b.release, release) {
			continue
		}
		if b.release == release {
			return i
		}
		if found < 0 {
			found = i
		}
	}
	return found
}

// staleBaselineHint names the likely cause when the baseline tag is older than a release the
// known-breaks table names, which is what a clone that has not fetched tags looks like.
func staleBaselineHint(table []knownReleaseBreak, baseline string) string {
	for _, b := range table {
		if c, ok := releasebaseline.Compare(baseline, b.release); ok && c < 0 {
			return fmt.Sprintf(" (the newest local tag is %s, older than %s, which the known-breaks table names: "+
				"run `git fetch --tags` if this clone is behind)", baseline, b.release)
		}
	}
	return ""
}

// knownSkippedBreakFor recognizes only a listed unknown-field or unknown-kind diagnostic for the exact released
// yolo and pack. It covers skipped program/provider contributions (a keyed provider table's unknown model field
// among them), pack-wide fields it ignores or reads without an unknown member, and unknown grouped kinds. Every such entry carries a repair, so the rest of what the skip hid is decoded again without it. Other
// skips remain failures in the release-compatibility test.
func knownSkippedBreakFor(release, pack, skipped string) int {
	fieldSkip := strings.Contains(skipped, "skipping the program contribution") ||
		strings.Contains(skipped, "skipping the provider contribution") || strings.Contains(skipped, `" is ignored`) ||
		strings.Contains(skipped, "skipping provider declaration with unknown provider model field") ||
		strings.Contains(skipped, "is read without its unknown field") ||
		strings.Contains(skipped, "keeping the autonomy contribution without its unknown field") ||
		strings.Contains(skipped, "keeping the blocked-tool contribution") ||
		strings.Contains(skipped, "skipping the env contribution") ||
		strings.Contains(skipped, "skipping the files contribution") ||
		strings.Contains(skipped, "skipping the config-list contribution") ||
		strings.Contains(skipped, "skipping the config-overlay contribution") ||
		strings.Contains(skipped, "skipping the hook contribution") ||
		strings.Contains(skipped, "skipping the briefing contribution") ||
		strings.Contains(skipped, "skipping the skills contribution")
	// Two wordings name an unknown grouped kind: v0.21's "skipping unknown kind" and the
	// "this yolo does not know the kind" note a release from v0.22 on writes (internal/packdecl/skew.go).
	kindSkip := strings.Contains(skipped, "skipping unknown kind") || strings.Contains(skipped, "this yolo does not know the kind")
	if !fieldSkip && !kindSkip {
		return -1
	}
	for i, b := range knownReleaseBreaks {
		if !breakApplies(b.release, release) || b.pack != pack || !strings.Contains(skipped, b.problem) {
			continue
		}
		if (fieldSkip && (strings.HasPrefix(b.problem, `unknown field "`) ||
			strings.HasPrefix(b.problem, `unknown provider model field "`) ||
			strings.Contains(b.problem, `without its unknown field "`))) ||
			(kindSkip && (strings.HasPrefix(b.problem, `unknown kind "`) || strings.HasPrefix(b.problem, `does not know the kind "`))) {
			return i
		}
	}
	return -1
}

func TestKnownSkippedReleaseBreakMatchesOnlyTheListedField(t *testing.T) {
	const diagnostic = `pack claude: contributes[0]: skipping the program contribution "claude" — unknown field "sandbox_tmpdir_env", which this yolo does not know`
	want := knownBreakFor("v0.15.1", "claude", `unknown field "sandbox_tmpdir_env"`)
	if want < 0 || knownReleaseBreaks[want].repair == nil {
		t.Fatal("the v0.15.1 Claude temp follower break must be listed with a repair")
	}
	if got := knownSkippedBreakFor("v0.15.1", "claude", diagnostic); got != want {
		t.Fatalf("listed diagnostic matched %d, want %d", got, want)
	}
	const envDiagnostic = `pack pi: pack.toml:201:1 (env[1]): skipping the env contribution — unknown field "jail_only", which this yolo does not know`
	envWant := knownBreakFor("v0.17.0", "pi", `unknown field "jail_only"`)
	if envWant < 0 || knownReleaseBreaks[envWant].repair == nil {
		t.Fatal("the v0.17.0 Pi jail-only env break must be listed with a repair")
	}
	if got := knownSkippedBreakFor("v0.17.0", "pi", envDiagnostic); got != envWant {
		t.Fatalf("listed env diagnostic matched %d, want %d", got, envWant)
	}
	for _, tc := range []struct {
		name, release, pack, diagnostic string
	}{
		{"wrong release", "v0.15.2", "claude", diagnostic},
		{"wrong pack", "v0.15.1", "pi", diagnostic},
		{"different field", "v0.15.1", "claude", `skipping the program contribution "claude" — unknown field "sandbox_tmpdir_env_typo"`},
		{"not a skipped program", "v0.15.1", "claude", `unknown field "sandbox_tmpdir_env"`},
		{"a skipped provider's other field", "v0.15.1", "claude-auth", `skipping the provider contribution "anthropic" — unknown field "pinned_endpoint_typo"`},
		{"a skipped kind the list does not name", "v0.15.1", "claude-auth", `skipping the loophole contribution "x" — unknown field "pinned_endpoint"`},
		{"env later release", "v0.17.1", "pi", envDiagnostic},
		{"env wrong pack", "v0.17.0", "claude", envDiagnostic},
		{"env different field", "v0.17.0", "pi", `skipping the env contribution — unknown field "jail_only_typo"`},
		{"env not a skip", "v0.17.0", "pi", `unknown field "jail_only"`},
		{"env unlisted kind", "v0.17.0", "pi", `skipping the config contribution — unknown field "jail_only"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := knownSkippedBreakFor(tc.release, tc.pack, tc.diagnostic); got != -1 {
				t.Fatalf("unlisted skip matched break %d", got)
			}
		})
	}
}

func TestKnownSkippedReleaseKindBreakMatchesOnlyTheListedKind(t *testing.T) {
	const diagnostic = `pack codex: contributes[0]: skipping unknown kind "mcp-auth" — this build does not know it`
	want := knownBreakFor("v0.16.1", "codex", `unknown kind "mcp-auth"`)
	if want < 0 || knownReleaseBreaks[want].repair == nil {
		t.Fatal("the v0.16.1 Codex mcp-auth kind break must be listed with a repair")
	}
	if got := knownSkippedBreakFor("v0.16.1", "codex", diagnostic); got != want {
		t.Fatalf("listed diagnostic matched %d, want %d", got, want)
	}
	for _, tc := range []struct {
		name, release, pack, diagnostic string
	}{
		{"later release", "v0.16.2", "codex", diagnostic},
		{"wrong pack", "v0.16.1", "claude", diagnostic},
		{"different kind", "v0.16.1", "codex", `skipping unknown kind "mcp-auth-typo"`},
		{"not an unknown-kind skip", "v0.16.1", "codex", `unknown kind "mcp-auth"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := knownSkippedBreakFor(tc.release, tc.pack, tc.diagnostic); got != -1 {
				t.Fatalf("unlisted skip matched break %d", got)
			}
		})
	}
}

// repairManifest applies repair to the manifest in dir, in place: the materialized copy, never
// the source tree. A pack.toml is rendered as its legacy pack.json first, the shape every repair
// edits. A manifest is JSON5 and a shipped one carries comments (each install hint's
// source is one), so it is read as the pack loader reads it and written back as plain JSON,
// which every release's reader reads; the comments it drops are nothing a reader decodes.
func repairManifest(t *testing.T, dir string, repair func(any) any) {
	t.Helper()
	path := filepath.Join(dir, "pack.json")
	if toml := filepath.Join(dir, "pack.toml"); fileExists(toml) {
		// A repair edits the legacy shape, so a pack.toml is first replaced by the pack.json the
		// same manifest means; a reader refuses a pack holding both.
		legacy := legacyManifestJSON(t, filepath.Base(dir), shippedManifest(t, filepath.Base(dir)))
		if err := os.WriteFile(path, legacy, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(toml); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("repairing %s: %v", dir, err)
	}
	parsed, err := json5.Decode(raw)
	if err != nil {
		t.Fatalf("repairing %s: the manifest does not parse: %v", path, err)
	}
	fixed, err := json.Marshal(repair(jsonx.Plain(parsed)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, fixed, 0o644); err != nil {
		t.Fatal(err)
	}
}

// lastRelease finds the repository root and highest valid release tag not pointing at this
// candidate commit. Excluding the candidate preserves the previous-reader compatibility check.
func lastRelease(t *testing.T) (root, tag string) {
	t.Helper()
	inCI := os.Getenv("GITHUB_ACTIONS") == "true"
	unavailable := func(format string, args ...any) {
		t.Helper()
		if inCI {
			t.Fatalf(format+" — CI must fetch full history and tags (actions/checkout fetch-depth: 0) "+
				"for this check to run", args...)
		}
		t.Skipf(format, args...)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		unavailable("no git on PATH to read the last release from")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Dir(wd)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("this test runs from packs/, so %s should be the module root, and it holds no go.mod: %v", root, err)
	}
	if err := exec.Command(git, "-C", root, "rev-parse", "--git-dir").Run(); err != nil {
		unavailable("not a git checkout, so there is no last release to read")
	}
	tag, err = releasebaseline.LatestBefore(root, "HEAD")
	if err != nil {
		unavailable("no valid local release tag other than the candidate HEAD: %v", err)
	}
	return root, tag
}

// extractRelease writes the tree at tag into dest, streaming `git archive` through archive/tar
// so no tar binary is needed. The whole tree, not a package list: a future release's reader may
// import anything in its module.
func extractRelease(t *testing.T, root, tag, dest string) {
	t.Helper()
	cmd := exec.Command("git", "-C", root, "archive", "--format=tar", tag)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	untarInto(t, stdout, tag, dest)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("git archive %s: %v\n%s", tag, err, stderr.String())
	}
}

// untarInto writes the tar stream r (`git archive` of tag) into dest.
func untarInto(t *testing.T, r io.Reader, tag, dest string) {
	t.Helper()
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("reading git archive %s: %v", tag, err)
		}
		name := filepath.Clean(h.Name)
		if name == "." || strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			continue
		}
		path := filepath.Join(dest, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.Copy(f, tr); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			_ = os.Symlink(h.Linkname, path)
		}
	}
	// Read past the end-of-archive marker to the stream's end: the writer's record padding is
	// still in the pipe, and a writer blocked on it never exits (TestUntarIntoReadsTheWholeStream).
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatalf("draining git archive %s: %v", tag, err)
	}
}

// shippedManifest decodes pack's shipped manifest with the CURRENT reader, from whichever name
// it ships under: pack.toml once converted, pack.json for a pack still on its legacy manifest.
func shippedManifest(t *testing.T, pack string) *packdecl.Manifest {
	t.Helper()
	if raw, err := packs.FS.ReadFile(pack + "/pack.toml"); err == nil {
		manifest, problems := packdecl.DecodeTOML(raw)
		if len(problems) != 0 {
			t.Fatalf("current reader refused %s/pack.toml: %v", pack, problems)
		}
		return manifest
	}
	raw, err := packs.FS.ReadFile(pack + "/pack.json")
	if err != nil {
		t.Fatal(err)
	}
	manifest, problems := packdecl.Decode(raw)
	if len(problems) != 0 {
		t.Fatalf("current reader refused %s/pack.json: %v", pack, problems)
	}
	return manifest
}

// materialize copies the embed a binary built from this tree carries into dest, one directory
// per pack: the shape a host stages into a jail's _official tree. Every release since v0.16.0
// reads pack.toml, so the tree is handed over as it ships; repairManifest renders a pack's
// legacy pack.json only for a pack it must edit.
func materialize(t *testing.T, dest string) {
	t.Helper()
	err := fs.WalkDir(packs.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dest, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := fs.ReadFile(packs.FS, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// legacyManifestJSON renders manifest as the pack.json the last release reads. json.Marshal
// alone is not that rendering: an OptionDefault has a decoder but no encoder, so a provider
// option marshals as the struct ({"Defaulted":…}) where the legacy shape is the string
// default, or null for an option declared with no default. Each contribution's options are
// rewritten from the typed values, so an option a pack.toml declares with no default
// (`false`) reaches the old reader as the null it means.
func legacyManifestJSON(t *testing.T, pack string, manifest *packdecl.Manifest) []byte {
	t.Helper()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("rendering %s's pack.json for the last release's reader: %v", pack, err)
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatalf("re-reading %s's rendered pack.json: %v", pack, err)
	}
	contributes, _ := tree["contributes"].([]any)
	for i, c := range manifest.Contributes {
		if len(c.Options) == 0 {
			continue
		}
		options := make(map[string]any, len(c.Options))
		for name, value := range c.Options {
			if value.Defaulted {
				options[name] = value.Value
			} else {
				options[name] = nil
			}
		}
		contributes[i].(map[string]any)["options"] = options
	}
	out, err := json.Marshal(tree)
	if err != nil {
		t.Fatalf("rendering %s's pack.json for the last release's reader: %v", pack, err)
	}
	return out
}

// testFuncExists reports whether any _test.go file under root declares func name(.
func testFuncExists(t *testing.T, root, name string) bool {
	t.Helper()
	re := regexp.MustCompile(`(?m)^func ` + regexp.QuoteMeta(name) + `\(`)
	found := false
	for _, dir := range []string{"internal", "cmd", "packs", "integration"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || found {
				return nil
			}
			if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return nil
			}
			if b, err := os.ReadFile(path); err == nil && re.Match(b) {
				found = true
			}
			return nil
		})
	}
	return found
}

// TestUntarIntoReadsTheWholeStream pins that the release extraction consumes git archive's output
// to its end, record padding included. tar's reader stops at the end-of-archive marker; a writer
// still holding padding then blocks on a full pipe while the test waits for it to exit, which on a
// loaded host (where Linux shrinks new pipes to one page past pipe-user-pages-soft) hung
// TestModelListCheckPackWideMetadataPreservesTheLastReleasesProgram for ten minutes.
func TestUntarIntoReadsTheWholeStream(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	body := []byte("package x\n")
	if err := tw.WriteHeader(&tar.Header{Name: "x/x.go", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	buf.Write(make([]byte, 20*512)) // git archive pads its last record, as tar(1) does
	r := bytes.NewReader(buf.Bytes())
	untarInto(t, r, "v0.0.0", t.TempDir())
	if r.Len() != 0 {
		t.Errorf("untarInto left %d bytes of the stream unread; a pipe writer would block on them", r.Len())
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestAKnownBreakAppliesToEveryBaselineUpToItsRelease pins the cumulative lookup: a clone whose
// newest local tag (v0.19.0) lags a break listed under v0.20.0 is still excused, and a break
// listed under an older release (v0.18.0) never excuses a newer baseline.
func TestAKnownBreakAppliesToEveryBaselineUpToItsRelease(t *testing.T) {
	table := []knownReleaseBreak{
		{release: "v0.20.0", pack: "pi", problem: `unknown kind "per-setup-state"`},
		{release: "v0.18.0", pack: "pi", problem: `unknown field "mcp_header_form"`},
	}
	if got := breakIn(table, "v0.19.0", "pi", `unknown kind "per-setup-state"`); got != 0 {
		t.Errorf("a v0.19.0 baseline must be excused by a break listed under v0.20.0, got %d", got)
	}
	if got := breakIn(table, "v0.20.0", "pi", `unknown kind "per-setup-state"`); got != 0 {
		t.Errorf("the exact release must match, got %d", got)
	}
	if got := breakIn(table, "v0.20.0", "pi", `unknown field "mcp_header_form"`); got != -1 {
		t.Errorf("a break listed under v0.18.0 must not excuse a v0.20.0 baseline, got %d", got)
	}
	if got := breakIn(table, "v0.18.0", "pi", `unknown field "mcp_header_form"`); got != 1 {
		t.Errorf("a break listed under v0.18.0 must excuse a v0.18.0 baseline, got %d", got)
	}
	if got := breakIn(table, "v0.19.0", "claude", `unknown kind "per-setup-state"`); got != -1 {
		t.Errorf("another pack must not be excused, got %d", got)
	}
}

func TestAStaleBaselineSaysToFetchTags(t *testing.T) {
	table := []knownReleaseBreak{{release: "v0.20.0", pack: "pi", problem: "x"}}
	if got := staleBaselineHint(table, "v0.19.0"); !strings.Contains(got, "git fetch --tags") {
		t.Errorf("a baseline older than the table's newest release must suggest fetching tags: %q", got)
	}
	if got := staleBaselineHint(table, "v0.20.0"); got != "" {
		t.Errorf("a current baseline needs no hint: %q", got)
	}
}
