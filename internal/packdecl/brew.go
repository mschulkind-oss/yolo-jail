package packdecl

import (
	"fmt"
	"path"
	"strings"
	"unicode"
)

// ViaBrew is the `via` a private-tap Homebrew program declares
// (docs/reference/private-tap-programs.md PT-D13): the host runs the user's own `brew` to fetch
// the build for the jail's platform into a content-addressed tap store, each jail backend
// receives the verified bytes read-only, and `yolo host` runs brew's own copy.
const ViaBrew = "brew"

// InstallKindBrew is Install.Kind for a program delivered via Homebrew tap fetch (ViaBrew).
const InstallKindBrew = "brew"

// BrewFormulaTap returns the `owner/tap` prefix of a fully-qualified `owner/tap/name` formula,
// or "" if formula is not well-formed.
func BrewFormulaTap(formula string) string {
	if BrewFormulaProblem(formula) != "" {
		return ""
	}
	parts := strings.Split(formula, "/")
	return parts[0] + "/" + parts[1]
}

// BrewFormulaProblem reports why a Homebrew `formula` selector is invalid, or "" when valid.
// It must be fully qualified as `owner/tap/name` so a bare name can never resolve to
// homebrew/core (docs/reference/private-tap-programs.md#declaration).
func BrewFormulaProblem(formula string) string {
	if formula == "" {
		return "is empty — name a fully-qualified tap formula like \"org/tap/tool\""
	}
	for _, r := range formula {
		switch {
		case unicode.IsSpace(r):
			return fmt.Sprintf("contains whitespace (U+%04X) — write a single fully-qualified formula \"owner/tap/name\"", r)
		case r == '"' || r == '\'' || r == '`':
			return fmt.Sprintf("contains a quote (%q) — write a plain \"owner/tap/name\" formula", r)
		case r < 0x20 || r == 0x7f:
			return fmt.Sprintf("contains a control character (U+%04X)", r)
		}
	}
	if strings.HasPrefix(formula, "/") || strings.HasSuffix(formula, "/") {
		return "must be fully qualified as \"owner/tap/name\" without leading or trailing slashes"
	}
	parts := strings.Split(formula, "/")
	if len(parts) != 3 {
		return "must be fully qualified as \"owner/tap/name\" (three slash-separated segments; a bare name could resolve to homebrew/core)"
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Sprintf("has invalid segment %q — write a fully-qualified \"owner/tap/name\"", seg)
		}
	}
	return ""
}

// BrewPathProblem reports why a `via = "brew"` program's optional `path` is invalid, or ""
// when valid (or empty). When set, it must be a clean relative path inside the downloaded
// archive: non-empty, not absolute, no `..` segments, and no control characters.
func BrewPathProblem(p string) string {
	if p == "" {
		return ""
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Sprintf("contains a control character (U+%04X)", r)
		}
	}
	if strings.HasPrefix(p, "/") {
		return "must be a relative path inside the downloaded archive, not an absolute path"
	}
	if strings.Contains(p, `\`) {
		return "must use forward slashes, not backslashes"
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "must not contain \"..\" segments"
		}
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "must name a file inside the archive, not \".\" or \"..\""
	}
	if clean != p {
		return fmt.Sprintf("is not a cleaned relative path — write %q", clean)
	}
	return ""
}

type brewBaseField struct {
	name, why string
	set       bool
}

func brewBaseFields(c Contribution) []brewBaseField {
	return []brewBaseField{
		{"package", "it names an npm package, and a tap program is fetched via Homebrew", c.Package != ""},
		{"url", "it names a vendor installer, and a tap program is fetched via Homebrew", c.URL != ""},
		{"flags", "they are npm install flags, and a tap program is not installed by npm", c.Flags != nil},
		{"update", "tap programs update evergreen via host brew rather than a jail self-update verb", c.Update != nil},
		{"versions_dir", "it is where a vendor installer keeps its releases, which a tap program has none of", c.VersionsDir != ""},
		{"installer_env", "it is the environment of a vendor installer, and a tap program has none", c.InstallerEnv != nil},
		{"install_hints", "formula is the one spelling; yolo derives the brew install hint from it", len(c.InstallHints) > 0},
	}
}

// brewProblems validates a `program` delivered `via: "brew"` (PT-D11, PT-D13).
func brewProblems(label string, c Contribution) []string {
	var problems []string
	for _, f := range brewBaseFields(c) {
		if f.set {
			problems = append(problems, fmt.Sprintf("%s: a program delivered via %q does not take %q — %s",
				label, ViaBrew, f.name, f.why))
		}
	}
	if c.Formula == "" {
		problems = append(problems, label+": a program delivered via \"brew\" needs \"formula\" — a "+
			"fully-qualified Homebrew tap formula such as \"org/tap/tool\"")
	} else if prob := BrewFormulaProblem(c.Formula); prob != "" {
		problems = append(problems, fmt.Sprintf("%s.formula %q: %s", label, c.Formula, prob))
	}
	if c.Path != "" {
		if prob := BrewPathProblem(c.Path); prob != "" {
			problems = append(problems, fmt.Sprintf("%s.path %q: %s", label, c.Path, prob))
		}
	}
	return problems
}

// brewFieldPlacementProblems refuses `formula` anywhere except a `program` delivered `via: "brew"`.
// (`path` placement is handled beside `config-list` in validateContribution.)
func brewFieldPlacementProblems(label string, c Contribution) []string {
	if c.Formula == "" {
		return nil
	}
	if c.Kind == KindProgram && c.Via == ViaBrew {
		return nil
	}
	if c.Kind == KindProgram {
		return []string{fmt.Sprintf("%s: \"formula\" is only read by a \"program\" delivered via %q (this one uses via %q) — drop \"formula\" or use via %q",
			label, ViaBrew, c.Via, ViaBrew)}
	}
	return []string{fmt.Sprintf("%s: kind %q does not take \"formula\" — it names a Homebrew tap formula, which only a \"program\" with via %q reads",
		label, c.Kind, ViaBrew)}
}
