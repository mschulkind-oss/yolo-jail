package entrypoint

import (
	"encoding/json"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

const (
	isolatedHomeSpecSentinel = "__YOLO_ISOLATED_HOME_SPEC__"
	isolatedJailHomeSentinel = "__YOLO_ISOLATED_JAIL_HOME__"
)

// isolatedHomeShellFn exports HOME to a prepared durable bucket when YOLO_AGENT_HOME is set.
// It runs after REAL_BIN is resolved and before exec, so the launcher's existing PATH/REAL_BIN
// resolution works unchanged and direct HOME=<bucket> reuse is preserved via bucket symlinks.
const isolatedHomeShellFn = `if [ -n "${YOLO_AGENT_HOME:-}" ]; then
    _yolo_ih_spec=` + isolatedHomeSpecSentinel + `
    if [ -z "$_yolo_ih_spec" ]; then
        echo "yolo: YOLO_AGENT_HOME is set ($YOLO_AGENT_HOME) but this binary has no [isolated_home] pack declaration; unset YOLO_AGENT_HOME or add [isolated_home] to the pack manifest" >&2
        exit 1
    fi
    _yolo_ih_home=` + isolatedJailHomeSentinel + `
    if [ -z "$_yolo_ih_home" ]; then
        _yolo_ih_home="$HOME"
    fi
    _yolo_ih_bucket=$(YOLO_BYPASS_SHIMS=1 yolo internal agent-home prepare --spec "$_yolo_ih_spec" --bucket "$YOLO_AGENT_HOME" --home "$_yolo_ih_home") || exit 1
    export HOME="$_yolo_ih_bucket"
fi
`

func isolatedHomeSplices(inst *packdecl.Install, jailHome string) []string {
	spec := ""
	if inst != nil && inst.IsolatedHome != nil {
		if raw, err := json.Marshal(inst.IsolatedHome); err == nil {
			spec = string(raw)
		}
	}
	return []string{
		isolatedHomeSpecSentinel, shquote.Quote(spec),
		isolatedJailHomeSentinel, shquote.Quote(jailHome),
	}
}
