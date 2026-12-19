package cli

import (
	"os"
	"strings"
)

// packTreeBootID is the host's boot identity, which a pack-tree failure record carries so that a
// record from before a reboot is never honored after it (BG-D13): trimmed
// /proc/sys/kernel/random/boot_id on Linux, "" when it cannot be read (the readers then fall back to
// their timestamp checks). A variable so a test injects it.
var packTreeBootID = func() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
