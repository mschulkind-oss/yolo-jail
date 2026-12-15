package cli

// configpromotewrite.go is the promote write half (docs/reference/config-ownership.md#what-promote-does): the
// WRITE half of `yolo config promote` — resolving a destination, declaring the keys there,
// and resetting them out of the capture overlay so the value is declared in exactly one
// place.
//
// # Steps 5 and 6 are ONE logical write
//
// config-ownership.md#what-promote-does: "if any part fails the whole promotion is abandoned with nothing changed: a
// half-promoted key is declared AND captured, which is the double-declaration the verb
// exists to end". There is no transaction across two files, so the substitute is a
// pre-image per file and a rollback that restores every one of them — which is exactly the
// contract agentcfg.DeleteOverlayKeys returns its pre-image for, and why the manifest write
// keeps its own.
//
// # Step 7 of config-ownership.md#what-promote-does (record the move in the destination's provenance) is NOT built
//
// Nothing in the tree carries per-pack provenance, and the two ways to invent it are both
// worse than the gap. A field on the contribution would have to be added to packdecl's
// closed vocabulary (which DisallowUnknownFields makes a hard refusal for every older yolo
// that reads the pack) to record something no reader consumes. A sidecar beside pack.json
// would be provenance nobody can read, which is the exact failure `config diff`'s R3
// reporting exists to fix. What DOES record the move is the destination file itself: it is
// the user's own, hand-readable, and usually in git — which is what [OQ-CO7] already leans
// on for the later-regression case.
//
// # Two refusals about the destination FILE, not the pack
//
// A `pack.jsonc` is refused because promotion rewrites the manifest through a JSON encoder
// and would silently drop every comment in it. A fetched pack is refused because it is not
// the user's file to edit (config-ownership.md#promotion). Both name what they found.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// The destination names `--to` accepts. `pack:<name>` is the second, matched by prefix.
// retiredPromoteDestHost is the spelling `--to host` had, kept only for its own refusal
// (refuseRetiredPromoteHost).
const (
	promoteDestLocal       = "local"
	promoteDestPackPrefix  = "pack:"
	retiredPromoteDestHost = "host"
)

// promoteDest is a resolved destination: which pack it is, and which file would be written.
type promoteDest struct {
	// pack is the pack NAME the keys would be declared in — the same name the fold order is
	// keyed on, which is what lets the precedence check ask where this destination sits.
	pack string
	// dir is the pack directory; path is the manifest inside it.
	dir  string
	path string
	// implicit marks the conventional local pack when it does not exist yet: this
	// promotion creates it, which is a fact the report states rather than doing silently.
	implicit bool
}

// label is how the destination is named in output: "local" or "pack:<name>".
func (d promoteDest) label() string {
	if d.pack == config.LocalPackName {
		return promoteDestLocal
	}
	return promoteDestPackPrefix + d.pack
}

// resolvePromoteDest turns a `--to` value into a writable destination, or refuses.
//
// rc != 0 is a REFUSAL the caller returns, and every one of them names both what was found
// and why it stops here. Resolution happens before the plan is built, including under
// --plan: a classification against a destination that can never be written would be a plan
// for something that cannot happen.
func resolvePromoteDest(to string, errw io.Writer) (promoteDest, int) {
	switch {
	case to == retiredPromoteDestHost:
		return promoteDest{}, refuseRetiredPromoteHost(errw)
	case to == promoteDestLocal:
		dir := paths.LocalPackDir()
		d := promoteDest{pack: config.LocalPackName, dir: dir, path: filepath.Join(dir, "pack.json")}
		if _, err := os.Stat(dir); err != nil {
			d.implicit = true
		}
		return d, refusePromoteManifestForm(d, errw)
	case strings.HasPrefix(to, promoteDestPackPrefix):
		return resolvePromotePack(strings.TrimPrefix(to, promoteDestPackPrefix), errw)
	case to == "workspace":
		// [OQ-CO8]: out of scope as a DECISION, not a wait — and unbuildable besides (the
		// workspace layer has no config key and no producer). Named rather than swept into
		// "unknown destination", because a user who read the design will type it.
		fmt.Fprintf(errw, "yolo surface promote: `--to workspace` is not supported, because "+
			"the workspace layer has no config key and nothing sets it, so there "+
			"is no file to write. Use `--to local` (every jail and the host) or "+
			"`--to pack:<name>`.\n")
		return promoteDest{}, 1
	default:
		fmt.Fprintf(errw, "yolo surface promote: unknown destination %q (want %s or %s<name>)\n",
			to, promoteDestLocal, promoteDestPackPrefix)
		return promoteDest{}, 2
	}
}

// refuseRetiredPromoteHost refuses `--to host`, which was retired with `host_management:
// "assert"` (docs/reference/config-ownership.md#the-retired-assert step 4, built with OQ-CO14). It wrote a key
// into the surface's own real-home file, which is legal under neither value left: at `none`
// yolo writes nothing into the home, and at `own` the file is derived output the next apply
// composes over. With no contract to exist in, the destination is dissolved rather than
// refused per contract, and the spelling keeps a message of its own — the shape a retired
// spelling takes in this CLI — naming `--to local`, which reaches every jail and the host.
func refuseRetiredPromoteHost(errw io.Writer) int {
	fmt.Fprintf(errw, "yolo surface promote: `--to host` is retired along with host_management "+
		"\"assert\". It wrote a key into your real home's own file, which neither remaining value "+
		"allows. \"none\" writes nothing there and \"own\" builds that file from your "+
		"packs. Use `--to local` (every jail and the host) or `--to pack:<name>`.\n")
	return 1
}

// resolvePromotePack resolves `--to pack:<name>` against the configured packs.
func resolvePromotePack(name string, errw io.Writer) (promoteDest, int) {
	if name == "" {
		fmt.Fprintf(errw, "yolo surface promote: `--to %s` needs a pack name\n", promoteDestPackPrefix)
		return promoteDest{}, 2
	}
	entries, err := config.LoadPacks(nil)
	if err != nil {
		fmt.Fprintf(errw, "yolo surface promote: reading the configured packs: %v\n", err)
		return promoteDest{}, 1
	}
	for _, e := range entries {
		if e.Name != name {
			continue
		}
		switch {
		case e.Embedded():
			// An embedded pack lives inside the yolo binary; its on-disk tree is a read-only,
			// content-addressed copy shared by every process of the build (packload.Embedded's
			// contract), so a write there would be refused, or would edit yolo's file for every
			// other process — and would vanish with the next build's tree either way.
			fmt.Fprintf(errw, "yolo surface promote: `%s` is a pack that yolo ships, and its manifest "+
				"is inside the yolo program, not a file on disk. Promote to `--to local` instead, whose "+
				"config-overlay is applied after every shipped pack.\n", name)
			return promoteDest{}, 1
		case !e.IsLocal():
			// config-ownership.md#promotion: refused for a fetched pack — not the user's file to edit. The store's
			// tree is keyed by COMMIT and never rewritten in place, so a write would not be
			// overwritten so much as abandoned: the next time the pin moves (a launch's hourly
			// refresh of a branch, or an explicit install/update), resolution reads a
			// different commit's tree and the edit silently stops applying.
			fmt.Fprintf(errw, "yolo surface promote: `%s` is a fetched pack (%s), so it is not "+
				"your file to edit. yolo stores each fetched version by commit, so the next time "+
				"its pin moves (a launch refreshing a branch, or `yolo pack install` or `yolo pack update`) "+
				"the edit is silently left behind. Promote to `--to local`, or edit that pack "+
				"at its source.\n", name, e.Source)
			return promoteDest{}, 1
		}
		dir := strings.TrimPrefix(e.Source, "file://")
		d := promoteDest{pack: name, dir: dir, path: filepath.Join(dir, "pack.json")}
		return d, refusePromoteManifestForm(d, errw)
	}
	// A pack nothing selects renders nothing, so a key promoted there would be declared and
	// still not reach any file — the silent non-delivery this verb exists to end.
	fmt.Fprintf(errw, "yolo surface promote: no configured pack named %q. A key declared in a "+
		"pack that is not in `packs` would apply nowhere. Run `yolo pack ls` to list your packs.\n", name)
	return promoteDest{}, 1
}

// refusePromoteManifestForm refuses a destination whose manifest is a `pack.jsonc`.
//
// packload reads pack.jsonc in preference to pack.json, so writing the JSON form beside it
// would produce a manifest yolo IGNORES — a promotion that reports success and delivers
// nothing. Rewriting the .jsonc itself is worse: the round trip goes through a JSON encoder
// and would silently delete every comment the user wrote, in a file they hand-maintain.
func refusePromoteManifestForm(d promoteDest, errw io.Writer) int {
	jsonc := filepath.Join(d.dir, "pack.jsonc")
	if _, err := os.Stat(jsonc); err != nil {
		return 0
	}
	fmt.Fprintf(errw, "yolo surface promote: %s is a `pack.jsonc`, and promote writes JSON. "+
		"Rewriting it would strip its comments, and writing a `pack.json` beside it "+
		"would be ignored, because yolo reads the .jsonc first.\n"+
		"  Add the entry by hand, or rename the manifest to pack.json first.\n", jsonc)
	return 1
}

// applyPromotion is steps 5-6 of config-ownership.md#what-promote-does: declare the promotable keys at the destination and
// reset exactly those keys out of the capture overlay.
//
// WITHOUT promoteFlagAccept IT WRITES NOTHING and says what it would have written. The
// report above has already printed the plan, so this is the "dry run IS the confirmation"
// shape hostrevert.go takes, for the same reason: the user has seen the exact keys, and a
// [y/N] on top of that asks the same question twice. The flag NAMES what is approved
// ([OQ-CO4]), so it cannot be the generic --yes someone pastes.
//
// # ONE WINDOW, stated because it is a consequence of the reset being sidecar-only
//
// last_render is deliberately left alone (agentcfg.DeleteOverlayKeys says why), so until
// the next BOOT it still predates the promotion — and a capture taken in between (a jail
// still running, or its capture-on-terminate fold) will diff the unchanged surface file
// against that older baseline and record the promoted key again. The VALUE is identical, so
// nothing renders differently and nothing is lost; the entry is simply a redundant capture,
// which the next `promote` names as redundant and `config reset` clears. Moving last_render
// to close the window would be the far worse trade: it is the branch selector, so writing it
// here turns the next boot into a first migration, which ADOPTS the on-disk file — putting
// the key back in the overlay for real, not merely redundantly.
func applyPromotion(plan promotePlan, o promoteOptions, pr richtext.Printer, errw io.Writer) int {
	moves := promotableCount(plan)
	if moves == 0 {
		// config-ownership.md#degenerate-inputs's no-ops: no captures, or every captured key redundant. Exit 0 — nothing is
		// wrong, and the report above already named what was found.
		pr.Printf("[dim]Nothing to promote for %s%s.[/dim]", plan.Agent, surfaceSuffix(o.surface))
		return 0
	}
	if problems := plan.destManifestProblems(); len(problems) > 0 {
		// A MANIFEST EVERY LAUNCH REFUSES IS NO DESTINATION. The fold's resolver already named
		// the pack as not inspected (resolveConfiguredPack, NS-D14); declaring a key there
		// would clear it from the capture overlay and render it NOWHERE, since every launch and
		// `yolo host apply --assert` refuse the pack — while the success line said the next
		// launch renders it. The value would survive in the manifest, so what this stops is a
		// promotion reported as delivered that is not. The dry run says the same and exits 0.
		if !o.accept {
			pr.Printf("[bold]%d %s would be declared in %s[/bold] [dim](%s)[/dim]",
				moves, plural(moves, "key", "keys"), plan.Dest.label(), plan.Dest.path)
			pr.Printf("Nothing was written, and %s is refused until the destination's problems "+
				"are fixed.", promoteFlagAccept)
			return 0
		}
		them := plural(len(problems), "it", "them")
		fmt.Fprintf(errw, "yolo surface promote: refusing, because the destination %s (%s) has %s. "+
			"Every launch and `yolo host apply --assert` refuse the pack over %s, so a key "+
			"declared there would apply nowhere. %s\n"+
			"  Fix %s, run `yolo pack lint %s` to check the pack, and promote again. Nothing was "+
			"written.\n", plan.Dest.label(), plan.Dest.path,
			plural(len(problems), "a problem", "problems"), them,
			strings.Join(problems, "; "), them, plan.Dest.dir)
		return 1
	}
	if !o.accept {
		pr.Printf("[bold]%d %s would be declared in %s[/bold] [dim](%s)[/dim]",
			moves, plural(moves, "key", "keys"), plan.Dest.label(), plan.Dest.path)
		pr.Printf("Nothing was written. Re-run with [cyan]%s[/cyan] to write them and clear "+
			"them from the capture overlay and list capture.", promoteFlagAccept)
		return 0
	}
	set, err := buildPromoteWrite(plan)
	if err != nil {
		fmt.Fprintf(errw, "yolo surface promote: %v\n", err)
		return 1
	}
	if err := set.apply(); err != nil {
		fmt.Fprintf(errw, "yolo surface promote: %v\n", err)
		return 1
	}
	for _, ps := range plan.Surfaces {
		var moved []string
		for _, k := range ps.Keys {
			if k.promotable() {
				moved = append(moved, k.Key)
			}
		}
		for _, l := range ps.Lists {
			if l.promotable() {
				moved = append(moved, l.Path)
			}
		}
		if len(moved) == 0 {
			continue
		}
		pr.Printf("Promoted [cyan]%s/%s[/cyan] → %s: %s",
			ps.Surface.Agent, ps.Surface.Name, plan.Dest.label(), strings.Join(moved, ", "))
	}
	if plan.Dest.implicit {
		pr.Printf("[dim]Created %s, your local pack. It needs no `packs` "+
			"entry and is applied after every other pack.[/dim]", plan.Dest.dir)
	}
	pr.Printf("[dim]Declared in %s. The next launch renders these keys from there; the "+
		"capture overlay no longer holds them.[/dim]", plan.Dest.path)
	return 0
}

// destManifestProblems is the destination pack's manifest problems when the fold's resolver
// found some (manifestProblemsError, carried on plan.Unresolved), or nil — for a destination
// that resolved clean, and for the conventional local pack before it exists.
func (plan promotePlan) destManifestProblems() []string {
	for _, u := range plan.Unresolved {
		if u.Name == plan.Dest.pack && len(u.ManifestProblems) > 0 {
			return u.ManifestProblems
		}
	}
	return nil
}

// promotableCount is how many keys and list records the plan would actually move.
func promotableCount(plan promotePlan) int {
	n := 0
	for _, ps := range plan.Surfaces {
		for _, k := range ps.Keys {
			if k.promotable() {
				n++
			}
		}
		for _, l := range ps.Lists {
			if l.promotable() {
				n++
			}
		}
	}
	return n
}

// promoteWrite is the whole write as data: every file to change, with the bytes to restore
// it. Built completely before anything is written, so a failure at any point has a
// pre-image for every file already touched.
type promoteWrite struct {
	files []promoteFileWrite
}

// promoteFileWrite is one file's new content plus what undoes it. preImage == nil means the
// file did not exist, and the rollback is to remove it.
type promoteFileWrite struct {
	// dst is the file: the manifest by plain path, since ~/.config/yolo-jail is the host's own;
	// an overlay as the classification opened it (promoteSurface.Overlay), which host-side is
	// rooted in the jail's writable store.
	dst      captureFile
	data     []byte
	preImage []byte
	existed  bool
	// mkdir is the directory to create first (the conventional local pack's, on the run
	// that creates it).
	mkdir string
}

// buildPromoteWrite computes the destination manifest and the reset sidecars.
func buildPromoteWrite(plan promotePlan) (promoteWrite, error) {
	var w promoteWrite
	manifestPre, existed, err := readIfPresent(plan.Dest.path)
	if err != nil {
		return w, fmt.Errorf("reading %s: %w", plan.Dest.path, err)
	}
	decl, err := decodePackManifest(manifestPre, existed, plan.Dest.pack)
	if err != nil {
		return w, err
	}
	for _, ps := range plan.Surfaces {
		keys := map[string]any{}
		var names []string
		for _, k := range ps.Keys {
			if !k.promotable() {
				continue
			}
			keys[k.Key] = k.value
			names = append(names, k.Key)
		}
		if len(names) > 0 {
			if err := declareOverlayKeys(decl, ps.Surface.Agent+"/"+ps.Surface.Name, keys); err != nil {
				return w, err
			}
			updated, pre, _, derr := agentcfg.DeleteOverlayKeys(ps.OverlayJSON, names)
			if derr != nil {
				return w, derr
			}
			w.files = append(w.files, promoteFileWrite{
				dst:      ps.Overlay,
				data:     append(updated, '\n'),
				preImage: pre,
				existed:  true,
			})
		}
		// PK-D3: one config-list contribution per (surface, path), and the lifted entries
		// leave the list-capture sidecar in the same rollback transaction.
		gone := map[string]agentcfg.ListRecord{}
		for _, l := range ps.Lists {
			if !l.promotable() {
				continue
			}
			if err := declareListEdit(decl, ps.Surface.Agent+"/"+ps.Surface.Name, l); err != nil {
				return w, err
			}
			gone[l.Path] = l.plain
		}
		if len(gone) > 0 {
			updated, pre, derr := agentcfg.DeleteListCaptureEntries(ps.ListJSON, gone)
			if derr != nil {
				return w, derr
			}
			w.files = append(w.files, promoteFileWrite{
				dst:      ps.List,
				data:     append(updated, '\n'),
				preImage: pre,
				existed:  true,
			})
		}
	}
	body, err := jsonx.DumpsIndent(decl, 2)
	if err != nil {
		return w, fmt.Errorf("encoding %s: %w", plan.Dest.path, err)
	}
	// The MANIFEST FIRST, so a failure resetting an overlay leaves the declaration to roll
	// back rather than a captured key already gone with nowhere to put it back.
	w.files = append([]promoteFileWrite{{
		dst: captureFile{name: plan.Dest.path}, data: []byte(body + "\n"),
		preImage: manifestPre, existed: existed, mkdir: plan.Dest.dir,
	}}, w.files...)
	return w, nil
}

// apply writes every file, rolling ALL of them back if any write fails.
//
// The rollback is best-effort by necessity — if the filesystem refused one write it may
// refuse another — so a failed rollback is reported as loudly as the original failure. What
// it must never do is stay silent, which is the state where a key is declared and captured
// at once.
func (w promoteWrite) apply() error {
	for i, f := range w.files {
		if f.mkdir != "" {
			if err := os.MkdirAll(f.mkdir, 0o755); err != nil {
				return fmt.Errorf("creating %s: %w", f.mkdir, err)
			}
		}
		if err := promoteWriteFile(f.dst, f.data); err != nil {
			rollback := w.rollback(i)
			if rollback != nil {
				return fmt.Errorf("writing %s: %w. Undoing the earlier writes also failed (%v), so the "+
					"promotion is half done. Run `yolo surface diff <agent>` to see what the overlay "+
					"still holds", f.dst.path(), err, rollback)
			}
			return fmt.Errorf("writing %s: %w. The promotion was abandoned and every file "+
				"was restored", f.dst.path(), err)
		}
	}
	return nil
}

// rollback restores the first n files (those already written) to their pre-images.
func (w promoteWrite) rollback(n int) error {
	var failed error
	for i := 0; i < n; i++ {
		f := w.files[i]
		var err error
		if f.existed {
			err = promoteWriteFile(f.dst, f.preImage)
		} else {
			err = f.dst.remove()
		}
		if err != nil && failed == nil {
			failed = err
		}
	}
	return failed
}

// promoteWriteFile writes one file atomically (captureFile.replace): a temp file in the
// destination directory, then a rename over the target, so a crash mid-write cannot leave a
// truncated pack manifest or a truncated capture overlay. An overlay is rooted in the jail's
// writable store host-side, and both halves then happen beneath that root, so a link the jail
// left at the overlay is replaced rather than written through, and one at `.yolo` or
// `.yolo/prism` is refused.
//
// A package var so a test can make one named path fail, which is the only way to exercise
// the rollback: the writes are ordinary files in a temp home, and the test suite runs as
// root in this jail, where permissions refuse nothing.
var promoteWriteFile = func(dst captureFile, data []byte) error {
	return dst.replace(data, 0o644)
}

// readIfPresent reads a file, reporting whether it existed. An absent file is not an error
// — it is the config-ownership.md#degenerate-inputs case where the destination has no manifest and one is created.
func readIfPresent(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}

// decodePackManifest decodes the destination manifest, or scaffolds one (config-ownership.md#degenerate-inputs: "destination
// pack has no pack.json — one is created with the pack's name").
//
// Decoded with jsonx rather than encoding/json so the user's own key ORDER survives the
// round trip and an integer stays an integer. A manifest that does not decode is an error:
// promote must not overwrite a file it could not read.
func decodePackManifest(data []byte, existed bool, name string) (*jsonx.OrderedMap, error) {
	if !existed {
		m := jsonx.NewOrderedMap()
		m.Set("name", name)
		m.Set("contributes", []any{})
		return m, nil
	}
	v, err := jsonx.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("the destination manifest does not parse as JSON (%w), and promote "+
			"will not overwrite a manifest it cannot read", err)
	}
	m, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return nil, fmt.Errorf("the destination manifest is not a JSON object")
	}
	if _, present := m.Get("name"); !present {
		m.Set("name", name)
	}
	return m, nil
}

// declareOverlayKeys merges the promoted keys into the manifest's config-overlay for one
// surface, appending the contribution when there is none.
//
// IT TARGETS THE UNPROFILED OVERLAY, and never a `profile`-gated one: a gated contribution
// applies only while that profile is active for the agent, so merging a promoted key into
// it would deliver the key sometimes — the silent non-delivery a promotion must not produce.
// A pack whose only overlay on this surface is gated therefore gets a second, ungated
// contribution beside it.
func declareOverlayKeys(decl *jsonx.OrderedMap, surface string, keys map[string]any) error {
	list, present := decl.Get("contributes")
	items, isList := list.([]any)
	if present && list != nil && !isList {
		// Replacing it would silently delete whatever the user has there. promote does not
		// repair a manifest it cannot read, for the same reason decodePackManifest refuses
		// one that will not parse.
		return fmt.Errorf("the destination manifest's `contributes` is not a list — fix it by "+
			"hand rather than having promote overwrite it (%s)", surface)
	}
	for _, item := range items {
		c, ok := item.(*jsonx.OrderedMap)
		if !ok {
			continue
		}
		if kind, _ := c.Get("kind"); kind != "config-overlay" {
			continue
		}
		if target, _ := c.Get("surface"); target != surface {
			continue
		}
		if profile, present := c.Get("profile"); present && profile != "" {
			continue
		}
		body, _ := c.Get("config")
		cfg, ok := body.(*jsonx.OrderedMap)
		if !ok {
			return fmt.Errorf("the existing config-overlay for %s has no object `config` body "+
				"— fix it by hand rather than having promote rewrite it", surface)
		}
		managed, _ := cfg.Get("managed")
		mm, ok := managed.(*jsonx.OrderedMap)
		if !ok {
			mm = jsonx.NewOrderedMap()
		}
		for _, k := range sortedMapKeys(keys) {
			existing, present := mm.Get(k)
			if present {
				mm.Set(k, promoteMergeValue(existing, keys[k]))
				continue
			}
			mm.Set(k, keys[k])
		}
		cfg.Set("managed", mm)
		c.Set("config", cfg)
		return nil
	}
	managed := jsonx.NewOrderedMap()
	for _, k := range sortedMapKeys(keys) {
		managed.Set(k, keys[k])
	}
	cfg := jsonx.NewOrderedMap()
	cfg.Set("managed", managed)
	c := jsonx.NewOrderedMap()
	c.Set("kind", "config-overlay")
	c.Set("surface", surface)
	c.Set("config", cfg)
	decl.Set("contributes", append(items, c))
	return nil
}

// promoteMergeValue deep-merges a promoted value over what the destination already
// declares, the promoted side winning (config-ownership.md#degenerate-inputs: "deep-merged; the promoted value wins").
//
// DEEP, not replace, and the capture overlay's own shape is why: a capture is a merge
// PATCH, so the value for an object key holds only the leaves that changed. Replacing would
// drop every sibling the destination already declared — the pack's own `permissions.ask`
// under a promoted `permissions.defaultMode`.
func promoteMergeValue(dst, src any) any {
	dstMap, dstOK := dst.(*jsonx.OrderedMap)
	srcMap, srcOK := src.(*jsonx.OrderedMap)
	if !dstOK || !srcOK {
		return src
	}
	out := jsonx.NewOrderedMap()
	for _, k := range dstMap.Keys() {
		v, _ := dstMap.Get(k)
		out.Set(k, v)
	}
	for _, k := range srcMap.Keys() {
		v, _ := srcMap.Get(k)
		if existing, present := out.Get(k); present {
			out.Set(k, promoteMergeValue(existing, v))
			continue
		}
		out.Set(k, v)
	}
	return out
}

// declareListEdit adds one captured list record to the manifest as a `config-list`
// contribution for (surface, path): merged into an existing UNPROFILED contribution for the
// same pair (new entries appended to its `add`/`remove`, entries already there kept once), or
// appended as a new one. Like declareOverlayKeys it never targets a `profile`-gated
// contribution, which would deliver the entries only while that profile is active.
func declareListEdit(decl *jsonx.OrderedMap, surface string, l promoteList) error {
	list, present := decl.Get("contributes")
	items, isList := list.([]any)
	if present && list != nil && !isList {
		return fmt.Errorf("the destination manifest's `contributes` is not a list — fix it by "+
			"hand rather than having promote overwrite it (%s)", surface)
	}
	for _, item := range items {
		c, ok := item.(*jsonx.OrderedMap)
		if !ok {
			continue
		}
		if kind, _ := c.Get("kind"); kind != "config-list" {
			continue
		}
		if target, _ := c.Get("surface"); target != surface {
			continue
		}
		if path, _ := c.Get("path"); path != l.Path {
			continue
		}
		if profile, present := c.Get("profile"); present && profile != "" {
			continue
		}
		for _, f := range []struct {
			field   string
			entries []any
		}{{"add", l.add}, {"remove", l.remove}} {
			if len(f.entries) == 0 {
				continue
			}
			merged, err := mergeListEntries(c, f.field, f.entries, surface)
			if err != nil {
				return err
			}
			c.Set(f.field, merged)
		}
		return nil
	}
	c := jsonx.NewOrderedMap()
	c.Set("kind", "config-list")
	c.Set("surface", surface)
	c.Set("path", l.Path)
	if len(l.add) > 0 {
		c.Set("add", append([]any(nil), l.add...))
	}
	if len(l.remove) > 0 {
		c.Set("remove", append([]any(nil), l.remove...))
	}
	decl.Set("contributes", append(items, c))
	return nil
}

// mergeListEntries appends the entries an existing contribution's array does not already
// hold, compared as whole JSON values.
func mergeListEntries(c *jsonx.OrderedMap, field string, entries []any, surface string) ([]any, error) {
	var out []any
	if raw, present := c.Get(field); present && raw != nil {
		arr, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("the existing config-list for %s has a non-array `%s` — fix "+
				"it by hand rather than having promote rewrite it", surface, field)
		}
		out = append(out, arr...)
	}
	have := map[string]bool{}
	for _, e := range out {
		have[jsonx.MustDumpsCompact(e)] = true
	}
	for _, e := range entries {
		if k := jsonx.MustDumpsCompact(e); !have[k] {
			have[k] = true
			out = append(out, e)
		}
	}
	return out, nil
}
