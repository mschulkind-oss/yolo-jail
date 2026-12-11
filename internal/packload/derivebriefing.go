package packload

// derivebriefing.go pairs a pack's DECLARED briefing producers (`briefing` lines with
// `derive`, packdecl.Contribution.IsBriefingProducer) with the `yolo.briefing(name, fn)`
// registrations its derive.lua performs, and builds the narrow evaluation context for one
// destination (docs/design/computed-briefings.md §3.1–§3.3, §3.6).
//
// The pairing is two-way and asymmetric on purpose:
//
//   - a registration no line declares is REFUSED (the script would run something no
//     manifest line discloses or scopes);
//   - a declaration with no registration WARNS and contributes nothing (the pack is merely
//     incomplete; its prose slot stays empty).
//
// It never hydrates provider credentials and hands the producer no surface-derive tables:
// the only inputs are what BriefingCtxFor builds.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// BriefingProducers returns the briefing producers a pack declares, in declaration order.
func BriefingProducers(p *Pack) []packdecl.Contribution {
	if p == nil || p.Decl == nil {
		return nil
	}
	var out []packdecl.Contribution
	for _, c := range p.Decl.Contributions() {
		if c.IsBriefingProducer() {
			out = append(out, c)
		}
	}
	return out
}

// briefingScript reads derive.lua. A missing file is "" with no error (a declared producer
// then warns as unregistered); any other read error is an attributed composition error, never
// a disguised missing registration.
func briefingScript(p *Pack) (string, error) {
	if p.Root == "" || p.Projection != nil {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(p.Root, "derive.lua"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("pack %s: reading derive.lua: %w", p.Name, err)
	}
	return string(data), nil
}

// NewBriefingSession opens ONE producer session for the pack's composition: it runs the
// registrations of derive.lua under the five-second budget and refuses a registration no
// `derive` line declares. The caller closes the session. A pack with no derive.lua and no
// declared producer returns (nil, nil); with declared producers it returns (nil, nil) too and
// BriefingPairingWarnings names each as unregistered.
func NewBriefingSession(p *Pack) (luahook.BriefingSession, error) {
	script, err := briefingScript(p)
	if err != nil {
		return nil, err
	}
	if script == "" {
		return nil, nil
	}
	sess, err := (luahook.GopherLuaVM{}).NewBriefingSession(script)
	if err != nil {
		return nil, fmt.Errorf("pack %s: derive.lua briefing registrations: %w", p.Name, err)
	}
	declared := map[string]bool{}
	for _, c := range BriefingProducers(p) {
		declared[c.Derive] = true
	}
	var surplus []string
	for _, name := range sess.Registrations() {
		if !declared[name] {
			surplus = append(surplus, name)
		}
	}
	if len(surplus) > 0 {
		sess.Close()
		return nil, fmt.Errorf("pack %s: derive.lua registers yolo.briefing(%s) but no `briefing` line declares "+
			"`derive` for it — add {\"kind\": \"briefing\", \"derive\": %q} to the manifest, or remove the registration",
			p.Name, strings.Join(quoteAll(surplus), ", "), surplus[0])
	}
	return sess, nil
}

// BriefingPairingWarnings names every declared producer the session did not register
// (sess may be nil when there is no script). Sorted, one line each.
func BriefingPairingWarnings(p *Pack, sess luahook.BriefingSession) []string {
	registered := map[string]bool{}
	if sess != nil {
		for _, n := range sess.Registrations() {
			registered[n] = true
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range BriefingProducers(p) {
		if registered[c.Derive] || seen[c.Derive] {
			continue
		}
		seen[c.Derive] = true
		out = append(out, fmt.Sprintf("pack %s: `derive` %q is declared but derive.lua registers no "+
			"yolo.briefing(%q, fn), so it contributes nothing", p.Name, c.Derive, c.Derive))
	}
	sort.Strings(out)
	return out
}

// BriefingCtxFor builds the context for ONE destination of producer c: only the declared
// `reads` sources, taken from facts. A declared source facts lacks is an error unless the
// read is optional, which is present with running = false. Every call builds a new context,
// so nothing one destination's producer does to its input reaches another's.
func BriefingCtxFor(c packdecl.Contribution, notch, agent string,
	facts map[string]luahook.BriefingAccess) (luahook.BriefingCtx, error) {
	ctx := luahook.BriefingCtx{Notch: notch, Agent: agent,
		Access: make(map[string]luahook.BriefingAccess, len(c.Reads.Access))}
	for _, r := range c.Reads.Access {
		a, ok := facts[r.Access]
		switch {
		case ok:
			ctx.Access[r.Access] = a
		case r.Optional:
			ctx.Access[r.Access] = luahook.BriefingAccess{WhyNot: "no facts were supplied for access source " + r.Access}
		default:
			return luahook.BriefingCtx{}, fmt.Errorf("briefing producer %q reads access %q, which this composition has no facts for",
				c.Derive, r.Access)
		}
	}
	return ctx, nil
}

// BriefingReadsSummary renders a producer's declared reads in declaration order for
// `yolo pack lint` and the footprint: one entry per source, "git" or "git, optional", joined
// by "; " (the listing's `reads access: git, optional`).
func BriefingReadsSummary(c packdecl.Contribution) string {
	var parts []string
	for _, r := range c.Reads.Access {
		if r.Optional {
			parts = append(parts, r.Access+", optional")
		} else {
			parts = append(parts, r.Access)
		}
	}
	return strings.Join(parts, "; ")
}

func quoteAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = fmt.Sprintf("%q", s)
	}
	return out
}
