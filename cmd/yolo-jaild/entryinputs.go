package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// readEntryInputs is the supervisor's InputReader: what the yolo-user-env.sh of the entry snapshot
// named snapshot gives every process, or of the shared file when snapshot is "". It lives here
// because internal/entrypoint, which owns the file's grammar, imports the supervisor.
//
// Only that one file is read. The snapshot's per-agent files hold the credentials scoped to an
// agent, which a daemon must not be started with.
func readEntryInputs(home, snapshot string) (supervisor.Inputs, error) {
	path := filepath.Join(home, ".config", "yolo-user-env.sh")
	if snapshot != "" {
		if !entrypoint.ValidSessionID(snapshot) {
			return supervisor.Inputs{}, errors.New("the snapshot name is not a session id")
		}
		path = filepath.Join(home, entrypoint.SessionSnapshotDirRel(snapshot), "yolo-user-env.sh")
	}
	data, err := readRegularFile(path)
	if err != nil {
		return supervisor.Inputs{}, fmt.Errorf("cannot read the entry's environment: %w", err)
	}
	exports, ok := entrypoint.ParseEntryChannel(data)
	if !ok {
		return supervisor.Inputs{}, fmt.Errorf("%s holds no complete entry channel", path)
	}
	in := supervisor.Inputs{Exports: exports, Defaults: map[string]string{},
		Tokens: entrypoint.ParseScopedCallerTokens(data)}
	if in.Tokens == nil {
		in.Tokens = map[string]string{}
	}
	for k, v := range exports {
		if paths.IsServiceCallerTokenEnv(k) && svcendpoint.IsToken(v) {
			in.Tokens[k] = v
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, def, ok := entrypoint.ParseExportLine(line); ok && def {
			in.Defaults[k] = v
		}
	}
	return in, nil
}

// readRegularFile reads path when it is a regular file and not a link. Opened non-blocking, so a
// FIFO there is refused rather than waited on.
func readRegularFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return io.ReadAll(f)
}
