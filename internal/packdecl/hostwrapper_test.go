package packdecl

import (
	"strings"
	"testing"
)

func TestHostWrapperDecodesAndProjectsOntoInstall(t *testing.T) {
	jsonManifest := `{
		"name": "flapboard",
		"contributes": [
			{"kind": "program", "bin": "flapboard", "via": "npm", "package": "flapboard", "host_wrapper": false},
			{"kind": "program", "bin": "helper", "via": "npm", "package": "helper", "host_wrapper": true},
			{"kind": "program", "bin": "defaulted", "via": "npm", "package": "defaulted"}
		]
	}`
	m, probs := Decode([]byte(jsonManifest))
	if len(probs) != 0 {
		t.Fatalf("Decode(pack.json) problems: %v", probs)
	}
	installs := m.InstallContributions()
	if len(installs) != 3 {
		t.Fatalf("len(InstallContributions) = %d, want 3", len(installs))
	}
	if installs[0].HostWrapperDefault() {
		t.Errorf("flapboard HostWrapperDefault() = true, want false")
	}
	if !installs[1].HostWrapperDefault() {
		t.Errorf("helper HostWrapperDefault() = false, want true")
	}
	if !installs[2].HostWrapperDefault() {
		t.Errorf("defaulted HostWrapperDefault() = false, want true")
	}
	// Mutating projected pointer does not affect manifest source.
	*installs[0].HostWrapper = true
	if m.InstallContributions()[0].HostWrapperDefault() {
		t.Errorf("mutating Install.HostWrapper affected manifest source")
	}

	tomlManifest := `
name = "flapboard"

[[program]]
bin = "flapboard"
via = "npm"
package = "flapboard"
host_wrapper = false
`
	mt, probs := DecodeTOML([]byte(tomlManifest))
	if len(probs) != 0 {
		t.Fatalf("Decode(pack.toml) problems: %v", probs)
	}
	ti := mt.InstallContributions()
	if len(ti) != 1 || ti[0].HostWrapperDefault() {
		t.Fatalf("TOML InstallContributions = %+v, want HostWrapperDefault=false", ti)
	}
}

func TestHostWrapperRefusedOnNonProgramContribution(t *testing.T) {
	_, probs := Decode([]byte(`{
		"name": "bad",
		"contributes": [
			{"kind": "env", "vars": {"FOO": "bar"}, "host_wrapper": false}
		]
	}`))
	if len(probs) == 0 || !strings.Contains(strings.Join(probs, "\n"), `does not take "host_wrapper"`) {
		t.Fatalf("expected refusal for host_wrapper on kind=env, got: %v", probs)
	}
}
