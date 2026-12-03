package entrypoint

// prism.go wires the agentcfg composition engine (the "prism") into boot,
// surface by surface. It is the boot-side counterpart of `yolo config render`:
// where that command previews a surface host-side, this RENDERS it into the jail
// home and persists the §5 sidecars so in-jail edits survive regeneration.
//
// This is the first entrypoint code to import internal/agentcfg — the
// config-composition cutover (docs/reference/config-migration-to-prism.md). Each Configure*Prism function
// replaces one bespoke Configure* writer once its surface is verified at parity;
// pi is the proof-of-concept (§4.3). The bespoke writers are deleted in Phase C.
//
// Responsibilities that stay HERE (not in the pure engine):
//   - resolving the HOST SOURCE for a surface — in-jail that is a :ro mount
//     (/ctx/host-pi/settings.json), gated by the host_*_files allow-list, which
//     is environment-dependent and so cannot live in the codec-agnostic manifest;
//   - the sidecar file layout under <workspace>/.yolo/prism/ (§5);
//   - the one-time §4.7 orphan-file cleanup, gated on the first-migration signal.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/codec"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonptr"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// prismSidecarDir is the directory holding the §5 capture-diff sidecars (last_render,
// overlay, selection) for THIS target. In a jail that is the workspace's gitignored .yolo/ —
// the overlay is per-workspace scope (§4) and the agent never sees it; at the host notch
// under `host_management: own` it is the state-dir capture store
// (docs/reference/config-ownership.md#the-host-capture-store). EMPTY at a target that keeps no
// capture state, which every caller here already treats as "do not write one".
//
// Target-resolved, never hand-built: the three paths below are the file-NAMING half, and the
// Target owns both halves so the CLI's readers and this writer cannot disagree about either.
func prismSidecarDir(e *Env) string {
	return e.renderTarget().SidecarDir()
}

// prismLastRenderPath is the last_render sidecar for one surface: the exact
// surface-codec bytes yolo wrote last boot (§5).
func prismLastRenderPath(e *Env, agent, name string) string {
	return e.renderTarget().LastRenderPath(agent, name)
}

// prismSelectionRecordPath is the selection record for one surface: the value
// yolo's SELECTION mechanism last wrote, per config key (JSON). It is the state the
// edge-triggered apply (agentcfg.ApplySelection) reads to tell a yolo-written value
// from a user-written one, and it is deliberately NOT the last_render sidecar: that
// one is the bytes of the render one boot ago, so a user's edit — captured into the
// overlay and re-asserted by it — is indistinguishable in it from yolo's own write
// one boot later. See agentcfg.ApplySelection for the trace that forces a separate
// record.
//
// It sits beside the other §5 sidecars because it is the same kind of thing they
// are: per-surface state the boot render owns, the agent never sees, and a
// `yolo config diff` reader may have to explain. Unlike them it is written ONLY
// when the surface writes a selection — a surface whose derive emits no selection
// gets no file at all.
func prismSelectionRecordPath(e *Env, agent, name string) string {
	return e.renderTarget().SelectionPath(agent, name)
}

// writeSidecar writes one capture sidecar at the mode its target's store requires, and then
// ENFORCES that mode rather than trusting the create.
//
// The chmod is not belt-and-braces. WriteInPlace truncates an existing inode (it must — a
// sidecar can be bind-mount-visible), and os.WriteFile's perm argument applies at CREATION
// only, so a store whose files predate a mode change would keep the old one forever. The host
// store's 0600 is a claim about what other accounts in a real home can read, and a claim that
// holds only for files yolo happened to create today is not one.
func writeSidecar(t render.Target, path, content string) error {
	if path == "" {
		// A target with no capture store. Callers check before composing, so this is the
		// belt: writing a bare relative name into the process's cwd is the failure
		// render.Target.sidecarPath returns "" to prevent.
		return fmt.Errorf("entrypoint: no capture sidecar store at this target")
	}
	if err := WriteStringInPlace(path, content, t.SidecarFileMode()); err != nil {
		return err
	}
	return os.Chmod(path, t.SidecarFileMode())
}

// readSelectionRecord loads the selection record a previous boot left, or nil when
// there is nothing to read. FAIL-SAFE, like readProvenanceRecord: the record is
// yolo's memory of which values are its own, so an absent, truncated, or corrupt
// one must mean "claim nothing" — every key then reads as the user's, and the apply
// keeps their values rather than re-asserting over them. A lost record costs yolo
// its claims; it can never cost the user their file.
func readSelectionRecord(e *Env, agent, name string) map[string]any {
	data, err := os.ReadFile(prismSelectionRecordPath(e, agent, name))
	if err != nil {
		// THE RECORD THE RETIRED `assert` KEPT, read when the capture store has none (CO-D14). A
		// home `assert` wrote into kept it beside the provenance record; without this read the
		// first owned apply found no record, read the user's own model pick as unrecorded, and
		// a re-selection moved it — the "a pick of your own after that stands" its warning
		// promises was false for exactly that home. Read-only: the owned write lands in the
		// capture store, which wins from then on, and `--revert` removes the old file.
		if legacy := legacySelectionRecordPath(e, agent, name); legacy != "" {
			if data, lerr := os.ReadFile(legacy); lerr == nil {
				return agentcfg.ParseSelectionRecord(data)
			}
		}
		return nil
	}
	return agentcfg.ParseSelectionRecord(data)
}

// legacySelectionRecordPath is where the retired `assert` kept a host surface's selection record —
// beside the provenance record, since that contract had no capture store — or "" off the host
// notch. Nothing writes it any more (render.Target.SelectionPath is the capture store's alone);
// readSelectionRecord falls back to it and `--revert` removes it.
func legacySelectionRecordPath(e *Env, agent, name string) string {
	t := e.renderTarget()
	if t.KindOf() != render.KindHost {
		return ""
	}
	dir := t.ProvenanceDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, agent+"-"+name+".selection.json")
}

// noteSelectionClears records, in the boot log by default and echoed to stderr when
// YOLO_JAIL_DIAG=1 (DB-D1, OQ-PSW4, docs/reference/providers.md#oq-psw4: "no print, except
// in verbose mode"), each key a deselect cleared out of the file the render just wrote
// (agentcfg.StatefulOutput.SelectionCleared).
//
// A key is deselected when the selection stops naming it, which is not only a profile
// leaving: a derive can stop emitting one key while its profile stays active (pi's codex
// scope, docs/design/model-lists-and-pickers.md ML-D2). So the line says the selection no
// longer sets the key, which is true of both, and not that the profile left.
//
// The value is printed: a selection key carries a provider or model choice the agent's own
// config file already holds in plain text, never a credential (credentials reach an agent
// through its environment, not through the selection namespace). It is capped so a long
// list reads as one line.
func noteSelectionClears(e *Env, surface manifest.Surface, cleared []agentcfg.SelectionClear) {
	verbose := e.Getenv(paths.JailDiagEnv) != ""
	for _, c := range cleared {
		v, err := json.Marshal(c.Value)
		val := string(v)
		if err != nil {
			val = fmt.Sprint(c.Value)
		}
		if len(val) > 200 {
			val = val[:200] + "…"
		}
		msg := fmt.Sprintf("selection: cleared %s/%s %s (was %s): yolo's selection no longer sets it",
			surface.Agent, surface.Name, c.Key, val)
		if verbose {
			e.warn(msg)
		} else {
			e.note(msg)
		}
	}
}

// writeSelectionRecord persists a surface's selection record, best-effort and only
// when there is something to record. An EMPTY record is never written: a surface
// whose derive emits no selection keeps no selection state at all, so the sidecar
// tree grows only where the mechanism is actually in use.
//
// The write sits beside the last_render write because the two records answer the
// same question about the same boot — "which of these values did yolo write?" — for
// different mechanisms, and a surface write that skipped one while writing the
// other would leave the pair disagreeing about a boot that did not happen.
func writeSelectionRecord(e *Env, agent, name string, record map[string]any) {
	recPath := prismSelectionRecordPath(e, agent, name)
	if len(record) == 0 {
		_ = os.Remove(recPath)
		return
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		e.warn("warning: could not encode the selection record for " + agent + "/" + name +
			": " + err.Error())
		return
	}
	// THE STORE MAY NOT EXIST YET. At an owned host the record lives in the capture store
	// (render.Target.SelectionPath), and only a `stateful` render creates that directory — so an
	// `rmw`-declared surface rendered first, or alone, had nowhere to write, the write failed
	// with a warning, and every later apply re-asserted the selection over the user's own pick.
	// Under the retired `assert` the record sat beside the provenance record, whose writer makes
	// its directory; since OQ-CO14 `own` is the only contract that renders, so this is its path.
	t := e.renderTarget()
	if recPath != "" {
		if err := os.MkdirAll(filepath.Dir(recPath), t.SidecarDirMode()); err != nil {
			e.warn("warning: could not create the directory for the selection record of " +
				agent + "/" + name + ": " + err.Error())
			return
		}
	}
	if err := writeSidecar(t, recPath, string(data)+"\n"); err != nil {
		e.warn("warning: could not write the selection record for " + agent + "/" + name +
			": " + err.Error())
	}
}

// prismProvenancePath is the provenance record for one surface: per-key "which
// layer set this key" (Compose already computes it; this persists it). It is what
// makes config-overlay overrides legible
// ("key X: claude pack lost to house-rules overlay") and generalizes to the
// footprint's per-key record. Additive: a new file beside the surface, never a
// change to the surface bytes.
//
// Target-keyed (render.Target.ProvenancePath), because this is the ONE sidecar the host
// notch keeps too — a host render is pure RMW, so it has no last_render baseline and no
// capture overlay, but it still knows which layer won each key, and without the record
// `yolo config diff` at the host has nothing to annotate from and guesses. The Target
// decides where: the jail's .yolo/prism tree, or the rendered home's state dir. See
// render.Target.ProvenanceDir for why the state dir and not the two alternatives.
func prismProvenancePath(e *Env, agent, name string) string {
	return e.renderTarget().ProvenancePath(agent, name)
}

// writeProvenanceRecord persists a surface's per-key winning layers, best-effort.
//
// Three properties, all deliberate, all shared by the jail and host callers:
//
//   - ADDITIVE. A new file, never a change to the surface bytes, so it cannot regress
//     the A12-fatal render (or perturb the render fingerprint gate).
//   - BEST-EFFORT. The surface itself is already written by the time this runs, so a
//     failure here must not fail the boot or the apply. It is warned, not returned.
//   - EMPTY IS WRITTEN, not skipped. An empty record says "rendered, and no keys were
//     attributed"; an absent one says "never rendered here". Collapsing the two would
//     make `config diff` report an unrendered surface as one where every overlay lost.
//
// A Target with nowhere to keep a record (no home at all) is a silent no-op: there is
// no user-facing decision to report, and warning on every such render would be noise.
func writeProvenanceRecord(e *Env, agent, name string, provenance map[string]string) {
	path := prismProvenancePath(e, agent, name)
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.warn("warning: could not create the provenance dir for " +
			agent + "/" + name + ": " + err.Error())
		return
	}
	text := strings.Join(provenanceLines(provenance), "\n")
	if text != "" {
		text += "\n"
	}
	if err := writeInPlaceString(path, text); err != nil {
		e.warn("warning: could not write provenance for " + agent + "/" + name + ": " + err.Error())
	}
}

// provenanceLines renders a key→layer map as sorted "key\tlayer" lines — the same shape
// agentcfg.Result.ProvenanceLines produces, for the callers that build the map themselves
// because their mode has no Result to read it from (rmw has no layer fold). Sorted so a
// re-render writes byte-identical output.
func provenanceLines(provenance map[string]string) []string {
	keys := make([]string, 0, len(provenance))
	for k := range provenance {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"\t"+provenance[k])
	}
	return lines
}

// prismOverlayPath is the overlay sidecar for one surface: the accumulated
// in-jail edits, always JSON (the one codec that round-trips null tombstones).
func prismOverlayPath(e *Env, agent, name string) string {
	return e.renderTarget().OverlayPath(agent, name)
}

// prismListCapturePath is the list-capture sidecar for one surface: the per-entry capture at
// its config-list paths (agentcfg.ListRecord), written only for a surface that has one.
func prismListCapturePath(e *Env, agent, name string) string {
	return e.renderTarget().ListCapturePath(agent, name)
}

// surfaceContribs is what OTHER packs contribute to one surface, resolved cross-pack by the
// caller (packoverlay.Collect): config-overlay layers and config-list entries. One value
// rather than two parameters, so the render helpers that carried overlays carry lists too
// without every signature growing — and a POINTER, so a caller with none passes nil, which
// every accessor reads as "nothing contributed".
type surfaceContribs struct {
	overlays []agentcfg.Overlay
	lists    []agentcfg.ListContribution
	// hostLeaves and hostClears are the HOST's computed-layer leaf assertions for an `rmw`
	// write (HC-D10 rule 2, hostcomputed.go): every derived key that is not a table in full,
	// written leaf by leaf after the tables, and the selection keys a deselect clears. Carried
	// here, beside the other packs' contributions, because every rmw helper — the write, the
	// preview, the change predicate, the loss and formatting probes — already takes this
	// value, so the leaves reach each of them without a second parameter. A jail never sets
	// them: its rmw arm regenerates what regenerateManagedTables is handed (OQ-CO15).
	hostLeaves map[string]any
	hostClears []string
	// hostLeafClears are the RFC 6901 pointers of the computed leaves a host apply clears: each a
	// leaf yolo's derive asserted on an earlier apply, still holding yolo's value, that the derive
	// no longer asserts (hostRMWLeafRecord, HC-D25). Applied after hostClears.
	hostLeafClears []string
	// providerKeys are the surface's provider keys resolved for this render's selection
	// (providerkeys.go), handed to the stateful render, which drops a captured value at each.
	// Set by the jail's render alone (renderPlannedSurface): the host notch writes the user's
	// real file, where yolo deletes nothing it did not write (PP-D1).
	providerKeys []agentcfg.OwnedLeaf
}

// withHostLeaves is c with the host's leaf layer attached, as a new value (c is shared with
// nothing, but a nil c is the common case). leafClears are pointers (hostLeafClears).
func (c *surfaceContribs) withHostLeaves(leaves map[string]any, clears, leafClears []string) *surfaceContribs {
	if len(leaves) == 0 && len(clears) == 0 && len(leafClears) == 0 {
		return c
	}
	out := &surfaceContribs{hostLeaves: leaves, hostClears: clears, hostLeafClears: leafClears}
	if c != nil {
		out.overlays, out.lists, out.providerKeys = c.overlays, c.lists, c.providerKeys
	}
	return out
}

// leafLayer is the host leaf half, nil for none.
func (c *surfaceContribs) leafLayer() (map[string]any, []string) {
	if c == nil {
		return nil, nil
	}
	return c.hostLeaves, c.hostClears
}

// leafClears is the host's computed-leaf clears, nil for none.
func (c *surfaceContribs) leafClears() []string {
	if c == nil {
		return nil
	}
	return c.hostLeafClears
}

// contribsFor is one surface's contributions out of the collected set, with ${home} and
// ${home_sq} resolved against home (G1).
func contribsFor(set *packoverlay.OverlaySet, agent, name, home string) *surfaceContribs {
	ov := agentcfg.SubstituteHomeOverlays(set.For(agent, name), home)
	ls := agentcfg.SubstituteHomeLists(set.ListsFor(agent, name), home)
	if len(ov) == 0 && len(ls) == 0 {
		return nil
	}
	return &surfaceContribs{overlays: ov, lists: ls}
}

// overlayLayers is the config-overlay half, nil for none.
func (c *surfaceContribs) overlayLayers() []agentcfg.Overlay {
	if c == nil {
		return nil
	}
	return c.overlays
}

// listContribs is the config-list half, nil for none.
func (c *surfaceContribs) listContribs() []agentcfg.ListContribution {
	if c == nil {
		return nil
	}
	return c.lists
}

// listPacks names the packs contributing list entries, first-seen order, each once.
func (c *surfaceContribs) listPacks() []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range c.listContribs() {
		if !seen[l.Pack] {
			seen[l.Pack] = true
			out = append(out, l.Pack)
		}
	}
	return out
}

// renderSurfaceStateful runs the §5/§3.2 stateful render for one builtin surface
// and persists the three artifacts (surface file, last_render, overlay). It
// resolves the host source via hostBytes (caller supplies, since the mount and
// allow-list are surface-specific), reads the two sidecars, composes, and writes
// everything back. It returns the StatefulOutput so the caller can act on
// FirstMigration (e.g. the §4.7 orphan cleanup).
//
// computed is yolo's per-boot DYNAMIC layer (§4 computed slot) — content derived
// from live config rather than the static manifest: the reconciled MCP-server
// table (codex/opencode), claude's LSP-driven enabledPlugins toggles and
// env.ENABLE_LSP_TOOL, and the mcpServers tombstone that strips a host block.
// jsonx-sourced content (the MCP tables) is deep-converted to the engine's plain
// value model via prismMap first; claude builds its layer as native map[string]any
// directly. It merges ABOVE the captured overlay and BELOW managed, so yolo's
// freshly regenerated data wins over a stale in-jail edit
// (regenerate-don't-reconcile) yet a managed key still wins the floor. A nil
// value inside it is an RFC-7386 tombstone: the key is deleted from the render
// and omitted from the output. Pass nil for a static-only surface (copilot/agy/pi
// settings).
//
// The reserved selection namespace (agentcfg.SelectionKey) is a computed-layer
// citizen like any other at this entry, and is taken out and applied here with the
// rest — see renderSurfaceStatefulSurface.
//
// inFull names the computed tables the caller regenerates IN FULL (CO13 — what a pack
// derive declares with ctx.in_full; see agentcfg.Inputs.ComputedInFull). A core surface
// has no derive, so its Go caller states it directly.
//
// A recoverable on-disk condition never aborts boot (ComposeStateful self-heals
// corrupt/absent sidecars); only a genuine error (unknown codec, Lua failure)
// propagates, and boot's genStep downgrades even that to a warning.
func renderSurfaceStateful(e *Env, agent, name string, hostBytes []byte, computed map[string]any, inFull []string) (*agentcfg.StatefulOutput, error) {
	surface, ok := agentcfg.BuiltinManifest().Lookup(agent, name)
	if !ok {
		return nil, &missingSurfaceError{agent: agent, name: name}
	}
	// No overlays: this entry renders CORE's own surfaces (mise/config), and a
	// config-overlay names a surface a PACK owns. A pack pointing an overlay at a core
	// surface is reported as ownerless rather than honored here — see packoverlay.Collect.
	return renderSurfaceStatefulSurface(e, surface, hostBytes, computed, inFull, nil)
}

// renderSurfaceStatefulSurface is the surface-taking core of the stateful
// render, split out of renderSurfaceStateful so host_files can render a
// user-declared surface (Agent="user", Name=slug) that is NOT in the builtin
// manifest. The sidecar paths key on surface.Agent/surface.Name, so a user
// surface's sidecars are user-<slug>.{last_render,overlay.json} — collision-free
// with any builtin (no builtin agent is "user", and the slug is injective on the
// destination path).
// contribs are the config-overlay layers and config-list entries other packs contribute to
// this surface (nil for none, the common case). Both fold BELOW the capture overlay, so a
// user's in-jail edit still wins over another pack's contribution.
//
// inFull names the top-level computed tables regenerated IN FULL (CO13 — a derive's
// ctx.in_full declarations, or the host's own table set); nil for none, and then every
// computed table claims only the leaves it names on an adopting render.
func renderSurfaceStatefulSurface(e *Env, surface manifest.Surface, hostBytes []byte, computed map[string]any, inFull []string, contribs *surfaceContribs) (*agentcfg.StatefulOutput, error) {
	r, err := renderSurfaceStatefulDetail(e, surface, hostBytes, computed, inFull, contribs)
	if err != nil {
		return nil, err
	}
	return r.out, nil
}

// renderSurfaceStatefulDetail is the same render, handing back the whole statefulRender
// instead of just the compose output. It exists for the one thing the caller cannot learn
// from StatefulOutput: where persist put the ADOPTION ARCHIVE (OQ-CO7). The host notch has
// to REPORT that path — `yolo host apply` prints one line per surface and e.Stderr is nil
// there by design — while the boot notch announces it on stderr as it goes.
//
// A non-nil render comes back even on a refusal AT THE WRITE, so a caller can still see what
// was decided before persist declined; callers that only need the output keep the wrapper
// above. A refusal at the COMPOSE — a surface file that exists and cannot be read — has no
// render to hand back and returns nil, which is why the host arm reads sr for the archive path
// under a nil check rather than unconditionally.
func renderSurfaceStatefulDetail(e *Env, surface manifest.Surface, hostBytes []byte, computed map[string]any, inFull []string, contribs *surfaceContribs) (*statefulRender, error) {
	r, err := composeStatefulSurface(e, surface, hostBytes, computed, inFull, contribs)
	if err != nil {
		return nil, err
	}
	if err := persistStatefulSurface(e, r); err != nil {
		return r, err
	}
	return r, nil
}

// statefulRender is one composed stateful surface and everything persisting it needs: the
// render, the file it goes to, and the selection record decided alongside it.
//
// It exists because the HOST notch has an OBSERVE posture the boot path does not — `yolo host
// apply` without --assert must report what an apply would do while writing nothing — and the
// honest way to answer "would this change the file?" is to run the render the writer runs and
// compare its bytes. Splitting compose from persist is what lets both postures share ONE
// render; re-deriving the answer from the layers would be a second model of the write, which
// is exactly the drift hostSurfaceWouldChange's docstring refuses for the rmw half.
type statefulRender struct {
	surface manifest.Surface // after ${workspace} substitution — what actually composed
	path    string           // the destination, home-expanded for this target
	current []byte           // the file's bytes BEFORE this render (nil when absent)
	out     *agentcfg.StatefulOutput
	// selection is the record this render decided, persisted only if it writes. A dry run
	// must not advance it: the record is yolo's memory of which values are its own, and
	// moving it without writing the file would leave the next real render reading a
	// baseline that never reached disk.
	selection map[string]any
	// archived is where persist copied the PRE-EXISTING file before an adopting render
	// composed over it (OQ-CO7, adoptionarchive.go), or "" when this render archived
	// nothing — which is every steady-state render, every surface with no file yet, and
	// every second adoption of a surface already archived.
	//
	// Set by the WRITE half, so it is empty on a composed-but-not-persisted render: an
	// observe posture copies nothing, which is what lets `yolo host apply --dry-run` run
	// the full render for free.
	archived string
	// header is the banner this target's write puts above the body
	// (render.Target.GeneratedHeader), decided at compose time by the target that composed it,
	// so text() and pureText() — and so the archive gate and the change predicate — read the
	// words the write will carry at this notch rather than the jail's.
	header string
	// overlayBefore is the capture overlay sidecar as this render found it (nil when absent),
	// so the write can log what it changed there (capturelog).
	overlayBefore []byte
}

// text is the exact file content this render produces — the same expression persist writes,
// so a caller comparing it against r.current is comparing against what would land.
func (r *statefulRender) text() string {
	return r.header + surfaceText(r.surface, r.out.Result.Encoded)
}

// pureText is what this surface's LAYERS ALONE produce — the same expression text() builds,
// over the adoption's own pure render instead of over the composed result — or "" when this
// render computed no pure half (see agentcfg.StatefulOutput.PureBytes for when that is).
//
// It answers "are these bytes anything other than yolo's own?" without consulting the
// adoption at all, which is what makes it usable as a gate on the one-time archive where
// r.text() is not. archiveAdoption is its only caller and states the difference there.
func (r *statefulRender) pureText() string {
	if r.out == nil || r.out.PureBytes == nil {
		return ""
	}
	return r.header + surfaceText(r.surface, r.out.PureBytes)
}

// composeStatefulSurface is the PURE half of the stateful render: read the sidecars and the
// current file, decide the selection, compose. It writes nothing.
func composeStatefulSurface(e *Env, surface manifest.Surface, hostBytes []byte, computed map[string]any, inFull []string, contribs *surfaceContribs) (*statefulRender, error) {
	// A11: resolve ${workspace} in the surface's layer DATA before composing. The
	// workspace root is not always "/workspace" (YOLO_WORKSPACE; macos-user has no
	// /workspace), so a literal in the manifest would assert keys under a path the
	// agent never looks at. THE TARGET decides it now (render.Target.Prepare) rather than
	// this function reading Env.WorkspaceDir() — the placeholder has one resolution per
	// notch, and the host notch's is "prune it, do not bind it".
	//
	// Done here as well as inside the render below, because the lines between the two read
	// the surface: Prepare is a no-op on an already-prepared surface (nothing is keyed on
	// the placeholder any more), so stating it at the top costs a deep copy and buys a
	// function whose `surface` means one thing throughout.
	t := e.renderTarget()
	surface = t.Prepare(surface)
	surfacePath := t.SurfacePath(surface)

	// THE READ FAILS CLOSED ON ANYTHING BUT ABSENCE, and the three-way distinction is the
	// whole point (OQ-CO7's D2, docs/reference/config-ownership.md#the-adoption-archive):
	//
	//	absent                  => nil bytes, an ordinary first render. The common case, and
	//	                           the one that must never refuse: most homes have no
	//	                           ~/.pi/agent/settings.json and never will.
	//	present and unparseable => the bytes, kept. ComposeStateful skips capture and the
	//	                           render replaces the file wholesale, which is exactly why
	//	                           archiveAdoption gates on BYTES rather than on parsing.
	//	present but UNREADABLE  => a REFUSAL, new here. EACCES, EIO, EISDIR and a symlink
	//	                           loop all yield no bytes, so `current, _ := os.ReadFile`
	//	                           made a file that EXISTS indistinguishable from one that
	//	                           does not: the render composed from nothing, WriteInPlace
	//	                           chmodded the file writable if it had to, and replaced it —
	//	                           a total loss with no archive, because the gate saw zero
	//	                           bytes. That is the unparseable case's loss one errno away
	//	                           and unnetted, which is precisely the class the archive
	//	                           exists for.
	//
	// Refusing is what every other read in this path already does. decodeSurfaceObject
	// refuses an unreadable surface in these same words at the host notch ("the file is left
	// untouched"), and hostSurfaceBytes fails closed on the host LAYER (OQ-CO10) — the
	// surface's OWN file is not owed less than the layer folded beneath it. Both notches then
	// report it in their existing vocabulary with no branch of their own: at the host this is
	// the per-surface `refused: …` line RenderHostPack already prints, and at a jail it is
	// A12-fatal like every other failing read. Fatal is right here and warn-and-carry-on is
	// not, because the rmw arm's downgrade rests on a premise this condition does not meet —
	// an agent can produce an unparseable file by crashing mid-write; it cannot produce EACCES.
	current, rerr := os.ReadFile(surfacePath)
	if rerr != nil && !os.IsNotExist(rerr) {
		return nil, refuseRMW(surface, "cannot read %s: %v — the file is left untouched",
			surfacePath, rerr)
	}

	lastRenderPath := prismLastRenderPath(e, surface.Agent, surface.Name)
	lastRenderBytes, lastErr := os.ReadFile(lastRenderPath)
	overlayJSON, _ := os.ReadFile(prismOverlayPath(e, surface.Agent, surface.Name))
	// The list-capture sidecar: absent for every surface without a config-list, and then nil
	// is exactly the no-list render. Its KEYS are input as well as its records — see
	// agentcfg.StatefulInputs.ListCaptureJSON for why the path set is sticky.
	listCaptureJSON, _ := os.ReadFile(prismListCapturePath(e, surface.Agent, surface.Name))
	// The config-list insert record, read for ADOPTION only (agentcfg.StatefulInputs
	// .InsertRecordJSON): at the host it names the entries yolo inserted under either
	// contract, so a switch to `own` never adopts a pack's entries as the user's.
	var insertRecordJSON []byte
	if p := t.ListRecordPath(surface.Agent, surface.Name); p != "" {
		insertRecordJSON, _ = os.ReadFile(p)
	}

	// The reserved selection namespace, taken out of the computed layer and decided
	// BEFORE the compose, so its keys enter the fold as ordinary computed keys at the
	// surface root — the file must not show the namespace, only the keys it names.
	//
	// The decision needs the file AS IT IS, before this render rewrites it: the whole
	// point of the edge trigger is comparing what the agent's file holds now against
	// what yolo's selection last wrote, and the render's own output is the wrong
	// baseline for that. See agentcfg.ApplySelection for the per-key rules and for
	// why the baseline is a record of its own rather than lastRenderBytes.
	computed, selection, selProblems := agentcfg.TakeSelection(computed)
	for _, problem := range selProblems {
		e.warn(surface.Agent + "/" + surface.Name + ": " + problem)
	}
	selectionRecord := readSelectionRecord(e, surface.Agent, surface.Name)
	if e.captureOnly {
		// A capture of another session's home: its own edits only, no selection (Env.captureOnly).
		selection, selectionRecord = nil, nil
	}
	if len(selection) > 0 && surface.Kind() != codec.KindObject {
		// A keyless surface has no keys to lift, so there is nothing the namespace
		// could mean. Dropped above; named here because a pack author reading a
		// silent no-op deserves the reason.
		e.warn(surface.Agent + "/" + surface.Name + ": derive emitted the reserved " +
			agentcfg.SelectionKey + " namespace, which needs an object surface; dropped")
		selection = nil
	}
	fileObj := agentcfg.DecodeSurfaceObject(surface.Codec, current)
	var hostOwned map[string]bool
	if len(selection) > 0 {
		// Which of the file's values are the HOST's, so a selection outranks them rather
		// than reading them as in-jail edits (OQ-SW1). The previous render's provenance is
		// read here, before this render overwrites it.
		hostOwned = agentcfg.HostOwnedKeys(fileObj,
			agentcfg.DecodeSurfaceObject(surface.Codec, hostBytes),
			agentcfg.DecodeSurfaceObject(surface.Codec, lastRenderBytes),
			readProvenanceRecord(e, surface.Agent, surface.Name))
		// AT THE HOST the real file is what a jail's host layer carries, and there is no host
		// layer beside it, so the same rule reads the record instead: a value the selection
		// never wrote predates it (hostSelectionBaseline, HC-D17). The rmw arm asks the same
		// function, so the two contracts apply one selection rule.
		if e.hostTarget {
			hostOwned = hostSelectionBaseline(fileObj, selectionRecord)
		}
	}
	lift, next, cleared := agentcfg.ApplySelectionReport(selection, fileObj, selectionRecord, hostOwned)
	lift = dropKeptAtProviderKeys(lift, next, contribs.providerKeyLeaves())
	if len(lift) > 0 {
		computed = mergeSurfaceRoot(computed, lift)
	}
	if next != nil {
		selectionRecord = next
	}

	surface, out, err := t.ComposeStateful(surface,
		render.Layers{HostBytes: hostBytes, Overlays: contribs.overlayLayers(), Computed: computed,
			ComputedInFull: inFull, Lists: contribs.listContribs()},
		render.State{
			CurrentBytes:      current,
			LastRenderPresent: lastErr == nil,
			LastRenderBytes:   lastRenderBytes,
			OverlayJSON:       overlayJSON,
			ListCaptureJSON:   listCaptureJSON,
			InsertRecordJSON:  insertRecordJSON,
			SelectionCleared:  cleared,
			ProviderKeys:      contribs.providerKeyLeaves(),
		})
	if err != nil {
		return nil, err
	}

	// The banner (A10 — telling an agent that hand-editing this file is the wrong move) is the
	// target's: render.Target.GeneratedHeader says why it is TOML-only and why its wording is the
	// notch's. One probe result worth keeping where the boot path can see it: a leading TOML
	// comment yields an empty overlay ({}) rather than a captured change, because the §5 diff
	// runs on decoded values. So keeping the banner out of the last_render baseline is
	// belt-and-braces on top of that, plus it keeps the sidecar a faithful record of what the
	// engine produced.
	return &statefulRender{surface: surface, path: surfacePath, current: current,
		out: out, selection: selectionRecord, header: t.GeneratedHeader(surface),
		overlayBefore: overlayJSON}, nil
}

// dropKeptAtProviderKeys is lift without every KEPT value (one the selection keeps as the user's,
// so the record does not hold it) at a top-level provider key this render drops
// (providerKeyLeaves): lifted, it would sit in the computed layer, beyond the drop's reach, and a
// Bedrock-only `/model` pick would survive claude leaving Bedrock
// (docs/design/model-lists-and-pickers.md MM-D44). Omitted, the value falls through to the
// captured overlay, where the provider-key drop removes it and says so. A value the selection
// wrote stands: the selection is the provider's own voice at the key.
func dropKeptAtProviderKeys(lift, next map[string]any, owned []agentcfg.OwnedLeaf) map[string]any {
	if len(lift) == 0 || len(owned) == 0 {
		return lift
	}
	for k, v := range lift {
		if wrote, ok := next[k]; ok && sameJSON(wrote, v) {
			continue
		}
		for _, leaf := range owned {
			if steps, err := jsonptr.Parse(leaf.Pointer); err != nil || len(steps) != 1 || steps[0] != k {
				continue
			}
			s, isString := v.(string)
			if leaf.Matches == nil || (isString && leaf.Matches.MatchString(s)) {
				delete(lift, k)
				break
			}
		}
	}
	return lift
}

// persistStatefulSurface writes what composeStatefulSurface decided: the surface file, the
// three capture sidecars, and the provenance record.
func persistStatefulSurface(e *Env, r *statefulRender) error {
	surface, out := r.surface, r.out
	// Persist the render to the surface path.
	if IsMountPoint(r.path) {
		return nil
	}
	// ⚠ THE ONE-TIME ADOPTION ARCHIVE (OQ-CO7), and it must stay FIRST. This is the only
	// write that has to happen BEFORE the surface file is touched: an adopting render
	// composes the whole file out of what the file already holds, so once the line below
	// runs there is nothing left to copy. Past the mount-point return above, because a
	// render that never reaches the file needs no net.
	//
	// It refuses rather than warns when the copy cannot be made — see archiveRefusal for
	// the argument, and note that refusing HERE is what makes "the file is untouched"
	// true rather than aspirational.
	if err := archiveAdoption(e, r); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	if err := writeInPlaceString(r.path, r.text()); err != nil {
		return err
	}
	// The render's report, not ApplySelectionReport's, once the file holds it: a clear that left it.
	noteSelectionClears(e, surface, out.SelectionCleared)

	// Persist the two sidecars (last_render matches the surface bytes exactly, so
	// the next boot's mergeDiff has a truthful baseline). The last_render sidecar
	// must be the SAME bytes written to the surface — so it goes through the same
	// surfaceText codec-aware terminator, or the next boot's diff sees a spurious
	// change on a keyless surface.
	//
	// THE STORE'S OWN MODES, from the Target. The host capture store is 0700/0600 — it sits
	// in a real home and the overlay holds whatever the user's file held that yolo's layers do
	// not, a credential included — while the jail's workspace tree stays 0755/0644. ⚠ 0600 is
	// a FILE mode: a directory without its execute bit cannot be traversed, so even the owner
	// would get EACCES opening anything in it (config-ownership.md#the-host-capture-store, measured).
	target := e.renderTarget()
	if err := os.MkdirAll(prismSidecarDir(e), target.SidecarDirMode()); err != nil {
		return err
	}
	if err := writeSidecar(target, prismLastRenderPath(e, surface.Agent, surface.Name),
		surfaceText(surface, out.LastRenderBytes)); err != nil {
		return err
	}
	// A session's own baseline now matches its file: no longer the seeded one (seededBaselineSuffix).
	_ = os.Remove(prismLastRenderPath(e, surface.Agent, surface.Name) + seededBaselineSuffix)
	// The selection record, if this surface carries a selection at all: what yolo's
	// selection mechanism wrote THIS boot, so the next boot can tell its own values
	// from the user's. Beside the last_render write for the reason
	// writeSelectionRecord gives; skipped on the mount-point early return above,
	// where no render reached the file.
	writeSelectionRecord(e, surface.Agent, surface.Name, r.selection)
	if err := writeSidecar(target, prismOverlayPath(e, surface.Agent, surface.Name),
		string(out.OverlayJSON)+"\n"); err != nil {
		return err
	}
	logOverlayChange(e, target, r)
	// The FOURTH sidecar, and only for a surface with a config-list path: the per-entry
	// capture (agentcfg.ListRecord). nil for every other surface, which then keeps exactly
	// the three files it had. Same store, same mode, same failure contract as the overlay —
	// it is the same kind of thing (durable captured edits), split out only so no overlay
	// reader mistakes it for a user key.
	if out.ListCaptureJSON != nil {
		if err := writeSidecar(target, prismListCapturePath(e, surface.Agent, surface.Name),
			string(out.ListCaptureJSON)+"\n"); err != nil {
			return err
		}
	}
	// Provenance record: the per-key winning layer Compose already computed. Additive,
	// best-effort, and empty-is-written — see writeProvenanceRecord for why each of the
	// three matters.
	if out.Result != nil {
		writeProvenanceRecord(e, surface.Agent, surface.Name, out.Result.Provenance)
	}
	writeStatefulInsertRecord(e, surface, out)
	noteProviderKeyDrops(e, surface, out.ProviderKeyDrops)
	noteCapturedOverlay(e, surface, out)
	noteRepairedValues(e, out)
	for _, n := range out.ListNotes {
		e.warn(n)
	}
	return nil
}

// noteCapturedOverlay prints a one-line boot notice when a surface renders with a
// NON-EMPTY capture overlay. It is the boot-time half of `yolo config ls`: an
// overlay outranks the host layer permanently, so a divergence that is only
// recorded in a sidecar is invisible state — the notice makes it something the
// user sees at the moment it is applied, with the command that explains it.
//
// Deliberately quiet in the normal case (an empty overlay says nothing), and
// deliberately not a warning: capture is a supported mode, not a fault.
func noteCapturedOverlay(e *Env, surface manifest.Surface, out *agentcfg.StatefulOutput) {
	if out == nil || e.Stderr == nil {
		return
	}
	if n := overlayEntryCount(out.OverlayJSON); n > 0 {
		unit := "keys"
		if n == 1 {
			unit = "key"
		}
		e.warn(fmt.Sprintf("%s: %d %s from captured in-jail edits (yolo config diff %s)",
			surface.Path, n, unit, surface.Agent))
	}
	// The per-entry half: list entries an in-jail edit added or removed at a config-list
	// path. Counted separately because they are entries, not keys, and a user reading "1
	// key" for a list they appended three packages to would be misled.
	if n := agentcfg.ListCaptureEntryCount(out.ListCaptureJSON); n > 0 {
		unit := "entries"
		if n == 1 {
			unit = "entry"
		}
		e.warn(fmt.Sprintf("%s: %d list %s from captured in-jail edits (yolo config diff %s)",
			surface.Path, n, unit, surface.Agent))
	}
}

// noteRepairedValues announces every rejected value THIS stateful render removed from the
// surface's capture overlay (agentcfg/rejectedvalues.go).
//
// IT IS NOT SUPPRESSIBLE AND IT IS NOT AN OPTION. The repair is a one-shot mutation of the
// user's own captured config state, taken without asking, so the notice IS the mechanism's
// trust boundary — the same standing rule the launch's pack banners hold (`packhostgrants.go`:
// "the boundary today is DISCLOSURE, not consent"), and the same reason a decision taken
// silently is the defect here rather than the decision (see internal/cli/run's
// flock_test.go's silent-hang naming for the class).
//
// A WARNING, not a note, and the difference from noteCapturedOverlay right above is
// deliberate: capture is a supported mode reporting a divergence the user created, while this
// reports a value YOLO shipped that broke the program and state yolo has just edited on the
// user's behalf. One of those is information and the other is an apology.
//
// Placed in the PERSIST half so the sentence is only ever spoken about a write that happened:
// the host notch's observe posture composes without persisting, and a repair it merely decided
// shows up there as the surface's own "would change" line rather than as a claim that yolo
// edited a file it did not touch.
func noteRepairedValues(e *Env, out *agentcfg.StatefulOutput) {
	if out == nil {
		return
	}
	noteRepairs(e, out.Repairs, "the captured in-jail edits for this surface")
}

// noteRepairs is the one printer both notches use — the stateful overlay repair and the rmw
// file repair — so the two cannot describe the same mutation in different words. The SENTENCE
// is agentcfg.Repair.Describe's; this only decides where it goes and how loud it is.
func noteRepairs(e *Env, repairs []agentcfg.Repair, where string) {
	for _, r := range repairs {
		e.warn("repaired " + r.Describe("removed", where))
	}
}

// overlayEntryCount reports how many captured entries an overlay sidecar holds: the
// key count for an object surface, and 1 for a non-empty KEYLESS surface (raw or
// lines, whose overlay is a whole-file scalar or list — such a file has exactly one
// "key", itself). 0 means the overlay contributes nothing.
func overlayEntryCount(overlayJSON []byte) int {
	if len(bytes.TrimSpace(overlayJSON)) == 0 {
		return 0
	}
	var v any
	if err := json.Unmarshal(overlayJSON, &v); err != nil || v == nil {
		return 0
	}
	switch t := v.(type) {
	case map[string]any:
		return len(t)
	case []any:
		if len(t) == 0 {
			return 0
		}
		return 1
	case string:
		if t == "" {
			return 0
		}
		return 1
	default:
		return 1
	}
}

// surfaceText is render.SurfaceText under this package's name — the boot path's spelling
// of the rule, kept so the call sites here read as they did while the RULE lives in one
// place. It moved because internal/cli held a hand-copy of it (pureRenderText, whose
// docstring said so), and two spellings of "what bytes does a render produce" is how the
// file and its §5 baseline come to disagree.
func surfaceText(surface manifest.Surface, encoded []byte) string {
	return render.SurfaceText(surface, encoded)
}

// renderSurfaceStatelessSurface is the surface-taking core of the stateless
// render. Unlike renderSurfaceComputed it accepts hostBytes: host_files
// readonly/copy/once modes seed the `host` layer from a /ctx mount (or inline
// content), and dropping that layer would compose only defaults<computed<managed
// — silently losing the file's actual content. It writes ONLY the surface file
// (no sidecars) and returns the Result so a caller can chmod or inspect it.
func renderSurfaceStatelessSurface(e *Env, surface manifest.Surface, hostBytes []byte, computed map[string]any, contribs *surfaceContribs) (*agentcfg.Result, error) {
	t := e.renderTarget()
	surface, res, err := t.Compose(surface, // A11 (${workspace}) is the target's, see the stateful core
		render.Layers{HostBytes: hostBytes, Overlays: contribs.overlayLayers(), Computed: computed,
			Lists: contribs.listContribs()})
	if err != nil {
		return nil, err
	}

	surfacePath := t.SurfacePath(surface)
	if IsMountPoint(surfacePath) {
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(surfacePath), 0o755); err != nil {
		return nil, err
	}
	if err := writeInPlaceString(surfacePath, t.FileText(surface, res.Encoded)); err != nil {
		return nil, err
	}
	return res, nil
}

// missingSurfaceError is returned when a requested builtin surface is absent —
// a programmer error (the manifest and the caller disagree), surfaced loudly.
type missingSurfaceError struct{ agent, name string }

func (e *missingSurfaceError) Error() string {
	return "agentcfg builtin manifest missing surface " + e.agent + "/" + e.name
}

// expandHomePath expands a leading "~/" in a manifest surface path against the Env's
// resolved Home (the jail home, or the native-macOS home), by projecting the Env onto its
// Target and asking that. It used to say it "mirrors internal/cli.expandHome" — the mirror
// is gone: render.Target.ExpandHome is the one resolver, and internal/cli's expandHome
// reaches the same code through a Target of its own.
func expandHomePath(e *Env, p string) string {
	return e.renderTarget().ExpandHome(p)
}

// renderSurfaceRMWSurface is the surface-taking core of the RMW render, so a
// PACK-DECLARED surface reaches the identical mechanism a builtin does. See
// renderSurfaceRMW for what RMW is and why it exists.
//
// computed is the surface's derived dynamic layer (the MCP-server block in
// ~/.claude.json). yolo OWNS each top-level key of it — it regenerates the block
// wholesale from config every boot, exactly like every other agent's MCP surface
// does (regenerate-don't-reconcile). A server the user added at USER scope through
// the agent's own UI is overwritten; the boot notes what it dropped so it is not
// silent. This replaced the sidecar-tracked `reconcile` mechanism (OQ12 (d)): a
// one-of-a-kind stateful special case for Claude, against "config is the source
// of truth". Pass nil computed for a plain RMW surface with no dynamic table.
//
// overlays are the config-overlay layers other packs contribute. On an RMW surface they
// are ASSERTED (force-written), not merely defaulted, because an overlay's body says
// `managed` — a contributor asserting a key means "keep this key at this value", so
// fill-if-absent would make the fzf case work once and then never update. They are
// applied FIRST so both the derived tables and the owner's own managed layer still win
// their keys, which is the §5 precedence (config-overlay < computed < managed) expressed
// in the one mode that has no layer fold to express it with.
//
// CODEC-AWARE at both ends, via surfacecodec.go. It used to be unconditionally JSON — read
// with loadObject (which silently yields {} for anything it cannot parse) and written with
// dumpJSONIndent2 — which was invisible while the only RMW surfaces the JAIL rendered were
// JSON, and destructive the moment `yolo host apply` made every surface RMW: a codex user's
// TOML config.toml was read as "no keys at all" and rewritten as JSON, so every key they
// owned disappeared. Now the surface's declared codec decides the decode AND the encode, and
// a file yolo cannot parse is REFUSED (returned as *rmwRefusedError, file untouched) rather
// than replaced from an empty object.
func renderSurfaceRMWSurface(e *Env, surface manifest.Surface, computed map[string]any, contribs *surfaceContribs) error {
	r, err := composeRMWSurface(e, surface, computed, contribs)
	if err != nil {
		return err
	}
	surface, path := r.surface, r.path
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := writeInPlaceString(path, r.text); err != nil {
		return err
	}
	// The config-list insert record, AFTER the file write it describes: a record naming
	// entries the file never received would have the next render remove or decline them.
	writeListRecord(e, surface, r.lists)
	// The repair decided in the compose has now landed in the file. Announce it — see
	// noteRepairedValues for why this is never suppressible.
	noteRepairs(e, r.repairs, "the file")
	// Record which layer won each key — at the notches whose census says THIS MECHANISM is
	// the one that records (render.ModeSet). True at an owned host, false in a jail, and the
	// asymmetry is precisely the shape of the bug it fixes.
	//
	// In a JAIL, `rmw` keeping no sidecar is a documented design decision
	// (pack-config-collaboration.md §8): rmw is one mode among four, and the surfaces that
	// matter there are `stateful`, which do record. So an absent record on a jail rmw
	// surface is expected, `config diff` says exactly that, and adding one here would both
	// falsify that message and put a new write on the A12-fatal boot path for no gain.
	//
	// At the HOST notch the record is the only per-home mark yolo leaves for an rmw surface,
	// and `--revert` consumes it. Under the retired `assert` rmw was the ONLY mode there (pure
	// RMW by resolved decision, OQ-4), so "rmw records nothing" meant "the host records
	// nothing", which is what left `config diff` inferring a winner from declarations and
	// reporting an overlay as having LOST a key it in fact WON. Under `own` a surface its pack
	// declares `rmw` still runs here, and records for the same reasons (render.HostOwnedModes).
	//
	// ASKED OF THE CENSUS rather than of the Kind (plan §6b D2 / Q8). This was
	// `KindOf() == render.KindHost` — the codebase's only live KindHost special-case — and
	// the two spellings agree for every notch that exists. What the census adds is that the
	// two paragraphs above are now DATA a new notch has to answer for: `guest` reads
	// undecided (records nothing) until Phase 7 states its policy, instead of inheriting
	// whichever side of an equality test its Kind happened to fall on.
	//
	// AFTER the surface write, so a provenance failure cannot cost the render; derived
	// rather than read from a Result, because rmw has no layer fold to produce one.
	if e.renderTarget().Modes().Records(manifest.ModeRMW) {
		// The PREVIOUS record, read at the notch that keeps one. It is what makes a key
		// whose owning layer has gone away distinguishable from a key the user wrote — the
		// correct attribution exists only in the record one apply earlier, so a derivation
		// that ignored it would launder yolo's own output into "the user set this" on the
		// very next apply. See rmwProvenance's `previous` parameter.
		writeProvenanceRecord(e, surface.Agent, surface.Name, r.provenance(e, computed, contribs))
	}
	return nil
}

// rmwRender is one composed rmw surface: the file text a write would put at path, and what
// the write's bookkeeping needs beside it. It is the rmw twin of statefulRender, and it exists
// for the same reason: an OBSERVE caller (`yolo config render --at host`, which previews what
// `yolo host apply` writes) must be handed THE WRITE'S OWN BYTES, and the honest way to get
// them is to run the compose the writer runs and stop before the write. A preview that
// re-derived the file from the surface's layers would be a second model of the write
// (docs/plans/notch-convergence.md item 23, row D5).
type rmwRender struct {
	surface manifest.Surface // after ${workspace} substitution — what actually composed
	path    string           // the destination, home-expanded for this target
	text    string           // the exact file content the write puts at path
	repairs []agentcfg.Repair
	lists   rmwListOutcome
	// present and intact are the provenance snapshots taken BEFORE the layer fold: the file's
	// own top-level keys, and which of them still hold exactly their `defaults` value.
	present []string
	intact  map[string]bool
}

// provenance is the per-key record the write keeps at a notch whose census records rmw
// (render.ModeSet.Records): which layer won each key. It reads the PREVIOUS record, so it
// must be computed before the write replaces it.
func (r *rmwRender) provenance(e *Env, computed map[string]any, contribs *surfaceContribs) map[string]string {
	// The host's computed LEAVES are the computed layer's too: each top-level key one lands
	// under reads `computed`, at the record's top-level grain, so a leaf yolo stops asserting
	// is retired as `retired:computed` rather than laundered into the user's (HC-D10 rule 4).
	// rmwProvenance labels an OBJECT-valued computed key, so each leaf key joins the map it
	// reads as one — this copy is the record's, never the write's.
	if leaves, _ := contribs.leafLayer(); len(leaves) > 0 {
		withLeaves := make(map[string]any, len(computed)+len(leaves))
		for k, v := range computed {
			withLeaves[k] = v
		}
		for k := range leaves {
			if _, set := withLeaves[k]; !set {
				withLeaves[k] = map[string]any{}
			}
		}
		computed = withLeaves
	}
	return rmwProvenance(r.surface, r.present, r.intact, computed, contribs.overlayLayers(), r.lists,
		readProvenanceRecord(e, r.surface.Agent, r.surface.Name))
}

// composeRMWSurface is the PURE half of the rmw render: read the file, repair yolo's own
// unloadable values, fold the layers, encode. It writes nothing — not the file, not a parent
// directory, not a record — so it is safe in the observe posture. renderSurfaceRMWSurface is
// this plus the write, which is what makes a preview built on it byte-identical to the file.
func composeRMWSurface(e *Env, surface manifest.Surface, computed map[string]any, contribs *surfaceContribs) (*rmwRender, error) {
	surface = agentcfg.SubstituteWorkspace(surface, e.WorkspaceDir())

	// Codec gate FIRST, before any mkdir: a surface whose codec cannot round-trip through
	// RMW must leave no trace at all, not an empty parent directory.
	if refusal := rmwCodecRefusal(surface); refusal != nil {
		return nil, refusal
	}
	path := expandHomePath(e, surface.Path)
	orig, obj, before, err := readRMWSource(surface, path)
	if err != nil {
		return nil, err
	}
	// THE ONE-SHOT REPAIR (agentcfg/rejectedvalues.go), and it must run HERE — before the
	// two snapshots below and before the layer writes.
	//
	// This is the notch where the value is frozen HARDEST. An rmw render reads the file
	// back as its `host` layer, so a value yolo wrote as a `defaults` fill on an earlier
	// apply reads as the user's from the next apply on (rmwProvenance's `host` pass) and
	// no later default will ever displace it. Deleting the key here makes the three lines
	// that follow tell the truth about it: `present` no longer claims it for `host`,
	// `intact` no longer sees a filled default, and applyRMWLayers fills the CURRENT
	// default into the same object — so the file gets the fixed value and the provenance
	// record reads `defaults`, which is where a fill-if-absent key belongs.
	//
	// Reported after the write, not here: a refusal further down leaves the file
	// untouched, and announcing a mutation that did not land is worse than not announcing.
	repairs := agentcfg.RepairRejected(surface, obj)
	// The file's own top-level keys BEFORE the render, snapshotted for provenance: on an
	// rmw surface the existing content is the `host` layer, and it beats defaults
	// (fill-if-absent) while losing to everything yolo force-writes. Taken here because
	// the writes below mutate obj in place.
	present := obj.Keys()
	// Which of those keys still hold exactly what the `defaults` layer declares. Snapshotted
	// here for the same reason `present` is — the defaults write below fills into obj in
	// place, so after it every default key trivially matches and the measurement is worthless.
	// See intactDefaults for what the answer is used for.
	intact := intactDefaults(surface, obj)

	lists, err := applyRMWLayers(e, surface, obj, computed, contribs)
	if err != nil {
		return nil, err // a config-list type conflict: refused, and nothing has been written
	}

	text, err := encodeSurfaceObject(surface, obj, orig, before)
	if err != nil {
		return nil, err
	}
	return &rmwRender{surface: surface, path: path, text: text, repairs: repairs, lists: lists,
		present: present, intact: intact}, nil
}

// readProvenanceRecord loads the record a PREVIOUS render of this surface left, as
// key → winning layer, or nil when there is nothing trustworthy to read.
//
// FAIL-SAFE IS THE CONTRACT, and it is why this returns nil rather than an error. Its one
// caller uses the result to decide which keys yolo may still claim as its own output; so
// every unreadable state — no record, no path, an I/O failure — must mean "prove nothing",
// which leaves every key attributed exactly as a first-ever apply would attribute it (the
// file's content is the user's). A record cannot claim a key by being broken.
//
// Corruption inside a readable file is handled one line at a time rather than by rejecting
// the file: agentcfg.ParseProvenanceRecord skips any line without a tab, and the caller
// only honors layers agentcfg.LayerAsserted recognizes — a closed set of exact tokens. So
// garbage yields no claims while the intact lines around it still count, which is strictly
// better than letting one bad byte relaunder every key in the surface.
func readProvenanceRecord(e *Env, agent, name string) map[string]string {
	path := prismProvenancePath(e, agent, name)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return agentcfg.ParseProvenanceRecord(data)
}

// rmwProvenance derives the per-key winning layer for an RMW render, by REPLAYING the
// write order the function above performs.
//
// It has to be derived rather than read off a Result, and that is the whole reason this
// exists: `rmw` has no layer fold — it merges each layer into whatever is in the file, in
// order — so Compose never runs and there is no Result.Provenance to persist. Without
// this, the one mode the HOST notch uses for every surface (`yolo host apply` is pure RMW by
// resolved decision) would be the one mode that records nothing, which is exactly the gap
// that let `config diff` state the opposite of what happened.
//
// Built in ASCENDING precedence so a later layer overwrites the attribution, mirroring
// both the write order and Compose's own fold:
//
//	defaults < host (the file's existing content) < config-overlay < computed < managed
//
// RETIREMENT is the one thing here that is not a replay of this render, and it is not an
// exception to the ordering so much as a correction applied after it. A key the file HAS and
// no live layer claims gets `host` from the pass above — correct for a key the user wrote,
// and a lie for one yolo wrote last apply for a pack that has since been dropped from
// config. `previous` is what tells the two apart, and the retirement pass rewrites only the
// keys it can prove yolo force-wrote (agentcfg.LayerAsserted). See RetiredLayer.
//
// Per TOP-LEVEL key, matching Compose's documented contract — a layer that sets a NESTED
// key claims the whole top-level key, so an overlay contributing a sibling under a parent
// the owner also manages reads as `managed`, exactly as it would on a stateful surface.
// One coarseness in both places beats two different ones, since one reader serves both.
//
// ── SECOND OF TWO "which layer won" derivations. UNIFY AT THE THIRD, not before. ──
//
// The other is agentcfg.Compose (internal/agentcfg/compose.go), which folds the layer stack.
// The duplication is DELIBERATE and was ruled on
// (docs/reference/pack-system.md#two-provenance-derivations): forcing one implementation means
// either handing RMW a synthetic layer stack it does not have, or making Compose simulate
// sequential writes — both more fiction than the duplication.
//
// What keeps them honest meanwhile is the shared-corpus parity table
// (provenanceparity_test.go): one set of layer/key fixtures asserted against BOTH, so a
// divergence in OUTCOME fails, not merely one in shape. It also RECORDS the two places the two
// renders genuinely differ (a scalar `computed` key, and an overlay null tombstone) — in both
// the record is truthful about the file its own notch wrote, so closing the gap means changing
// a render, not a derivation.
//
// THE TRIGGER: a THIRD derivation. The likely one is the `guest` notch (env-manager Phase 7,
// unbuilt) — it renders into a real home like the host but keeps a workspace like the jail, so
// it may need a derivation of its own. That is the moment to unify all three (rule of three
// applied, rather than an abstraction guessed from two cases). If you are here adding it, this
// note and its twin on Compose are the two sites to collapse.
//
// ── PARAMETERS ─────────────────────────────────────────────────────────────────────────
//
// previous is the record a prior render of this surface left (nil for a first-ever apply, or
// whenever the record cannot be trusted — see readProvenanceRecord). It is consulted ONLY by
// the two CORRECTION passes at the end (keepFilledDefaults, retireUnclaimed), and only to keep
// an attribution the record already made; nothing about this render's own outcome is read from
// it. That containment is what keeps the parity claim above intact: on the first render into a
// fresh home `previous` is nil, both passes are no-ops, and this function is the pure
// write-order replay the shared corpus compares against Compose.
//
// intact names the default keys the file's PRE-RENDER content already satisfies, measured by
// the caller (intactDefaults). Like `previous` it is read only by a correction pass, and for
// the same reason: it answers a question about a file yolo wrote EARLIER, which a replay of
// this render cannot see.
func rmwProvenance(surface manifest.Surface, present []string, intact map[string]bool,
	computed map[string]any, overlays []agentcfg.Overlay, lists rmwListOutcome,
	previous map[string]string) map[string]string {
	prov := map[string]string{}
	// defaults: the floor, and only where the key was absent — the `host` pass below
	// corrects the ones the file already had, which is what fill-if-absent means.
	if defaults, isMap := surface.Defaults.(map[string]any); isMap {
		for k := range defaults {
			prov[k] = agentcfg.LayerDefaults
		}
	}
	// The file's own content: on rmw the existing file IS the host layer. Recorded for
	// every key it had, including the ones yolo never declares — "this key is yours, yolo
	// did not set it" is a real answer to "why does this file say that".
	for _, k := range present {
		prov[k] = agentcfg.LayerHost
	}
	for _, ov := range overlays {
		layer, isMap := ov.Data.(map[string]any)
		if !isMap {
			continue
		}
		for k := range layer {
			prov[k] = agentcfg.OverlayLayer(ov.Pack)
		}
	}
	// config-list: a top-level key ONLY the list step created — Compose's label for the same
	// case, after the same layers (a key a lower layer held keeps that layer's label). Never
	// asserted, so no retirement or revert removes the whole array on its strength.
	for _, k := range lists.created {
		if _, set := prov[k]; !set {
			prov[k] = agentcfg.LayerConfigList
		}
	}
	// Only OBJECT-valued computed keys are dynamic managed tables, matching
	// regenerateManagedTables — a non-object computed value is skipped there, so claiming
	// it here would attribute a write that never happened.
	for k, v := range computed {
		if _, isObj := v.(map[string]any); isObj {
			prov[k] = agentcfg.LayerComputed
		}
	}
	if managed, isMap := surface.Managed.(map[string]any); isMap {
		for k, v := range managed {
			if v == nil {
				continue // an RFC-7386 tombstone asserts no value to attribute
			}
			prov[k] = agentcfg.LayerManaged
		}
	}
	return retireUnclaimed(keepListCreated(keepFilledDefaults(prov, previous, intact), previous,
		lists.topKeys()), previous)
}

// keepListCreated keeps a key the list step CREATED on an earlier render labelled
// `config-list` on the renders after it, where the file already holds it and the `host`
// pass would otherwise claim it for the user. The same blind spot keepFilledDefaults closes,
// with the same evidence (the previous record) and the same restriction to a key that is
// still a list path this render — so a list the user took over by hand after its pack left
// reads as theirs. On a first render `previous` is nil and this is a no-op, which keeps the
// parity corpus a pure write-order replay.
func keepListCreated(prov, previous map[string]string, listKeys map[string]bool) map[string]string {
	for k, layer := range prov {
		if layer == agentcfg.LayerHost && listKeys[k] && previous[k] == agentcfg.LayerConfigList {
			prov[k] = agentcfg.LayerConfigList
		}
	}
	return prov
}

// keepFilledDefaults undoes the `host` guess for a key that is only IN the file because yolo's
// own `defaults` layer filled it, and that the user has not changed since.
//
// THE DEFECT (V2, `yolo host apply` is not whole-home idempotent). The `host` pass above reads the
// existing file as the user's layer, which is right for a file the user wrote and wrong for the
// part of it yolo wrote LAST APPLY. A default key is absent on apply 1 — so it records
// `defaults` — and present on apply 2, because the apply-1 write put it there, so it records
// `host`. Nothing changed but the record did, and it converged only from apply 3 on. Two runs
// over one unchanged config produced two different homes, which destroys the only thing an
// apply report is for: telling "something changed" apart from "the tool is unsettled".
//
// It is the same shape as retireUnclaimed's defect and takes the same evidence — the previous
// record — because it is the same blind spot: `present` cannot distinguish content the user
// authored from content this command emitted, and only the earlier record can.
//
// THREE CONDITIONS, and each one is load-bearing:
//
//	this render says `host`   The one attribution that is a guess. A key a live layer still
//	                          claims (managed/computed/an overlay) was attributed by the passes
//	                          above and is none of this pass's business.
//	previously `defaults`     The proof that yolo FILLED the key rather than found it. Without
//	                          it, a file the user wrote whose value happens to equal the
//	                          declared default would be quietly reattributed to yolo — and on a
//	                          first render `previous` is nil, so the pass cannot fire at all,
//	                          which is what keeps the parity corpus a pure write-order replay.
//	still AT the default      intactDefaults. `defaults` is fill-if-absent: yolo writes the
//	                          value once and the key is the user's to change from then on. The
//	                          moment their value differs, `host` is the true answer again and
//	                          this pass must not fight it.
//
// It runs BEFORE retireUnclaimed, which only rewrites keys still reading `host` — so a key this
// pass hands back to `defaults` is correctly out of retirement's reach. It was never in it
// anyway: agentcfg.LayerAsserted excludes `defaults` precisely because a filled default is not
// yolo's output to retire.
func keepFilledDefaults(prov, previous map[string]string, intact map[string]bool) map[string]string {
	for k, layer := range prov {
		if layer != agentcfg.LayerHost || !intact[k] {
			continue
		}
		if previous[k] == agentcfg.LayerDefaults {
			prov[k] = agentcfg.LayerDefaults
		}
	}
	return prov
}

// intactDefaults reports which of the surface's declared default keys the file ALREADY
// satisfies — i.e. which ones the fill-if-absent write below would leave untouched.
//
// Measured against the PRE-RENDER object, which is the only moment the answer means anything:
// applyRMWLayer fills the defaults into that same object, so afterwards every default key is
// satisfied by construction and the measurement degenerates to "yes".
//
// SATISFIED, not equal, and the difference only shows on a nested default. applyRMWLayer
// recurses into an object-valued default and fills each absent LEAF, so "the default still
// stands" means every leaf it declares is present with the declared value — a sibling key the
// user added under the same parent does not make the default any less intact. Mirroring the
// writer's own recursion is what keeps this a measurement of that write rather than a second,
// subtly different rule.
//
// Values are compared through jsonx.Plain because the two sides arrive from different decoders:
// the declared layer from a stdlib decode of pack.json (numbers as float64), the file from
// jsonx/tomlx (integer literals preserved as their own type). Comparing the raw values would
// report a difference for `1` versus `1` and quietly disable the fix for every integer default.
func intactDefaults(surface manifest.Surface, obj *jsonx.OrderedMap) map[string]bool {
	defaults, isMap := surface.Defaults.(map[string]any)
	if !isMap {
		return nil
	}
	intact := map[string]bool{}
	for k, want := range defaults {
		have, present := obj.Get(k)
		if !present {
			continue // absent: the fill is a real write, and `defaults` is already the answer
		}
		if defaultSatisfied(jsonx.Plain(have), want) {
			intact[k] = true
		}
	}
	return intact
}

// defaultSatisfied reports whether `have` (in jsonx.Plain form) already carries everything the
// declared default `want` asserts. See intactDefaults for why this mirrors applyRMWLayer.
func defaultSatisfied(have, want any) bool {
	if sub, isObject := want.(map[string]any); isObject {
		hm, isObject := have.(map[string]any)
		if !isObject {
			return false
		}
		for k, v := range sub {
			hv, present := hm[k]
			if !present || !defaultSatisfied(hv, v) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(have, want)
}

// retireUnclaimed rewrites the attributions this render derived so a key yolo FORCE-WROTE for
// a layer that has since stopped claiming it reads as `retired:<that layer>` instead of
// `host`.
//
// THE DEFECT (host-pack-drop-cleanup.md, "The real defect: provenance laundering"). rmw
// derives `host` for every key the existing file has, then upgrades the ones a live layer
// claims. That is right for a key the user wrote and wrong for one YOLO wrote: drop the pack
// whose config-overlay contributed `fileSuggestion` and, on the next apply, the key is still
// in the file and no layer claims it, so the record flips from `config-overlay:dropme` to
// `host`. yolo's own output is relabelled as user content — and self-reinforcingly, since
// every mechanism that then asks "did yolo write this?" answers no. The previous record is
// the only place the true answer survives, so this pass carries it forward.
//
// The three conditions a key must meet, each one closing a way to get this wrong:
//
//	this render says `host`   Anything yolo still claims (managed/computed/a live overlay) is
//	                          attributed by the passes above and must not be touched — a
//	                          re-added pack's key goes straight back to its overlay label.
//	                          Restricting to `host` also means the pass can only ever
//	                          overwrite the ONE attribution that is a guess.
//	previously ASSERTED       agentcfg.LayerAsserted: managed, computed, or a config-overlay.
//	                          Never `host` (retiring the user's own key is the same laundering
//	                          in reverse, and the direction that costs something) and never
//	                          `defaults`, which is fill-if-absent — yolo writes it once and
//	                          the value is the user's from then on.
//	still in the file         A key the file no longer has is simply gone; there is nothing
//	                          left to attribute, and inventing an entry for it would report a
//	                          key the reader cannot find.
//
// Retirement is STICKY, deliberately: `retired:X` is itself an asserted-through label, so a
// key stays retired across later applies rather than laundering one apply later than it used
// to. Reached via RetiredOf so the label keeps naming the ORIGINAL layer instead of nesting
// into retired:retired:X.
//
// A nil `previous` (first apply, or an unreadable record) proves nothing and changes nothing —
// the fail-safe the caller's contract rests on.
func retireUnclaimed(prov, previous map[string]string) map[string]string {
	for k, layer := range prov {
		if layer != agentcfg.LayerHost {
			continue
		}
		was, seen := previous[k]
		if !seen {
			continue
		}
		if last, wasRetired := agentcfg.RetiredOf(was); wasRetired {
			prov[k] = agentcfg.RetiredLayer(last) // already retired: keep naming the original
			continue
		}
		if agentcfg.LayerAsserted(was) {
			prov[k] = agentcfg.RetiredLayer(was)
		}
	}
	return prov
}

// regenerateManagedTables replaces each dynamic managed table on an RMW surface
// (the `mcpServers` block) with the derived layer, wholesale — yolo owns the key,
// so its previous content is disposable output, not state to preserve.
//
// Each top-level key of `computed` whose value is an object is a managed dynamic
// table: its block is cleared and rewritten from the derived value. This is
// "regenerate, don't reconcile" (§2 principle 1) for the one RMW surface with a
// dynamic table. A server present in the file but absent from the derived layer is
// REMOVED: it was either yolo's from a prior boot (stale) or a server the user
// added through the agent's UI at user scope (which belongs in yolo's
// `mcp_servers` config, reaching every agent). Either way it is dropped, and the
// drop is announced (noteDroppedManagedEntries) so it is never a silent surprise.
// Local-scope servers (nested under a project path, not the top-level key) and the
// project `.mcp.json` are untouched — yolo only ever writes this one top-level key.
//
// ⚠ IT DOES NOT READ THE CO13 DECLARATION (ctx.in_full, luahook.DeriveOutput.InFull), so on
// the jail path a table the derive does NOT declare in full is regenerated whole here too,
// while the stateful adoption and the host's table probe (hostTableKeys) claim only its
// leaves. Unobservable for the shipped packs — every object-valued key a shipped rmw
// surface's derive returns is declared — and left so on purpose: whether rmw should assert
// such a table's leaves or skip it is a ruling, not a guess
// (docs/reference/config-ownership.md, "Built 2026-09-25 — what shipped").
func regenerateManagedTables(e *Env, surface manifest.Surface, obj *jsonx.OrderedMap, computed map[string]any) {
	for _, to := range sortedKeys(computed) {
		table, isObj := computed[to].(map[string]any)
		if !isObj {
			continue // only object-valued derived keys are dynamic tables
		}
		dest := setDefaultMap(obj, to)
		noteDroppedManagedEntries(e, surface, to, dest, table)
		// Clear the block and rewrite it from the derived layer, deterministically. Over a
		// COPY of the keys: Keys() is the map's own slice and Delete shifts it in place, so
		// ranging over it directly steps over every other entry — with a, b, c in the file,
		// b survived while the loss report named all three dropped.
		for _, existing := range slices.Clone(dest.Keys()) {
			dest.Delete(existing)
		}
		names := make([]string, 0, len(table))
		for name := range table {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			dest.Set(name, table[name])
		}
	}
}

// dropRemedyUserConfig is the user config as the boot drop notice names it: the host path, as
// a reader on the host types it, beside the workspace's config file.
const dropRemedyUserConfig = "your user config (`yolo config set <key> <value> --user`)"

// envFileAddCommand is the command that lists a dotenv file whose variables every launch reads,
// for the boot notices that name it. It writes either config format.
const envFileAddCommand = "yolo config add env.files <file> --user"

// noteDroppedManagedEntries prints a one-line boot notice for each entry in the
// existing managed block that config does not (re)assert — the visible-drop
// requirement of OQ12 (d). Quiet when nothing is dropped. Not a warning: dropping
// a stale/hand-added entry is the intended behavior, but a user who added a server
// through the agent's UI must be told where it went, with the fix.
//
// THE REMEDY IS THE TABLE'S, NOT THE MCP CLASS'S. A derive builds each table from the
// config's own tables (manifest's Source* names, the ctx the derive reads), so the one
// declaration that keeps a dropped entry is in the config table its kind lives in. Core
// cannot say which table a pack's derive reads for a key — no declaration says so, and
// core knows no vendor's key names — so the remedy names the dropped table and each kind's
// home (manifest.EntryKindHomes, the one spelling the host's mcpEntryRemedy shares), the
// remedy-contract form the host gives the same loss class
// (docs/reference/report-tiers.md, the remedy contract; HC-D20). It used to hardcode
// `mcp_servers` whatever table it named, which keeps nothing for an LSP or provider table
// (docs/reference/diagnostics-past-the-boundary.md#dropped-managed-table-entry-remedy).
//
// Unlike the host's, it offers no `config-overlay` alternative, because in a jail one does
// not keep the entry: an rmw render asserts overlays FIRST and the regeneration below then
// clears the table (applyRMWLayers), so the overlay's entry is the one this notice reports.
//
// A SERVER CAPABILITY-DRIVEN DELIVERY WITHHELD IS NOT "NOT IN CONFIG", and gets a line of its
// own (noteWithheldMCPEntries). It is declared under `mcp_servers`, and the derive never saw it
// because the agent's active source does the job its `provides` names (luahook's
// eligibleMCPServers), so the declare-it remedy below changes nothing for it: MEASURED
// 2026-10-01, a launch on kilo wrote the server and the next one on claude's own login told the
// reader to declare what was declared (docs/reference/mcp-configuration.md). Which names the
// boundary withheld is recorded per surface by the render step that ran the derive
// (Env.recordMCPWithheld). Matched by NAME in whichever table lost the entry, because core
// cannot say which table a derive builds from its MCP servers; a derive that renames its
// servers leaves its withheld ones under the remedy below, as before.
func noteDroppedManagedEntries(e *Env, surface manifest.Surface, key string, dest *jsonx.OrderedMap, table map[string]any) {
	if e.Stderr == nil {
		return
	}
	withheld := e.mcpWithheld[surface.Key()]
	// The requires_env gate's removals are named only in the table built from MCP servers. Core
	// cannot say which table that is (a derive names its own keys), so this matches by NAME, as
	// the withheld record does; a gated server a derive renames keeps the declare remedy.
	gatedVars := e.mcpGatedFor(surface.Agent)
	var dropped, held, gated []string
	for _, name := range dest.Keys() {
		if _, kept := table[name]; kept {
			continue
		}
		if _, isRemoteWithheld := e.remoteMCPWithheld[surface.Agent][name]; isRemoteWithheld {
			continue // the remote-form notice names this declared server once after all surfaces render
		}
		if _, isPlatformWithheld := e.mcpPlatformWithheld[surface.Key()][name]; isPlatformWithheld {
			continue // gated on another provider platform (OQ-BR22)
		}
		if _, isSuperseded := e.mcpSuperseded[surface.Agent][name]; isSuperseded {
			continue // the superseded notice names this declared server once after all surfaces render (BWS-D3)
		}
		if _, isHeld := withheld.servers[name]; isHeld {
			held = append(held, name)
		} else if _, isGated := gatedVars[name]; isGated {
			gated = append(gated, name)
		} else {
			dropped = append(dropped, name)
		}
	}
	noteWithheldMCPEntries(e, surface, key, held, withheld)
	noteGatedMCPEntries(e, surface, key, gated, gatedVars)
	if len(dropped) == 0 {
		return
	}
	sort.Strings(dropped)
	// The table is named as what yolo rebuilds, never as where to declare: "under the table
	// <key>" read as an instruction to add the agent's own key to yolo-jail.jsonc, which no
	// config table is called.
	//
	// THE USER CONFIG FIRST, as the host's remedy and the remedy contract's group key have it:
	// it is the one file every kind may be declared in whole. A workspace config refuses a
	// provider's endpoints, key variable and platform (config.validateProviderCredentialScope),
	// so naming yolo-jail.jsonc alone sent a dropped provider to a refusal. The workspace file
	// stays named, because an MCP or LSP server is accepted there and it is the one an agent in
	// the jail can edit. The user config is spelled as the host path: in a jail, ~/.config is
	// the jail's own copy, not the file the launch reads.
	//
	// The workspace file is named as the loader resolves it (config.ResolveWorkspaceConfigPath):
	// `yolo-jail.jsonc` beside a `yolo-jail.json` would be a new file shadowing the user's config.
	_, wsConfigName := config.ResolveWorkspaceConfigPath(e.WorkspaceDir(), config.WorkspaceConfigName)
	fmt.Fprintf(e.Stderr, "%s/%s: dropping from %s (not in config): %s "+
		"— yolo rebuilds %s from its config at every boot; to keep it, declare it in "+
		"%s on the host, or in this workspace's %s (%s), reaching every agent\n",
		surface.Agent, surface.Name, key, strings.Join(dropped, ", "), key,
		dropRemedyUserConfig, wsConfigName, manifest.EntryKindHomes())
}

// mcpWithholding is what capability-driven MCP delivery withheld from one surface's derive:
// each server, mapped to the capability its `provides` names, and the active source that
// performs that capability, as the notice names it.
type mcpWithholding struct {
	source  string
	servers map[string]string
}

// recordMCPWithheld records what the ctx boundary withheld from the derive that ran over ctx
// (luahook.WithheldMCPServers), for the drop notice of the same surface's rmw write. A surface
// that withheld nothing has its record cleared, so a stale one can never speak for this render.
func (e *Env) recordMCPWithheld(surface manifest.Surface, ctx *luahook.DeriveCtx) {
	withheld := luahook.WithheldMCPServers(ctx)
	if len(withheld) == 0 {
		delete(e.mcpWithheld, surface.Key())
		return
	}
	// The source the rule read (luahook's sourceCapabilities): the selected provider's row when a
	// profile selects one, the agent's built-in login otherwise.
	source := surface.Agent + "'s own login"
	if ctx.SelectedProvider != "" {
		source = fmt.Sprintf("provider %q", ctx.SelectedProvider)
	}
	if e.mcpWithheld == nil {
		e.mcpWithheld = map[manifest.SurfaceKey]mcpWithholding{}
	}
	e.mcpWithheld[surface.Key()] = mcpWithholding{source: source, servers: withheld}
}

// noteWithheldMCPEntries is the drop notice's line for the entries of table key that left the
// file because capability-driven delivery withheld them (names, from w). Quiet when there are
// none. It names where each is declared, the capability and the source that performs it, and
// the one change that delivers it here — removing its `provides` — rather than the declare-it
// remedy, which for a declared server changes nothing.
func noteWithheldMCPEntries(e *Env, surface manifest.Surface, key string, names []string, w mcpWithholding) {
	if len(names) == 0 {
		return
	}
	sort.Strings(names)
	items := make([]string, len(names))
	for i, name := range names {
		items[i] = fmt.Sprintf("%s (provides %s)", name, w.servers[name])
	}
	it, stays, its := "it", "it stays", "its"
	if len(names) > 1 {
		it, stays, its = "them", "each stays", "their"
	}
	fmt.Fprintf(e.Stderr, "%s/%s: dropping from %s (in config, withheld by capability): %s "+
		"— %s does that job itself, so yolo does not deliver %s to this agent; %s declared "+
		"under `%s`, and to deliver %s anyway, remove %s `provides`\n",
		surface.Agent, surface.Name, key, strings.Join(items, ", "), w.source, it, stays,
		manifest.SourceMCPServers, it, its)
}

// noteGatedMCPEntries is the drop notice's line for the entries of table key that left the file
// because the requires_env gate removed them (names; each one's missing variables in vars). Quiet
// when there are none. It says each is declared, names the variable unset for this agent, and the
// one change that delivers it. The declare-it remedy, for a declared server, changes nothing.
//
// That change depends on where the variable is. When another agent's own table kept the server
// (e.mcpGatedReach), the variable reaches that agent through its own env file, which the
// credential gate writes for a selected profile: a provider-claimed `env_sources` value goes only
// to the agents whose profile resolves to the claiming provider (providers.md, "The credential
// gate"). It is already in `env_sources`, so the change is selecting, for this agent, a profile
// that delivers it, and each such server gets a line of its own naming the agents that have it.
// Otherwise nothing delivers it, and the change is setting it in a dotenv file the user config's
// `env_sources` lists.
func noteGatedMCPEntries(e *Env, surface manifest.Surface, key string, names []string, vars map[string][]string) {
	if len(names) == 0 {
		return
	}
	sort.Strings(names)
	var unreached []string
	for _, name := range names {
		var others []string
		for _, a := range e.mcpGatedReach[name] {
			if a != surface.Agent {
				others = append(others, a)
			}
		}
		if len(others) == 0 {
			unreached = append(unreached, name)
			continue
		}
		missing := strings.Join(vars[name], ", ")
		fmt.Fprintf(e.Stderr, "%s/%s: dropping from %s (in config, required env not set): %s "+
			"(needs %s) — %s reaches only %s, through %s, so the `requires_env` gate left it "+
			"out for %s; it stays declared under `%s`, and to deliver it, choose for %s a "+
			"provider that delivers %s, as %s, with `yolo active-provider %s <provider>` on the host, then "+
			"launch again\n",
			surface.Agent, surface.Name, key, name, missing, missing, strings.Join(others, ", "),
			plural(len(others), "the provider it selected", "the providers they selected"),
			surface.Agent, manifest.SourceMCPServers, surface.Agent, missing,
			plural(len(others), "that one does", "those do"), surface.Agent)
	}
	names = unreached
	if len(names) == 0 {
		return
	}
	items := make([]string, len(names))
	var unset []string
	seen := map[string]bool{}
	for i, name := range names {
		items[i] = fmt.Sprintf("%s (needs %s)", name, strings.Join(vars[name], ", "))
		for _, v := range vars[name] {
			if !seen[v] {
				seen[v] = true
				unset = append(unset, v)
			}
		}
	}
	stays, it, isUnset := "it stays", "it", "is"
	if len(names) > 1 {
		stays, it = "each stays", "them"
	}
	if len(unset) > 1 {
		isUnset = "are"
	}
	fmt.Fprintf(e.Stderr, "%s/%s: dropping from %s (in config, required env not set): %s "+
		"— %s %s unset for %s, so the `requires_env` gate left %s out; %s declared under `%s`, "+
		"and to deliver %s, set %s in a dotenv file and add that file with "+
		"`%s` on the host, then launch again\n",
		surface.Agent, surface.Name, key, strings.Join(items, ", "),
		strings.Join(unset, ", "), isUnset, surface.Agent, it, stays, manifest.SourceMCPServers,
		it, strings.Join(unset, ", "), envFileAddCommand)
}

// sortedKeys returns layer's keys in a deterministic order, so a re-render writes
// byte-identical output rather than shuffling with Go's map iteration.
func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// mergeSurfaceRoot returns base with every key of over written at its top level, as
// a new map. It is how the decided selection reaches the fold: the namespace's keys
// are SURFACE keys, so they lift to the surface root and fold as ordinary computed
// keys — above the captured overlay, below managed — which is
// both what puts them at the top level of the agent's file and what lets a NEW
// selection outrank a stale captured edit.
//
// A shallow merge is exact here, because a lifted value is a scalar or an array of
// scalars, and an array is a leaf replaced whole (agentcfg.TakeSelection refuses
// objects): there is nothing to recurse into.
func mergeSurfaceRoot(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// applyRMWLayers folds every layer an RMW render asserts into obj, in the §5 precedence
// order the mode expresses as WRITE order (there is no layer fold in `rmw`): the
// config-overlay contributions first, then the dynamic managed tables, then the owner's
// `managed`, then `defaults` filling only where a key is absent.
//
// Factored out of renderSurfaceRMWSurface so the OBSERVE path can compute the same result
// without writing (hostFormattingLosses needs the post-render object to say which comments
// this render would drop). Duplicating the order in a second function is exactly how a
// dry-run starts previewing something the assert does not do.
func applyRMWLayers(e *Env, surface manifest.Surface, obj *jsonx.OrderedMap,
	computed map[string]any, contribs *surfaceContribs) (rmwListOutcome, error) {
	deleteNulls := surface.Codec == "toml"
	// FIRST, each computed leaf yolo wrote on an earlier host apply that its derive no longer
	// asserts, still holding yolo's value (HC-D25): removed from the file's own content, its
	// parent kept, BEFORE any layer writes. A clear takes back yolo's stale write and nothing
	// else, so every live layer below (a config-overlay, managed, a default) still asserts the
	// same path over it, and the list snapshot sees the file as the user left it. Nothing here
	// in a jail, which sets no clears.
	for _, p := range contribs.leafClears() {
		deleteLeaf(obj, p)
	}
	// The file's arrays at every config-list path, snapshotted BEFORE any layer writes:
	// the record's "the user removed this entry" is a statement about the file as the user
	// left it, and the overlays below may force-write the same array.
	lists := beginRMWLists(e, surface, obj, contribs.listContribs())
	// config-overlay contributions: below everything yolo and the owner assert, above
	// the file's existing content (see renderSurfaceRMWSurface's doc comment).
	for _, ov := range contribs.overlayLayers() {
		if layer, isMap := ov.Data.(map[string]any); isMap {
			applyRMWLayer(obj, layer, true, deleteNulls, ov.AppendArrays)
		}
	}
	// Dynamic managed tables (MCP servers) FIRST, so a managed key nested under the
	// same parent still wins the floor.
	regenerateManagedTables(e, surface, obj, computed)
	// The host's computed LEAVES (HC-D10 rule 2), at the computed layer's own position: above
	// the overlays and the tables, below managed. Force-written leaf by leaf, so the rest of an
	// object the derive only asserts a leaf of stays as the file holds it; then the selection
	// keys a deselect cleared go (OQ-PSW2). Nothing here in a jail, which sets neither.
	if leaves, clears := contribs.leafLayer(); len(leaves) > 0 || len(clears) > 0 {
		applyRMWLayer(obj, leaves, true, deleteNulls, false)
		for _, k := range clears {
			obj.Delete(k)
		}
	}
	// Managed: yolo owns these outright, so re-assert every boot.
	if managed, isMap := surface.Managed.(map[string]any); isMap {
		applyRMWLayer(obj, managed, true, deleteNulls, false)
	}
	// Defaults: user-overridable, so fill only where the key is absent.
	if defaults, isMap := surface.Defaults.(map[string]any); isMap {
		applyRMWLayer(obj, defaults, false, deleteNulls, false)
	}
	// config-list entries LAST — after the defaults fill, or a default array whose key the
	// file lacked would be filled over the appended entries' array and lost (Compose folds
	// defaults first, so that would be a parity break) — and skipping every path managed or
	// a dynamic table asserts, which win the array whatever the list says.
	if err := lists.apply(surface, obj, computed); err != nil {
		return rmwListOutcome{}, err
	}
	return lists, nil
}

// applyRMWLayer writes layer into obj. force=true overwrites (managed semantics);
// force=false only fills absent keys (default semantics). appendArrays preserves the base
// array's order, then appends only canonically new overlay entries. Nested objects recurse so
// a sibling key the agent owns under the same parent survives — the deep-merge
// behavior composition's Enforce already provides. deleteNulls is true for TOML,
// whose value model has no literal null; there a declarative nil is a removal.
func applyRMWLayer(obj *jsonx.OrderedMap, layer map[string]any, force, deleteNulls, appendArrays bool) {
	for _, k := range sortedKeys(layer) {
		v := layer[k]
		if deleteNulls && v == nil {
			obj.Delete(k)
			continue
		}
		if sub, isMap := v.(map[string]any); isMap {
			applyRMWLayer(setDefaultMap(obj, k), sub, force, deleteNulls, appendArrays)
			continue
		}
		if patch, isArray := v.([]any); isArray && appendArrays {
			base, _ := obj.Get(k)
			current, _ := base.([]any)
			merged := append([]any(nil), current...)
			for _, entry := range patch {
				if !containsRMWOverlayEntry(merged, entry) {
					merged = append(merged, entry)
				}
			}
			obj.Set(k, merged)
			continue
		}
		if force {
			obj.Set(k, v)
		} else {
			setDefault(obj, k, v)
		}
	}
}

func containsRMWOverlayEntry(values []any, candidate any) bool {
	for _, value := range values {
		if agentcfg.EntriesEqual(value, candidate) {
			return true
		}
	}
	return false
}

// ── config-list at an rmw surface ──────────────────────────────────────────────────────

// rmwListOutcome is the rmw list step for one render (OQ-AL1's per-entry capture on `rmw`,
// docs/reference/pack-system.md#config-list-capture). An rmw surface has no last render and
// no capture, so the baseline is yolo's own RECORD of which entries it inserted
// (agentcfg.ListInsertRecord) — read from the previous render, updated here, and persisted
// by the writer only (writeListRecord), so an observe pass never advances it.
//
// The zero value is a render with no list path, and every method is a no-op on it.
type rmwListOutcome struct {
	lists  []agentcfg.ListContribution
	paths  []string            // live contribution paths ∪ recorded paths, sorted
	tokens map[string][]string // path → parsed tokens
	prev   map[string]agentcfg.ListInsertRecord
	before map[string]rmwListBefore
	// record is the updated record to persist, one entry per path.
	record map[string]agentcfg.ListInsertRecord
	// created are the top-level keys the list step created (the `config-list` label).
	created []string
}

// rmwListBefore is the file's array at a list path before this render wrote anything.
type rmwListBefore struct {
	arr     []any
	present bool // the file held an ARRAY there
}

// beginRMWLists resolves the list paths — the live contributions' plus every path the
// previous record names, so a dropped pack's inserted entries are still found and removed —
// and snapshots the file's arrays at them before any layer is written.
func beginRMWLists(e *Env, surface manifest.Surface, obj *jsonx.OrderedMap,
	lists []agentcfg.ListContribution) rmwListOutcome {
	prev := readListRecord(e, surface.Agent, surface.Name)
	o := rmwListOutcome{lists: lists, tokens: map[string][]string{}, prev: prev,
		before: map[string]rmwListBefore{}, record: map[string]agentcfg.ListInsertRecord{}}
	add := func(p string) {
		if _, seen := o.tokens[p]; seen {
			return
		}
		t, err := jsonptr.Parse(p)
		if err != nil || len(t) == 0 {
			return
		}
		o.tokens[p] = t
		o.paths = append(o.paths, p)
	}
	for _, p := range agentcfg.ListPaths(lists) {
		add(p)
	}
	for p := range prev {
		add(p)
	}
	sort.Strings(o.paths)
	for _, p := range o.paths {
		if v, st, _ := rmwLookup(obj, o.tokens[p]); st == pathFoundRMW {
			arr, isArr := v.([]any)
			o.before[p] = rmwListBefore{arr: arr, present: isArr}
		}
	}
	return o
}

// topKeys is the set of top-level keys the list paths live under.
func (o rmwListOutcome) topKeys() map[string]bool {
	out := map[string]bool{}
	for _, p := range o.paths {
		out[o.tokens[p][0]] = true
	}
	return out
}

// apply runs agentcfg.ReconcileInsertedList at every list path of the post-layer object. A
// path managed or a dynamic table holds (or holds an ancestor of) is skipped with its record
// kept: those layers win the array whatever the list says. A non-object parent or non-array
// value at a path a LIVE contribution targets refuses the render
// (pack-system.md#config-list-type-conflict) as an rmw refusal — a warning, the file
// untouched — because the conflicting value is in an agent-owned file; at a path only a
// stale record names, the conflict just leaves the record as it was.
func (o *rmwListOutcome) apply(surface manifest.Surface, obj *jsonx.OrderedMap, computed map[string]any) error {
	if len(o.paths) == 0 {
		return nil
	}
	tables := map[string]any{}
	for k, v := range computed {
		if _, isObj := v.(map[string]any); isObj {
			tables[k] = v // only object-valued computed keys are written (regenerateManagedTables)
		}
	}
	// A path this render does not reconcile keeps its record, SUSPENDED: whatever the file
	// holds there afterwards is managed's or a table's write (or a conflict nobody resolved),
	// not the user's edit, so the next reconciling render must not read yolo's inserted
	// entries missing from it as declined.
	suspend := func(p string) {
		rec := o.prev[p]
		rec.Suspended = true
		o.record[p] = rec
	}
	for _, p := range o.paths {
		t := o.tokens[p]
		if agentcfg.ListPathReplacedBy(surface.ManagedMap(), p) || agentcfg.ListPathReplacedBy(tables, p) {
			suspend(p)
			continue
		}
		contributed := agentcfg.ContributedEntries(o.lists, p)
		v, st, depth := rmwLookup(obj, t)
		var cur []any
		conflict := ""
		switch st {
		case pathBlockedRMW:
			conflict = fmt.Sprintf("%s holds %s, not an object", jsonptr.Format(t[:depth+1]), rmwTypeName(v))
		case pathFoundRMW:
			arr, isArr := v.([]any)
			if !isArr {
				conflict = fmt.Sprintf("the value there is %s, not an array", rmwTypeName(v))
			}
			cur = arr
		}
		if conflict != "" {
			if len(contributed) > 0 {
				return refuseRMW(surface, "config-list from %s at %s: %s — refusing rather than "+
					"overwriting or skipping the conflicting value; the file is left untouched",
					strings.Join(listPacksAt(o.lists, p), ", "), p, conflict)
			}
			suspend(p)
			continue
		}
		b := o.before[p]
		next, rec, changed := agentcfg.ReconcileInsertedList(b.arr, b.present && !o.prev[p].Suspended,
			cur, contributed, o.prev[p])
		o.record[p] = rec
		if st == pathAbsentRMW && len(next) == 0 {
			continue
		}
		if changed || st == pathAbsentRMW {
			rmwSetPath(obj, t, next)
			if st == pathAbsentRMW && depth == 0 {
				o.created = append(o.created, t[0])
			}
		}
	}
	return nil
}

// listPacksAt names the packs contributing at one path.
func listPacksAt(lists []agentcfg.ListContribution, path string) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range lists {
		if l.Path == path && !seen[l.Pack] {
			seen[l.Pack] = true
			out = append(out, l.Pack)
		}
	}
	return out
}

const (
	pathAbsentRMW = iota
	pathFoundRMW
	pathBlockedRMW
)

// rmwLookup resolves object-key tokens in a decoded rmw document.
func rmwLookup(obj *jsonx.OrderedMap, tokens []string) (any, int, int) {
	var node any = obj
	for i, tok := range tokens {
		var val any
		var ok bool
		switch n := node.(type) {
		case *jsonx.OrderedMap:
			val, ok = n.Get(tok)
		case map[string]any:
			val, ok = n[tok]
		}
		if !ok {
			return nil, pathAbsentRMW, i
		}
		if i == len(tokens)-1 {
			return val, pathFoundRMW, i
		}
		switch val.(type) {
		case *jsonx.OrderedMap, map[string]any:
			node = val
		default:
			return val, pathBlockedRMW, i
		}
	}
	return nil, pathAbsentRMW, 0
}

// rmwSetPath writes value at tokens, creating missing parents. The caller has ruled out a
// non-object ancestor; a plain-map ancestor (a value an earlier layer set whole) is lifted
// into an ordered map so the write lands in the document rather than in a copy.
func rmwSetPath(obj *jsonx.OrderedMap, tokens []string, value any) {
	node := obj
	for _, tok := range tokens[:len(tokens)-1] {
		if v, ok := node.Get(tok); ok {
			if m, isPlain := v.(map[string]any); isPlain {
				om := jsonx.NewOrderedMap()
				for _, k := range sortedKeys(m) {
					om.Set(k, m[k])
				}
				node.Set(tok, om)
			}
		}
		node = setDefaultMap(node, tok)
	}
	node.Set(tokens[len(tokens)-1], value)
}

func rmwTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case *jsonx.OrderedMap, map[string]any:
		return "an object"
	case []any:
		return "an array"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	}
	return "a number"
}

// readListRecord loads the insert record a previous rmw render left, FAIL-SAFE like
// readProvenanceRecord: an absent, unreadable or corrupt record claims nothing, so every
// entry in the file reads as the user's and none is removed.
func readListRecord(e *Env, agent, name string) map[string]agentcfg.ListInsertRecord {
	path := e.renderTarget().ListRecordPath(agent, name)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return agentcfg.ParseListInsertRecords(data)
}

// writeListRecord persists the insert record after the file write it describes. Only for a
// surface with a list path; best-effort and warned like the provenance record, because the
// file is already written — a lost record degrades to "every entry is the user's", which
// removes nothing.
func writeListRecord(e *Env, surface manifest.Surface, o rmwListOutcome) {
	if len(o.paths) == 0 {
		return
	}
	t := e.renderTarget()
	path := t.ListRecordPath(surface.Agent, surface.Name)
	if path == "" {
		return
	}
	data, err := agentcfg.MarshalListInsertRecords(o.paths, o.record)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o755)
	}
	if err == nil {
		err = WriteStringInPlace(path, string(data)+"\n", t.SidecarFileMode())
	}
	if err == nil {
		err = os.Chmod(path, t.SidecarFileMode())
	}
	if err != nil {
		e.warn("warning: could not write the config-list record for " + surface.Agent + "/" +
			surface.Name + ": " + err.Error())
	}
}

// writeStatefulInsertRecord keeps the `rmw` insert record current beside a STATEFUL surface
// at the HOST, the record the rmw arm reads to know which entries yolo put there: `own` adopts
// through it (agentcfg.StatefulInputs.InsertRecordJSON), and a home the retired `assert` wrote
// into — through rmw — left one an owned apply reads the same way. Without it a switch turns
// every contributed entry into the user's, and a later pack drop removes nothing. It is also
// what lets `yolo host apply --revert`, run under `none` after an owned apply, withdraw exactly
// the inserted entries. A jail never switches contracts, so it writes none.
// Best-effort and warned, like writeListRecord: a lost record only claims less.
func writeStatefulInsertRecord(e *Env, surface manifest.Surface, out *agentcfg.StatefulOutput) {
	t := e.renderTarget()
	if t.KindOf() != render.KindHost || out == nil || out.ListCaptureJSON == nil {
		return
	}
	path := t.ListRecordPath(surface.Agent, surface.Name)
	if path == "" {
		return
	}
	data, err := agentcfg.InsertRecordFromRender(out.Result, out.ListCaptureJSON)
	if err != nil || data == nil {
		return
	}
	err = os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		err = WriteStringInPlace(path, string(data)+"\n", t.SidecarFileMode())
	}
	if err == nil {
		err = os.Chmod(path, t.SidecarFileMode())
	}
	if err != nil {
		e.warn("warning: could not write the config-list record for " + surface.Agent + "/" +
			surface.Name + ": " + err.Error())
	}
}
