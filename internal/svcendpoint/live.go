package svcendpoint

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// liveBrokersDir is paths.JailLiveBrokersDir; a variable only so a test can stand one up.
var liveBrokersDir = paths.JailLiveBrokersDir

// LiveEndpointPath is where a broker activated after the jail started has its endpoint file, as the
// jail names it. name is a loophole name, never a path.
func LiveEndpointPath(name string) string {
	return filepath.Join(liveBrokersDir, name+paths.ServiceEndpointExt)
}

// ResolveEndpoint is the endpoint file a client of the named host service dials: the one its jail's
// background yolo process published live when that is a regular file, else launch, the path the
// launch froze into the environment ("" when the launch started no such service). The live
// directory is a read-only bind the jail cannot write, so a file there is the host's word. Asked at
// every call, because a broker can be activated or deactivated while the client's shell runs.
func ResolveEndpoint(name, launch string) string {
	if name == "" || strings.ContainsAny(name, "/\\") {
		return launch
	}
	live := LiveEndpointPath(name)
	// Lstat: a symlink is not a published endpoint.
	if st, err := os.Lstat(live); err == nil && st.Mode().IsRegular() {
		return live
	}
	return launch
}

// CertSHA256 is the fingerprint a live-broker reply carries: the lower-case hex SHA-256 of the
// certificate the endpoint file pins.
func (e Endpoint) CertSHA256() string {
	sum := sha256.Sum256(e.CertDER)
	return hex.EncodeToString(sum[:])
}
