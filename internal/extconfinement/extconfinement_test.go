package extconfinement_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/extconfinement"
)

var full = extconfinement.Capabilities{
	FilesystemConfinement: true, CredentialOmission: true,
	ReadOnlyPaths: true, CustomHome: true, CustomEnv: true, LoopbackPorts: true,
}

var everything = extconfinement.Request{Autonomy: true, ReadOnlyPaths: true, CustomHome: true, CustomEnv: true, LoopbackPorts: true}

func TestAFullProviderGrantsEverything(t *testing.T) {
	if err := extconfinement.ValidateGrants("sandvault", full, everything); err != nil {
		t.Fatal(err)
	}
}

func TestEachMissingCapabilityRefusesByName(t *testing.T) {
	for _, c := range []struct {
		drop func(*extconfinement.Capabilities)
		want string
	}{
		{func(c *extconfinement.Capabilities) { c.FilesystemConfinement = false }, "filesystem confinement"},
		{func(c *extconfinement.Capabilities) { c.CredentialOmission = false }, "credential omission"},
		{func(c *extconfinement.Capabilities) { c.ReadOnlyPaths = false }, "read-only paths"},
		{func(c *extconfinement.Capabilities) { c.CustomHome = false }, "a custom HOME"},
		{func(c *extconfinement.Capabilities) { c.CustomEnv = false }, "custom environment"},
		{func(c *extconfinement.Capabilities) { c.LoopbackPorts = false }, "loopback ports"},
	} {
		caps := full
		c.drop(&caps)
		err := extconfinement.ValidateGrants("sandvault", caps, everything)
		var r *extconfinement.Refusal
		if !errors.As(err, &r) || !reflect.DeepEqual(r.Missing, []string{c.want}) {
			t.Errorf("without %s: %#v", c.want, err)
			continue
		}
		msg := err.Error()
		for _, w := range []string{`setup provider "sandvault" cannot guarantee ` + c.want, "yolo --setup seatbelt-self -- claude"} {
			if !strings.Contains(msg, w) {
				t.Errorf("without %s: %q wants %q", c.want, msg, w)
			}
		}
	}
}

// An unrequested grant is never a refusal: a launch with no mounts does not need ReadOnlyPaths.
func TestOnlyRequestedGrantsAreChecked(t *testing.T) {
	if err := extconfinement.ValidateGrants("p", extconfinement.Capabilities{FilesystemConfinement: true, CredentialOmission: true},
		extconfinement.Request{Autonomy: true}); err != nil {
		t.Fatal(err)
	}
	if err := extconfinement.ValidateGrants("p", extconfinement.Capabilities{}, extconfinement.Request{}); err != nil {
		t.Fatal(err)
	}
}

// Autonomy needs both walls; one is not enough, and both are named.
func TestAutonomyNeedsBothDeclarations(t *testing.T) {
	err := extconfinement.ValidateGrants("p", extconfinement.Capabilities{}, extconfinement.Request{Autonomy: true})
	var r *extconfinement.Refusal
	if !errors.As(err, &r) || !reflect.DeepEqual(r.Missing, []string{"filesystem confinement", "credential omission"}) {
		t.Fatalf("%#v", err)
	}
}

func TestTheMockIsAProvider(t *testing.T) {
	var p extconfinement.Provider = &extconfinement.Mock{
		ProviderName: "mock", Caps: full, Acct: extconfinement.Account{User: "sandbox", Home: "/Users/sandbox"},
		Prefix: []string{"mock-wall", "--"},
	}
	spec := extconfinement.ExecSpec{Workspace: "/w", Argv: []string{"claude"}}
	if got := p.WallPrefix(spec); !reflect.DeepEqual(got, []string{"mock-wall", "--"}) {
		t.Fatalf("prefix %v", got)
	}
	if m := p.(*extconfinement.Mock); len(m.Calls) != 1 || !reflect.DeepEqual(m.Calls[0], spec) {
		t.Fatalf("the mock records each exec it wrapped: %+v", m.Calls)
	}
}
