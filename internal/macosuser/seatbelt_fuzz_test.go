package macosuser

import (
	"fmt"
	"strings"
	"testing"
)

// fuzzSBPLForms walks a rendered profile the way the SBPL reader does: `;` comments run to the end
// of the line, `"…"` and `#"…"` literals honor backslash escapes. It returns the top-level
// form heads in order, or an error naming the first structural break: an unterminated or
// newline-bearing string, or unbalanced parentheses.
func fuzzSBPLForms(profile string) (heads []string, err error) {
	depth := 0
	wantHead := false
	for i := 0; i < len(profile); i++ {
		c := profile[i]
		switch {
		case c == ';':
			for i < len(profile) && profile[i] != '\n' {
				i++
			}
		case c == '"':
			i++
			for {
				if i >= len(profile) {
					return nil, fmt.Errorf("unterminated string")
				}
				if profile[i] == '\\' {
					i += 2
					continue
				}
				if profile[i] == '\n' {
					return nil, fmt.Errorf("raw newline inside a string at byte %d", i)
				}
				if profile[i] == '"' {
					break
				}
				i++
			}
		case c == '(':
			depth++
			wantHead = depth == 1
		case c == ')':
			depth--
			if depth < 0 {
				return nil, fmt.Errorf("unbalanced ')' at byte %d", i)
			}
		case wantHead && c != ' ' && c != '\n' && c != '\t':
			j := i
			for j < len(profile) && !strings.ContainsRune(" \n\t()\"", rune(profile[j])) {
				j++
			}
			heads = append(heads, profile[i:j])
			wantHead = false
			i = j - 1
		}
	}
	if depth != 0 {
		return nil, fmt.Errorf("unbalanced parentheses: depth %d at end", depth)
	}
	return heads, nil
}

// FuzzSeatbeltProfileRender feeds hostile path strings to DenyDefaultProfile: the render must
// stay well-formed SBPL, open with (deny default), and allow nothing after the closing denies.
func FuzzSeatbeltProfileRender(f *testing.F) {
	f.Add("/Users/a/ws", "/Users/a/ws/.yolo/home", "/Users/a", "/tmp/x")
	f.Add(`/Users/a/"quoted"`, `/Users/a\`, `/Users/a/"))(allow default)`, "/tmp/\"")
	f.Add("/ws\n(allow default)", "/home\n", "/h\n(allow file-read*)", "/t\n")
	f.Add("/ws\\\"", "/home\\", "/h\\\\\"", "/t;(")
	f.Add("relative", "", "/", "/")
	f.Fuzz(func(t *testing.T, ws, home, hostHome, extra string) {
		p := ProfileParams{
			Workspace:      ws,
			Home:           home,
			HostHome:       hostHome,
			SandboxTmp:     extra,
			MachineDirs:    []string{extra},
			ServicesDirs:   []string{extra},
			WorktreeGitDir: extra,
		}.WithProductionRulings()
		got := DenyDefaultProfile(p)

		heads, err := fuzzSBPLForms(got)
		if err != nil {
			t.Fatalf("malformed profile: %v", err)
		}
		if !strings.Contains(got, "(deny default)\n") {
			t.Fatalf("profile lacks (deny default)")
		}
		if len(heads) < 2 || heads[0] != "version" || heads[1] != "deny" {
			t.Fatalf("first forms are %v, want version then (deny default)", heads[:min(2, len(heads))])
		}
		closing := closingDenies(absClean(hostHome), "")
		if !strings.HasSuffix(got, closing) {
			t.Fatalf("profile does not end with the closing denies block")
		}
		tail, err := fuzzSBPLForms(closing)
		if err != nil {
			t.Fatalf("malformed closing block: %v", err)
		}
		for _, h := range tail {
			if strings.HasPrefix(h, "allow") {
				t.Fatalf("(%s …) after the closing denies", h)
			}
		}
	})
}
