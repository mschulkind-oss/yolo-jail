package cli

// configdiff.go implements `yolo config diff` and `yolo config reset` — the
// inspect-and-undo half of the capture overlay.
//
// `mode: capture` is only defensible if divergence is visible AND reversible: a
// captured edit outranks every layer but `computed` and `managed` forever — configls.go's
// header states the fold and what naming the host layer alone got wrong — so without
// these two commands the only cure is knowing to delete a file in
// <workspace>/.yolo/prism/ by hand (docs/reference/composed-file-permissions.md §5).
//
// `diff` carries a SECOND kind of divergence for the same reason: a pack's
// `config-overlay` contributions to a surface another pack owns (ruling R3,
// docs/reference/pack-system.md §7). Same shape of question — a key in the
// file that the file itself cannot account for — so it reads out of the same command.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/codec"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// surfaceArgs parses the shared `<agent[/surface]>` argument shape used by diff,
// reset, and capture. Returns rc=-1 when parsing succeeded.
func surfaceArgs(cmd string, args []string, out, errw io.Writer) (agent, surface string, force bool, rc int) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case isHelpToken(a):
			writeSurfaceUsage(out, colorForWriter(out))
			return "", "", false, 0
		case a == "--surface" || strings.HasPrefix(a, "--surface="):
			fmt.Fprintf(errw, "yolo surface %s: --surface was removed. Name the file as <agent>/<file> instead, such as %s/settings.\n", cmd, firstNonFlag(args))
			return "", "", false, 2
		case a == "--force":
			// The escape hatch for the host-side write guard (below). Only meaningful
			// when the surfaces are NOT local (host-side or another workspace's jail);
			// harmless otherwise.
			force = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo surface %s: unknown flag %q\n\n%s\n", cmd, a, surfaceUsage)
			return "", "", false, 2
		default:
			if agent != "" {
				fmt.Fprintf(errw, "yolo surface %s: unexpected argument %q after agent %q. Name one agent.\n", cmd, a, agent)
				return "", "", false, 2
			}
			agent = a
		}
	}
	if agent == "" {
		fmt.Fprintf(errw, "yolo surface %s: this needs an agent, such as 'yolo surface %s claude'.\n\n%s\n",
			cmd, cmd, surfaceUsage)
		return "", "", false, 2
	}
	agent, surface, rc = parseSurfaceIdentity(cmd, agent, errw)
	if rc != 0 {
		return "", "", false, rc
	}
	return agent, surface, force, -1
}

func firstNonFlag(args []string) string {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") && !strings.Contains(arg, "/") {
			return arg
		}
	}
	return "agent"
}

// parseSurfaceIdentity splits the canonical identity printed by `config ls`.
// A bare agent selects all of its surfaces; a single slash selects exactly one.
func parseSurfaceIdentity(cmd, identity string, errw io.Writer) (agent, surface string, rc int) {
	if strings.Count(identity, "/") == 0 {
		return identity, "", 0
	}
	parts := strings.Split(identity, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		fmt.Fprintf(errw, "yolo surface %s: %q is not a valid file name. Use <agent>/<file>, with exactly one slash and a name on each side.\n", cmd, identity)
		return "", "", 2
	}
	return parts[0], parts[1], 0
}

// refuseHostSideWrite is the Phase-0 data-loss guard. Host-side `config reset`/`capture`
// resolve `~` against the INVOKING human's real home (expandHome → paths.Home()) and
// write it — reset truncates a real dotfile to its (often empty) pure render; capture
// copies real host config into the workspace sidecar tree. Both are destructive on a
// file yolo does not own IN THAT CONTEXT. configTarget.local is true only in the jail that
// owns the resolved workspace; anywhere else (host-side, or a different workspace's
// surfaces) a write is refused unless --force. Returns true when the caller must abort.
//
// IT READS THE RESOLVED TARGET, and that is the only change this design makes to the guard:
// [OQ-CR2](docs/reference/config-target-resolution.md#oq-cr2) is explicit that the resolution
// produces a TARGET, NOT A PERMISSION. Nothing here is loosened — in particular a directory
// that resolves no workspace gets the host target, where a write is refused exactly as it
// was.
//
// # `host_management: own` answers the premise for RESET, and that is why reset is exempt
//
// The guard's whole argument is the clause above — a file yolo does not own. Under `own` the
// user has declared that yolo DOES own these files: they are derived output, the host render
// composes them whole, and truncating one to its pure render is not data loss but the
// operation working (docs/reference/config-ownership.md#the-host-notch-under-own).
//
// It is LOAD-BEARING rather than parity. ComposeStateful's adoption is safe against reset
// ONLY because reset also truncates the surface to its pure render: without that, reset →
// no baseline → adopt would resurrect the very edits the user asked to discard, making reset
// a silent no-op (the engine's own comment says the two halves are one change). So an owned
// host whose reset refused would have an adoption path with nothing to discard against.
//
// # `own` answers it for CAPTURE too — OQ-CO3, ruled yes-under-own 2026-09-10
//
// ([OQ-CO3](../../docs/reference/config-ownership.md#oq-co3).)
//
// Capture's premise is the G2 PRIVACY defect — a credential copied out of a real file into the
// WORKSPACE sidecar tree, which a jail reads and git plausibly commits. Under `own` that is not
// where it writes: the destination is the host capture store, render.Target.SidecarDir at the
// host notch — a 0700 directory of 0600 files under the state dir in the user's own home — and
// the bytes are the ones the next `yolo host apply` records there anyway, because the verb
// persists the capture half of the apply's own render of the surface, run in observe
// (ownedHostRender.capture) — not the jail notch's captureSurfaceAt, whose layer-less
// composition at the autonomous posture erased edits the apply keeps. So it adds no writer the
// render disagrees with; it folds early what the next apply folds, which is the visibility
// `yolo config diff --setup host-self` was missing. Under `none` (and the retired `assert`) there is
// NO store, so a capture has nothing to write into — and --force was no
// answer there: it ran, found no baseline, and reported every surface "never rendered here".
// That case is refused before --force is read, naming the contract that keeps a store.
//
// # A JAIL-NOTCH RESET IS THE THIRD WRITER, and the premise is false for it too
//
// [OQ-CR4](docs/reference/config-target-resolution.md#oq-cr4) rules (a): a host-side `reset` of
// a JAIL's captured edits exists, because the guard's premise — *"these surfaces resolve
// against a real home"* — is true of a real home and false of a workspace's own home
// overlay, which is what a workspace target now resolves (configTarget.surfaceStateFile, through
// jailHomeRel). Without it, discarding a stopped jail's captures required LAUNCHING
// that jail, and a launch renders and captures first: the undo reachable only by performing
// the act being undone.
//
// What replaces the guard for that one case is an ORDERING condition, not a weaker version
// of it — see configrunningjail.go, which also states why `--force` reaches it.
func refuseHostSideWrite(t configTarget, cmd string, force bool, errw io.Writer) bool {
	if t.local {
		return false
	}
	if (cmd == "reset" || cmd == "capture") && t.hostOwned() {
		return false
	}
	if cmd == "capture" && t.notch == render.KindHost {
		// Which value the contract was read from, in the user's own terms: an unset key and the
		// retired "assert" both resolve to `none` (OQ-CO14), and naming "none" for either would
		// describe a file the user did not write.
		state := fmt.Sprintf("`host_management: %q`", t.ownership.String())
		if config.HostManagementRetired() != "" {
			state = "the retired `host_management: \"assert\"`, read as \"none\","
		} else if _, declared, loadErr := config.HostManagementLoad(); loadErr != nil {
			fmt.Fprintf(errw, "yolo surface capture: nothing to capture into. %s\n",
				config.HostManagementUnreadable(loadErr))
			return true
		} else if !declared {
			state = "an unset `host_management` (\"none\")"
		}
		fmt.Fprintf(errw, "yolo surface capture: nothing to capture into. Under %s yolo "+
			"keeps no capture store for your real home, so an edit there stays in the file as "+
			"you made it. To keep a store, run `%s`. "+
			"To capture a jail's edits, run `yolo surface capture` inside the jail that "+
			"owns the workspace.\n",
			state, config.HostManagementOwnCommand)
		return true
	}
	if force {
		return false
	}
	if cmd == "reset" && t.notch == render.KindJail {
		return refuseWhileJailRuns(t, cmd, errw)
	}
	fmt.Fprintf(errw, "yolo surface %s: refusing to write, because these config files are in your real "+
		"home and not a jail's, so writing them could overwrite your own config. Run this "+
		"inside the jail that owns the workspace. To write the host's files, run it again "+
		"with --force.\n", cmd)
	// ⚠ THE `own` REMEDY THAT SAT HERE IS GONE, and what removed it is the arm above rather
	// than a change of mind. It told a user standing in a workspace that their owned real
	// home was reachable with `--setup host-self`, because before [OQ-CR4] a jail-notch reset refused
	// and that shipped path would otherwise have become unreachable without guessing the
	// flag. A jail-notch reset no longer refuses, so the branch was unreachable — and the
	// sentence would have been wrong anyway: the user is now acting on the jail they asked
	// about.
	return true
}

// capturedSurfaces returns the (agent, name) pairs that can carry a capture
// overlay for the given agent, honoring an optional surface filter. It works for
// the pseudo-agent "user" too, whose surfaces are host_files slugs rather than
// manifest entries — those are discovered from the sidecar files on disk, since
// the CLI cannot know which entries a past boot staged.
func capturedSurfaces(t configTarget, agent, surface string) []manifest.Surface {
	if agent == "user" {
		return userSidecarSurfaces(t, surface)
	}
	var out []manifest.Surface
	for _, s := range surfaceManifest().ForAgent(agent) {
		if surface != "" && s.Name != surface {
			continue
		}
		// Only CAPTURE surfaces have sidecars; rmw/copy/unrendered have none, so
		// diff and reset have nothing to operate on.
		if surfaceMode(s) != "capture" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// userSidecarSurfaces discovers host_files capture surfaces from the sidecar dir.
// The slug is opaque here (it is a percent-escaped destination path), so the
// surfaces are synthesized from the file names rather than the config — which also
// means `reset user` can clean up after an entry the user has since removed.
func userSidecarSurfaces(t configTarget, surface string) []manifest.Surface {
	if t.sidecarDir() == "" {
		return nil
	}
	// Through the store's own opener: at the jail notch a link at `.yolo` or at `.yolo/prism`
	// is refused, and named by the verb, rather than listed.
	entries, err := t.storeDir().readDir()
	if err != nil {
		return nil
	}
	var out []manifest.Surface
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "user-") || !strings.HasSuffix(name, ".overlay.json") {
			continue
		}
		slug := strings.TrimSuffix(strings.TrimPrefix(name, "user-"), ".overlay.json")
		if surface != "" && slug != surface {
			continue
		}
		out = append(out, userSurfaceFor(slug))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// configDiff implements `yolo config diff <agent[/surface]>`: what the capture
// overlay is contributing, key by key, versus the layers beneath it.
//
// It reports the overlay's own content rather than re-composing, deliberately: the
// overlay IS the divergence, and showing it directly cannot drift from what the
// engine will apply. Each key is annotated with what the layers underneath say, so
// a redundant capture (same value as the host layer — the common case) is
// distinguishable from a real edit.
//
// IT REPORTS THE CAPTURED DIVERGENCE AND NOTHING ELSE
// ([OQ-CR7](docs/reference/config-target-resolution.md#oq-cr7), ruled (a) against its own
// leaning). It used to print a per-key config-overlay PROVENANCE block beside the capture;
// that block now lives in `yolo config ls`, where the render is described — see
// configprovenance.go's header for the argument. In short: provenance answers *"which layer
// did this key come from"*, a property of the RENDER, so it would read identically before and
// after the wipe this verb measures against — and it was the second reader that let one
// report describe two homes (F1, docs/reference/config-target-resolution.md#the-config-target).
//
// The name was never the problem. *"What survives deleting every surface and regenerating
// them"* IS a diff — current state against a regenerated baseline — so the word names this
// exactly; it was only the second block that made the verb look mis-named.
func configDiff(t configTarget, args []string, out, errw io.Writer, color bool) (rc int) {
	// A link refused in the workspace's jail-writable state is named, and fails the report:
	// its answer would otherwise describe a store it did not read (stateRefusals).
	defer func() { rc = t.reportRefusals("diff", errw, rc, true) }()
	agent, surface, _, rc := surfaceArgs("diff", args, out, errw)
	if rc >= 0 {
		return rc
	}
	// THE STORE'S OWN STATE FIRST, because an unreadable store cannot be reported as an
	// absence of edits ([P3](docs/reference/config-target-resolution.md#principles), and
	// docs/reference/config-target-resolution.md#unknown-is-not-empty).
	// It read as empty until this design: os.ReadDir's error became nil and the verb printed
	// the same confident negative it prints for a store it really did read.
	state, serr := t.storeState()
	if state == storeUnreadable {
		if !t.refusals.note(serr) {
			fmt.Fprintf(errw, "yolo surface diff: cannot read the capture store %s: %v\n",
				t.sidecarDir(), serr)
		}
		return 1
	}
	pr := richtext.Printer{W: out, Color: color}
	surfaces := capturedSurfaces(t, agent, surface)
	if len(surfaces) == 0 {
		fmt.Fprintf(errw, "yolo surface diff: yolo keeps no captured edits for agent %q%s.\n",
			agent, surfaceSuffix(surface))
		return 1
	}

	contribs := renderContributions(t, io.Discard)
	found := false
	for _, s := range surfaces {
		overlay := readOverlayValue(t.overlayFile(s.Agent, s.Name))
		// The per-entry capture at the surface's config-list paths is captured divergence
		// too — the same kind of state, kept in its own file only so no overlay reader
		// mistakes it for a key — so it is reported here and nothing else about the lists
		// is: which PACKS contributed entries is a property of the render, and belongs to
		// `config ls` and `config render --explain` (OQ-CR7).
		listLines := listCaptureDiffLines(t.listCaptureFile(s.Agent, s.Name))
		if overlayIsEmpty(overlay) && len(listLines) == 0 {
			continue
		}
		found = true
		pr.Printf("[bold]# %s/%s → %s[/bold]", s.Agent, s.Name, surfacePathOrSidecar(s))
		if !overlayIsEmpty(overlay) {
			baseline := readDeclaredRenderKeys(t, s, contribs)
			for _, line := range overlayDiffLines(overlay, baseline) {
				pr.Print(line)
			}
		}
		for _, line := range listLines {
			pr.Print(line)
		}
		pr.Printf("")
	}
	if !found {
		// WHICH negative this is. "No captured edits" is a measurement and may only be
		// printed for a store that was actually read; the other two answers name themselves.
		if reason := t.noCaptureReason(state); reason != "" {
			pr.Printf("[dim]%s%s: %s.[/dim]", agent, surfaceSuffix(surface), reason)
			return 0
		}
		pr.Printf("[dim]No captured in-jail edits for %s%s.[/dim]", agent, surfaceSuffix(surface))
		return 0
	}
	pr.Printf("[dim]These values were captured from in-jail edits and outrank every layer but `computed` and `managed`.[/dim]")
	pr.Printf("[dim]Discard them with: yolo surface reset %s[/dim]", surfaceIdentity(agent, surface))
	return 0
}

// listCaptureDiffLines renders one line per captured list entry: the list path, `+` for an
// entry an in-jail edit added and `-` for one it removed. Empty for a surface with no list
// path, or one whose records are all empty (a list nobody edited in-jail).
func listCaptureDiffLines(f captureFile) []string {
	if f.name == "" {
		return nil
	}
	data, err := f.read()
	if err != nil {
		return nil
	}
	paths, recs := agentcfg.ListCaptureRecords(data)
	var lines []string
	for _, p := range paths {
		for _, e := range recs[p].Add {
			lines = append(lines, fmt.Sprintf("  [magenta]%s[/magenta]  [green]+ %s[/green] [dim](added in-jail)[/dim]",
				p, oneLineJSON(e)))
		}
		for _, e := range recs[p].Remove {
			lines = append(lines, fmt.Sprintf("  [magenta]%s[/magenta]  [red]- %s[/red] [dim](removed in-jail)[/dim]",
				p, oneLineJSON(e)))
		}
	}
	return lines
}

func surfaceIdentity(agent, surface string) string {
	if surface == "" {
		return agent
	}
	return agent + "/" + surface
}

// overlayKeyState is one captured key's relationship to yolo's own last render — the
// comparison `config diff` prints and `config promote` acts on.
//
// IT IS DATA BECAUSE IT HAS TWO CONSUMERS NOW. The comparison used to exist only as
// formatted lines, and promote needs the same answer as a decision: step 2 of
// docs/reference/config-ownership.md#what-promote-does drops every REDUNDANT key before
// classifying anything, and a second implementation of "is this capture identical to what
// yolo wrote?" is precisely the shape that made this comparison wrong for TOML surfaces
// until readLastRenderKeys' codec fix — one reader corrected, another left to drift. So
// the two commands read one function and can only be wrong together.
type overlayKeyState struct {
	// Key is the captured top-level key.
	Key string
	// Value is the captured value as one-line JSON, for DISPLAY ONLY. `config diff` prints
	// it; promote must not, and does not — see promotePlanDoc's header on why a plan names
	// keys and never values.
	Value string
	// Was is the last render's value for the key as one-line JSON, empty when the last
	// render had no such key.
	Was string
	// Redundant reports a capture identical to yolo's own last render — the common case,
	// and the one promote drops rather than declaring a value the layers already produce.
	Redundant bool
	// Deleted reports a null tombstone: the key was deleted in-jail, and the capture is the
	// record of that deletion rather than of a value.
	Deleted bool
}

// overlayKeyStates compares a decoded capture overlay against the last-render baseline,
// key by key, in sorted order. ok=false for a KEYLESS surface (raw/lines), whose overlay
// is the whole file and has no keys to compare — the caller decides what to say about it.
func overlayKeyStates(overlay any, baseline map[string]string) ([]overlayKeyState, bool) {
	m, isObject := overlay.(*jsonx.OrderedMap)
	if !isObject {
		return nil, false
	}
	states := make([]overlayKeyState, 0, m.Len())
	for _, k := range sortedKeys(m) {
		v, _ := m.Get(k)
		got := oneLineJSON(v)
		states = append(states, overlayKeyState{
			Key: k, Value: got, Was: baseline[k],
			Redundant: v != nil && baseline[k] == got,
			Deleted:   v == nil,
		})
	}
	return states, true
}

// overlayDiffLines renders one line per captured key: the key, the captured value,
// and how it compares to the last render (the bytes yolo itself wrote).
func overlayDiffLines(overlay any, baseline map[string]string) []string {
	states, ok := overlayKeyStates(overlay, baseline)
	if !ok {
		// A keyless surface (raw/lines): the whole file is the captured value.
		return []string{"  [magenta]<file>[/magenta]  " + oneLineJSON(overlay)}
	}
	var lines []string
	for _, s := range states {
		switch {
		case s.Deleted:
			lines = append(lines, fmt.Sprintf("  [magenta]%s[/magenta]  [red]deleted in-jail[/red]", s.Key))
		case s.Redundant:
			lines = append(lines, fmt.Sprintf("  [magenta]%s[/magenta]  %s [dim](same as yolo's declared render — redundant capture)[/dim]", s.Key, s.Value))
		case s.Was != "":
			lines = append(lines, fmt.Sprintf("  [magenta]%s[/magenta]  %s [dim](was %s)[/dim]", s.Key, s.Value, s.Was))
		default:
			lines = append(lines, fmt.Sprintf("  [magenta]%s[/magenta]  %s [dim](added in-jail)[/dim]", s.Key, s.Value))
		}
	}
	return lines
}

// readLastRenderKeys decodes the GIVEN last_render sidecar into per-key one-line
// JSON — path-taking for readProvenance's reason, one function over: there are two stores to
// read, and the CHOICE of which belongs to the caller holding the resolved target. A reader
// that resolved its own is how `diff` and `reset` came to describe different stores on an
// owned host (F3, docs/reference/config-target-resolution.md#the-config-target).
//
// so a captured value can be compared against what yolo last wrote. An absent or
// undecodable sidecar yields an empty map (everything reads as "added in-jail").
//
// It decodes through the SURFACE'S OWN CODEC, and that is the whole correctness
// argument. The sidecar holds the exact bytes of the last render, so its format is
// the surface's — TOML for codex/config and mise/config, JSON for the rest. Reading
// every sidecar as JSON made both TOML surfaces fail to decode, yielding an empty
// baseline, so a capture that was byte-for-byte the last render was reported as
// "(added in-jail)" — a fully redundant capture presented as a new in-jail edit.
//
// The two-step re-encode below is the other half. The overlay sidecar is
// agentcfg.marshalOverlay's encoding/json over CODEC-DECODED values, so running the
// baseline through the same transform (JSON codec encode, jsonx decode) lands both
// sides in one value model and makes them comparable by construction. Skipping it
// would trade the TOML bug for a JSON one: an integer reaches the overlay side as a
// jsonx integer literal ("5") and the codec side as float64 ("5.0"), so every
// integer-valued key in a JSON surface would start misreporting instead.
func readLastRenderKeys(lastRender captureFile, s manifest.Surface) map[string]string {
	baseline := map[string]string{}
	if lastRender.name == "" {
		return baseline
	}
	data, err := lastRender.read()
	if err != nil {
		return baseline
	}
	c, ok := codec.LookupCodec(s.Codec)
	if !ok {
		return baseline
	}
	decoded, derr := c.Decode(data)
	if derr != nil {
		return baseline
	}
	// Only the object codecs have keys; a keyless surface (lines/raw) decodes to a
	// slice or a string and falls back to the whole-file line.
	m, isObject := decoded.(map[string]any)
	if !isObject {
		return baseline
	}
	return keysFromObjectConfig(m)
}

// readDeclaredRenderKeys composes s from its declared layers (without the capture
// overlay) and returns its top-level keys as one-line JSON strings. Unlike
// last_render — which is written with the overlay applied and therefore echoes live
// captured keys back as if yolo declared them — this measures captured keys against
// what yolo's own layers produce.
func readDeclaredRenderKeys(t configTarget, s manifest.Surface, contribs *packoverlay.OverlaySet) map[string]string {
	if s.Kind() != codec.KindObject {
		return map[string]string{}
	}
	hostBytes, _, herr := hostLayerFor(t, s)
	if herr != nil {
		hostBytes = nil
	}
	var overlays []agentcfg.Overlay
	var lists []agentcfg.ListContribution
	if contribs != nil {
		overlays = contribs.For(s.Agent, s.Name)
		lists = contribs.ListsFor(s.Agent, s.Name)
	}
	_, res, err := t.composeTarget().Compose(s, render.Layers{
		HostBytes: hostBytes,
		Overlays:  overlays,
		Lists:     lists,
	})
	if err != nil {
		return map[string]string{}
	}
	m, isObject := res.Config.(map[string]any)
	if !isObject {
		return map[string]string{}
	}
	return keysFromObjectConfig(m)
}

func keysFromObjectConfig(m map[string]any) map[string]string {
	baseline := map[string]string{}
	encoded, eerr := codec.JSON{}.Encode(m)
	if eerr != nil {
		return baseline
	}
	rt, rerr := jsonx.Decode(encoded)
	if rerr != nil {
		return baseline
	}
	om, isMap := rt.(*jsonx.OrderedMap)
	if !isMap {
		return baseline
	}
	for _, k := range om.Keys() {
		v, _ := om.Get(k)
		baseline[k] = oneLineJSON(v)
	}
	return baseline
}

// configReset implements `yolo config reset <agent[/surface]>`: discard the
// capture overlay so the surface returns to what its layers produce.
//
// It removes the overlay sidecar AND the last_render sidecar, then truncates the surface to
// its pure render and WRITES THE BASELINE BACK for what it just wrote. Removing last_render
// first is not incidental — a baseline left pointing at the pre-reset render would have the
// next boot diff the truncated file against it and capture the discard as an edit — and
// neither is writing the new one: see reseedResetBaseline for what deleting it cost.
func configReset(t configTarget, args []string, out, errw io.Writer, color bool) (rc int) {
	// A link refused in the workspace's jail-writable state is named. A refusal that stopped
	// the reset has already set rc; one met by a count (a sidecar reset removes anyway) leaves
	// it alone (stateRefusals).
	defer func() { rc = t.reportRefusals("reset", errw, rc, false) }()
	agent, surface, force, rc := surfaceArgs("reset", args, out, errw)
	if rc >= 0 {
		return rc
	}
	if refuseHostSideWrite(t, "reset", force, errw) {
		return 1
	}
	surfaces := capturedSurfaces(t, agent, surface)
	if len(surfaces) == 0 {
		fmt.Fprintf(errw, "yolo surface reset: yolo keeps no captured edits for agent %q%s.\n",
			agent, surfaceSuffix(surface))
		return 1
	}

	pr := richtext.Printer{W: out, Color: color}
	// UNDER `own`, RESET IS A HOST APPLY OF THE SURFACE, so it takes the apply's composition and
	// the host-apply lock (hostapplylock.go). The lock because reset is three writes — the
	// sidecars, the truncation, the re-render — and an apply interleaved between the first two
	// would find no baseline over the user's file and adopt the very edits being discarded.
	// ⚠ What it serializes with is every OTHER TAKER of that lock: the gated launch's apply
	// (`yolo host -- <bin>`), and another reset or capture. An explicit `yolo host apply` takes
	// no lock (hostapplygate.go: "an explicit apply run alongside a gated launch is still
	// unserialised"), so one run at the same moment as a reset can still interleave with it.
	var owned *ownedHostRender
	if t.hostOwned() {
		lock, ok := holdOwnedHostLock(t, "reset", "yolo did not reset anything", surfaceIdentity(agent, surface), errw)
		if !ok {
			return 1
		}
		defer lock.Close()
		owned = newOwnedHostRender(t.store.Home)
	}
	cleared, rendered := 0, 0
	for _, s := range surfaces {
		if t.overlayPath(s.Agent, s.Name) == "" {
			// A target that keeps no capture store has no sidecars to discard, and a bare
			// os.Remove("") would report a confusing ENOENT for a path nobody named.
			continue
		}
		// A LINK AT THE SURFACE, or at a directory above it, is refused BEFORE anything is
		// discarded: the truncation below would otherwise write through it, and a reset that
		// dropped the captures and then declined the surface would leave the next launch to
		// adopt the very edits it was asked to discard.
		if surf, ok := t.surfaceStateFile(s.Path); ok {
			if err := surf.refuseLink("write"); err != nil {
				if !t.refusals.note(err) {
					fmt.Fprintf(errw, "yolo surface reset: %s/%s: %v\n", s.Agent, s.Name, err)
				}
				return 1
			}
		}
		// Filtering is fail-closed. Resolve it before removing capture sidecars so a
		// malformed staged document cannot partially reset the surface.
		if !t.hostOwned() {
			if _, _, err := hostLayerFor(t, s); err != nil {
				fmt.Fprintf(errw, "yolo surface reset: %s/%s: %v\n", s.Agent, s.Name, err)
				return 1
			}
		}
		overlayFile, lastRenderFile := t.overlayFile(s.Agent, s.Name), t.lastRenderFile(s.Agent, s.Name)
		listCaptureFile := t.listCaptureFile(s.Agent, s.Name)
		had, hadList := overlayKeyCountAt(overlayFile), listCaptureCountAt(listCaptureFile)
		overlayBefore, _ := overlayFile.read()
		removedAny := false
		// The list capture goes with the overlay: it IS captured edits (per entry, at the
		// surface's config-list paths), and a reset that kept it would re-apply the discarded
		// additions and removals on the next render. A link the jail left at any of the three
		// is removed itself, never followed.
		for _, f := range []captureFile{overlayFile, lastRenderFile, listCaptureFile} {
			if err := f.remove(); err == nil {
				removedAny = true
			} else if !os.IsNotExist(err) {
				if !t.refusals.note(err) {
					fmt.Fprintf(errw, "yolo surface reset: %s: %v\n", filepath.Base(f.path()), err)
				}
				return 1
			}
		}
		if !removedAny {
			continue
		}
		logCaptureChange(overlayFile, s, "reset", overlayBefore, nil,
			"removed by `yolo surface reset`", t.sidecarFileMode())
		// Ruling 1 / B1: also TRUNCATE the surface to its pure render.
		//
		// This is what makes reset survive adopt-on-first-migration. Deleting the two
		// sidecars is how the discard used to take effect: no baseline meant the next
		// boot re-seeded from scratch. But B1 changed that path to ADOPT the on-disk
		// file (so a first migration stops wiping agent state), and "no baseline" is
		// indistinguishable from "the user asked to discard" — so without this,
		// reset → no baseline → adopt would bring back the very edits the user just
		// discarded, making reset a silent no-op. The two halves are one change.
		//
		// Truncating also makes reset VISIBLE immediately rather than only after the
		// next boot, which is what a user means by "reset".
		baseline, note, err := truncateSurfaceToPureRender(t, s, owned)
		if err != nil {
			if !t.refusals.note(err) {
				fmt.Fprintf(errw, "yolo surface reset: %s/%s: %v\n", s.Agent, s.Name, err)
			}
			return 1
		}
		if note != "" {
			// The truncation composed something other than the full pure render, and the
			// file it just wrote looks exactly as correct either way — so say which
			// ([OQ-CR6]: an unreachable layer is reported, never silently substituted).
			pr.Printf("[dim]%s/%s: %s.[/dim]", s.Agent, s.Name, note)
		}
		// AND RE-SEED THE BASELINE THE TRUNCATION JUST MADE TRUE, rather than leaving the
		// next render to infer one (OQ-CO7 D1). See reseedResetBaseline.
		if err := reseedResetBaseline(t, lastRenderFile, baseline); err != nil {
			if !t.refusals.note(err) {
				fmt.Fprintf(errw, "yolo surface reset: %s/%s: %v\n", s.Agent, s.Name, err)
			}
			return 1
		}
		// UNDER `own`, THE RE-RENDER: the truncation above composed the surface's DECLARED
		// layers alone, and the next apply composes more — the config-overlays and config-lists
		// other packs contribute, the computed layer the derive builds from your providers,
		// servers and profile, the selection. Left there, the reset wrote a file that was neither
		// yours nor yolo's render (pi's settings.json down to two keys, its mcp.json emptied,
		// while the line below said "Cleared"). So the reset now lands what the apply lands,
		// through the apply's own write for this one surface, with the baseline it has just
		// re-seeded as the discard point: nothing of the discarded edits is left to capture.
		reRendered, rerr := owned.rerender(pr, s)
		if rerr != nil {
			fmt.Fprintf(errw, "yolo surface reset: %s/%s: the captured edits are discarded and the "+
				"file holds its declared layers, but re-rendering the rest failed: %v. Run "+
				"`yolo host apply --assert` to finish it.\n", s.Agent, s.Name, rerr)
			return 1
		}
		if reRendered {
			rendered++
		}
		cleared++
		pr.Printf("%s", resetLine(s, had, hadList, reRendered))
	}
	if cleared == 0 {
		pr.Printf("[dim]Nothing to reset for %s%s.[/dim]", agent, surfaceSuffix(surface))
		return 0
	}
	// WHICH COMMAND RE-RENDERS depends on the notch this reset ran at, and naming the wrong
	// one sends a host-side user to relaunch a jail that has nothing to do with the file they
	// just truncated. An owned host whose every surface was re-rendered here has nothing left
	// for that command to do, and says so instead.
	switch {
	case t.hostOwned() && rendered == cleared:
		pr.Printf("[dim]Re-rendered as `yolo host apply --assert` renders them, so the next " +
			"apply finds nothing to change here.[/dim]")
	case t.hostOwned():
		pr.Printf("[dim]The next `yolo host apply --assert` re-renders these files from " +
			"their layers.[/dim]")
	default:
		pr.Printf("[dim]The next jail launch re-renders these files from their layers.[/dim]")
	}
	return 0
}

// resetLine is the one line a reset prints for one surface: what it discarded, and — under
// `own` — that it re-rendered the surface. A reset that found nothing captured says so in those
// words: "Cleared … — no captured edits" read as though something had been cleared.
func resetLine(s manifest.Surface, had, hadList int, reRendered bool) string {
	id := fmt.Sprintf("[cyan]%s/%s[/cyan]", s.Agent, s.Name)
	tail := "."
	if reRendered {
		tail = ", and re-rendered it from its layers."
	}
	switch {
	case had > 0 && hadList > 0:
		return fmt.Sprintf("Reset %s — discarded %d captured %s and %d captured list %s%s", id,
			had, plural(had, "key", "keys"), hadList, plural(hadList, "entry", "entries"), tail)
	case had > 0:
		return fmt.Sprintf("Reset %s — discarded %d captured %s%s", id, had,
			plural(had, "key", "keys"), tail)
	case hadList > 0:
		return fmt.Sprintf("Reset %s — discarded %d captured list %s%s", id, hadList,
			plural(hadList, "entry", "entries"), tail)
	case reRendered:
		return fmt.Sprintf("Reset %s — no captured edits to discard; re-rendered it from its "+
			"layers.", id)
	}
	return fmt.Sprintf("Reset %s — no captured edits to discard (baseline re-seeded).", id)
}

// ownedHostRender is what `yolo config reset` and `yolo config capture` render from under
// `host_management: own`: the host apply's composition (composeHostPrelude, then
// composeHostInputs), resolved once per invocation, so a reset of one surface lands the bytes
// `yolo host apply --assert` would, and a capture records the overlay it would.
//
// nil is the jail notch's, and every method answers for it as a no-op.
type ownedHostRender struct {
	home    string
	prelude hostRenderPrelude
	inputs  *entrypoint.HostInputs
	// failure is why the full render cannot run here — a composition host apply refuses too —
	// and noted is whether that has been said: once per invocation, at the first surface.
	failure string
	noted   bool
}

// newOwnedHostRender composes the host apply's inputs for home. A composition host apply would
// refuse is not an error here: the reset still discards, truncates to the declared layers and
// says what is missing (rerender).
func newOwnedHostRender(home string) *ownedHostRender {
	r := &ownedHostRender{home: home, prelude: composeHostPrelude()}
	switch {
	case len(r.prelude.unresolved) > 0:
		r.failure = "these configured packs cannot be resolved: " +
			describeUnresolved(r.prelude.unresolved)
	case len(r.prelude.collisions) > 0:
		c := r.prelude.collisions[0]
		r.failure = fmt.Sprintf("%s is claimed by %s (%s)", c.Target,
			strings.Join(c.Packs, ", "), c.Reason)
	case len(r.prelude.overlays.Problems) > 0:
		r.failure = r.prelude.overlays.Problems[0]
	default:
		in, err := r.prelude.inputs(home)
		if err != nil {
			r.failure = err.Error()
		} else {
			r.inputs = in.inputs
		}
	}
	return r
}

// configured is the configured pack that declares s, and s as that pack composes it at the
// HOST notch's posture — never the autonomous one surfaceManifest() folds for reporting, which
// written into a real home is the 2026-08-01 permission-bypass leak. A surface no configured
// pack declares (a `user` host_files slug) comes back as it was given, with no pack.
func (r *ownedHostRender) configured(s manifest.Surface) (*packload.Pack, manifest.Surface) {
	autonomy := render.Host(r.home, nil, hostOwnership()).Profile().AgentAutonomy
	var owner *packload.Pack
	found := s
	for _, p := range r.prelude.packs {
		surfaces, probs := p.SurfacesFor(autonomy)
		if len(probs) > 0 {
			continue
		}
		// The last declaration wins, as manifest.Merge's rule has it.
		for _, ps := range surfaces {
			if ps.Agent == s.Agent && ps.Name == s.Name {
				owner, found = p, ps
			}
		}
	}
	if owner == nil {
		if hs, ok := hostSurfaceManifest().Lookup(s.Agent, s.Name); ok {
			found = hs
		}
	}
	return owner, found
}

// rerender runs the owned write for s alone (entrypoint.RenderHostSurface) and reports whether
// it landed. When it cannot run — the composition failed, no configured pack declares the
// surface, or the render refused it — the file keeps the declared layers the truncation wrote,
// and the line printed says why and what lands the rest.
func (r *ownedHostRender) rerender(pr richtext.Printer, s manifest.Surface) (bool, error) {
	if r == nil {
		return false, nil
	}
	p, _ := r.configured(s)
	if r.failure != "" {
		if !r.noted {
			r.noted = true
			pr.Printf("[yellow]Reset to the declared layers only — %s. Fix that, then run "+
				"`yolo host apply --assert` to land the rest (overlays, the computed layer and "+
				"your profile's selection).[/yellow]", richtext.Escape(r.failure))
		}
		return false, nil
	}
	if p == nil {
		return false, nil // a surface no pack declares: its declared layers are the whole render
	}
	res, ok, err := entrypoint.RenderHostSurface(p, s.Agent, s.Name, r.home, hostOwnership(),
		r.prelude.overlays, r.inputs)
	if err != nil || !ok {
		return false, err
	}
	if !strings.HasPrefix(res.Action, "rendered") && res.Action != "unchanged" &&
		res.Action != "adopted" {
		pr.Printf("[yellow]%s/%s: reset to its declared layers only — the full render did not "+
			"run (%s). `yolo host apply` shows the same line; fix what it names and run "+
			"`yolo host apply --assert`.[/yellow]", s.Agent, s.Name, richtext.Escape(res.Action))
		return false, nil
	}
	return true, nil
}

// capture is `yolo config capture` for s at an owned host: the host apply's own render of that one
// surface, in OBSERVE — the configured pack at the host posture, the overlays and config-lists,
// the computed layer and the selection — whose capture half (entrypoint.HostRenderResult.Capture)
// is persisted, and nothing else. A `host_files` surface takes the apply's own render of the
// user's entries (entrypoint.RenderHostUserFiles), from the user-scope config the apply reads.
//
// It returns the surface's captured count (overlay keys plus list entries), or -1 when nothing was
// captured, having said why; refused is a reason the user has to act on — a composition or a
// surface the apply refuses too, which leaves the edits in the file for the apply that can run.
//
// It replaces the jail notch's capture (captureSurfaceAt) here, and why it must: that runs the
// engine at the jail's Target with no layers, over the shipped pack's autonomous declaration, so
// its narrowing erased a `permissions.deny` an apply had captured (the jail posture manages it)
// and kept a key the computed layer writes (MEASURED 2026-10-04, both), and a `copy` host_files
// entry's content was not the managed layer the host folds it into.
func (r *ownedHostRender) capture(pr richtext.Printer, t configTarget, s manifest.Surface) (n int,
	refused bool, err error) {
	id := s.Agent + "/" + s.Name
	if r.failure != "" {
		if !r.noted {
			r.noted = true
			pr.Printf("[yellow]Not captured — %s. `yolo host apply` refuses this too, so nothing "+
				"records your edits until it is fixed; they stay in the files. Fix that, then run "+
				"`yolo host apply --assert`, which captures them as it renders.[/yellow]",
				richtext.Escape(r.failure))
		}
		return -1, true, nil
	}
	var results []entrypoint.HostRenderResult
	if s.Agent == userSurfaceAgent {
		var entries []config.HostFileEntry
		for _, e := range readHostUserFiles(config.UserScopeConfigOrEmpty()).render {
			if e.Slug() == s.Name {
				entries = append(entries, e)
			}
		}
		results, err = entrypoint.RenderHostUserFiles(entries, r.home, hostOwnership(), true)
	} else if p, _ := r.configured(s); p != nil {
		results, err = entrypoint.RenderHostPack(p, r.home, hostOwnership(), true,
			r.prelude.overlays, r.inputs, id)
	}
	if err != nil {
		return -1, false, err
	}
	var res *entrypoint.HostRenderResult
	for i := range results {
		if results[i].Surface == id {
			res = &results[i]
		}
	}
	if res == nil {
		pr.Printf("[dim]%s: `yolo host apply` renders nothing there in this config — nothing to "+
			"capture[/dim]", id)
		return -1, false, nil
	}
	c, ok := res.Capture()
	switch {
	case !ok && strings.HasPrefix(res.Action, "refused"):
		pr.Printf("[yellow]%s: not captured — `yolo host apply` refuses this file too (%s), "+
			"so nothing records your edits there yet; they stay in the file. Fix what it names, "+
			"then run `yolo host apply --assert`.[/yellow]", id, richtext.Escape(res.Action))
		return -1, true, nil
	case !ok && strings.HasPrefix(res.Action, "skipped"):
		pr.Printf("[dim]%s: not rendered at the host (%s) — nothing to capture[/dim]", id,
			richtext.Escape(strings.TrimPrefix(res.Action, "skipped: ")))
		return -1, false, nil
	case !ok:
		// No file, or no baseline: the jail notch's answer, in its words.
		pr.Printf("[dim]%s: never rendered here — nothing to capture[/dim]", id)
		return -1, false, nil
	}
	// The two sidecars the apply's write persists, in its bytes, at the store's own mode — and
	// REPLACED, as captureSurfaceAt replaces them, so a crash cannot leave a truncated overlay.
	overlay, listCapture := t.overlayFile(s.Agent, s.Name), t.listCaptureFile(s.Agent, s.Name)
	overlayBefore, _ := overlay.read()
	if err := overlay.replace(append(append([]byte(nil), c.Overlay...), '\n'),
		t.sidecarFileMode()); err != nil {
		return -1, false, err
	}
	logCaptureChange(overlay, s, "capture (host)", overlayBefore, c.Overlay,
		"dropped by the capture", t.sidecarFileMode())
	if c.ListCapture != nil && listCapture.name != "" {
		if err := listCapture.replace(append(append([]byte(nil), c.ListCapture...), '\n'),
			t.sidecarFileMode()); err != nil {
			return -1, false, err
		}
	}
	for _, line := range c.Repairs {
		pr.Printf("[yellow]%s.[/yellow]", richtext.Escape(line))
	}
	return overlayKeyCountAt(overlay) + listCaptureCountAt(listCapture), false, nil
}

// holdOwnedHostLock takes the host-apply lock for a `yolo config` verb writing an owned real home
// (reset, capture), or refuses with the command to run again. Not waited for, as the launch gate
// does not wait: a held lock is another process writing this home, and the verb is simply run
// again once it is done. what is the refusal's opening ("not reset"). The refusal names the
// lock's takers as they are — a gated launch's apply, another reset or capture — and not an
// explicit `yolo host apply`, which takes no lock (hostapplygate.go).
func holdOwnedHostLock(t configTarget, cmd, what, identity string, errw io.Writer) (*hostApplyLock,
	bool) {
	lock := tryHostApplyLock(t.store.Home)
	if lock == nil {
		fmt.Fprintf(errw, "yolo surface %s: %s, because another yolo process is writing this home right "+
			"now (a `yolo host -- <agent>` launch's apply, or another `yolo surface reset` or "+
			"`capture`), or yolo cannot take the lock under %s. Once it has finished, run "+
			"`yolo surface %s %s --setup host-self` again.\n", cmd, what,
			prettyHomePath(t.store.Home, filepath.Dir(hostApplyLockPath(t.store.Home))), cmd,
			identity)
		return nil, false
	}
	return lock, true
}

// reseedResetBaseline writes the last_render sidecar for the bytes `reset` has just truncated
// the surface to, or leaves it removed when the truncation wrote nothing.
//
// # Why reset writes a baseline at all, when its whole first half is deleting sidecars
//
// The deletion's STATED purpose is already this — configReset's own output says "baseline
// re-seeded", and the ruling that deletes last_render says it does so because that "makes the
// next boot take the §3.2 first-migration path, which re-seeds a truthful baseline". Reset
// then writes the file itself (ruling 1's truncation), so the truthful baseline is in its
// hands at that moment and deferring it to a boot is what costs something:
//
//   - THE NEXT RENDER MISREADS RESET'S OWN OUTPUT AS THE USER'S FILE. No trusted last_render
//     over a non-empty file is a first migration, and a first migration over bytes is an
//     ADOPTION — so it spent OQ-CO7's one-per-surface adoption archive on a copy of yolo's
//     own render, announced it as "the file as yolo found it", and left the next genuine
//     adoption with no net at all. Measured 2026-09-12 (config-ownership.md#the-adoption-archive, D1).
//   - "Cannot tell an edit from yolo's own output" is the reason captureSurfaceAt declines to
//     act with no baseline. Reset used to create exactly that state and then hand it to the
//     boot render, which has no such guard.
//
// Ruling 1's "the two halves are one change" is untouched by this — the truncation and the
// discard both stay, and this is the same re-seed the deletion was reaching for, performed by
// the half that knows the bytes instead of by the one that has to guess them. What it costs
// is that the next boot is no longer a first migration for this surface, so the §4.7 orphan
// retirement does not fire on it; that sweep is keyed to a surface's FIRST render into a home
// (RetireOnFirstRender), which a reset is not.
//
// An ABSENT surface file leaves the sidecar deleted, and that is not an omission: last_render
// means "the exact bytes yolo wrote last", so a baseline for a file that does not exist is a
// lie the next render would act on — it would read the absent file as an empty one, diff it
// against the baseline, and capture a tombstone for every key.
func reseedResetBaseline(t configTarget, lastRender captureFile, baseline []byte) error {
	if len(baseline) == 0 {
		return nil
	}
	// THE STORE'S OWN MODE, off the same target that decided where the store is — 0600 in a
	// real home, 0644 in a workspace. Read through the Target rather than spelled here: a
	// hand-copied 0644 would put a host user's own config bytes, credentials included, in a
	// world-readable file.
	// A regular file in the store, whatever the jail left at the name, and written atomically
	// (captureFile.replace): a baseline truncated by a crash would be diffed by the next
	// render as the user's edit.
	return lastRender.replace(baseline, t.sidecarFileMode())
}

// readOverlayValue decodes the GIVEN overlay sidecar, or nil. File-taking for
// readLastRenderKeys' reason: which store is the resolved target's answer, not this
// reader's.
func readOverlayValue(f captureFile) any {
	if f.name == "" {
		return nil
	}
	data, err := f.read()
	if err != nil {
		return nil
	}
	v, err := jsonx.Decode(data)
	if err != nil {
		return nil
	}
	return v
}

// overlayIsEmpty reports whether an overlay contributes nothing.
func overlayIsEmpty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case *jsonx.OrderedMap:
		return t.Len() == 0
	case []any:
		return len(t) == 0
	case string:
		return t == ""
	default:
		return false
	}
}

// unslugHostFilePath reverses config.HostFileEntry.Slug: "_hh" is a two-hex-digit
// escape and every other byte passed through unchanged. A malformed tail is
// returned as-is rather than dropped — this is display text, so being readable
// matters more than being strict.
func unslugHostFilePath(slug string) string {
	var b strings.Builder
	for i := 0; i < len(slug); i++ {
		if slug[i] != '_' || i+2 >= len(slug) {
			b.WriteByte(slug[i])
			continue
		}
		var v int
		if _, err := fmt.Sscanf(slug[i+1:i+3], "%02x", &v); err != nil {
			b.WriteByte(slug[i])
			continue
		}
		b.WriteByte(byte(v))
		i += 2
	}
	return b.String()
}

// surfacePathOrSidecar names a surface's destination, falling back to the sidecar
// identity for a user surface (whose path lives in config, not the manifest).
func surfacePathOrSidecar(s manifest.Surface) string {
	if s.Path != "" {
		return s.Path
	}
	if built, ok := surfaceManifest().Lookup(s.Agent, s.Name); ok && built.Path != "" {
		return built.Path
	}
	return "(host_files entry " + s.Name + ")"
}

func surfaceSuffix(surface string) string {
	if surface == "" {
		return ""
	}
	return "/" + surface
}

// oneLineJSON renders a decoded value as compact single-line JSON for a diff line.
func oneLineJSON(v any) string {
	s, err := jsonx.DumpsCompact(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return s
}

// sortedKeys returns an ordered map's keys sorted, for deterministic output.
func sortedKeys(m *jsonx.OrderedMap) []string {
	keys := append([]string(nil), m.Keys()...)
	sort.Strings(keys)
	return keys
}

// truncateSurfaceToPureRender rewrites a surface file with the composition yolo
// would produce from its declared layers alone — no captured overlay. It is the
// second half of `reset` (see configReset): discarding the sidecars is what stops
// the edits being re-applied, and this is what removes them from the file the agent
// reads right now.
//
// It RETURNS the bytes it wrote, in the shape the last_render sidecar takes (the encoded
// surface plus the codec's terminator, no generated header — entrypoint.surfaceText's shape,
// which is what the boot writer persists). That return is what lets reset re-seed the baseline
// for its own write instead of deleting it and leaving the next render to guess; see
// reseedResetBaseline. nil means nothing was written.
//
// An ABSENT surface file is left absent: reset discards edits, it does not create
// files the jail has not written yet.
//
// The computed layer is deliberately not supplied — for the same reason
// `config render` omits it (jail-absolute paths built from $HOME; see
// renderSurface). The next boot recomputes it, so the only cost is that a
// computed-layer key is briefly missing from the file between reset and restart,
// which is strictly better than leaving a discarded edit in place.
//
// # It has two notches, because "the pure render" is the NOTCH's, not the surface's
//
// In a jail it is the jail's: ${workspace} resolves to the container workspace, and a
// surface with a host layer re-reads its own file for those bytes. Host-side under
// `host_management: own` BOTH of those are wrong, and each in a way that would defeat the
// reset it is performing:
//
//   - ${workspace} HAS NO HOST REFERENT. Substituting the container's literal would write
//     "/workspace"-keyed entries into the user's real home — keys their agent never looks at.
//     The host render prunes those branches instead (entrypoint.PruneWorkspaceKeyed), and this
//     calls the SAME function so the truncation lands on the bytes the next apply would write.
//   - THERE IS NO SEPARATE HOST LAYER TO RE-READ. At this notch the surface's own file IS
//     what a `host` layer carries elsewhere, and it reaches the render through ADOPTION, not
//     as a layer (see the `stateful` arm of entrypoint.RenderHostPack). Feeding it back here
//     would preserve exactly the keys the user asked to discard — reset as a no-op, which is
//     the failure the truncation exists to prevent.
func truncateSurfaceToPureRender(t configTarget, s manifest.Surface, owned *ownedHostRender) ([]byte, string, error) {
	surf, ok := t.surfaceStateFile(s.Path)
	if !ok {
		// NOT RESOLVABLE AT THIS NOTCH (§4.1's last row). Never a fallback to the process
		// home: host-side that is the invoking human's own dotfile, and truncating it is the
		// class that put a jail's autonomy posture into a real home once.
		return nil, "", nil
	}
	// The plain form FOLLOWS a link, on purpose: at the host notch, or in-jail, the file is
	// the process's own, and a real-home surface may be a link into a dotfiles repo. The
	// rooted form, a jail's overlay read from the host, refuses one (captureFile).
	if err := surf.refuseLink("write"); err != nil {
		return nil, "", err
	}
	if !surf.rooted() {
		if _, err := os.Stat(surf.name); err != nil {
			if os.IsNotExist(err) {
				return nil, "", nil
			}
			return nil, "", err
		}
	} else if _, err := surf.lstat(); err != nil {
		if os.IsNotExist(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	if s.Codec == "" {
		// A SURFACE NOBODY CAN RE-RENDER, so there is no "pure render" to truncate to — and
		// since [OQ-CR4] made a host-side jail-notch reset routine rather than
		// --force-only, this is the ONE case left rather than every `user` surface.
		//
		// A `user` surface now carries the codec, defaults and managed layers of the
		// `host_files` entry whose Slug matches (userSurfaceFor), which is what the comment
		// this replaces named as the better answer. What remains codec-less is an entry the
		// user has SINCE REMOVED: its sidecars are still on disk — cleaning up after
		// exactly that is why `reset user` discovers surfaces from file names rather than
		// from config — and there is no declaration left to re-render from. Discarding the
		// sidecars is the whole of reset for it, correctly.
		return nil, "", nil
	}
	if t.hostOwned() {
		if owned == nil {
			owned = newOwnedHostRender(t.store.Home)
		}
		text, err := truncateHostSurfaceToPureRender(t, owned, s, surf.name)
		return text, "", err
	}
	// THE HOST LAYER IS THE PREVIEW'S, which is [OQ-CR4] inheriting [OQ-CR6]'s answer — the
	// dependency the design states as *"the truncation writes the same layer"*.
	//
	// It read the surface's own DESTINATION until then, and for a `readsHost` surface that
	// is the file being reset: the captured edit came straight back in as a `host` key and
	// the reset was a no-op on the one surface class most likely to have one. (The trap is
	// recorded from the other side in configls_test.go's withScratchHome, which noticed that
	// a truncation of claude/settings "composes the same bytes back".) hostLayerFor reads
	// the copy the LAUNCH staged instead, so an in-jail reset keeps the user's own host keys
	// and discards only the capture — and host-side, where that copy is out of reach, it
	// says so and composes without, which the next launch re-renders correctly.
	hostBytes, note, err := hostLayerFor(t, s)
	if err != nil {
		return nil, "", err
	}
	// The jail notch's own Target does the ${workspace} substitution and the fold — the
	// same render.Target.Compose the boot render calls, which is what makes "the pure
	// render" one definition rather than this file's opinion of one.
	sub, res, err := t.composeTarget().Compose(s, render.Layers{HostBytes: hostBytes})
	if err != nil {
		return nil, "", err
	}
	text := pureRenderText(sub, res.Encoded)
	// Truncate in place, in every form, never a rename: the surface is a mount-visible file.
	// Host-side at the host notch it can be a `host_files` source a running jail binds as a
	// single file; in-jail it can be a single-file bind target; and a workspace's store is
	// itself a bind source for single files (`bash_history`, `yolo-user-env.sh` and the rest
	// at the top of <workspace>/.yolo/home, internal/cli/run/assemble_parts.go), which a home
	// surface such as ~/.bash_history maps onto (jailHomeRel). docs/reference/jail-home.md,
	// "No rename-writes to mount-visible files". The sidecars are the atomic half
	// (captureFile.replace): no mount names a file in either store.
	if err := surf.write(text, 0o644); err != nil {
		return nil, "", err
	}
	return text, note, nil
}

// userSurfaceFor is the manifest.Surface a `user` host_files slug composes as: the declared
// entry's codec, defaults and managed layers when the entry is still declared, and the bare
// name-and-path synthesis when it is not.
//
// The PATH is derived from the slug either way — a reversible percent-escape of the
// destination (config.HostFileEntry.Slug) — so a diff header names the FILE rather than the
// escaped slug even for an entry that is gone, which is the case `reset user` exists to
// clean up after.
//
// The LAYERS need the config, and that is the read the residue this replaces declined to do.
// Without them a `user` surface has no codec, so the truncation could not run at all; with
// them it composes exactly what the boot render composes for that entry
// (entrypoint.HostFileSurface is the one lowering, so the two cannot disagree about which
// layers an entry contributes).
func userSurfaceFor(slug string) manifest.Surface {
	if entry, ok := userHostFileEntry(slug); ok {
		s := entrypoint.HostFileSurface(entry)
		s.Path = "~/" + unslugHostFilePath(slug)
		return s
	}
	return manifest.Surface{Agent: "user", Name: slug, Path: "~/" + unslugHostFilePath(slug)}
}

// pureRenderText is the file body for a composed surface at this notch: render.SurfaceText,
// as []byte for the writers below. It RESTATED entrypoint.surfaceText's rule until the two
// render paths were collapsed — the docstring said so, which is what made it findable — and
// now calls the one definition, so "reset's bytes, reset's baseline, and the boot render's
// bytes are the same bytes" is a fact rather than three blocks agreeing by hand.
//
// Deliberately the BODY and not render.FileText: what this returns is written to the file AND
// returned to reseed the §5 baseline (see the caller), and the baseline must hold what the
// engine produced, without the generated header. A toml surface therefore comes back from a
// reset without its banner and regains it on the next boot render, which the capture diff
// cannot see either way — it runs on decoded values.
func pureRenderText(s manifest.Surface, encoded []byte) []byte {
	return []byte(render.SurfaceText(s, encoded))
}

// truncateHostSurfaceToPureRender is truncateSurfaceToPureRender at the host notch under
// `host_management: own`: compose from the DECLARED layers alone — no ${workspace} referent,
// no host layer, no overlay — and write that. See its caller for why each of those three is
// a deliberate difference rather than an omission.
//
// # A FOURTH difference, and the one that is not about layers: the AUTONOMY POSTURE
//
// The surface handed in came from surfaceManifest(), which folds each pack's AUTONOMOUS
// posture because its callers are reporting commands (see hostSurfaceManifest for the whole
// argument). Writing that composition into a real home puts the jail's permission bypass into
// the user's own config — the 2026-08-01 leak. So the surface is RE-RESOLVED here at the host
// notch, by its own (agent, name), from the CONFIGURED pack that declares it, at the host
// Target's posture (ownedHostRender.configured) — the pack host apply renders, which for a
// configured pack shadowing a shipped one is not the shipped declaration the lookup here used to
// read.
//
// Re-resolving rather than taking the resolved surface as a parameter keeps the choice at the
// one place that writes: a caller that forgot to pass the host surface would be a silent leak,
// while a surface no configured pack declares falls back to the shipped host-posture manifest
// and then to the one it was given — a pseudo-agent "user" host_files slug, which declares no
// autonomy posture and so cannot carry the keys this guards against.
func truncateHostSurfaceToPureRender(t configTarget, owned *ownedHostRender, s manifest.Surface,
	path string) ([]byte, error) {
	_, s = owned.configured(s)
	// PRUNE, then compose at the host Target — which substitutes nothing, because a host
	// notch has no ${workspace} referent to substitute against (render.Target.Prepare).
	// The two steps are the same pair entrypoint.RenderHostPack performs, in the same
	// order, which is the whole reason PruneWorkspaceKeyed is exported.
	sub, _ := entrypoint.PruneWorkspaceKeyed(s)
	sub, res, err := t.store.Compose(sub, render.Layers{})
	if err != nil {
		return nil, err
	}
	text := pureRenderText(sub, res.Encoded)
	// 0644 and truncate-in-place, as the jail twin does: this is the agent's own file, not a
	// sidecar, and its inode may be one something else is holding.
	if err := os.WriteFile(path, text, 0o644); err != nil {
		return nil, err
	}
	return text, nil
}

// configCapture folds the current on-disk edits into the overlay sidecar NOW, instead
// of waiting for the next boot (E3).
//
// It exists for observability, not correctness. Nothing is lost without it: every
// composed surface lives under a host-backed bind, so an edit and its baseline both
// survive `--rm`, and the next boot captures normally. What lags is VISIBILITY — until
// that boot, `yolo config diff` cannot show an edit made this session, so a user
// checking their own divergence sees a stale answer with no indication it is stale.
//
// It performs exactly the capture half of a render and writes nothing else: diff the file
// against the last_render baseline, accumulate into the overlay, narrow it against the layers
// that outrank it, persist. It deliberately does NOT re-render the surface.
//
// WHICH RENDER'S CAPTURE HALF depends on the notch, because the narrowing reads the layers. In
// the jail it is the engine's capture with no layers (captureSurfaceAt), which is the boot
// render's for every key the jail's declared layers decide. At an owned host it is the host
// apply's own render of the surface, in observe (ownedHostRender.capture), because there the
// narrowing reads what the jail's does not — the host posture's managed layer and the computed
// layer — and a capture composed the jail's way erased edits the apply keeps.
func configCapture(t configTarget, args []string, out, errw io.Writer, color bool) (rc int) {
	// A link refused in the workspace's jail-writable state is named. Capture replaces a link
	// at a sidecar it writes rather than following it, so a refusal fails the verb only where
	// it stopped the capture (a link at the surface, or at a directory) and has set rc.
	defer func() { rc = t.reportRefusals("capture", errw, rc, false) }()
	agent, surface, force, rc := surfaceArgs("capture", args, out, errw)
	if rc >= 0 {
		return rc
	}
	if refuseHostSideWrite(t, "capture", force, errw) {
		return 1
	}
	surfaces := capturedSurfaces(t, agent, surface)
	if len(surfaces) == 0 {
		fmt.Fprintf(errw, "yolo surface capture: yolo keeps no captured edits for agent %q%s.\n",
			agent, surfaceSuffix(surface))
		return 1
	}
	pr := richtext.Printer{W: out, Color: color}
	// UNDER `own`, THE APPLY'S LOCK, as reset takes it: an apply writes the file and then its
	// baseline, and a capture reading between the two would record yolo's own new values as edits
	// of yours. The same boundary as reset's: an explicit `yolo host apply` takes no lock.
	var owned *ownedHostRender
	if t.hostOwned() {
		lock, ok := holdOwnedHostLock(t, "capture", "yolo did not capture anything", surfaceIdentity(agent, surface),
			errw)
		if !ok {
			return 1
		}
		defer lock.Close()
		owned = newOwnedHostRender(t.store.Home)
	}
	captured, refused := 0, false
	for _, s := range surfaces {
		if owned != nil {
			n, declined, err := owned.capture(pr, t, s)
			if err != nil {
				if !t.refusals.note(err) {
					fmt.Fprintf(errw, "yolo surface capture: %s/%s: %v\n", s.Agent, s.Name, err)
				}
				return 1
			}
			refused = refused || declined
			if n >= 0 {
				captured++
				pr.Printf("Captured [cyan]%s/%s[/cyan] — %d %s now recorded.",
					s.Agent, s.Name, n, plural(n, "key", "keys"))
			}
			continue
		}
		n, err := captureSurfaceNoting(t, s, func(line string) {
			pr.Printf("[yellow]%s[/yellow]", richtext.Escape(line))
		})
		if err != nil {
			if !t.refusals.note(err) {
				fmt.Fprintf(errw, "yolo surface capture: %s/%s: %v\n", s.Agent, s.Name, err)
			}
			return 1
		}
		if n < 0 {
			// No baseline yet: the surface has never been rendered in this workspace,
			// so there is nothing to diff against. Skipping is right, but say so —
			// silence would read as "captured, nothing to do".
			pr.Printf("[dim]%s/%s: never rendered here — nothing to capture[/dim]", s.Agent, s.Name)
			continue
		}
		captured++
		pr.Printf("Captured [cyan]%s/%s[/cyan] — %d %s now recorded.",
			s.Agent, s.Name, n, plural(n, "key", "keys"))
	}
	if captured > 0 {
		pr.Printf("[dim]`yolo surface diff` now reflects the current files.[/dim]")
	}
	if refused {
		// The verb did not do what it was asked for at least one surface, and each line above
		// named why and the next step.
		return 1
	}
	return 0
}

// captureLocation is where ONE capture reads and writes: the surface file itself
// plus its sidecars.
//
// It exists because capture has two callers that resolve those files
// differently, and only differently. `yolo config capture` runs inside the jail
// that owns the workspace, so `~` is the jail's home and the sidecar dir is the
// cwd's — the local case. Capture-on-terminate runs on the HOST after the
// container is gone, where `~` is the invoking human's real home and reading it
// would be the G2 privacy defect refuseHostSideWrite exists to stop; it resolves
// the same files against the workspace's host-side backing dirs instead, and
// beneath a root on each (captureFile), because the jail can write both.
// Making the files a parameter is what lets the second caller reuse the engine
// call below rather than grow a second capture implementation that would be free
// to disagree with it.
type captureLocation struct {
	surface    captureFile // the composed file the agent reads and may have edited
	lastRender captureFile // yolo's own last output, the baseline an edit is measured against
	overlay    captureFile // the accumulated captured edits (written)
	// listCapture is the per-entry capture at the surface's config-list paths (read AND
	// written). It is also where this capture learns WHICH paths are list paths — it passes
	// no layers, so no contribution can tell it — and without it a capture would freeze the
	// whole array into the overlay, the defect per-entry capture exists to end. An empty
	// name means the caller has none.
	listCapture captureFile
	// layers carries optional declared layers so captureSurfaceAt can retire keys
	// that already converged with host/pack declarations.
	layers render.Layers
	// sidecarMode is the mode the written sidecars get: their store's
	// (render.Target.SidecarFileMode), 0600 in a real home.
	sidecarMode fs.FileMode
	// note receives the one line per provider key the capture refused (captureproviderkeys.go);
	// nil prints nothing, and the key is refused all the same.
	note func(string)
	// skipUnedited is set by the teardown capture only (CBT-D16): when the surface file equals
	// yolo's last render byte for byte there is no edit to record, so nothing is composed or
	// written. The on-demand capture leaves it false and always captures.
	skipUnedited bool
}

// captureFile is one file a `yolo config` verb, or a capture, reads or writes: name below a
// root, or, with no root, name as a plain path.
//
// The ROOTED form is the host's, for a file in a workspace's jail-writable state: the capture
// store `<workspace>/.yolo/prism`, or the workspace overlay `<workspace>/.yolo/home` that backs
// the jail's home. The jail can leave a symbolic link at any name there, or at a directory on
// the way, so the host never follows one (docs/reference/jail-home.md, "Host code in
// jail-writable state"): a read takes only a regular file, a write replaces anything else at
// name with a regular file, a remove takes the name itself, and a link at a directory on the
// way, or at a name being read, is refused with errStateIsLink, naming it. The root is either
// held by the caller (root: capture-on-terminate opens its two once) or opened for each access
// (workspace and dir: the `yolo config` verbs, through configTarget), so a target carries no
// open handle. The plain form is the in-jail verbs' and the host notch's, where every path is
// the process's own.
type captureFile struct {
	root *os.Root
	// workspace and dir name the root to open for each access, when root is nil:
	// <workspace>/.yolo/<dir>, opened through openCaptureDir: dir is one name (prism, the legacy
	// home) or a setup's home, setups/<setup>/home.
	workspace, dir string
	name           string
	// refusals, when set, collects every link refusal read() meets, for the verbs whose
	// readers swallow a read error (see stateRefusals).
	refusals *stateRefusals
}

// errStateIsLink is why a verb refused a name in a workspace's jail-writable state.
var errStateIsLink = errors.New("it is a symbolic link, and the jail can write the directory " +
	"it is in, so yolo config does not follow it (remove the link; the next launch writes a " +
	"real one)")

func (f captureFile) rooted() bool { return f.root != nil || f.workspace != "" }

// rootDir is the directory the root is on, for naming a path in a refusal.
func (f captureFile) rootDir() string {
	if f.root != nil {
		return f.root.Name()
	}
	return filepath.Join(paths.WorkspaceStateDir(f.workspace), f.dir)
}

// path is the file's full path, for naming it.
func (f captureFile) path() string {
	if !f.rooted() {
		return f.name
	}
	return filepath.Join(f.rootDir(), f.name)
}

// beneath runs fn on the root, after refusing a link at `.yolo`, at the root's own directory,
// at a directory on the way to name, and, when leaf is set, at name itself. The rooted form
// only: every caller checks rooted() first.
func (f captureFile) beneath(op string, leaf bool, fn func(r *os.Root) error) error {
	r := f.root
	if r == nil {
		opened, err := openCaptureDir(f.workspace, f.dir)
		if err != nil {
			var linked *paths.LinkedStateDirError
			if errors.As(err, &linked) {
				return &fs.PathError{Op: op, Path: linked.Path, Err: errStateIsLink}
			}
			return err
		}
		defer opened.Close()
		r = opened
	}
	parts := strings.Split(f.name, string(filepath.Separator))
	n := len(parts) - 1
	if leaf {
		n = len(parts)
	}
	for i := 1; i <= n; i++ {
		prefix := filepath.Join(parts[:i]...)
		fi, err := r.Lstat(prefix)
		if err != nil {
			break // absent, or unreadable: fn meets it and reports it
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return &fs.PathError{Op: op, Path: filepath.Join(f.rootDir(), prefix), Err: errStateIsLink}
		}
	}
	return fn(r)
}

func (f captureFile) read() ([]byte, error) {
	if !f.rooted() {
		return os.ReadFile(f.name)
	}
	var data []byte
	err := f.beneath("read", true, func(r *os.Root) (err error) {
		data, err = paths.ReadRegularFileBeneath(r, f.name)
		return err
	})
	f.refusals.note(err)
	return data, err
}

func (f captureFile) write(data []byte, perm fs.FileMode) error {
	if !f.rooted() {
		return os.WriteFile(f.name, data, perm)
	}
	return f.beneath("write", false, func(r *os.Root) error {
		return paths.WriteRegularFileBeneath(r, f.name, data, perm)
	})
}

// replace writes name atomically, a temp file beside it and then a rename over it, so a crash
// mid-write cannot leave it truncated. Rooted, both halves stay beneath the root: the temp is
// created O_EXCL, so never through a link the jail left at its name, and the rename replaces
// whatever is at name, a link included, without following it. A link at a directory on the
// way is refused, as for write.
func (f captureFile) replace(data []byte, perm fs.FileMode) error {
	if !f.rooted() {
		return replaceFile(nil, f.name, data, perm)
	}
	return f.beneath("write", false, func(r *os.Root) error {
		return replaceFile(r, f.name, data, perm)
	})
}

// replaceFile is replace's one implementation, beneath r, or by plain path when r is nil.
func replaceFile(r *os.Root, name string, data []byte, perm fs.FileMode) error {
	var (
		open   = os.OpenFile
		rename = os.Rename
		remove = os.Remove
	)
	if r != nil {
		open, rename, remove = r.OpenFile, r.Rename, r.Remove
	}
	var tmp string
	var t *os.File
	for i := 0; ; i++ {
		tmp = filepath.Join(filepath.Dir(name), fmt.Sprintf(".yolo-replace-%d-%d", os.Getpid(), i))
		var err error
		t, err = open(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || i == 99 {
			return err
		}
	}
	if _, err := t.Write(data); err != nil {
		t.Close()
		remove(tmp)
		return err
	}
	// Chmod through the handle: O_CREATE's perm is masked by the umask.
	if err := t.Chmod(perm); err != nil {
		t.Close()
		remove(tmp)
		return err
	}
	if err := t.Close(); err != nil {
		remove(tmp)
		return err
	}
	if err := rename(tmp, name); err != nil {
		remove(tmp)
		return err
	}
	return nil
}

// remove removes name itself: a link there is removed, never followed.
func (f captureFile) remove() error {
	if !f.rooted() {
		return os.Remove(f.name)
	}
	return f.beneath("remove", false, func(r *os.Root) error { return r.Remove(f.name) })
}

// lstat reports what is at name without following a link there.
func (f captureFile) lstat() (fs.FileInfo, error) {
	if !f.rooted() {
		return os.Lstat(f.name)
	}
	var fi fs.FileInfo
	err := f.beneath("read", false, func(r *os.Root) (err error) {
		fi, err = r.Lstat(f.name)
		return err
	})
	f.refusals.note(err)
	return fi, err
}

// readDir lists the directory at name (for the store itself, ".").
func (f captureFile) readDir() ([]fs.DirEntry, error) {
	if !f.rooted() {
		return os.ReadDir(f.name)
	}
	var entries []fs.DirEntry
	err := f.beneath("read", false, func(r *os.Root) (err error) {
		entries, err = fs.ReadDir(r.FS(), f.name)
		return err
	})
	f.refusals.note(err)
	return entries, err
}

// refuseLink returns the refusal of a link at name, or on the way to it, before a caller
// that must not start an operation it cannot finish (reset, which discards the captures
// only once it knows it can truncate the surface). nil for a plain file, and for an absent
// one.
func (f captureFile) refuseLink(op string) error {
	if !f.rooted() {
		return nil
	}
	err := f.beneath(op, true, func(*os.Root) error { return nil })
	if errors.Is(err, errStateIsLink) {
		return err
	}
	return nil
}

// stateRefusals collects the link refusals a verb's readers met, once per path, so the verb
// can name them. Most of those readers swallow a read error by design (an absent sidecar is
// no edits), and a refused link must not read as an absent file: the verb would print a
// confident answer about a store it did not read.
type stateRefusals struct {
	seen map[string]bool
	errs []error
}

// note records err when it is a link refusal, reporting whether it was. A nil log records
// nothing and reports false, so its caller prints the error itself.
func (l *stateRefusals) note(err error) bool {
	if l == nil || !errors.Is(err, errStateIsLink) {
		return false
	}
	key := err.Error()
	var pe *fs.PathError
	if errors.As(err, &pe) {
		key = pe.Path
	}
	if l.seen == nil {
		l.seen = map[string]bool{}
	}
	if !l.seen[key] {
		l.seen[key] = true
		l.errs = append(l.errs, err)
	}
	return true
}

// reportRefusals prints every link refusal the verb met, and turns a successful rc into 1
// when failed is set: `diff` and `ls` report on files they could not read, so their answer
// is incomplete. `reset` and `capture` finished what they were asked to do, replacing or
// removing the link rather than following it, so they name it and keep their rc.
func (t configTarget) reportRefusals(cmd string, errw io.Writer, rc int, failed bool) int {
	if t.refusals == nil || len(t.refusals.errs) == 0 {
		return rc
	}
	for _, err := range t.refusals.errs {
		fmt.Fprintf(errw, "yolo surface %s: %v\n", cmd, err)
	}
	t.refusals.errs, t.refusals.seen = nil, nil
	if failed && rc == 0 {
		return 1
	}
	return rc
}

// captureSurface folds one surface's on-disk state into its overlay, returning the
// resulting overlay key count, or -1 when there is no baseline to diff against. Every path
// comes off the RESOLVED TARGET, which is what makes this and the diff that reports it read
// one store.
func captureSurface(t configTarget, s manifest.Surface) (int, error) {
	return captureSurfaceNoting(t, s, nil)
}

// captureSurfaceNoting is captureSurface with note receiving the line for each provider key the
// capture refused (captureLocation.note).
func captureSurfaceNoting(t configTarget, s manifest.Surface, note func(string)) (int, error) {
	surf, ok := t.surfaceStateFile(s.Path)
	if !ok {
		return -1, nil // not resolvable at this notch: the same answer as "no baseline"
	}
	overlay, listCapture := t.overlayFile(s.Agent, s.Name), t.listCaptureFile(s.Agent, s.Name)
	var layers render.Layers
	if hostBytes, _, herr := hostLayerFor(t, s); herr == nil {
		layers.HostBytes = hostBytes
	}
	if contribs := renderContributions(t, io.Discard); contribs != nil {
		layers.Overlays = contribs.For(s.Agent, s.Name)
		layers.Lists = contribs.ListsFor(s.Agent, s.Name)
	}
	captured, err := captureSurfaceAt(s, captureLocation{
		surface:     surf,
		lastRender:  t.lastRenderFile(s.Agent, s.Name),
		overlay:     overlay,
		listCapture: listCapture,
		layers:      layers,
		sidecarMode: t.sidecarFileMode(),
		note:        note,
	})
	if err != nil || !captured {
		return -1, err
	}
	return overlayKeyCountAt(overlay) + listCaptureCountAt(listCapture), nil
}

// captureSurfaceAt is the capture itself, over explicit files. Both callers land
// here, so there is exactly one definition of what capturing means. It reports false
// when there was nothing to capture: no surface file, or no baseline.
func captureSurfaceAt(s manifest.Surface, at captureLocation) (bool, error) {
	current, err := at.surface.read()
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	lastRender, err := at.lastRender.read()
	if err != nil {
		return false, nil // no baseline: cannot tell an edit from yolo's own output
	}
	if at.skipUnedited && bytes.Equal(current, lastRender) {
		return false, nil // unedited since yolo's last render: nothing to capture (CBT-D16)
	}
	overlayJSON, _ := at.overlay.read()
	var listCaptureJSON []byte
	if at.listCapture.name != "" {
		listCaptureJSON, _ = at.listCapture.read()
	}

	// Reuse the RENDERER's capture path rather than reimplementing the diff: a second
	// implementation would be free to disagree with the boot render, which is the one
	// thing this must not do. Same entry the boot render calls, at the jail notch's
	// Target — no layers, because capture only compares what is on disk (see above).
	//
	// THE PROVIDER KEYS ARE NEVER CAPTURED (PP-D15, ruled 2026-10-11: "we should in fact
	// overwrite that. That's just the way precedence works… the profile should [win]"): a key
	// the agent's provider selection decides is a managed key, so an in-jail edit at one is
	// refused here, logged, and named, and the profile stays the only way to set it.
	_, out, err := localTarget().ComposeStateful(s, at.layers, render.State{
		CurrentBytes:      current,
		LastRenderPresent: true,
		LastRenderBytes:   lastRender,
		OverlayJSON:       overlayJSON,
		ListCaptureJSON:   listCaptureJSON,
		ProviderKeys:      captureProviderKeys(s),
	})
	if err != nil {
		return false, err
	}
	// Both sidecars are REPLACED (captureFile.replace), never truncated in place, so a crash
	// mid-write cannot leave the next render a truncated overlay; and at the store's own mode,
	// which a rename takes from the writer rather than from the file it replaces.
	if err := at.overlay.replace(append(out.OverlayJSON, '\n'), at.sidecarMode); err != nil {
		return false, err
	}
	logCaptureChangeWith(at.overlay, s, "capture", overlayJSON, out.OverlayJSON,
		"dropped by the capture", at.sidecarMode, out.ProviderKeyDrops)
	noteCaptureProviderKeyDrops(at.note, s, out.ProviderKeyDrops)
	// The per-entry half, written only when the surface HAS a list path (the sidecar named
	// one) — nil otherwise, and then no file is created.
	if out.ListCaptureJSON != nil && at.listCapture.name != "" {
		if err := at.listCapture.replace(append(out.ListCaptureJSON, '\n'), at.sidecarMode); err != nil {
			return false, err
		}
	}
	return true, nil
}

// listCaptureCountAt is how many captured list entries the given list-capture sidecar
// holds (adds plus removes), 0 when absent — the per-entry half of a surface's captured
// edits, counted beside the overlay's keys.
func listCaptureCountAt(f captureFile) int {
	if f.name == "" {
		return 0
	}
	data, err := f.read()
	if err != nil {
		return 0
	}
	return agentcfg.ListCaptureEntryCount(data)
}

// userHostFileEntry is the `host_files` entry a `user` surface slug came from, or ok=false
// when the user no longer declares one.
//
// Read with probeSource=false, the same way `config ls` reads them: these are inspection and
// undo commands, which must not differ (or fail) because a host path is absent, and in-jail
// those paths are not in the mount namespace at all.
//
// DELIBERATELY UNCACHED, unlike surfaceManifest beside it. That cache is safe because a
// manifest is a property of the BINARY; this answer is a property of the user's config on
// disk, so a process-lifetime memo would pin whichever config was loaded first — invisible
// in a one-shot CLI and wrong in anything that reads two (the test binary is the one that
// exists today). A handful of loads per interactive invocation is not worth that.
func userHostFileEntry(slug string) (config.HostFileEntry, bool) {
	cfg, err := config.LoadConfig("", false, func(string) {})
	if err != nil {
		return config.HostFileEntry{}, false
	}
	entries, err := config.LoadHostFiles(cfg, func(string) {}, false)
	if err != nil {
		return config.HostFileEntry{}, false
	}
	for _, e := range entries {
		if e.Slug() == slug {
			return e, true
		}
	}
	return config.HostFileEntry{}, false
}
