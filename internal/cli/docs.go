package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

const docsUsage = `Usage: yolo docs [topic] [--output text|json] [--reference]
       yolo docs --help

Browse the complete yolo command index grouped by task, inspect a topic or
command, emit the machine-readable command schema as JSON, or generate the full
CLI reference from the live command tree.

Arguments:
  [topic]                  Optional section topic (launch, setup, config,
                           approvals) or subcommand name to display.

Flags:
  --output <fmt>           Output format: text (default) or json.
  --format <fmt>           Alias for --output.
  --json                   Shorthand for --output json.
  --reference              Generate the full CLI reference from all registered
                           commands and their live usage texts.
  -h, --help               Show this help text and exit.

Effects:
  Read-only; performs no filesystem writes and launches no containers.

Examples:
  yolo docs                # list all commands grouped by task
  yolo docs launch         # show commands in the Launch section
  yolo docs --output json  # emit the live command tree as JSON
  yolo docs --reference    # generate the full CLI reference`

type docsTopic struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Commands []string `json:"commands"`
}

type docsCommand struct {
	Name    string   `json:"name"`
	Section string   `json:"section"`
	Blurb   string   `json:"blurb"`
	Usage   string   `json:"usage,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
}

type docsSchemaPayload struct {
	SchemaVersion int           `json:"schemaVersion"`
	Name          string        `json:"name"`
	Version       string        `json:"version"`
	Summary       string        `json:"summary"`
	Topics        []docsTopic   `json:"topics"`
	Commands      []docsCommand `json:"commands"`
}

func runDocs(args []string) int {
	if answerHelp("docs", args, os.Stdout) {
		return 0
	}
	return runDocsW(args, os.Stdout, os.Stderr, os.Getenv)
}

func runDocsW(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	// Skip leading "docs" token if invoked via dispatchNative.
	rest := args
	if len(rest) > 0 && rest[0] == "docs" {
		rest = rest[1:]
	}

	format := outfmt.Text
	reference := false
	var topic string

	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--" {
			break
		}
		switch {
		case a == "--json":
			format = outfmt.JSON
		case a == "--reference":
			reference = true
		case a == "--output" || a == "--format":
			if i+1 >= len(rest) {
				fmt.Fprintf(stderr, "yolo docs: %s needs a value (%s|%s)\n", a, outfmt.Text, outfmt.JSON)
				return 2
			}
			i++
			format = rest[i]
		case strings.HasPrefix(a, "--output="):
			format = a[len("--output="):]
		case strings.HasPrefix(a, "--format="):
			format = a[len("--format="):]
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(stderr, "yolo docs: unknown flag %q. Run `yolo docs --help` for usage.\n", a)
			return 2
		default:
			if topic != "" {
				fmt.Fprintf(stderr, "yolo docs: unexpected argument %q (at most one topic is allowed)\n", a)
				return 2
			}
			topic = a
		}
	}

	if !outfmt.Valid(format) {
		fmt.Fprintf(stderr, "yolo docs: unknown output format %q (want %s or %s)\n", format, outfmt.Text, outfmt.JSON)
		return 2
	}
	if reference && format == outfmt.JSON {
		fmt.Fprintln(stderr, "yolo docs: --reference and --output json cannot be combined; use `yolo docs --output json` for the structured command tree")
		return 2
	}

	if format == outfmt.JSON {
		payload, ok := buildDocsSchema(topic, getenv)
		if !ok {
			fmt.Fprintf(stderr, "yolo docs: unknown topic %q. Run `yolo docs` to list available topics and commands.\n", topic)
			return 2
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return 0
	}

	if reference {
		if topic != "" {
			text, ok := docsTopicReferenceText(topic)
			if !ok {
				fmt.Fprintf(stderr, "yolo docs: unknown topic %q. Run `yolo docs` to list available topics and commands.\n", topic)
				return 2
			}
			fmt.Fprint(stdout, richtext.Render(text, colorForWriter(stdout)))
			return 0
		}
		fmt.Fprint(stdout, richtext.Render(docsReferenceText(), colorForWriter(stdout)))
		return 0
	}

	if topic != "" {
		text, ok := docsTopicText(topic)
		if !ok {
			fmt.Fprintf(stderr, "yolo docs: unknown topic %q. Run `yolo docs` to list available topics and commands.\n", topic)
			return 2
		}
		fmt.Fprint(stdout, richtext.Render(text, colorForWriter(stdout)))
		return 0
	}

	fmt.Fprint(stdout, richtext.Render(docsText(), colorForWriter(stdout)))
	return 0
}

// emitCLISchemaJSON writes the CLI Schema v1 JSON object for `yolo __schema`.
func emitCLISchemaJSON(w io.Writer, getenv func(string) string) int {
	payload, _ := buildDocsSchema("", getenv)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(payload)
	return 0
}

// docsText renders the complete, task-grouped command index from commandSections
// and commandHelp (used by `yolo docs` and pinned by TestEveryRegisteredCommandIsListedInHelp).
func docsText() string {
	var b strings.Builder
	b.WriteString("[bold]yolo docs[/bold] — complete command index grouped by task.\n\n")
	blurbs := commandBlurbMap()
	width := 0
	for _, c := range commandHelp {
		if len(c.name) > width {
			width = len(c.name)
		}
	}
	b.WriteString("[bold]Commands:[/bold]\n")
	for i, sec := range commandSections {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("[bold]" + sec.title + ":[/bold]\n")
		for _, name := range sec.names {
			b.WriteString("  [cyan]" + name + "[/cyan]" + strings.Repeat(" ", width-len(name)+2) + blurbs[name] + "\n")
		}
	}
	b.WriteString("\n[bold]Topics:[/bold]\n")
	for _, sec := range commandSections {
		slug := sectionSlug(sec.title)
		b.WriteString("  [cyan]" + slug + "[/cyan]" + strings.Repeat(" ", max(2, 24-len(slug))) + sec.title + "\n")
	}
	b.WriteString("\nRun '[cyan]yolo docs <topic>[/cyan]' for one section or command, '[cyan]yolo docs --reference[/cyan]' for the full CLI reference, '[cyan]yolo docs --output json[/cyan]' for JSON, or '[cyan]yolo config-ref[/cyan]' for config keys.\n")
	return b.String()
}

func sectionSlug(title string) string {
	s := strings.ToLower(title)
	s = strings.ReplaceAll(s, " & ", "-")
	s = strings.ReplaceAll(s, " ", "-")
	return s
}

func sectionAliases(title string) []string {
	slug := sectionSlug(title)
	aliases := []string{slug, strings.ToLower(title)}
	switch slug {
	case "launch":
		aliases = append(aliases, "launch")
	case "setup-check":
		aliases = append(aliases, "setup", "check", "setup-and-check")
	case "config-packs":
		aliases = append(aliases, "config", "packs", "config-and-packs")
	case "approvals-brokers":
		aliases = append(aliases, "approvals", "brokers", "approvals-and-brokers")
	}
	return aliases
}

func matchSection(topic string) (int, bool) {
	want := strings.ToLower(strings.TrimSpace(topic))
	for i, sec := range commandSections {
		if slices.Contains(sectionAliases(sec.title), want) {
			return i, true
		}
	}
	return -1, false
}

func docsTopicText(topic string) (string, bool) {
	if idx, ok := matchSection(topic); ok {
		sec := commandSections[idx]
		blurbs := commandBlurbMap()
		width := 0
		for _, name := range sec.names {
			if len(name) > width {
				width = len(name)
			}
		}
		var b strings.Builder
		b.WriteString("[bold]" + sec.title + ":[/bold]\n")
		for _, name := range sec.names {
			b.WriteString("  [cyan]" + name + "[/cyan]" + strings.Repeat(" ", width-len(name)+2) + blurbs[name] + "\n")
		}
		b.WriteString("\nRun '[cyan]yolo <command> --help[/cyan]' for full flags and examples.\n")
		return b.String(), true
	}
	if spec, ok := subcommandUsage[topic]; ok {
		return spec.text + "\n", true
	}
	return "", false
}

func docsReferenceText() string {
	var b strings.Builder
	b.WriteString("[bold]yolo CLI Reference[/bold] (generated from live command registry)\n\n")
	b.WriteString("[bold]Global options:[/bold]\n")
	b.WriteString("  --user-layer <file>    Layer a config file at user-level precedence for this invocation.\n")
	b.WriteString("  -v, --verbose          Enable verbose diagnostics (YOLO_JAIL_DIAG=1 in jail).\n")
	b.WriteString("  --version [--full]     Print version (and commit/sha256 with --full).\n")
	b.WriteString("  YOLO_NO_BANNER=1       Suppress the stderr startup banner.\n\n")
	b.WriteString("For yolo-jail.toml config keys, run 'yolo config-ref'.\n\n")

	blurbs := commandBlurbMap()
	for _, sec := range commandSections {
		b.WriteString("================================================================================\n")
		b.WriteString("[bold]" + sec.title + "[/bold]\n")
		b.WriteString("================================================================================\n\n")
		for _, name := range sec.names {
			b.WriteString("[bold]yolo " + name + "[/bold] — " + blurbs[name] + "\n\n")
			if spec, ok := subcommandUsage[name]; ok {
				b.WriteString(strings.TrimSpace(spec.text) + "\n\n")
			}
		}
	}
	return b.String()
}

func docsTopicReferenceText(topic string) (string, bool) {
	if idx, ok := matchSection(topic); ok {
		sec := commandSections[idx]
		blurbs := commandBlurbMap()
		var b strings.Builder
		b.WriteString("[bold]" + sec.title + "[/bold]\n\n")
		for _, name := range sec.names {
			b.WriteString("[bold]yolo " + name + "[/bold] — " + blurbs[name] + "\n\n")
			if spec, ok := subcommandUsage[name]; ok {
				b.WriteString(strings.TrimSpace(spec.text) + "\n\n")
			}
		}
		return b.String(), true
	}
	if spec, ok := subcommandUsage[topic]; ok {
		return spec.text + "\n", true
	}
	return "", false
}

func buildDocsSchema(topic string, getenv func(string) string) (docsSchemaPayload, bool) {
	repoRes, _ := reporoot.Resolve(getenv)
	ver := version.Line(repoRes.Root)
	blurbs := commandBlurbMap()

	payload := docsSchemaPayload{
		SchemaVersion: 1,
		Name:          "yolo",
		Version:       ver,
		Summary:       "Describe your agentic development environment once and run it anywhere from inside a jail to your own shell.",
	}

	aliasesByCmd := map[string][]string{
		"check": {"doctor"},
	}

	if topic == "" {
		for _, sec := range commandSections {
			payload.Topics = append(payload.Topics, docsTopic{
				ID:       sectionSlug(sec.title),
				Title:    sec.title,
				Commands: slices.Clone(sec.names),
			})
			for _, name := range sec.names {
				payload.Commands = append(payload.Commands, docsCommand{
					Name:    name,
					Section: sec.title,
					Blurb:   blurbs[name],
					Usage:   strings.TrimSpace(subcommandUsage[name].text),
					Aliases: aliasesByCmd[name],
				})
			}
		}
		return payload, true
	}

	if idx, ok := matchSection(topic); ok {
		sec := commandSections[idx]
		payload.Topics = append(payload.Topics, docsTopic{
			ID:       sectionSlug(sec.title),
			Title:    sec.title,
			Commands: slices.Clone(sec.names),
		})
		for _, name := range sec.names {
			payload.Commands = append(payload.Commands, docsCommand{
				Name:    name,
				Section: sec.title,
				Blurb:   blurbs[name],
				Usage:   strings.TrimSpace(subcommandUsage[name].text),
				Aliases: aliasesByCmd[name],
			})
		}
		return payload, true
	}

	if spec, ok := subcommandUsage[topic]; ok {
		secTitle := ""
		for _, sec := range commandSections {
			if slices.Contains(sec.names, topic) {
				secTitle = sec.title
				break
			}
		}
		payload.Commands = append(payload.Commands, docsCommand{
			Name:    topic,
			Section: secTitle,
			Blurb:   blurbs[topic],
			Usage:   strings.TrimSpace(spec.text),
			Aliases: aliasesByCmd[topic],
		})
		return payload, true
	}

	return docsSchemaPayload{}, false
}
