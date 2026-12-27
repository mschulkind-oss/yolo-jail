package cli

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
)

// OQ-SB1 / SB-D2: the size guidance the [stores] refusals and config-ref print is
// `yolo config set stores.<key> '"10 GiB"' --user`. The shell strips the outer single
// quotes, so the program receives the double-quoted TOML string as one argument. This
// test runs that argv through the edit verb for both keys and checks the value is written
// and loads, plus the integer byte form of each key.
func TestConfigSetAcceptsDocumentedStoresSizes(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"floor quoted size", []string{"set", "stores.headroom_floor", `"10 GiB"`, "--user"}, `headroom_floor = "10 GiB"`},
		{"floor integer bytes", []string{"set", "stores.headroom_floor", "1073741824", "--user"}, "headroom_floor = 1073741824"},
		{"budget quoted size", []string{"set", "stores.budgets.uv", `"5 GiB"`, "--user"}, `uv = "5 GiB"`},
		{"budget integer bytes", []string{"set", "stores.budgets.uv", "5368709120", "--user"}, "uv = 5368709120"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user, _ := genericFixture(t, "# keep user\n", configdoc.TOML, "# keep project\n")
			rc, out, errs := runConfigVerb(t, tc.args...)
			if rc != 0 {
				t.Fatalf("yolo config %s: rc=%d stdout=%q stderr=%q", strings.Join(tc.args, " "), rc, out, errs)
			}
			got := assertValidFile(t, user.Path, configdoc.TOML, "# keep user", "")
			if !strings.Contains(got, tc.want) {
				t.Fatalf("user config lacks %q:\n%s", tc.want, got)
			}
			if _, err := config.LoadStoresConfig(); err != nil {
				t.Fatalf("written [stores] does not load: %v\n%s", err, got)
			}
		})
	}
}
