package loopholedecl

import (
	"strings"
	"testing"
)

// hintManifest is a minimal manifest in fuzzDir ("x") carrying the given TOML body.
func hintManifest(body string) []byte {
	return []byte("name = \"x\"\ndescription = \"d\"\n" + body)
}

func TestHostCommandHintDecodesEveryField(t *testing.T) {
	m, err := Decode(hintManifest(`
client_bin = "tool"
[[host_command_hints]]
commands = ["tool", "tool2"]
subcommands = ["show", "stream"]
arg_globs = ["/dev/ttyUSB*"]
rewrite = "replace_bin"
example = "yolo-tool list"
narrowed_note = "narrowed"
`), fuzzDir)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(m.HostCommandHints) != 1 {
		t.Fatalf("want one hint, got %+v", m.HostCommandHints)
	}
	h := m.HostCommandHints[0]
	if strings.Join(h.Commands, ",") != "tool,tool2" || strings.Join(h.Subcommands, ",") != "show,stream" ||
		strings.Join(h.ArgGlobs, ",") != "/dev/ttyUSB*" || h.Rewrite != "replace_bin" ||
		h.Example != "yolo-tool list" || h.NarrowedNote != "narrowed" {
		t.Fatalf("fields not carried through: %+v", h)
	}
}

func TestHostCommandHintDefaultsRewrite(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"example only is template", `
[[host_command_hints]]
commands = ["a"]
example = "yolo-a list"
`, "template"},
		{"client_bin is replace_bin", `
client_bin = "tool"
[[host_command_hints]]
commands = ["a"]
`, "replace_bin"},
		{"narrowed_note only is advisory", `
[[host_command_hints]]
commands = ["a"]
narrowed_note = "n"
`, "advisory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Decode(hintManifest(tc.body), fuzzDir)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got := m.HostCommandHints[0].Rewrite; got != tc.want {
				t.Fatalf("rewrite = %q, want %q", got, tc.want)
			}
		})
	}
	if _, err := Decode(hintManifest(`
[[host_command_hints]]
commands = ["a"]
`), fuzzDir); err == nil {
		t.Fatal("a hint with no rewrite and no default source must be refused")
	}
}

func TestHostCommandHintRejectsInvalidDeclarations(t *testing.T) {
	bad := map[string]string{
		"no commands or globs": `
[[host_command_hints]]
rewrite = "advisory"
narrowed_note = "n"
`,
		"unknown rewrite": `
[[host_command_hints]]
commands = ["a"]
rewrite = "rewrite_everything"
narrowed_note = "n"
`,
		"replace_bin without client_bin": `
[[host_command_hints]]
commands = ["a"]
rewrite = "replace_bin"
`,
		"keep_argv without an executable": `
[[host_command_hints]]
commands = ["a"]
rewrite = "keep_argv"
`,
		"template without example": `
[[host_command_hints]]
commands = ["a"]
rewrite = "template"
`,
		"advisory without narrowed_note": `
[[host_command_hints]]
commands = ["a"]
rewrite = "advisory"
`,
		"advisory with example": `
[[host_command_hints]]
commands = ["a"]
rewrite = "advisory"
narrowed_note = "n"
example = "yolo-a"
`,
		"whitespace-only command": `
[[host_command_hints]]
commands = ["  "]
rewrite = "advisory"
narrowed_note = "n"
`,
		"whitespace-only subcommand": `
[[host_command_hints]]
commands = ["a"]
subcommands = ["\t"]
rewrite = "advisory"
narrowed_note = "n"
`,
		"malformed arg glob": `
[[host_command_hints]]
arg_globs = ["/dev/[tty"]
rewrite = "advisory"
narrowed_note = "n"
`,
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(hintManifest(body), fuzzDir); err == nil {
				t.Fatalf("accepted:\n%s", body)
			}
		})
	}
}

func TestHostCommandHintKeysAreCensused(t *testing.T) {
	body := `
[[host_command_hints]]
commands = ["a"]
rewrite = "advisory"
narrowed_note = "n"
bogus_key = 1
`
	if _, err := Decode(hintManifest(body), fuzzDir); err == nil || !strings.Contains(err.Error(), "bogus_key") {
		t.Fatalf("strict decode must name the unknown nested key, got %v", err)
	}
	_, skipped, err := DecodeTolerant(hintManifest(body), fuzzDir)
	if err != nil || !strings.Contains(strings.Join(skipped, "\n"), "bogus_key") {
		t.Fatalf("tolerant decode must say it ignored the nested key: err=%v skipped=%v", err, skipped)
	}
}

// TestHostCommandHintAcceptsEveryExecutableKeepArgvPath pins HCH-D3's keep_argv requirement: a
// kept argv needs a client_bin, or a call_broker or brokered block (execCapable). Either is enough.
func TestHostCommandHintAcceptsEveryExecutableKeepArgvPath(t *testing.T) {
	h := HostCommandHint{Commands: []string{"x"}, Rewrite: RewriteKeepArgv}
	if err := checkHintRewrite("m", "h", h, "", true); err != nil {
		t.Fatalf("keep_argv with a call_broker or brokered path must be accepted: %v", err)
	}
	if err := checkHintRewrite("m", "h", h, "tool", false); err != nil {
		t.Fatalf("keep_argv with a client_bin must be accepted: %v", err)
	}
	if err := checkHintRewrite("m", "h", h, "", false); err == nil {
		t.Fatal("keep_argv with neither a client_bin nor a broker path must be refused")
	}
}

// TestHostCommandHintArgGlobsAloneIsAccepted pins that an arg_globs-only hint needs no commands.
func TestHostCommandHintArgGlobsAloneIsAccepted(t *testing.T) {
	m, err := Decode(hintManifest(`
[[host_command_hints]]
arg_globs = ["/dev/ttyUSB*"]
narrowed_note = "devices only"
`), fuzzDir)
	if err != nil {
		t.Fatalf("an arg_globs-only advisory must be accepted: %v", err)
	}
	if h := m.HostCommandHints[0]; h.Rewrite != RewriteAdvisory || len(h.Commands) != 0 {
		t.Fatalf("got %+v", h)
	}
}

// TestHostCommandHintDefaultPrecedence pins that an example outranks client_bin when no rewrite is
// declared, and that client_bin outranks narrowed_note.
func TestHostCommandHintDefaultPrecedence(t *testing.T) {
	m, err := Decode(hintManifest(`
client_bin = "tool"
[[host_command_hints]]
commands = ["a"]
example = "yolo-a"
narrowed_note = "n"
`), fuzzDir)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := m.HostCommandHints[0].Rewrite; got != RewriteTemplate {
		t.Fatalf("example + client_bin defaults to %q, want template", got)
	}
}

// TestHostCommandHintKeyIsKnown pins that host_command_hints appears in KnownKeys.
func TestHostCommandHintKeyIsKnown(t *testing.T) {
	for _, k := range KnownKeys() {
		if k == keyHostCommandHints {
			return
		}
	}
	t.Fatalf("KnownKeys() = %v, missing %q", KnownKeys(), keyHostCommandHints)
}
