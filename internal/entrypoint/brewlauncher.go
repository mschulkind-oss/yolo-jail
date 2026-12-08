package entrypoint

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// brewTapLauncher renders the launcher placed in ~/.yolo/bin/launch/<bin> for a
// `program` declared `via = "brew"` (docs/reference/private-tap-programs.md PT-D5).
//
// The jail never fetches (PT-P4): the host fetched and verified the binary and delivered it
// read-only at `${YOLO_TAP_PROGRAMS_DIR:-/run/yolo/tap-programs}/<bin>`. In install-only mode
// (YOLO_INSTALL_ONLY=1, the bootstrap readiness check), the launcher only verifies that the
// delivered binary exists and is executable.
func brewTapLauncher(inst *packdecl.Install, flags []string) string {
	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\nset -euo pipefail\n")
	fmt.Fprintf(&b, "BIN=%s\n", shquote.Quote(inst.Bin))
	fmt.Fprintf(&b, "FORMULA=%s\n", shquote.Quote(inst.Formula))
	fmt.Fprintf(&b, "DIR=\"${%s:-%s}\"\n", paths.TapProgramDirEnv, paths.TapProgramContainerDir)
	b.WriteString("TARGET=\"$DIR/$BIN\"\n")
	b.WriteString("if [ ! -x \"$TARGET\" ]; then\n")
	b.WriteString("  echo \"yolo: tap program $BIN ($FORMULA) was not delivered into this jail\" >&2\n")
	b.WriteString("  exit 1\n")
	b.WriteString("fi\n")
	b.WriteString("if [ \"${YOLO_INSTALL_ONLY:-0}\" = \"1\" ]; then\n")
	b.WriteString("  exit 0\n")
	b.WriteString("fi\n")
	if len(flags) > 0 {
		fmt.Fprintf(&b, "if [ \"${YOLO_NO_LAUNCH_FLAGS:-0}\" != \"1\" ]; then\n")
		fmt.Fprintf(&b, "  exec \"$TARGET\" %s \"$@\"\n", shquote.Join(flags))
		b.WriteString("fi\n")
	}
	b.WriteString("exec \"$TARGET\" \"$@\"\n")
	return b.String()
}
