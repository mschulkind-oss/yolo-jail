package packdecl

import (
	"fmt"
	"regexp"
	"strings"
)

// herdrAgentName is the shape of a herdr agent name: one lower-case word, the spelling herdr's
// own detector lists (`omp`, `claude`, `copilot`).
var herdrAgentName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// herdrAgentProblems validates Contribution.HerdrAgent, the name herdr knows a program by. It is
// refused off a `program` for `update`'s reason (the launcher's herdr registration is its one
// reader, so anywhere else it would silently do nothing), and an empty or malformed value is
// refused by name, because the launcher would hand it to `herdr pane report-agent --agent` and
// herdr would reject the report on every launch.
func herdrAgentProblems(label string, c Contribution) []string {
	if c.HerdrAgent == nil {
		return nil
	}
	field := label + ".herdr_agent"
	if c.Kind != KindProgram {
		return []string{fmt.Sprintf(
			"%s: kind %q does not take \"herdr_agent\" — it names a PROGRAM to herdr, so only "+
				"\"program\" has one; remove the key", field, c.Kind)}
	}
	name := *c.HerdrAgent
	if name == "" {
		return []string{field + ": an empty name tells herdr nothing — omit the key to report the " +
			"program's own name, or set the name herdr recognizes (e.g. herdr_agent = \"omp\")"}
	}
	if !herdrAgentName.MatchString(name) {
		return []string{fmt.Sprintf("%s: %q is not a herdr agent name — use one lower-case word of "+
			"letters, digits, \".\", \"_\" or \"-\" (e.g. \"omp\"), or omit the key to report the "+
			"program's own name", field, name)}
	}
	return nil
}

// ResumeIDPlaceholder is the placeholder inside a program's `resume_args` template that the
// host substitutes with a validated session id (docs/reference/herdr-integration.md#host-built-per-pane-resume, HR-D11).
const ResumeIDPlaceholder = "{id}"

// resumeArgsProblems validates Contribution.ResumeArgs, the per-program resume argument
// template for host-built herdr resume commands (HR-D11, HR-D7).
func resumeArgsProblems(label string, c Contribution) []string {
	if c.ResumeArgs == nil {
		return nil
	}
	field := label + ".resume_args"
	if c.Kind != KindProgram {
		return []string{fmt.Sprintf(
			"%s: kind %q does not take \"resume_args\" — only \"program\" has one; remove the key",
			field, c.Kind)}
	}
	if len(c.ResumeArgs) == 0 {
		return []string{field + ": an empty list cannot build a resume command — omit the key or " +
			"set a template containing " + ResumeIDPlaceholder + " (e.g. [\"--resume\", \"{id}\"])"}
	}
	if len(c.ResumeArgs) > 16 {
		return []string{fmt.Sprintf("%s: has %d entries (maximum 16)", field, len(c.ResumeArgs))}
	}
	hasPlaceholder := false
	for i, arg := range c.ResumeArgs {
		if arg == "" {
			return []string{fmt.Sprintf("%s[%d]: empty argument", field, i)}
		}
		for _, r := range arg {
			if r < 0x20 || r == 0x7f || r == '\'' {
				return []string{fmt.Sprintf("%s[%d]: %q contains a control character or apostrophe, "+
					"which herdr refuses in resume argv", field, i, arg)}
			}
		}
		if strings.Contains(arg, ResumeIDPlaceholder) {
			hasPlaceholder = true
		}
	}
	if !hasPlaceholder {
		return []string{field + ": must contain the " + ResumeIDPlaceholder +
			" placeholder so the host can substitute the session id (e.g. [\"--resume\", \"{id}\"])"}
	}
	return nil
}
