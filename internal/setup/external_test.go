package setup_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestAnExternalSetupDecodesWithItsProvider(t *testing.T) {
	s, err := setup.Decode("sv", map[string]string{"confinement": "external", "provider": "sandvault"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Confinement != setup.ConfinementExternal || s.Provider != "sandvault" || s.ProviderBin != "" || s.RunAs != setup.RunAsSelf {
		t.Fatalf("decoded %+v", s)
	}
	if s.Kind() != setup.KindGuest || s.Backend() != "macos-user" {
		t.Fatalf("kind %v backend %q, want guest and macos-user (SI-D5)", s.Kind(), s.Backend())
	}
	if got := s.ProviderBinary(); got != "sv2" {
		t.Fatalf("ProviderBinary() = %q, want the provider's default sv2", got)
	}
	s, err = setup.Decode("sv", map[string]string{"confinement": "external", "provider": "sandvault", "provider_bin": "/opt/sv/bin/sv2"})
	if err != nil || s.ProviderBinary() != "/opt/sv/bin/sv2" {
		t.Fatalf("provider_bin: %+v, %v", s, err)
	}
}

func TestExternalDecodeRefusals(t *testing.T) {
	for _, c := range []struct {
		fields map[string]string
		want   []string
	}{
		{map[string]string{"confinement": "external"}, []string{
			"setups.sv: confinement = \"external\" needs a provider. Set one:\n    yolo config set setups.sv.provider sandvault --user",
		}},
		{map[string]string{"confinement": "external", "provider": "firejail"}, []string{
			`setups.sv: provider = "firejail" is not a provider. The values: sandvault.`,
			"yolo config set setups.sv.provider sandvault --user",
		}},
		{map[string]string{"confinement": "seatbelt", "provider": "sandvault"}, []string{
			"setups.sv: `provider` applies only to confinement = \"external\". Remove it:\n    yolo config unset setups.sv.provider --user",
		}},
		{map[string]string{"confinement": "podman", "provider_bin": "/opt/sv/bin/sv2"}, []string{
			"setups.sv: `provider_bin` applies only to confinement = \"external\". Remove it:\n    yolo config unset setups.sv.provider_bin --user",
		}},
		{map[string]string{"confinement": "external", "provider": "sandvault", "provider_bin": "bin/sv2"}, []string{
			`setups.sv: provider_bin = "bin/sv2" is neither an absolute path nor a bare command name.`,
			"yolo config set setups.sv.provider_bin sv2 --user",
		}},
	} {
		_, err := setup.Decode("sv", c.fields)
		if err == nil {
			t.Errorf("Decode(%v) accepted", c.fields)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("Decode(%v):\n%s\nwants %q", c.fields, err, w)
			}
		}
	}
}

func TestAnExternalSetupIsBuildableNowhereYet(t *testing.T) {
	sv := setup.Setup{Name: "sv", Confinement: setup.ConfinementExternal, Provider: "sandvault", RunAs: setup.RunAsSelf}
	all := func(string) bool { return true }

	if err := setup.Buildable(sv, "linux", all); err == nil || !strings.Contains(err.Error(), "uses SandVault, which only macOS has") {
		t.Errorf("linux: %v", err)
	}

	var missing *setup.MissingTechnologyError
	err := setup.Buildable(sv, "darwin", func(bin string) bool { return bin != "sv2" })
	if !errors.As(err, &missing) || missing.Binary != "sv2" || missing.Technology != "SandVault" ||
		missing.Install != "https://github.com/webcoyote/sandvault" {
		t.Errorf("missing sv2: %#v", err)
	}

	acct := sv
	acct.RunAs = setup.RunAsYoloAccount
	if err := setup.Buildable(acct, "darwin", all); err == nil ||
		!strings.Contains(err.Error(), "setups.sv: SandVault runs the agent under its own account. Run it as you:\n    yolo config set setups.sv.run_as self --user") {
		t.Errorf("yolo-account: %v", err)
	}

	// Until S1.4 substitutes the provider's wall, a defined external setup never launches.
	// S1.4 deletes this case with the branch it pins.
	if err := setup.Buildable(sv, "darwin", all); err == nil ||
		!strings.Contains(err.Error(), "setup \"sv\" is not built yet") ||
		!strings.Contains(err.Error(), "yolo --setup seatbelt-self -- claude") {
		t.Errorf("not built yet: %v", err)
	}
}

func TestAnExternalSetupSharesTheMacsNetwork(t *testing.T) {
	sv := setup.Setup{Name: "sv", Confinement: setup.ConfinementExternal, Provider: "sandvault", RunAs: setup.RunAsSelf}
	if got, want := setup.Describe(sv), "SandVault (external provider), as its own account; shares the Mac's network"; got != want {
		t.Errorf("Describe = %q, want %q", got, want)
	}
	if p := setup.NetworkModeProblem(sv, "bridge", setup.Here{GOOS: "darwin"}); !strings.Contains(p, "setup sv always shares the Mac's network") {
		t.Errorf("bridge: %q", p)
	}
	if p := setup.NetworkModeProblem(sv, "host", setup.Here{GOOS: "darwin"}); p != "" {
		t.Errorf("host is the network it has: %q", p)
	}
}
