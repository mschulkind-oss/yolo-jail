package run

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestNormalizeNarrativeHandlesLeasedEmbeddedPackLocations(t *testing.T) {
	for _, tc := range []struct {
		name, path, want string
	}{
		{"installed", "/host/state/embedded-packs/abc12345/claude/skills/yolo", "<embedded-packs>/claude/skills/yolo"},
		{"standalone test binary", "/durable/census/private/" + packload.TestSharedCachePrefix + "1234/abc12345/claude/skills/yolo", "<embedded-packs>/claude/skills/yolo"},
		{"ordinary pack path", "/host/user-packs/abc12345/claude/skills/yolo", "/host/user-packs/abc12345/claude/skills/yolo"},
		{"not a leased cache", "/host/" + packload.TestSharedCachePrefix + "user/abc12345/claude/skills/yolo", "/host/" + packload.TestSharedCachePrefix + "user/abc12345/claude/skills/yolo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := "validate " + tc.path + " lists what it calls\n"
			want := "validate " + tc.want + " lists what it calls\n"
			if got := normalizeNarrative(input, nil); got != want {
				t.Fatalf("normalized narrative = %q, want %q", got, want)
			}
		})
	}
}
