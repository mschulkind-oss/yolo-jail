package packload

// overlaycollide.go is the PURE detector for cross-pack `config-overlay` leaf collisions
// (docs/plans/BACKLOG.md, "Same-leaf-key config-overlay collision refusal (OQ-CO)"). Two distinct
// packs that write the same leaf keypath of one surface, or a keypath and one of its strict
// descendants, cannot both land: pack order would silently pick a winner. The rule is the same
// at a static footprint (Collisions) and at an active collection (packoverlay.Collect), so the
// detector lives here, below both: packload cannot import packoverlay (packoverlay imports
// packload), and it only needs packdecl and the flattening below.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// LocalPackName is the pack name the conventional local pack carries (config.LocalPackName is
// this constant; config imports packload, so the definition lives here). A collision involving
// it is never refused: it is the user's own layer and folds last (OQ-CO).
const LocalPackName = "local"

// OverlayLeaf is one leaf keypath an overlay writes: a scalar, an array, a null tombstone, or an
// empty object below the top level. Array marks an array leaf, the only leaf whose two sides can
// both land (an appended array).
type OverlayLeaf struct {
	Segments []string
	Array    bool
}

// OverlayClaim is one overlay placement's claim on one surface: the leaf keypaths it writes plus
// the gates that decide whether it can be active with another. Profile, Posture, HostOnly and
// WhenPack are the gate facts; Append is whether an array leaf appends rather than replaces.
type OverlayClaim struct {
	Pack    string
	Surface string // "agent/name"
	Profile string // "" when ungated
	Posture packdecl.Posture
	// HostOnly is a config-overlay withheld from confined notches (G6).
	HostOnly bool
	// WhenPack names a pack that must be selected for the overlay to apply (G3).
	WhenPack string
	Append   bool
	Leaves   []OverlayLeaf
}

// OverlayCollision is one refused pair of packs on one surface: the sorted pack names and every
// colliding keypath between them. Reason is the one line a user reads.
type OverlayCollision struct {
	Surface  string
	Packs    []string // sorted, two names
	Keypaths []string // exact keypaths ("a.b") or overlapping pairs ("a.b overlaps a.b.c")
	Reason   string
}

// FlattenOverlayLeaves returns the sorted leaf keypaths of one decoded overlay body. A nil or
// non-object body writes nothing. An empty top-level object writes nothing either: it contributes
// no claim. Scalars, arrays, explicit nulls and empty objects below the top level are leaves; a
// non-empty object recurses into its children.
func FlattenOverlayLeaves(body any) []OverlayLeaf {
	top, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	var out []OverlayLeaf
	var walk func(prefix []string, m map[string]any)
	walk = func(prefix []string, m map[string]any) {
		for k, v := range m {
			seg := append(append([]string(nil), prefix...), k)
			child, isObj := v.(map[string]any)
			if isObj && len(child) > 0 {
				walk(seg, child)
				continue
			}
			_, isArr := v.([]any)
			out = append(out, OverlayLeaf{Segments: seg, Array: isArr})
		}
	}
	walk(nil, top)
	sort.Slice(out, func(i, j int) bool {
		return keypathString(out[i].Segments) < keypathString(out[j].Segments)
	})
	return out
}

// keypathString renders a keypath in the dotted form every message uses.
func keypathString(segments []string) string { return strings.Join(segments, ".") }

// OverlayCollisions returns every refused pair of distinct packs writing one surface's leaf keypaths.
// selected names the packs in the set under consideration: a claim whose WhenPack is outside it can
// never apply, so it claims nothing. Two claims collide on a pair of leaves when their keypaths are
// equal or one is a strict segment-prefix of the other, unless one of these holds:
//
//   - both claims are gated on profiles and the two profile names differ (the active-set order
//     picks the winner: AP-D20);
//   - either pack is the local pack (LocalPackName);
//   - the leaves are equal, both are arrays, and both claims append (every entry lands);
//   - the claims are postures that cannot both be active: opposite autonomy postures, or a
//     host_only claim against an autonomous-posture claim.
//
// Output is sorted by surface, then pack pair.
func OverlayCollisions(claims []OverlayClaim, selected map[string]bool) []OverlayCollision {
	type pairKey struct{ surface, lo, hi string }
	keys := map[pairKey][]string{}
	var order []pairKey
	seen := map[pairKey]map[string]bool{}
	for i := range claims {
		a := claims[i]
		if !claimApplies(a, selected) {
			continue
		}
		for j := i + 1; j < len(claims); j++ {
			b := claims[j]
			if a.Surface != b.Surface || a.Pack == b.Pack || !claimApplies(b, selected) {
				continue
			}
			found := pairKeypaths(a, b)
			if len(found) == 0 {
				continue
			}
			lo, hi := a.Pack, b.Pack
			if hi < lo {
				lo, hi = hi, lo
			}
			k := pairKey{a.Surface, lo, hi}
			if seen[k] == nil {
				seen[k] = map[string]bool{}
				order = append(order, k)
			}
			for _, kp := range found {
				if !seen[k][kp] {
					seen[k][kp] = true
					keys[k] = append(keys[k], kp)
				}
			}
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].surface != order[j].surface {
			return order[i].surface < order[j].surface
		}
		if order[i].lo != order[j].lo {
			return order[i].lo < order[j].lo
		}
		return order[i].hi < order[j].hi
	})
	out := make([]OverlayCollision, 0, len(order))
	for _, k := range order {
		kps := keys[k]
		sort.Strings(kps)
		out = append(out, OverlayCollision{
			Surface:  k.surface,
			Packs:    []string{k.lo, k.hi},
			Keypaths: kps,
			Reason:   overlayCollisionReason(k.surface, k.lo, k.hi, kps),
		})
	}
	return out
}

// claimApplies reports whether a claim can be active in the set: its when_pack, if any, names a
// selected pack.
func claimApplies(c OverlayClaim, selected map[string]bool) bool {
	return c.WhenPack == "" || selected[c.WhenPack]
}

// pairKeypaths returns the keypaths two claims from distinct packs both write, or nil when the
// pair is exempt or disjoint.
func pairKeypaths(a, b OverlayClaim) []string {
	if a.Profile != "" && b.Profile != "" && a.Profile != b.Profile {
		return nil
	}
	if a.Pack == LocalPackName || b.Pack == LocalPackName {
		return nil
	}
	if postureExclusive(a, b) {
		return nil
	}
	var out []string
	for _, la := range a.Leaves {
		for _, lb := range b.Leaves {
			switch {
			case sameSegments(la.Segments, lb.Segments):
				if la.Array && lb.Array && a.Append && b.Append {
					continue
				}
				out = append(out, keypathString(la.Segments))
			case isStrictPrefix(la.Segments, lb.Segments):
				out = append(out, keypathString(la.Segments)+" overlaps "+keypathString(lb.Segments))
			case isStrictPrefix(lb.Segments, la.Segments):
				out = append(out, keypathString(lb.Segments)+" overlaps "+keypathString(la.Segments))
			}
		}
	}
	return out
}

// postureExclusive reports whether two claims can never be active together: opposite autonomy
// postures, or a host_only claim against an autonomous-posture claim (host_only applies only at
// the host, and an autonomous posture only when the confinement is off-host).
func postureExclusive(a, b OverlayClaim) bool {
	if a.Posture != "" && b.Posture != "" && a.Posture != b.Posture {
		return true
	}
	auto := packdecl.PostureAutonomous
	return (a.HostOnly && b.Posture == auto) || (b.HostOnly && a.Posture == auto)
}

func sameSegments(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// isStrictPrefix reports whether a is a strict segment-prefix of b.
func isStrictPrefix(a, b []string) bool {
	if len(a) >= len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// overlayCollisionReason is the refusal a user reads. It names both packs, the surface, every
// colliding keypath, and the next step.
func overlayCollisionReason(surface, lo, hi string, keypaths []string) string {
	return fmt.Sprintf("config-overlay collision on %s: packs %q and %q both write %s. "+
		"Two packs cannot both set one key, and pack order would pick a winner silently. "+
		"Remove one pack with `yolo pack remove <name>`, or take the key out of one pack's overlay.",
		surface, lo, hi, strings.Join(keypaths, ", "))
}

// OverlayAppendsArrays applies the grouped-manifest default to one config-overlay declaration:
// arrays append unless the declaration replaces, and legacy (non-TOML) manifests replace.
func OverlayAppendsArrays(overlay packdecl.ConfigOverlay) bool {
	return overlay.Origin.Format == packdecl.ManifestFormatTOML && !overlay.Replace
}

// overlayClaimsOf is one pack's overlay claims for Footprint: its config-overlay contributions, and
// its posture overlays (a posture's `config` entry on a surface the pack does not declare), each
// decoded to the leaf keypaths it writes. An overlay that does not decode is no claim here; its
// problem is reported where the overlay is placed.
func overlayClaimsOf(p *Pack) []OverlayClaim {
	own := map[string]bool{}
	surfaces, _ := p.Surfaces()
	for _, s := range surfaces {
		own[s.Key().String()] = true
	}
	var out []OverlayClaim
	for _, ov := range p.Decl.OverlayContributions() {
		key, err := manifest.ParseSurfaceID(ov.Surface)
		if err != nil {
			continue
		}
		var body any
		if ov.Posture == "" {
			data, probs := manifest.DecodeOverlay(ov.Surface, ov.Config)
			if len(probs) > 0 {
				continue
			}
			body = data
		} else {
			if own[key.String()] {
				continue // the posture fold merges it into the pack's own surface
			}
			_, data, wellFormed, probs := manifest.DecodePostureOverlay(
				fmt.Sprintf("%s %s.config %s", packdecl.KindAutonomy, ov.Posture, ov.Surface), ov.Config)
			if !wellFormed || len(probs) > 0 {
				continue
			}
			body = data
		}
		out = append(out, OverlayClaim{
			Pack:     p.Name,
			Surface:  key.String(),
			Profile:  ov.Profile,
			Posture:  ov.Posture,
			HostOnly: ov.HostOnly,
			WhenPack: ov.WhenPack,
			Append:   OverlayAppendsArrays(ov),
			Leaves:   FlattenOverlayLeaves(body),
		})
	}
	return out
}

// overlayKeyCollisions is Collisions' pass over config-overlay leaf keys: every pack in the set
// contributes its overlay claims, and each refused pair becomes a config-overlay Collision on the
// surface it writes.
func overlayKeyCollisions(packs []*Pack) []Collision {
	var claims []OverlayClaim
	selected := map[string]bool{}
	for _, p := range packs {
		selected[p.Name] = true
		claims = append(claims, FootprintOf(p).Overlays...)
	}
	var out []Collision
	for _, c := range OverlayCollisions(claims, selected) {
		out = append(out, Collision{
			Kind:   packdecl.KindConfigOverlay,
			Target: c.Surface,
			Packs:  c.Packs,
			Reason: c.Reason,
		})
	}
	return out
}
