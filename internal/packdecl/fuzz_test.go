package packdecl

import (
	"fmt"
	"strings"
	"testing"
)

// fuzzToken keeps only characters that are legal in a bare TOML key and a quoted string, so a
// fuzzed token shapes a manifest instead of breaking its syntax; the raw-bytes half of the
// target covers malformed documents.
func fuzzToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
		if b.Len() >= 40 {
			break
		}
	}
	return b.String()
}

func joinedProblems(p []string) string { return strings.Join(p, "\n") }

// FuzzPackTOMLVerdict asserts, for a manifest built around a fuzzed token:
//
//   - DecodeTOML refuses an unknown kind and an unknown hook, and DecodeTOMLTolerant refuses the
//     unknown hook too (it skips an unknown kind LOUDLY, naming it in skipped, never silently);
//   - whenever strict decoding refuses a document and the tolerant reader accepts it with
//     nothing skipped, CheckWorkspaceAdmission still refuses what it accepted, so the tolerant
//     read never widens what a workspace may select.
//
// It also feeds the raw bytes to every reader to assert none panics.
func FuzzPackTOMLVerdict(f *testing.F) {
	for _, s := range []string{
		"", "[[future_effect]]\nname = \"n\"\n", "[[hook]]\nhook = \"bogus\"\n",
		"[[hook]]\nhook = \"shared_credentials\"\nat = \"x\"\n", "[[program]]\nbin = \"x\"\nvia = \"brew\"\n",
		"[[state]]\nat = \"a\"\nscope = \"machine\"\nbecause = \"b\"\n", "name = \"p\"\n[[service]]\nname = \"s\"\n",
	} {
		f.Add([]byte(s), "future")
	}
	f.Add([]byte(""), "shared_credentials")
	f.Add([]byte(""), "per_jail_history")
	f.Add([]byte(""), "claude_plugins")
	f.Add([]byte(""), "")
	f.Fuzz(func(t *testing.T, data []byte, token string) {
		for _, decode := range []func([]byte) (*Manifest, []string, []string){
			func(d []byte) (*Manifest, []string, []string) { m, p := DecodeTOML(d); return m, p, nil },
			DecodeTOMLForUse, DecodeTOMLTolerant,
		} {
			if m, _, _ := decode(data); m != nil {
				_ = CheckWorkspaceAdmission(m, nil)
			}
		}

		tok := fuzzToken(token)
		docs := map[string]string{
			"hook":    fmt.Sprintf("[[hook]]\nhook = %q\nat = \"a\"\nfrom = \"b\"\n", tok),
			"brew":    fmt.Sprintf("[[program]]\nbin = %q\nvia = \"brew\"\nformula = \"org/tap/%s\"\n", "b"+tok, "b"+tok),
			"machine": fmt.Sprintf("[[state]]\nat = %q\nscope = \"machine\"\nbecause = \"x\"\n", "s"+tok),
			"unknown": fmt.Sprintf("[[x_%s]]\nname = \"n\"\n", tok),
		}
		for name, doc := range docs {
			_, sprobs := DecodeTOML([]byte(doc))
			strictRefused := len(sprobs) > 0
			switch name {
			case "unknown":
				if !strictRefused || !strings.Contains(joinedProblems(sprobs), "unknown kind") {
					t.Fatalf("DecodeTOML accepted unknown kind x_%s: %v", tok, sprobs)
				}
			case "hook":
				if !knownHook(tok) && (!strictRefused || (tok != "" && !strings.Contains(joinedProblems(sprobs), "unknown hook"))) {
					t.Fatalf("DecodeTOML accepted unknown hook %q: %v", tok, sprobs)
				}
			}
			tm, tprobs, tskipped := DecodeTOMLTolerant([]byte(doc))
			if name == "unknown" && (len(tprobs) != 0 || len(tskipped) == 0) {
				t.Fatalf("tolerant reader must skip unknown kind x_%s loudly: problems=%v skipped=%v", tok, tprobs, tskipped)
			}
			if name == "hook" && !knownHook(tok) && len(tprobs) == 0 {
				t.Fatalf("tolerant reader accepted unknown hook %q", tok)
			}
			if strictRefused && tm != nil && len(tprobs) == 0 && len(tskipped) == 0 {
				if probs := CheckWorkspaceAdmission(tm, nil); len(probs) == 0 {
					t.Fatalf("%s doc %q: strict refused (%v), tolerant accepted, and workspace admission admits it", name, doc, sprobs)
				}
			}
		}
	})
}
