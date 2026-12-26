package config

import (
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// unsharedTempEntries lists TMPDIR entries a resolve may leave behind,
// excluding the documented shared embedded-pack cache that go test
// binaries outside cmd/go's $WORK use (packload.TestSharedCachePrefix).
func unsharedTempEntries(tmp string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return nil, err
	}
	var out []os.DirEntry
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), packload.TestSharedCachePrefix) {
			out = append(out, e)
		}
	}
	return out, nil
}
