package main

import (
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// Helpers with no production caller, kept for tests only.

// endpointEnv is the variable the run pipeline emits for the macos-log loophole: a PATH to
// the endpoint file. Its absence means the bridge is off in this jail.
const endpointEnv = paths.MacosLogEndpointEnv
