package macosuser

import (
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// Helpers with no production caller, kept for tests only.

// maxBootPerfSteps caps how many steps one bootstrap's file may add to the host perf log. The file
// is the sandbox account's writing, so the host reads it as untrusted (perf.StepsFromMarks): bounded,
// every name reduced to [a-z0-9_], and a line that does not parse dropped.
const maxBootPerfSteps = perf.MaxForeignSteps
