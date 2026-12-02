package packdecl

import (
	"strings"
	"testing"
)

func TestDirectoryKindDecodesJSONAndTOML(t *testing.T) {
	jsonSrc := `{
		"name": "sample",
		"contributes": [
			{
				"kind": "directory",
				"at": ".sample",
				"measured_against": "sample 1.0",
				"entries": {
					"agent/": {"relocated_by": ["SAMPLE_DIR"]},
					"agent/settings.json": "yours",
					"agent/auth.json": {"class": "state", "credential": true},
					"agent/npm/": "cache",
					"agent/*.lock/": {"class": "state", "transient": true},
					"agent/AGENTS.override.md": {"class": "yours", "shadows": "agent/AGENTS.md"},
					"agent/extensions/": {"executes": true},
					"agent/legacy/": {"class": "yours", "note": "legacy — sample migrates it"}
				}
			},
			{
				"kind": "directory",
				"at": ".sample-shared-credentials/",
				"class": "state",
				"credential": true,
				"jail_only": true,
				"note": "shared credential store"
			}
		]
	}`
	tomlSrc := `
name = "sample"

[[directory]]
at = ".sample"
measured_against = "sample 1.0"
[directory.entries]
"agent/" = { relocated_by = ["SAMPLE_DIR"] }
"agent/settings.json" = "yours"
"agent/auth.json" = { class = "state", credential = true }
"agent/npm/" = "cache"
"agent/*.lock/" = { class = "state", transient = true }
"agent/AGENTS.override.md" = { class = "yours", shadows = "agent/AGENTS.md" }
"agent/extensions/" = { executes = true }
"agent/legacy/" = { class = "yours", note = "legacy — sample migrates it" }

[[directory]]
at = ".sample-shared-credentials/"
class = "state"
credential = true
jail_only = true
note = "shared credential store"
`
	for _, tc := range []struct {
		name string
		fn   func() (*Manifest, []string)
	}{
		{"json", func() (*Manifest, []string) { return Decode([]byte(jsonSrc)) }},
		{"toml", func() (*Manifest, []string) { return DecodeTOML([]byte(tomlSrc)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, problems := tc.fn()
			if len(problems) > 0 {
				t.Fatalf("unexpected problems: %v", problems)
			}
			dirs := m.DirectoryContributions()
			if len(dirs) != 2 {
				t.Fatalf("got %d directory contributions, want 2", len(dirs))
			}
			if dirs[0].At != ".sample" || dirs[0].MeasuredAgainst != "sample 1.0" {
				t.Errorf("dirs[0] header = %+v", dirs[0])
			}
			if got := dirs[0].DirectoryEntries["agent/settings.json"]; got.Class != DirectoryClassYours {
				t.Errorf("settings.json = %+v, want yours", got)
			}
			if got := dirs[0].DirectoryEntries["agent/auth.json"]; got.Class != DirectoryClassState || !got.Credential {
				t.Errorf("auth.json = %+v, want state+credential", got)
			}
			if got := dirs[0].DirectoryEntries["agent/extensions/"]; !got.Executes || got.Class != "" {
				t.Errorf("extensions/ = %+v, want executes walked-strict", got)
			}
			if !dirs[1].JailOnly || dirs[1].DirectoryClass != DirectoryClassState || !dirs[1].DirectoryCredential {
				t.Errorf("dirs[1] = %+v, want jail_only state+credential", dirs[1])
			}
		})
	}
}

func TestDirectoryKindRefusesDerivedClassesAndBadRoots(t *testing.T) {
	cases := []struct {
		name    string
		json    string
		wantSub string
	}{
		{
			name:    "composed refused as derived",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"a.json":"composed"}}]}`,
			wantSub: "derived status",
		},
		{
			name:    "laid refused as derived",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"a.json":"laid"}}]}`,
			wantSub: "derived status",
		},
		{
			name:    "retired refused as derived",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"a.json":"retired"}}]}`,
			wantSub: "derived status",
		},
		{
			name:    "unknown class refused",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"a.json":"bogus"}}]}`,
			wantSub: "unknown directory class",
		},
		{
			name:    "home root refused",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".","entries":{"a.json":"yours"}}]}`,
			wantSub: "may not be a directory root",
		},
		{
			name:    "core .config whole refused",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".config","entries":{"a.json":"yours"}}]}`,
			wantSub: "may not be a directory root",
		},
		{
			name:    "escaping entry refused",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"../escape":"yours"}}]}`,
			wantSub: "invalid path segment",
		},
		{
			name:    "double star glob refused",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"**/*.json":"yours"}}]}`,
			wantSub: "multi-segment glob",
		},
		{
			name:    "both at and adds_to refused",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","adds_to":".q","entries":{"a.json":"yours"}}]}`,
			wantSub: "not both",
		},
		{
			name:    "unknown entry field refused on strict decode",
			json:    `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"a.json":{"class":"yours","future_flag":true}}}]}`,
			wantSub: `unknown field "future_flag"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Decode([]byte(tc.json))
			joined := strings.Join(problems, "\n")
			if !strings.Contains(joined, tc.wantSub) {
				t.Errorf("problems = %v, want substring %q", problems, tc.wantSub)
			}
		})
	}

	// Subdirectory of .config IS allowed (opencode's case).
	_, problems := Decode([]byte(`{"name":"opencode","contributes":[{"kind":"directory","at":".config/opencode","entries":{"opencode.json":"yours"}}]}`))
	if len(problems) > 0 {
		t.Errorf(".config/opencode should be allowed, got problems: %v", problems)
	}
}

func TestDirectoryKindRefusesSamePackDeclaredTwiceCredential(t *testing.T) {
	// Same pack has shared_credentials on .pi/agent/auth.json AND credential: true on agent/auth.json.
	src := `{
		"name": "pi",
		"contributes": [
			{"kind": "state", "at": ".pi-shared-credentials", "scope": "machine", "because": "shared creds"},
			{"kind": "hook", "hook": "shared_credentials", "from": ".pi/agent/auth.json", "at": ".pi-shared-credentials"},
			{"kind": "directory", "at": ".pi", "entries": {
				"agent/auth.json": {"class": "state", "credential": true}
			}}
		]
	}`
	_, problems := Decode([]byte(src))
	joined := strings.Join(problems, "\n")
	if !strings.Contains(joined, "declared twice") {
		t.Fatalf("expected declared-twice refusal for same-pack credential mark, got: %v", problems)
	}

	// Without credential: true (relying on derivation), it loads clean.
	cleanSrc := strings.Replace(src, `{"class": "state", "credential": true}`, `"state"`, 1)
	_, problems = Decode([]byte(cleanSrc))
	if len(problems) > 0 {
		t.Fatalf("expected clean load when credential is derived, got: %v", problems)
	}
}

func TestDirectoryKindTolerantDecodeSkipsUnknownEntryField(t *testing.T) {
	src := `{"name":"p","contributes":[{"kind":"directory","at":".p","entries":{"a.json":{"class":"yours","future_flag":true}}}]}`
	m, problems, skipped := DecodeTolerant([]byte(src))
	if len(problems) > 0 {
		t.Fatalf("DecodeTolerant should not fail on unknown entry field, got problems: %v", problems)
	}
	if len(skipped) == 0 || !strings.Contains(strings.Join(skipped, "\n"), "future_flag") {
		t.Fatalf("DecodeTolerant should report skipped unknown entry field, got skipped: %v", skipped)
	}
	dirs := m.DirectoryContributions()
	if len(dirs) != 1 || dirs[0].DirectoryEntries["a.json"].Class != DirectoryClassYours {
		t.Fatalf("kept directory entry lost class: %+v", dirs)
	}
}
