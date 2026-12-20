package run

import (
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// retryInvocation is display-only: never execute the host command in the jail.
// Internal launches have no typed invocation and fall back to the ordinary launcher.
func (o *Options) retryInvocation() string {
	if o.Invocation == nil {
		return "yolo"
	}
	return shquote.Join(append([]string{filepath.Base(os.Args[0])}, o.Invocation...))
}

func (o *Options) retryHatches(hatches []patchrecovery.Hatch) []patchrecovery.Hatch {
	out := append([]patchrecovery.Hatch(nil), hatches...)
	for i := range out {
		out[i].Command = o.retryInvocation()
	}
	return out
}
