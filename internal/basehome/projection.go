package basehome

import (
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// ProjectedHook is one hook declaration projected from a loaded pack.
type ProjectedHook struct {
	Pack      string
	Name      string
	File      string // home-relative (from)
	SharedDir string // home-relative (at)
}

// ProjectedContent is one files/skills/briefing destination projected from a loaded pack.
type ProjectedContent struct {
	Pack     string
	Kind     packdecl.Kind
	Into     string   // home-relative
	Reserved []string // reserved child names (skills.reserved)
}

// ProjectedSurface is one config surface projected from a loaded pack.
type ProjectedSurface struct {
	Pack                string
	ID                  string
	Path                string // home-relative
	Mode                string // stateful | computed | rmw | unrendered
	RetireOnFirstRender []string
	NotAtHost           string
}

// PackProjection is the shared, pack-set-parameterized projection of pack declarations used by
// both basehome (over the shipped pack union) and internal/dirmap (over the selected packs,
// filtered by the notch's field set; docs/reference/agent-directory-map.md AM-D14).
type PackProjection struct {
	Hooks        []ProjectedHook
	ContentDests []ProjectedContent
	Surfaces     []ProjectedSurface
	Redirects    []Redirect
	Problems     []string
}

// ProjectPacks projects hooks, content destinations (slots and contributions), config surfaces,
// and core home-file redirects from the given packs.
func ProjectPacks(packs []*packload.Pack) PackProjection {
	proj := PackProjection{
		Redirects: redirects(),
	}
	resolved, _ := packload.ResolveDestinations(packs)
	for _, p := range resolved {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, h := range p.Decl.HookContributions() {
			ph := ProjectedHook{
				Pack: p.Name,
				Name: h.Name,
			}
			if h.File != "" {
				if rel, ok := HomeRel(h.File); ok {
					ph.File = rel
				}
			}
			if h.SharedDir != "" {
				if rel, ok := HomeRel(h.SharedDir); ok {
					ph.SharedDir = rel
				}
			}
			proj.Hooks = append(proj.Hooks, ph)
		}
		for _, s := range p.Decl.Slots() {
			if s.Into == "" {
				continue
			}
			if rel, ok := HomeRel(s.Into); ok {
				kind := packdecl.KindFiles
				switch s.Name {
				case "skills":
					kind = packdecl.KindSkills
				case "briefing":
					kind = packdecl.KindBriefing
				}
				proj.ContentDests = append(proj.ContentDests, ProjectedContent{
					Pack:     p.Name,
					Kind:     kind,
					Into:     rel,
					Reserved: append([]string(nil), s.Reserved...),
				})
			}
		}
		for _, c := range p.Decl.Contributions() {
			switch c.Kind {
			case packdecl.KindSkills, packdecl.KindBriefing, packdecl.KindFiles:
				if c.Into == "" {
					continue
				}
				if rel, ok := HomeRel(c.Into); ok {
					proj.ContentDests = append(proj.ContentDests, ProjectedContent{
						Pack:     p.Name,
						Kind:     c.Kind,
						Into:     rel,
						Reserved: append([]string(nil), c.Reserved...),
					})
				}
			}
		}
		surfaces, problems := p.Surfaces()
		if len(problems) > 0 {
			proj.Problems = append(proj.Problems,
				"pack "+p.Name+" declares config surfaces that could not be read, so its config files are not recognised")
			continue
		}
		for _, s := range surfaces {
			if rel, ok := HomeRel(s.Path); ok {
				id := s.Name
				if s.Agent != "" {
					id = s.Agent + "/" + s.Name
				}
				proj.Surfaces = append(proj.Surfaces, ProjectedSurface{
					Pack:                p.Name,
					ID:                  id,
					Path:                rel,
					Mode:                string(s.Mode),
					RetireOnFirstRender: append([]string(nil), s.RetireOnFirstRender...),
					NotAtHost:           s.NotAtHost,
				})
			}
		}
	}
	return proj
}
