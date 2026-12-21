package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// versionHeaderLine is the one line an operational command puts at the top of its human
// output so a pasted log names the yolo that produced it. It is the same `yolo-jail <version>`
// `yolo --version` prints, resolved the same way (reporoot, then version.Get).
func versionHeaderLine() string {
	repoRes, _ := reporoot.Resolve(os.Getenv)
	return "yolo-jail " + version.Get(repoRes.Root)
}

// writeVersionHeader writes versionHeaderLine to w. Callers pass stderr: the header is
// diagnostic, so stdout stays the command's own (--json and pipeable output are unchanged).
func writeVersionHeader(w io.Writer) {
	fmt.Fprintln(w, versionHeaderLine())
}
