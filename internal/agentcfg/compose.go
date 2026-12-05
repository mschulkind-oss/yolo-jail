package agentcfg

// compose.go is the exported orchestrator that stitches the pure engine
// (engine.go) to the codec and manifest subpackages into the runnable
// pipeline of docs/reference/pack-system.md, "Config surfaces and the compose engine":
//
//	decode(host) ─┐
//	defaults ─────┤ deepMerge → merged → enforce(managed) → encode
//	overlay ──────┘
//
// The Lua transform step that used to sit between the merge and the enforce is
// GONE (docs/reference/pack-system.md#oq-lt1): it had no user, and the package
// it ran on is now the pack derive sandbox alone.
//
// It is the single entrypoint shared byte-for-byte by the entrypoint boot
// render and `yolo config render` (§6): "what render prints" is "what the jail
// gets". The engine stays a pure leaf; everything with a dependency (codecs,
// the manifest) is injected through Inputs so this file — and its callers —
// can be tested without a container.

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/codec"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
)

// Inputs is everything Compose needs to render ONE surface. The layers that
// come from outside the manifest (the host file, the workspace layer, and the
// capture-diff overlay from §5) are passed here as already-read bytes / decoded
// maps; Compose owns the decode/merge/enforce/encode sequence.
type Inputs struct {
	// Surface is the manifest entry being rendered (path, codec name, defaults,
	// managed). Required.
	Surface manifest.Surface

	// HostBytes is the raw content of the host file the surface mirrors (§6.5 ①),
	// or nil/empty when the host has no such file. Decoded with the surface codec.
	HostBytes []byte

	// Workspace is the optional workspace-scope layer (already decoded). Merged
	// above host, below overlay (§4). nil = absent.
	//
	// Typed `any` (like every layer here) so a non-object surface can carry its
	// whole-file value: see the "non-object surfaces" note on Compose.
	Workspace any

	// Overlays are config-overlay contributions from OTHER packs onto a surface a
	// different pack owns (docs/reference/pack-system.md §3, §5). Each is a decoded object layer
	// plus the name of the contributing pack, for per-key provenance. They fold in
	// after Workspace and BELOW the capture Overlay and Computed — an overlay
	// overrides the owner's defaults (later-wins), but a user's in-jail edit
	// (capture) and yolo's freshly-regenerated computed data and the managed floor
	// all still win over it. Ordered: later entries win over earlier ones, matching
	// the "later pack wins" rule skills/bins already use. Empty = none.
	//
	// Only meaningful for object surfaces (a keyless surface has no keys to
	// overlay); a keyless surface with overlays is a caller error the boot path
	// prevents by only ever attaching overlays to object config kinds.
	Overlays []Overlay

	// Lists are config-list contributions onto this surface (listcontrib.go,
	// docs/reference/pack-system.md#config-list-fold): entries appended to one array each, applied
	// AFTER every ordinary layer and config-overlay and BELOW the capture Overlay (OQ-AL2),
	// in pack order then declaration order. Empty = none, and a surface with none composes
	// byte-identically to before the kind existed. Object surfaces only: a keyless surface
	// with a list is refused (a caller error the render entries prevent through
	// ListCaptureRefusal).
	Lists []ListContribution

	// Overlay is the capture-diff overlay layer (§5) that carries in-jail edits
	// across regeneration, already decoded. Merged above workspace + config
	// overlays, below managed. nil = absent.
	Overlay any

	// ListCapture is the per-entry capture at the surface's list paths (ListRecord),
	// applied directly above Overlay and below Computed. Like Overlay it is
	// ComposeStateful's to fill from the sidecar; nil = none.
	ListCapture map[string]ListRecord

	// Computed is the runtime-computed layer: yolo's per-boot DYNAMIC content that
	// is derived from live config rather than declared statically in the manifest
	// — e.g. the reconciled MCP-server table, or the LSP-plugin enable toggles and
	// ENABLE_LSP_TOOL env that depend on which LSP servers are configured. The
	// boot caller computes it and hands it in already decoded. It merges ABOVE
	// overlay and BELOW managed (§4 slot: it is yolo's freshly regenerated data,
	// so it wins over a stale in-jail edit to the same key — §2 principle 1
	// "regenerate, don't reconcile" — but managed still wins the floor). A null value is an
	// RFC-7386 tombstone (deletes the key), so a dynamic entry that is gone this
	// boot simply is not emitted — no sidecar memory needed. nil = absent.
	Computed any

	// ComputedInFull names the top-level keys of Computed whose table the derive DECLARED it
	// regenerates in full — the ctx.in_full sentinel (luahook.DeriveOutput.InFull; CO13,
	// docs/reference/config-ownership.md). It never folds and never reaches the
	// file: it is read by exactly one decision, what a first migration's adoption may claim
	// under such a table as yolo's own previous output (dropComputedTables). A key not named
	// here is a table the derive only asserts LEAVES of, whatever its size. nil = none.
	ComputedInFull []string

	// LiteralNulls marks the keypaths whose composed value must be a literal
	// `null` — the ONE shape the layer stack cannot express, carried beside it
	// rather than inside it. nil/empty = none, which is every caller that does
	// not read a file (see below).
	//
	// It is a SKELETON, not a layer: a map mirroring the marked paths, where a
	// `nil` leaf marks "null here" and an object value means "something below
	// this key is marked". It never merges. After the fold and after
	// enforceManaged, each marked path is set to nil wherever no layer that
	// OUTRANKS THE CAPTURE OVERLAY mentions it — a `computed` tombstone and a
	// `managed` floor win; `defaults`, `host`, `workspace` and every
	// `config-overlay` LOSE to it, exactly as they lose to a non-null captured
	// value. See overlayIdx below for why the line falls there and what it cost
	// to put it anywhere else. ⚠ A value already standing at the path is NOT a
	// veto: it is there precisely because some layer supplied it, and the question
	// of which layer has already been asked.
	//
	// WHY IT CANNOT BE A LAYER, which is the whole reason this field exists.
	// Every layer folds through RFC 7386, where a null under a key DELETES that
	// key (mergeValue) — the semantics the capture overlay depends on for a
	// tombstone to survive a boot (§3.4). So a layer carrying `k: null` removes
	// k; it can never produce it. A file the user wrote holding `"k": null`
	// therefore had no representation at all, and switching a home to `own`
	// silently deleted the key (docs/reference/config-ownership.md#keys-and-values-invariance,
	// OQ-CO12). The two meanings genuinely collide inside a merge patch, so
	// the value that is not a patch is carried outside it.
	//
	// WHO FILLS IT: ComposeStateful, from the DECODED CURRENT FILE, on every
	// branch — where a null is unambiguous, because a decoded file holds no
	// tombstones. That also makes it self-sustaining: the render writes the null
	// back, the next boot reads it again, and the overlay sidecar stays a clean
	// merge patch with no second meaning for null. `yolo config render` leaves it
	// empty, which is the same omission it already declares for the captured
	// overlay (renderSurface): both are per-workspace state this preview does not
	// read, and `yolo config diff` is the command for them.
	LiteralNulls map[string]any
}

// WholeFileKey is the Provenance key used for a KEYLESS surface (raw/lines):
// such a file has no top-level keys to attribute, so its single entry records
// which layer produced the whole file. Bracketed so it cannot collide with a
// real config key in an object surface's provenance map.
const WholeFileKey = "<file>"

// Result is the outcome of composing one surface.
type Result struct {
	// Config is the fully-composed decoded config (post-enforce).
	//
	// Typed `any`: its shape is the surface codec's (map[string]any for
	// json/toml, []any for lines, string for raw). Use ConfigMap for the object
	// case.
	Config any
	// Encoded is Config serialized with the surface codec — the exact bytes yolo
	// would write to Surface.Path.
	Encoded []byte
	// Provenance records, per top-level config key, which layer last set it —
	// the data behind `yolo config render --explain` (§6). A key only list contributions
	// created reads `config-list`; one a list extended keeps the label of the layer that
	// held it, and Lists carries the per-entry account.
	Provenance map[string]string
	// Lists is the per-entry account of every list path this render assembled (what
	// pack-system.md#config-list-visibility prints, since one provenance label cannot):
	// the entries in final order with their sources, and the layer that replaced the
	// assembled array when one did. Sorted by path; nil when the surface has no list path.
	Lists []ListProvenance
}

// ConfigMap returns Config as an object, or nil for a keyless surface. A
// convenience for the object-surface callers that dominate.
func (r *Result) ConfigMap() map[string]any {
	m, _ := r.Config.(map[string]any)
	return m
}

// Overlay is one config-overlay contribution: a decoded object layer and the
// name of the pack that contributed it. The Pack name is what makes an override
// legible in provenance ("key X: overlay:house-rules") rather than an anonymous
// "overlay". See Inputs.Overlays.
type Overlay struct {
	// Pack is the contributing pack's name, used only for provenance labelling.
	Pack string
	// Data is the decoded object layer (map[string]any). A nil/non-object entry
	// is skipped as absent.
	Data any
	// AppendArrays applies the grouped-manifest default: arrays append in order,
	// suppressing entries already present. Legacy layers and explicit replacement
	// leave this false and retain merge-patch array replacement.
	AppendArrays bool
}

// Layer names used in Provenance and Explain output.
const (
	layerDefaults  = "defaults"
	layerHost      = "host"
	layerWorkspace = "workspace"
	layerOverlay   = "overlay"
	layerComputed  = "computed"
	layerManaged   = "managed"
	// layerConfigOverlay is the provenance-label PREFIX for a config-overlay
	// contribution; the full label is "config-overlay:<pack>" so a reader sees
	// which pack's overlay won a key (OQ2).
	layerConfigOverlay = "config-overlay"
	// layerRetired is the provenance-label PREFIX for a key yolo WROTE for a layer
	// that no longer claims it — "retired:<the layer that last claimed it>". Compose
	// never emits it (a fold renders from the layers it has, so a layer that stopped
	// claiming a key simply does not contribute it and the key is not in the file);
	// it exists for the RMW notch, where the key stays in a file yolo re-reads. See
	// RetiredLayer.
	layerRetired = "retired"
)

// The provenance vocabulary, exported — because Compose is not the only writer that
// has to speak it.
//
// An `rmw` surface has no layer FOLD: it merges each layer into whatever is already in
// the file, in write order, and never produces a Result. So a caller that wants to
// record which layer won each key on an rmw render has to build the map itself — and it
// must use these exact strings, or `yolo config diff` ends up reading a second,
// hand-copied vocabulary that is free to drift from this one. Exported so there is one
// spelling of "managed" in the tree instead of one per writer.
const (
	LayerDefaults = layerDefaults
	LayerHost     = layerHost
	LayerComputed = layerComputed
	LayerManaged  = layerManaged
)

// OverlayLayer is the provenance label for a config-overlay contribution by pack —
// "config-overlay:<pack>". Both the writer that records a winner and the reader that
// asks "did MY pack win this key?" need the same construction; a literal on either
// side is a silent mismatch waiting to happen (the reader would report every win as a
// loss, which is precisely the class of confident-wrong-answer this record exists to
// remove).
func OverlayLayer(pack string) string { return layerConfigOverlay + ":" + pack }

// RetiredLayer is the provenance label for a key yolo FORCE-WROTE for a layer that no
// longer claims it: "retired:<the layer that last claimed it>", e.g.
// "retired:config-overlay:dropme".
//
// WHY A LAYER TOKEN AT ALL — the defect it closes (docs/reference/pack-system.md, "The
// `retired:` provenance label"). The RMW notch derives `host` for every key the existing
// file has, then upgrades the ones a live layer claims. Drop the pack that contributed a
// key and nothing claims it any more, so the key yolo itself wrote reads as `host` — "the
// user set this". That is self-reinforcing: once a key reads `host`, every mechanism that
// asks "did yolo write this?" answers no, forever, and the correct attribution existed one
// apply earlier. `retired:` is that earlier answer, KEPT.
//
// WHY A PREFIX ON THE PREVIOUS LABEL, rather than a bare "retired" or a second column:
//
//   - The record stays one `key\tlayer` line, so every existing reader parses it
//     unchanged (internal/cli.readProvenance, and the host reader behind `config diff`).
//   - Nothing is lost. The label carries WHICH layer last claimed the key verbatim, so
//     RetiredOf recovers it — "yolo wrote this, for dropme's overlay" is actionable in a
//     way that "yolo wrote this once" is not.
//   - It is not equal to OverlayLayer(pack), so a reader asking "did MY pack win this
//     key?" correctly answers no: a dropped pack is not setting the key any more. And it
//     is not `host`, so nothing mistakes the key for the user's.
//
// Compose never emits it. A fold renders the file from the layers it HAS, so a layer that
// stopped claiming a key simply does not contribute it and the key is not in the rendered
// file — there is nothing to launder. Retirement is a property of the one mode that
// re-reads a file it wrote before.
func RetiredLayer(last string) string { return layerRetired + ":" + last }

// RetiredOf reports the layer a retired label names, and whether the label is one. The
// inverse of RetiredLayer, for a reader that wants to say WHO the orphaned key belonged to.
//
// A bare "retired:" with no layer behind it is NOT a retirement — a truncated or corrupt
// record must not be able to claim a key (see LayerAsserted for the same rule on the
// claiming side).
func RetiredOf(layer string) (last string, retired bool) {
	rest, ok := strings.CutPrefix(layer, layerRetired+":")
	if !ok || rest == "" {
		return "", false
	}
	return rest, true
}

// LayerAsserted reports whether a key attributed to this layer was FORCE-WRITTEN by yolo —
// re-asserted on every render regardless of what the file said. It is the predicate that
// decides which of a previous record's attributions may be RETIRED when no live layer
// claims the key any more.
//
// The asserted layers are `managed`, `computed`, and every `config-overlay:<pack>`. What is
// deliberately NOT here is the interesting part:
//
//	host      the user's own key. Retiring it is the very laundering this fixes, reversed:
//	          it would hand a user's key to yolo, which is the direction that COSTS
//	          something (a prune reading the record would delete it).
//	defaults  fill-if-absent. yolo writes a default once and then never touches the key, so
//	          the moment it is in the file its value is the user's to change — which is why
//	          rmwProvenance's own `host` pass overwrites a defaults attribution for any key
//	          the file already had. A dropped default is not yolo's output to retire.
//
// FAIL-SAFE BY CONSTRUCTION. This is the whole filter a previous record's contents pass
// through, and it is a closed set of exact tokens: a corrupt, truncated, or hand-edited
// record can only claim a key by spelling one of them, and anything else — including a
// bare "config-overlay:" with no pack behind it — falls through to "prove nothing", which
// the caller already treats as "the key is the user's".
func LayerAsserted(layer string) bool {
	switch layer {
	case layerManaged, layerComputed:
		return true
	}
	pack, ok := strings.CutPrefix(layer, layerConfigOverlay+":")
	return ok && pack != ""
}

// ParseProvenanceRecord decodes a persisted "key\tlayer" record into key → winning layer.
// The inverse of Result.ProvenanceLines, and the ONE definition of the record format, so a
// writer and a reader cannot drift on it.
//
// Contract, which both callers depend on: a line with no tab or an empty key is SKIPPED
// (so a partial write cannot invent a key), and the result for parsable input is non-nil
// even when empty — "rendered and attributed nothing" is a measurement, distinct from the
// nil an absent record yields. Callers own the file I/O, because "absent" means different
// things to them (see internal/cli.readProvenance).
func ParseProvenanceRecord(data []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		key, layer, found := strings.Cut(line, "\t")
		if !found || key == "" {
			continue
		}
		out[key] = layer
	}
	return out
}

// layerAbsent reports whether a layer says nothing and must be skipped — as
// opposed to an explicitly empty value ("" / []any{} / {}) which is a real
// assertion the layers fold honors.
//
// A plain `data == nil` is not enough: a caller passing a nil map[string]any or
// []any as the Computed/Workspace layer (common — a "no dynamic content" boot)
// boxes a TYPED nil into the `any`, which is != nil. The object fold tolerated
// that (ranging a nil map is a no-op), but the keyless fold then tried to match
// a nil map against a scalar/array codec and failed with a spurious "layer is
// not string" — the exact break host_files' raw/lines surfaces hit as the first
// keyless callers with a nil computed layer. reflect.Value.IsNil catches the
// typed-nil map/slice/pointer case that == nil misses.
func layerAbsent(data any) bool {
	if data == nil {
		return true
	}
	switch v := reflect.ValueOf(data); v.Kind() {
	case reflect.Map, reflect.Slice, reflect.Ptr, reflect.Interface:
		return v.IsNil()
	default:
		return false
	}
}

// Compose runs the full §3.1 pipeline for one surface and returns the rendered
// config, its encoded bytes, and per-key provenance. It is pure: no file I/O,
// no container — the caller supplies bytes and decoded layers via in, and
// Compose returns bytes. Errors are loud and fail-closed (§3.4): a decode
// failure or a layer whose shape does not match the surface's kind aborts the
// render rather than shipping a partial file.
//
// ── ONE OF TWO "which layer won" derivations. UNIFY AT THE THIRD, not before. ──
//
// The Provenance map below (the fold, recording the last named layer to touch each top-level
// key) is one of two. The other is entrypoint.rmwProvenance
// (internal/entrypoint/prism.go), which derives the same answer by REPLAYING RMW WRITE ORDER
// because an rmw render never folds and so never produces a Result to read provenance off.
//
// The duplication is DELIBERATE and was ruled on
// (docs/reference/pack-system.md#two-provenance-derivations): the two answer the same question about
// genuinely different mechanisms, and collapsing them means either giving rmw a synthetic
// layer stack it does not have or making this function simulate sequential writes.
//
// What keeps them honest meanwhile is a shared-corpus parity table
// (internal/entrypoint/provenanceparity_test.go): one set of layer/key fixtures asserted
// against BOTH implementations, so a divergence in OUTCOME fails rather than only one in
// shape. Change the fold order, the layer names, or the tombstone handling here and that
// table is what tells you the host notch now disagrees.
//
// THE TRIGGER: a THIRD derivation — most likely the `guest` notch (env-manager Phase 7,
// unbuilt), which renders into a real home like the host but keeps a workspace like the jail.
// That is the moment to unify all three, rather than guessing an abstraction from two cases.
func Compose(in Inputs) (*Result, error) {
	c, err := codec.LookupCodec(in.Surface.Codec)
	if !err {
		return nil, fmt.Errorf("config file %s/%s: unknown format %q", in.Surface.Agent, in.Surface.Name, in.Surface.Codec)
	}

	kind := in.Surface.Kind()

	// Decode the host layer (the one layer that arrives as raw bytes). An
	// empty/absent host file is an empty layer, not an error.
	var host any
	if len(in.HostBytes) > 0 {
		decoded, derr := c.Decode(in.HostBytes)
		if derr != nil {
			return nil, fmt.Errorf("config file %s/%s: yolo could not read the existing file: %w", in.Surface.Agent, in.Surface.Name, derr)
		}
		// The decoded shape must match what the codec promises (codec.Kind), not
		// merely "be an object". A json surface whose host file holds a top-level
		// ARRAY is still an error — deep-merging it would silently discard it —
		// but a raw surface's string is now perfectly ordinary input.
		if !kind.Matches(decoded) {
			return nil, fmt.Errorf("config file %s/%s: yolo cannot use the existing file, because it holds %s where yolo expects %s. Fix the file, then run the command again",
				in.Surface.Agent, in.Surface.Name, jsonTypeName(decoded), kind)
		}
		host = decoded
	}

	// Track provenance by folding the same ascending-precedence layer list the
	// engine folds, recording which named layer last touched each top-level key.
	prov := map[string]string{}
	type composeLayer struct {
		name         string
		data         any
		appendArrays bool
	}
	preLayers := []composeLayer{
		{name: layerDefaults, data: in.Surface.Defaults},
		{name: layerHost, data: host},
		{name: layerWorkspace, data: in.Workspace},
	}
	// config-overlay contributions fold in after workspace, in order (later pack
	// wins), each labelled with its pack so an override is attributable (OQ2).
	for _, ov := range in.Overlays {
		preLayers = append(preLayers, composeLayer{
			name: layerConfigOverlay + ":" + ov.Pack, data: ov.Data, appendArrays: ov.AppendArrays,
		})
	}
	preLayers = append(preLayers,
		composeLayer{name: layerOverlay, data: in.Overlay},
		composeLayer{name: layerComputed, data: in.Computed},
	)

	// The object layers actually folded, kept past the branch: the literal-null
	// pass below has to ask which layers SPOKE for a key, and these are the lists.
	//
	// TWO lists, because A LITERAL NULL FOLDS AT THE CAPTURE OVERLAY'S PRECEDENCE — it
	// IS a captured value, the one shape the sidecar cannot hold — so the layers that
	// may overrule it are exactly the layers that OUTRANK the overlay, and `overlayIdx`
	// below is where that line falls. Two separate reasons put the cut there:
	//
	//   - ABOVE the overlay (`computed`, and `managed` which the caller appends): a
	//     computed tombstone removes a key on purpose (§2 principle 1,
	//     regenerate-don't-reconcile) and a managed floor is a floor. Putting the key
	//     back as null would undo a decision yolo made this boot. They win.
	//   - BELOW it (`defaults`, `host`, `workspace`, every `config-overlay:<pack>`):
	//     these lose to any captured value, and a null is one. MEASURED 2026-09-12: a
	//     file holding `"theme": null` against a pack whose `defaults` says
	//     `theme: "system"` keeps the null under `assert` — rmw fills a default only
	//     where the key is ABSENT, and a null-valued key is present — and became
	//     `"system"` under `own`. That is a VALUE changing across the switch, which
	//     config-ownership.md's keys-and-values criterion forbids in the form OQ-CO12 ruled it. The control settles
	//     it: the same file holding `"theme": "dark"` keeps "dark", because the capture
	//     overlay outranks `defaults`. A null must fold where a non-null does or the
	//     two disagree for no reason but the sidecar's inability to spell one.
	//
	// ⚠ THE CAPTURE OVERLAY ITSELF IS IN NEITHER CAMP: it is a record OF the file, so
	// letting it outrank the file is circular — and circular in the one direction that
	// loses the key. `mergeDiff` cannot tell a key the user ADDED with a null value
	// from a key the user DELETED (both are `k: null` in the patch), so a file gaining
	// `"k": null` puts a TOMBSTONE in the overlay, which then deletes the key it was
	// meant to record. MEASURED on a real jail boot 2026-09-12, and invisible to the
	// host-notch tests, which only ever exercise the adoption branch. It also self-heals
	// an overlay an older yolo already polluted; since 2026-10-16 the capture also sweeps a
	// tombstone the current file holds as null (dropHeldNullTombstones, CO-D20).
	//
	// ⚠ THE TOMBSTONE IS INERT FOR THE RENDER, AND THE REPORT HAS TO BE TOLD. `yolo config
	// diff` and `yolo config promote` read the sidecar directly, and until 2026-10-16 called
	// a key the file HOLDS a deletion, promote then writing that null into a pack's
	// config-overlay as a real tombstone at every notch. The steady-state capture now drops
	// every tombstone at a keypath the current file holds as a literal null
	// (dropHeldNullTombstones in ComposeStateful), so the sidecar no longer carries one for
	// them to misread (docs/reference/config-ownership.md#CO-D20).
	overlayIdx := -1
	for i, l := range preLayers {
		if l.name == layerOverlay {
			overlayIdx = i
		}
	}
	var nullEvidence []map[string]any
	var lists []ListProvenance

	var merged any
	if kind == codec.KindObject {
		// Object surfaces: the §3.1 deep-merge fold, with per-key provenance.
		//
		// THE FOLD IS SPLIT AROUND THE CAPTURE OVERLAY, because the list operations sit
		// there (listcontrib.go): contributions after every layer below the overlay, the
		// per-entry capture directly above it. render(a, b, c) is a left fold of deepMerge
		// from {}, so folding the same layers in the same order one at a time is the same
		// value — a surface with no list path composes byte-identically
		// (TestRenderFingerprintStable).
		folded := map[string]any{}
		traces := map[string]*listTrace{}
		var overlayMap map[string]any
		for i, l := range preLayers {
			if i == overlayIdx {
				var created []string
				var lerr error
				folded, created, lerr = applyListContributions(in.Surface, folded, in.Lists, traces)
				if lerr != nil {
					return nil, lerr
				}
				for _, k := range created {
					prov[k] = layerConfigList
				}
			}
			if !layerAbsent(l.data) {
				m, ok := l.data.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("config file %s/%s: the %s settings must be a table, but they hold %s",
						in.Surface.Agent, in.Surface.Name, l.name, jsonTypeName(l.data))
				}
				if i > overlayIdx {
					nullEvidence = append(nullEvidence, m)
				}
				for k := range m {
					// A null tombstone in a layer deletes the key; reflect that in
					// provenance so --explain doesn't claim a deleted key is present.
					if m[k] == nil {
						delete(prov, k)
					} else {
						prov[k] = l.name
					}
				}
				if l.appendArrays {
					folded = mergeAppendingArrays(folded, m)
				} else {
					folded = deepMerge(folded, m)
				}
				if i == overlayIdx {
					overlayMap = m
				}
			}
			if i == overlayIdx && len(in.ListCapture) > 0 {
				var applied []string
				folded, applied = applyListRecords(folded, in.ListCapture, overlayMap, traces)
				// A key a captured record applied under is the user's edit, labelled as the
				// capture overlay labels one — created or merely changed (applyListRecords).
				for _, k := range applied {
					prov[k] = layerOverlay
				}
			}
		}
		for _, t := range traces {
			switch {
			case replacesPath(in.Surface.ManagedMap(), t.tokens):
				t.replacedBy = layerManaged
			case replacesPath(in.Computed, t.tokens):
				t.replacedBy = layerComputed
			case replacesPath(overlayMap, t.tokens):
				t.replacedBy = layerOverlay
			}
		}
		lists = listProvenance(traces)
		merged = folded
	} else {
		if len(in.Lists) > 0 {
			return nil, fmt.Errorf("config file %s/%s: a config-list entry needs a file made of keys, but this file is a %s file with no keys to point into", in.Surface.Agent, in.Surface.Name, kind)
		}
		// KEYLESS surfaces (raw -> string, lines -> []any): whole-value
		// replacement in the same ascending order. There is no deep-merge to do
		// and no per-key attribution to make — a file with no keys has exactly
		// one "key", itself — so the highest present layer simply wins, and
		// provenance records that single winner under WholeFileKey.
		//
		// A layer is "present" iff non-nil. That is what makes an absent layer
		// skip rather than blank the file: `nil` means "this layer says nothing",
		// while an explicitly EMPTY value ("" or []any{}) is a real assertion
		// that the file is empty and does win. Conflating the two would let a
		// surface with no workspace layer erase its own host content.
		for _, l := range preLayers {
			if layerAbsent(l.data) {
				continue
			}
			if !kind.Matches(l.data) {
				return nil, fmt.Errorf("config file %s/%s: the %s settings must be %s, but they hold %s",
					in.Surface.Agent, in.Surface.Name, l.name, kind, jsonTypeName(l.data))
			}
			merged = l.data
			prov[WholeFileKey] = l.name
		}
		if merged == nil {
			merged = kind.ZeroValue()
		}
	}

	// Enforce step (§3.1): re-apply the managed layer over the merged value, so
	// managed keys win over every layer below. On a keyless surface a non-nil
	// managed layer replaces the whole value (see enforceManaged).
	var config any
	if in.Surface.Codec == "toml" {
		config = enforceManagedTOML(merged, in.Surface.Managed)
	} else {
		config = enforceManaged(merged, in.Surface.Managed)
	}
	if mm := in.Surface.ManagedMap(); mm != nil {
		for k := range mm {
			if mm[k] == nil {
				continue
			}
			prov[k] = layerManaged
		}
	} else if in.Surface.Managed != nil {
		prov[WholeFileKey] = layerManaged
	}

	// The one value the fold cannot carry, put back last (Inputs.LiteralNulls).
	// AFTER enforceManaged rather than before, because managed is not in the fold
	// above — a key only `managed` declares is absent until the enforce runs, and
	// reinstating before it would hand the floor to the file for exactly those
	// keys. Object surfaces only: a keyless file has no keypath to mark.
	if kind == codec.KindObject && len(in.LiteralNulls) > 0 {
		if cfgMap, cfgIsObj := config.(map[string]any); cfgIsObj {
			layers := nullEvidence
			if mm := in.Surface.ManagedMap(); mm != nil {
				layers = append(append([]map[string]any{}, nullEvidence...), mm)
			}
			for _, k := range reinstateLiteralNulls(cfgMap, in.LiteralNulls, layers) {
				// The FILE put it there, and `overlay` is this vocabulary's name
				// for "a key of yours that survived regeneration". It is not in
				// the overlay SIDECAR — nothing can put it there — so `yolo
				// config promote` will refuse it as not in the capture, which is
				// the honest answer: a pack's `config-overlay` is a merge patch
				// too and could not express it either. LayerAsserted("overlay")
				// is false, so every reader asking "did yolo write this?" still
				// correctly answers no.
				prov[k] = layerOverlay
			}
		}
	}

	encoded, eerr := c.Encode(config)
	if eerr != nil {
		return nil, fmt.Errorf("config file %s/%s: yolo could not write the file: %w", in.Surface.Agent, in.Surface.Name, eerr)
	}

	return &Result{
		Config:     config,
		Encoded:    encoded,
		Provenance: prov,
		Lists:      lists,
	}, nil
}

// ProvenanceLines renders Provenance as sorted "key\tlayer" lines for the
// --explain output (§6). Sorted so the output is deterministic and diffable.
func (r *Result) ProvenanceLines() []string {
	keys := make([]string, 0, len(r.Provenance))
	for k := range r.Provenance {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, fmt.Sprintf("%s\t%s", k, r.Provenance[k]))
	}
	return lines
}
