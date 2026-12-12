// Package companiondocs renders the self-teaching `docs` surface of the companion
// yolo-* binaries (yolo-ps, yolo-cglimit, yolo-serial; docs/design/goldfish-compliance.md
// GF-D2) from one Doc value, so the text, JSON and reference projections cannot drift.
package companiondocs

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Doc is one binary's self-description.
type Doc struct {
	Name      string     `json:"name"`
	DocsCmd   string     `json:"docs_command,omitempty"` // how to invoke the docs, e.g. "yolo-ps --docs"; default "<Name> docs"
	Summary   string     `json:"summary"`
	Usage     []string   `json:"usage"`
	Flags     []Flag     `json:"flags,omitempty"`
	Examples  []string   `json:"examples"`
	ExitCodes []ExitCode `json:"exit_codes"`
	Notes     []string   `json:"notes,omitempty"`
}

// Flag describes one option or subcommand.
type Flag struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ExitCode describes one exit status.
type ExitCode struct {
	Code    int    `json:"code"`
	Meaning string `json:"meaning"`
}

// StandardExits is the Goldfish exit-code table every companion shares; a binary
// appends its documented protocol codes (64 for a loophole grant refusal).
func StandardExits() []ExitCode {
	return []ExitCode{
		{0, "ok"},
		{1, "runtime fault (transport, daemon, or command failure)"},
		{2, "usage error (unknown flag, missing argument, bad value)"},
		{4, "precondition refused (the loophole is not turned on)"},
	}
}

// WantsJSON reports whether args ask for JSON output: --json, --output json or --format json.
func WantsJSON(args []string) bool {
	for i, a := range args {
		switch {
		case a == "--json":
			return true
		case (a == "--output" || a == "--format") && i+1 < len(args) && args[i+1] == "json":
			return true
		case a == "--output=json" || a == "--format=json":
			return true
		}
	}
	return false
}

// Topic picks the docs topic from the arguments after `docs` / `--docs`: the first word that
// is not an option, or "reference" when --reference is given; "" is the overview.
func Topic(args []string) string {
	for _, a := range args {
		if a == "--reference" {
			return "reference"
		}
	}
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func (d Doc) docsCmd() string {
	if d.DocsCmd != "" {
		return d.DocsCmd
	}
	return d.Name + " docs"
}

// Render writes the topic's docs to w. topic "" is the overview; "reference" is the
// full reference; JSON ignores the topic and emits the whole Doc. A topic that is not
// known returns an error naming the valid ones.
func Render(w io.Writer, d Doc, topic string, asJSON bool) error {
	if asJSON {
		b, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "%s\n", b)
		return err
	}
	switch topic {
	case "", "overview":
		fmt.Fprintf(w, "%s: %s\n\nUsage:\n", d.Name, d.Summary)
		for _, u := range d.Usage {
			fmt.Fprintf(w, "  %s\n", u)
		}
		fmt.Fprintf(w, "\nExamples:\n")
		for _, e := range d.Examples {
			fmt.Fprintf(w, "  %s\n", e)
		}
		fmt.Fprintf(w, "\nTopics: %s exit-codes | %s reference | %s --json\n", d.docsCmd(), d.docsCmd(), d.docsCmd())
	case "exit-codes":
		for _, c := range d.ExitCodes {
			fmt.Fprintf(w, "%d  %s\n", c.Code, c.Meaning)
		}
	case "reference":
		fmt.Fprintf(w, "# %s\n\n%s\n\n## Usage\n\n", d.Name, d.Summary)
		for _, u := range d.Usage {
			fmt.Fprintf(w, "    %s\n", u)
		}
		if len(d.Flags) > 0 {
			fmt.Fprintf(w, "\n## Options\n\n")
			for _, f := range d.Flags {
				fmt.Fprintf(w, "- `%s`: %s\n", f.Name, f.Description)
			}
		}
		fmt.Fprintf(w, "\n## Examples\n\n")
		for _, e := range d.Examples {
			fmt.Fprintf(w, "    %s\n", e)
		}
		fmt.Fprintf(w, "\n## Exit codes\n\n")
		for _, c := range d.ExitCodes {
			fmt.Fprintf(w, "- %d: %s\n", c.Code, c.Meaning)
		}
		if len(d.Notes) > 0 {
			fmt.Fprintf(w, "\n## Notes\n\n")
			for _, n := range d.Notes {
				fmt.Fprintf(w, "- %s\n", n)
			}
		}
	default:
		return fmt.Errorf("unknown docs topic %q: use one of overview, exit-codes, reference (for example: %s reference)", topic, d.docsCmd())
	}
	return nil
}

// ExampleCommands returns the command line of each example, comments stripped, so a
// test can check every printed example resolves.
func ExampleCommands(d Doc) []string {
	var out []string
	for _, e := range d.Examples {
		if i := strings.Index(e, "  #"); i >= 0 {
			e = e[:i]
		}
		out = append(out, strings.TrimSpace(e))
	}
	return out
}
