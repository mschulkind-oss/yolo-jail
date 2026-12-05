package config

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/packs"
)

// fuzzDropped returns the shipped names minus the ones the mask drops, so the fuzzer decides
// which names the build "ships" while the filesystem keeps every manifest readable.
func fuzzShippedNames(all []string, mask uint64) []string {
	var out []string
	for i, n := range all {
		if mask&(1<<(uint(i)%64)) == 0 {
			out = append(out, n)
		}
	}
	return out
}

// strictBare is the test's own spelling of "a bare pack name", independent of
// isWorkspaceBarePackName: no separators, scheme colon, whitespace, control byte or home tilde.
func strictBare(s string) bool {
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, "~") {
		return false
	}
	for _, r := range s {
		if r < 0x21 || r == 0x7f || r == '/' || r == '\\' || r == ':' {
			return false
		}
	}
	return true
}

// policyVetoes says, from the wire alone, when user-scope `workspace_packs` plainly vetoes a
// name: a top-level false, the name set to false, or "*" set to false with the name unset.
func policyVetoes(wire, name string) bool {
	if wire == "" {
		return false
	}
	v, err := jsonx.Decode([]byte(wire))
	if err != nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return !b
	}
	m, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return false
	}
	if x, present := m.Get(name); present {
		b, isBool := x.(bool)
		return isBool && !b
	}
	if x, present := m.Get("*"); present {
		b, isBool := x.(bool)
		return isBool && !b
	}
	return false
}

// FuzzWorkspacePacks drives EvaluateWorkspacePacks over an in-memory workspace config with an
// explicit list of shipped names, and asserts it never admits a pack that is not a bare shipped
// name, is vetoed, is already user-selected, or fails the workspace verdict (itself or through
// its transitive `needs`). It also asserts validateWorkspacePacksPolicy refuses a workspace-scope
// `workspace_packs` and accepts its absence.
func FuzzWorkspacePacks(f *testing.F) {
	f.Add("guardrails\nchrome-devtools", "", uint64(0), uint64(0), uint8(0))
	f.Add("claude\npi\ncodex-auth", `{"claude":false}`, uint64(0), uint64(1), uint8(1))
	f.Add("../x\nfile:///tmp/p\ngit+https://h/r\n~/p\na:b\n\x00\n.\n..\n {}", "false", uint64(0), uint64(0), uint8(0))
	f.Add("guardrails\nguardrails\n{}\n[]\nwire-bridge", `{"*":false}`, uint64(2), uint64(0), uint8(2))
	f.Add("claude-auth\ncerebras\nkilo\nbedrock", `{"*":true,"kilo":false}`, uint64(0), uint64(0), uint8(0))
	f.Fuzz(func(t *testing.T, packList, policy string, dropMask, userMask uint64, shape uint8) {
		all, err := packload.EmbeddedNamesFromFS(packs.FS)
		if err != nil || len(all) == 0 {
			t.Skip("no embedded packs")
		}
		shipped := fuzzShippedNames(all, dropMask)
		isShipped := map[string]bool{}
		for _, n := range shipped {
			isShipped[n] = true
		}
		var userEntries []PackEntry
		userSel := map[string]bool{}
		for i, n := range all {
			if userMask&(1<<(uint(i)%64)) != 0 {
				userEntries = append(userEntries, EmbeddedPackEntry(n))
				userSel[n] = true
			}
		}

		ws := jsonx.NewOrderedMap()
		var list []any
		for _, tok := range strings.Split(packList, "\n") {
			switch tok {
			case "{}":
				list = append(list, jsonx.NewOrderedMap())
			case "[]":
				list = append(list, []any{})
			default:
				list = append(list, tok)
			}
		}
		switch shape % 4 {
		case 3:
			ws.Set("packs", strings.Join(list2s(list), ","))
		default:
			ws.Set("packs", list)
		}
		ctx := &editValidationContext{rawWorkspace: ws, embeddedFS: packs.FS, embeddedNames: shipped}

		res := EvaluateWorkspacePacks("", userEntries, policy, packs.FS, shipped, ctx)

		pk, cached := fuzzPKIndex[dropMask]
		if !cached {
			pk = buildWorkspaceProviderKeyIndex(nil, packs.FS, shipped)
			fuzzPKIndex[dropMask] = pk
		}
		for _, o := range res.Outcomes {
			if o.Status != WorkspacePackAdmitted {
				continue
			}
			name := o.Name
			if !strictBare(name) {
				t.Fatalf("admitted non-bare pack name %q (list %q)", name, packList)
			}
			if !isShipped[name] {
				t.Fatalf("admitted unshipped pack %q (shipped %v)", name, shipped)
			}
			if userSel[name] {
				t.Fatalf("admitted %q although user scope selects it", name)
			}
			if policyVetoes(policy, name) {
				t.Fatalf("admitted %q although policy %q vetoes it", name, policy)
			}
			if o.Entry.EmbeddedName != name || o.Entry.Name != name {
				t.Fatalf("admitted entry %+v does not name %q", o.Entry, name)
			}
			// Recompute the verdict over the pack and its transitive needs, independently.
			seen := map[string]bool{name: true}
			queue := []string{name}
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				p, ok := embeddedPackDeclarationFromFS(packs.FS, cur)
				if !ok {
					t.Fatalf("admitted %q but %q in its closure is unreadable", name, cur)
				}
				if probs := packdecl.CheckWorkspaceAdmission(p.Decl, pk); len(probs) > 0 {
					t.Fatalf("admitted %q although %q fails workspace admission: %v", name, cur, probs)
				}
				for _, n := range p.Decl.Needs {
					if n.Pack != "" && !seen[n.Pack] {
						seen[n.Pack] = true
						queue = append(queue, n.Pack)
					}
				}
			}
		}
		for _, e := range res.AdmittedEntries() {
			if !isShipped[e.Name] {
				t.Fatalf("AdmittedEntries holds unshipped %q", e.Name)
			}
		}

		// validateWorkspacePacksPolicy: a workspace-scope workspace_packs is refused; absence is not.
		eff := jsonx.NewOrderedMap()
		var polVal any = true
		if v, err := jsonx.Decode([]byte(policy)); err == nil {
			polVal = v
		}
		eff.Set("workspace_packs", polVal)
		for _, at := range []bool{true, false} {
			w := jsonx.NewOrderedMap()
			if at {
				w.Set("workspace_packs", true)
			}
			var errs []string
			validateWorkspacePacksPolicy(eff, "", &errs, &editValidationContext{rawWorkspace: w})
			refused := false
			for _, e := range errs {
				if strings.Contains(e, "only your own config can") {
					refused = true
				}
			}
			if refused != at {
				t.Fatalf("workspace-scope workspace_packs present=%v but refused=%v (errs %v)", at, refused, errs)
			}
		}
	})
}

// fuzzPKIndex memoizes the provider-key index per shipped set; it depends on nothing else.
var fuzzPKIndex = map[uint64]*packdecl.ProviderKeyIndex{}

func list2s(l []any) []string {
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = fmt.Sprint(v)
	}
	return out
}
