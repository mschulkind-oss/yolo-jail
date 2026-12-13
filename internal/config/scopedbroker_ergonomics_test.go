package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
)

func TestScopedBrokerMultiResourceScopeAndDefaultContextRouting(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userTOML := `packs = ["aws"]

[contexts.work]
source = "aws"
profile = "work-profile"

[contexts.special]
source = "aws"
profile = "special-profile"

[allow.aws]
always = ["read"]
context = "work"

[scopes.special]
source = "aws"
resources = ["s3://alpha/", "s3://beta/"]
context = "special"
allow.always = ["read"]
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(userTOML), 0o644); err != nil {
		t.Fatal(err)
	}

	routing, err := CurrentBrokerRouting("aws")
	if err != nil {
		t.Fatalf("CurrentBrokerRouting: %v", err)
	}
	op := func(ids ...string) brokerpolicy.Operation {
		chain := make([]brokerpolicy.Resource, len(ids))
		for i, id := range ids {
			chain[i] = brokerpolicy.Resource{Type: "object", ID: id}
		}
		return brokerpolicy.Operation{Source: "aws", Kind: brokerpolicy.Read, Cell: "get_objects", Chain: chain}
	}

	if route, ok := routing.Policy.RouteFor(op("s3://alpha/x", "s3://alpha/")); !ok || route.Context != "special" || route.Scope != "s3://alpha/" {
		t.Fatalf("alpha route = %+v %v, want special", route, ok)
	}
	if route, ok := routing.Policy.RouteFor(op("s3://beta/y", "s3://beta/")); !ok || route.Context != "special" || route.Scope != "s3://beta/" {
		t.Fatalf("beta route = %+v %v, want special", route, ok)
	}
	if route, ok := routing.Policy.RouteFor(op("s3://gamma/z", "s3://gamma/")); !ok || route.Context != "work" || route.Scope != "" {
		t.Fatalf("gamma default route = %+v %v, want work default", route, ok)
	}
}

func TestScopedBrokerMultiResourceValidationRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		user string
		want string
	}{
		{
			name: "both resource and resources",
			user: `packs = ["aws"]
[scopes.a]
source = "aws"
resource = "s3://one/"
resources = ["s3://two/"]
`,
			want: "set either resource or resources, not both",
		},
		{
			name: "empty resources list",
			user: `packs = ["aws"]
[scopes.a]
source = "aws"
resources = []
`,
			want: "expected at least one resource",
		},
		{
			name: "duplicate inside resources",
			user: `packs = ["aws"]
[scopes.a]
source = "aws"
resources = ["s3://one/", "s3://one/"]
`,
			want: "name the same source/resource",
		},
		{
			name: "unroutable anchor in resources",
			user: `packs = ["aws"]
[contexts.work]
source = "aws"
profile = "work"
[scopes.a]
source = "aws"
resources = ["s3://one/", "ce://host-login"]
context = "work"
`,
			want: "route_anchors",
		},
		{
			name: "allow default context missing",
			user: `packs = ["aws"]
[allow.aws]
always = ["read"]
context = "missing"
`,
			want: "missing matching declared context",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			cfgDir := filepath.Join(home, ".config", "yolo-jail")
			if err := os.MkdirAll(cfgDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(tc.user), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := CurrentBrokerRouting("aws"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}
