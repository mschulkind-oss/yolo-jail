package loopholedecl

import (
	"fmt"
	"path"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// HostCommandHint is one `[[host_command_hints]]` table: a pack's declaration of which host
// command lines its loophole answers, and how a checker should rewrite them (HCH-D3). It is
// schema only. Matching, suppression and rendering belong to the checker, not this package.
type HostCommandHint struct {
	// Commands are the bare command names the hint matches (argv[0]), exactly as declared.
	Commands []string
	// Subcommands, when non-empty, narrows a command match to these first arguments.
	Subcommands []string
	// ArgGlobs are path.Match patterns an argument must satisfy for the hint to match.
	ArgGlobs []string
	// Rewrite is the advice shape: replace_bin, keep_argv, template or advisory. Always set
	// after decode: an empty declaration takes the HCH-D3 default.
	Rewrite string
	// Example is the in-jail command the advice names (required for template, forbidden for advisory).
	Example string
	// NarrowedNote says what the loophole narrows to (required for advisory).
	NarrowedNote string
}

// The rewrite shapes a hint may declare (HCH-D3).
const (
	RewriteReplaceBin = "replace_bin"
	RewriteKeepArgv   = "keep_argv"
	RewriteTemplate   = "template"
	RewriteAdvisory   = "advisory"
)

const keyHostCommandHints = "host_command_hints"

// Keys of one `[[host_command_hints]]` table. Spelled once for the walk and the census.
const (
	keyHintCommands     = "commands"
	keyHintSubcommands  = "subcommands"
	keyHintArgGlobs     = "arg_globs"
	keyHintRewrite      = "rewrite"
	keyHintExample      = "example"
	keyHintNarrowedNote = "narrowed_note"
)

// hostCommandHintKeys is the census for one hint table (keys.go).
var hostCommandHintKeys = []string{keyHintCommands, keyHintSubcommands, keyHintArgGlobs, keyHintRewrite, keyHintExample, keyHintNarrowedNote}

// parseHostCommandHints validates every hint table. clientBin is the manifest's client_bin ("" when
// absent) and execCapable says the loophole has a host path a kept argv could reach (a call broker
// or a brokered block). Both are facts only the whole manifest knows, so they are passed in rather
// than re-read.
func parseHostCommandHints(manifestPath string, raw any, clientBin string, execCapable bool) ([]HostCommandHint, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, Errorf("%s: 'host_command_hints' must be a list of [[host_command_hints]] tables", manifestPath)
	}
	var out []HostCommandHint
	for i, entry := range list {
		at := fmt.Sprintf("host_command_hints[%d]", i)
		m, isMap := entry.(*jsonx.OrderedMap)
		if !isMap {
			return nil, Errorf("%s: %s must be a table", manifestPath, at)
		}
		h, err := parseOneHostCommandHint(manifestPath, at, m, clientBin, execCapable)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

func parseOneHostCommandHint(manifestPath, at string, m *jsonx.OrderedMap, clientBin string, execCapable bool) (HostCommandHint, error) {
	var h HostCommandHint
	var err error
	if h.Commands, err = stringList(manifestPath, at, keyHintCommands, getOrNil(m, keyHintCommands)); err != nil {
		return h, err
	}
	if h.Subcommands, err = stringList(manifestPath, at, keyHintSubcommands, getOrNil(m, keyHintSubcommands)); err != nil {
		return h, err
	}
	if h.ArgGlobs, err = stringList(manifestPath, at, keyHintArgGlobs, getOrNil(m, keyHintArgGlobs)); err != nil {
		return h, err
	}
	if len(h.Commands) == 0 && len(h.ArgGlobs) == 0 {
		return h, Errorf("%s: %s needs a non-empty 'commands' or 'arg_globs'", manifestPath, at)
	}
	for _, g := range h.ArgGlobs {
		if _, err := path.Match(g, ""); err != nil {
			return h, Errorf("%s: %s.arg_globs entry %q is not a valid path pattern: %v", manifestPath, at, g, err)
		}
	}
	h.Example, err = optionalString(manifestPath, at, keyHintExample, getOrNil(m, keyHintExample))
	if err != nil {
		return h, err
	}
	h.NarrowedNote, err = optionalString(manifestPath, at, keyHintNarrowedNote, getOrNil(m, keyHintNarrowedNote))
	if err != nil {
		return h, err
	}
	h.Rewrite, err = optionalString(manifestPath, at, keyHintRewrite, getOrNil(m, keyHintRewrite))
	if err != nil {
		return h, err
	}
	if h.Rewrite == "" {
		switch {
		case h.Example != "":
			h.Rewrite = RewriteTemplate
		case clientBin != "":
			h.Rewrite = RewriteReplaceBin
		case h.NarrowedNote != "":
			h.Rewrite = RewriteAdvisory
		default:
			return h, Errorf("%s: %s has no 'rewrite', and none of 'example', 'client_bin' or 'narrowed_note' "+
				"lets yolo pick one; declare 'rewrite' explicitly", manifestPath, at)
		}
	}
	return h, checkHintRewrite(manifestPath, at, h, clientBin, execCapable)
}

// checkHintRewrite holds one hint's rewrite to its required and forbidden fields.
func checkHintRewrite(manifestPath, at string, h HostCommandHint, clientBin string, execCapable bool) error {
	switch h.Rewrite {
	case RewriteReplaceBin:
		if clientBin == "" {
			return Errorf("%s: %s rewrite %q needs the manifest's 'client_bin', the program it replaces", manifestPath, at, RewriteReplaceBin)
		}
	case RewriteKeepArgv:
		if clientBin == "" && !execCapable {
			return Errorf("%s: %s rewrite %q needs a 'client_bin' or a call_broker/brokered block to keep the argv for", manifestPath, at, RewriteKeepArgv)
		}
	case RewriteTemplate:
		if h.Example == "" {
			return Errorf("%s: %s rewrite %q needs an 'example' command", manifestPath, at, RewriteTemplate)
		}
	case RewriteAdvisory:
		if h.NarrowedNote == "" {
			return Errorf("%s: %s rewrite %q needs a 'narrowed_note'", manifestPath, at, RewriteAdvisory)
		}
		if h.Example != "" {
			return Errorf("%s: %s rewrite %q forbids 'example'; an advisory is never executable", manifestPath, at, RewriteAdvisory)
		}
	default:
		return Errorf("%s: %s 'rewrite' must be one of %s, not %q", manifestPath, at,
			strings.Join([]string{RewriteReplaceBin, RewriteKeepArgv, RewriteTemplate, RewriteAdvisory}, ", "), h.Rewrite)
	}
	return nil
}

// stringList reads an optional list of non-empty strings; absent is nil.
func stringList(manifestPath, at, key string, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, Errorf("%s: %s.%s must be a list of strings", manifestPath, at, key)
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, isStr := v.(string)
		if !isStr || strings.TrimSpace(s) == "" {
			return nil, Errorf("%s: %s.%s entries must be non-empty strings", manifestPath, at, key)
		}
		out = append(out, s)
	}
	return out, nil
}

// optionalString reads an optional string; absent is "".
func optionalString(manifestPath, at, key string, raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", Errorf("%s: %s.%s must be a string", manifestPath, at, key)
	}
	return s, nil
}
