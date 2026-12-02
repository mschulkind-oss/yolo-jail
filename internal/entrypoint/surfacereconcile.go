package entrypoint

import (
	"fmt"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// SurfaceReconciliationShortfall is a declared pack surface that neither rendered to disk
// nor was explained by a named render.ModeSet / render.FieldSet / unrendered / conditional
// exclusion (US-D4, docs/design/environment-manager-user-stories.md).
type SurfaceReconciliationShortfall struct {
	Pack    string
	Surface string
	Path    string
	Reason  string
}

func (s SurfaceReconciliationShortfall) String() string {
	return fmt.Sprintf("pack %s: declared surface %s (%s) did not render (%s)",
		s.Pack, s.Surface, s.Path, s.Reason)
}

// ReconcileRenderedSurfaces verifies that every declared surface across packs that is not
// excluded by the target's FieldSet, ModeSet, unrendered mode, whenListed gate, or
// session-skip rule exists on disk at its target path (US-D4).
func ReconcileRenderedSurfaces(e *Env, packs []*packload.Pack) []SurfaceReconciliationShortfall {
	t := e.renderTarget()
	if !t.Fields().Honors(packdecl.KindConfig) {
		return nil
	}
	var shortfalls []SurfaceReconciliationShortfall
	for _, p := range packs {
		if p == nil {
			continue
		}
		surfaces, _, _ := p.SurfacesForReport(t.Profile().AgentAutonomy)
		for _, s := range surfaces {
			if s.ResolvedMode() == manifest.ModeUnrendered {
				continue
			}
			if _, decided := t.Modes().Mechanism(s.ResolvedMode()); !decided {
				continue
			}
			if e.listSkipped != nil && e.listSkipped[s.Key()] {
				continue
			}
			if t.SessionSkips(expandHomePath(e, s.Path)) {
				continue
			}
			dest := t.SurfacePath(s)
			if _, err := os.Stat(dest); os.IsNotExist(err) {
				shortfalls = append(shortfalls, SurfaceReconciliationShortfall{
					Pack:    p.Name,
					Surface: s.Agent + "/" + s.Name,
					Path:    dest,
					Reason:  "expected file missing after surface render",
				})
			}
		}
	}
	return shortfalls
}

// ReconcileHostPackResults verifies that every declared surface of p at target's posture is
// accounted for in results (from RenderHostPack) unless excluded by target's FieldSet,
// ModeSet, or unrendered mode (US-D4).
func ReconcileHostPackResults(p *packload.Pack, target render.Target, results []HostRenderResult) []SurfaceReconciliationShortfall {
	if p == nil || !target.Fields().Honors(packdecl.KindConfig) {
		return nil
	}
	accounted := make(map[string]bool, len(results))
	for _, r := range results {
		accounted[r.Surface] = true
	}
	surfaces, _, _ := p.SurfacesForReport(target.Profile().AgentAutonomy)
	var shortfalls []SurfaceReconciliationShortfall
	for _, s := range surfaces {
		if s.ResolvedMode() == manifest.ModeUnrendered {
			continue
		}
		if _, decided := target.Modes().Mechanism(s.ResolvedMode()); !decided {
			continue
		}
		id := s.Agent + "/" + s.Name
		if !accounted[id] {
			shortfalls = append(shortfalls, SurfaceReconciliationShortfall{
				Pack:    p.Name,
				Surface: id,
				Path:    s.Path,
				Reason:  "not accounted for in host render results",
			})
		}
	}
	return shortfalls
}

// formatSurfaceShortfalls renders shortfalls into one actionable refusal message.
func formatSurfaceShortfalls(shortfalls []SurfaceReconciliationShortfall) string {
	lines := make([]string, 0, len(shortfalls))
	for _, sf := range shortfalls {
		lines = append(lines, sf.String())
	}
	return fmt.Sprintf("surface reconciliation failed (%d unexplained shortfall(s)): %s",
		len(shortfalls), strings.Join(lines, "; "))
}
