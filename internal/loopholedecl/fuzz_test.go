package loopholedecl

import (
	"fmt"
	"path"
	"strings"
	"testing"
)

const fuzzDir = "/fuzz/modules/x"

func fuzzWord(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
		if b.Len() >= 32 {
			break
		}
	}
	return b.String()
}

func hasProblem(problems []string, key string) bool {
	return strings.Contains(strings.Join(problems, "\n"), key)
}

// checkDecoded asserts what the two readers owe whatever bytes they accepted. The four banned
// declarations are refused in two layers: the structural decoders refuse the retired
// `host_daemon.scope = "host"` (the tolerant reader reads it as "jail" and says so in skipped,
// because a jail an older yolo launched booted manifests spelling it), and the pack-shipped
// subset (PackShippedProblems, which every loader of a shipped module applies) refuses
// `publishes: "endpoint"`, `jail_env` and an absolute `requires.file_exists`.
func checkDecoded(t *testing.T, who string, data []byte, m *Manifest) {
	t.Helper()
	if m == nil {
		return
	}
	// Every accepted host_command_hints entry satisfies HCH-D3's shape, whatever the input (hostcommandhint.go).
	for i, h := range m.HostCommandHints {
		if len(h.Commands) == 0 && len(h.ArgGlobs) == 0 {
			t.Fatalf("%s accepted host_command_hints[%d] with no commands or arg_globs: %q", who, i, data)
		}
		for _, g := range h.ArgGlobs {
			if _, err := path.Match(g, ""); err != nil {
				t.Fatalf("%s accepted host_command_hints[%d].arg_globs %q, which path.Match refuses: %q", who, i, g, data)
			}
		}
		switch h.Rewrite {
		case RewriteReplaceBin, RewriteKeepArgv, RewriteTemplate, RewriteAdvisory:
		default:
			t.Fatalf("%s accepted host_command_hints[%d] with rewrite %q: %q", who, i, h.Rewrite, data)
		}
		for _, list := range [][]string{h.Commands, h.Subcommands, h.ArgGlobs} {
			for _, s := range list {
				if strings.TrimSpace(s) == "" {
					t.Fatalf("%s accepted host_command_hints[%d] with a blank list entry: %q", who, i, data)
				}
			}
		}
		if h.Rewrite == RewriteReplaceBin && m.ClientBin == "" {
			t.Fatalf("%s accepted replace_bin host_command_hints[%d] without client_bin: %q", who, i, data)
		}
		if h.Rewrite == RewriteKeepArgv && m.ClientBin == "" && m.CallBroker == nil && m.Brokered == nil {
			t.Fatalf("%s accepted keep_argv host_command_hints[%d] with no executable path: %q", who, i, data)
		}
		if h.Rewrite == RewriteAdvisory && h.NarrowedNote == "" {
			t.Fatalf("%s accepted advisory host_command_hints[%d] without narrowed_note: %q", who, i, data)
		}
		if h.Rewrite == RewriteAdvisory && h.Example != "" {
			t.Fatalf("%s accepted an advisory host_command_hints[%d] carrying an example: %q", who, i, data)
		}
		if h.Rewrite == RewriteTemplate && h.Example == "" {
			t.Fatalf("%s accepted a template host_command_hints[%d] with no example: %q", who, i, data)
		}
	}
	problems := m.PackShippedProblems(fuzzDir + "/loophole.toml")
	if m.JailEnv != nil && m.JailEnv.Len() > 0 && !hasProblem(problems, "jail_env") {
		t.Fatalf("%s accepted jail_env and the pack-shipped subset did not refuse it: %q", who, data)
	}
	if m.HostDaemon != nil {
		if m.HostDaemon.Scope == RetiredScopeHost {
			t.Fatalf("%s kept host_daemon.scope = %q: %q", who, m.HostDaemon.Scope, data)
		}
		if m.HostDaemon.Publishes != PublishesSocket && !hasProblem(problems, "host_daemon.publishes") {
			t.Fatalf("%s accepted publishes %q and the pack-shipped subset did not refuse it: %q",
				who, m.HostDaemon.Publishes, data)
		}
	}
	if m.Requires.FileExistsSet && strings.HasPrefix(m.Requires.FileExists, "/") &&
		!hasProblem(problems, "requires.file_exists") {
		t.Fatalf("%s accepted absolute requires.file_exists %q and the pack-shipped subset did not refuse it",
			who, m.Requires.FileExists)
	}
	if m.HTTPProxy != nil {
		if m.HostDaemon != nil || m.CallBroker != nil || m.Brokered != nil {
			t.Fatalf("%s accepted http_proxy alongside host_daemon/call_broker/brokered", who)
		}
		if m.Transport != TransportLoopbackTLS {
			t.Fatalf("%s accepted http_proxy with transport %q", who, m.Transport)
		}
		if env := m.HTTPProxy.ClientEnv; env != nil {
			if !m.HTTPProxy.CallerToken || m.HTTPProxy.Listen == "" || len(m.Grants) == 0 || env.URL == env.Token || !ValidHTTPProxyEnvName(env.URL) || !ValidHTTPProxyEnvName(env.Token) {
				t.Fatalf("%s accepted invalid client_env", who)
			}
		}
		for _, h := range m.HTTPProxy.InjectHeaders {
			if strings.EqualFold(h.Name, "authorization") {
				t.Fatalf("%s accepted http_proxy.inject_headers with Authorization", who)
			}
		}
		if err := validateHTTPProxySettings(fuzzDir+"/loophole.toml", m.HTTPProxy, m.Settings); err != nil {
			t.Fatalf("%s accepted http_proxy with invalid settings: %v", who, err)
		}
	}
}

// FuzzLoopholeDecl feeds arbitrary bytes, and manifests injected with each banned declaration,
// to Decode and DecodeTolerant. See checkDecoded for the invariants.
func FuzzLoopholeDecl(f *testing.F) {
	f.Add([]byte(`{"name":"x","description":"d"}`), "", uint8(0))
	f.Add([]byte(`{"name":"x","description":"d","jail_env":{"A":"b"}}`), "a", uint8(0))
	f.Add([]byte(`{"name":"x","description":"d","requires":{"file_exists":"/etc/passwd"}}`), "etc", uint8(1))
	f.Add([]byte(`{"name":"x","description":"d","host_daemon":{"cmd":["a"],"publishes":"endpoint"}}`), "a", uint8(2))
	f.Add([]byte(`{"name":"x","description":"d","host_daemon":{"cmd":["a"],"scope":"host"}}`), "a", uint8(3))
	f.Add([]byte("name = \"x\"\ndescription = \"d\"\n[jail_env]\nA = \"b\"\n"), "a", uint8(0))
	f.Add([]byte("name = \"x\"\n[settings.url]\ntype = \"string\"\nscope = \"user\"\n[settings.token_file]\ntype = \"string\"\nscope = \"user\"\n[http_proxy]\nlisten = \"127.0.0.1:8311\"\ncaller_token = true\nstrip_headers = [\"X-Actor\"]\n[http_proxy.inject_headers]\n\"X-Actor\" = \"{actor}\"\n"), "x", uint8(4))
	f.Add([]byte(clientEnvProxyManifest), "x", uint8(4))
	f.Add([]byte(``), "", uint8(4))
	f.Add([]byte("name = \"x\"\ndescription = \"d\"\nclient_bin = \"journalctl\"\n[[host_command_hints]]\ncommands = [\"journalctl\"]\n"), "", uint8(4))
	f.Add([]byte("name = \"x\"\ndescription = \"d\"\nclient_bin = \"git\"\n[[host_command_hints]]\ncommands = [\"git\"]\nsubcommands = [\"push\"]\nrewrite = \"keep_argv\"\n"), "", uint8(4))
	f.Add([]byte("name = \"x\"\ndescription = \"d\"\n[[host_command_hints]]\ncommands = [\"aws\"]\nrewrite = \"advisory\"\n"), "", uint8(4))
	f.Add([]byte("name = \"x\"\ndescription = \"d\"\n[[host_command_hints]]\ncommands = [\"a\"]\nrewrite = \"keep_argv\"\n"), "", uint8(4))
	f.Add([]byte("name = \"x\"\ndescription = \"d\"\nclient_bin = \"x\"\n[[host_command_hints]]\narg_globs = [\"/dev/tty[\"]\nrewrite = \"replace_bin\"\n"), "", uint8(4))
	f.Fuzz(func(t *testing.T, data []byte, token string, variant uint8) {
		sm, serr := Decode(data, fuzzDir)
		if serr == nil {
			checkDecoded(t, "Decode", data, sm)
		}
		tm, _, terr := DecodeTolerant(data, fuzzDir)
		if terr == nil {
			checkDecoded(t, "DecodeTolerant", data, tm)
		}

		w := fuzzWord(token)
		base := `"name":"x","description":"d"`
		var doc string
		switch variant % 5 {
		case 0: // jail_env
			doc = fmt.Sprintf(`{%s,"jail_env":{"V_%s":"1"}}`, base, w)
		case 1: // absolute file_exists
			doc = fmt.Sprintf(`{%s,"requires":{"file_exists":"/%s"}}`, base, w)
		case 2: // publishes endpoint, spelled out and defaulted
			doc = fmt.Sprintf(`{%s,"host_daemon":{"cmd":[%q],"publishes":"endpoint"}}`, base, "d"+w)
			if len(w)%2 == 1 {
				doc = fmt.Sprintf(`{%s,"host_daemon":{"cmd":[%q]}}`, base, "d"+w)
			}
		case 3: // retired host scope
			doc = fmt.Sprintf(`{%s,"host_daemon":{"cmd":[%q],"scope":"host","publishes":"socket"}}`, base, "d"+w)
		default:
			return
		}
		dm, derr := Decode([]byte(doc), fuzzDir)
		switch variant % 5 {
		case 3:
			if derr == nil {
				t.Fatalf("Decode accepted host_daemon.scope = host: %s", doc)
			}
			tm, skipped, terr := DecodeTolerant([]byte(doc), fuzzDir)
			if terr != nil {
				return
			}
			if tm.HostDaemon == nil || tm.HostDaemon.Scope != ScopeJail || len(skipped) == 0 {
				t.Fatalf("DecodeTolerant must read scope host as jail and say so: %+v skipped=%v", tm.HostDaemon, skipped)
			}
		default:
			if derr != nil {
				return // refused by the structural decoder, which is also a refusal
			}
			if len(dm.PackShippedProblems(fuzzDir+"/loophole.toml")) == 0 {
				t.Fatalf("Decode accepted %s and the pack-shipped subset refused nothing", doc)
			}
			if tm, _, terr := DecodeTolerant([]byte(doc), fuzzDir); terr == nil &&
				len(tm.PackShippedProblems(fuzzDir+"/loophole.toml")) == 0 {
				t.Fatalf("DecodeTolerant accepted %s and the pack-shipped subset refused nothing", doc)
			}
		}
	})
}
