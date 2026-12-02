package ghbroker

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// Call-site pin: context-bound requests are refused by legacy revalidation, and an
// unbound scoped role is refused by ValidateOperationBinding. Deleting either guard
// in Authority.Revalidate fails this.
func TestRevalidateRefusesScopedAndContextRequests(t *testing.T) {
	a, base := authorityFixture(t)
	for _, tc := range []struct {
		name   string
		mutate func(*brokerstore.Request)
		want   string
	}{
		{"context name", func(q *brokerstore.Request) { q.ContextName = "other" }, "scoped operation approval is not active"},
		{"context digest", func(q *brokerstore.Request) { q.ContextDigest = strings.Repeat("ab", 32) }, "scoped operation approval is not active"},
		{"scoped role", func(q *brokerstore.Request) {
			q.CallWrites = []brokerstore.CallWrite{{Cell: "c", Role: brokerstore.RoleWithheldWrite}}
		}, "operation has no valid cell or bounded resource chain"},
	} {
		q := base
		tc.mutate(&q)
		if _, err := a.Revalidate(q); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err=%v, want %q", tc.name, err, tc.want)
		}
	}
}
