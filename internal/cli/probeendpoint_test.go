package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// THE WITNESS is a pinned handshake with the token accepted, against the certificate the keeper
// reported, over a regular file.
func TestTheLiveEndpointProbe(t *testing.T) {
	dir := probeServicesDir(t)
	path := liveProbeEndpoint(t, dir, "svc")
	ep, err := svcendpoint.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	if err := probeLiveEndpoint(path, ep.CertSHA256(), deadline); err != nil {
		t.Fatalf("a healthy endpoint: %v", err)
	}
	if err := probeLiveEndpoint(path, strings.Repeat("0", 64), deadline); err == nil || !strings.Contains(err.Error(), "pins certificate") {
		t.Errorf("another certificate: %v, want a mismatch", err)
	}
	link := filepath.Join(dir, "link.endpoint")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := probeLiveEndpoint(link, ep.CertSHA256(), deadline); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Errorf("a symlink: %v", err)
	}
	bad := ep
	bad.Token = strings.Repeat("0", len(ep.Token))
	wrong := filepath.Join(dir, "wrong.endpoint")
	if err := svcendpoint.Publish(wrong, bad); err != nil {
		t.Fatal(err)
	}
	if err := probeLiveEndpoint(wrong, ep.CertSHA256(), deadline); err == nil {
		t.Error("a wrong token was accepted")
	}
}

// The verb answers through `yolo internal`, refuses misuse, and a deadline already passed still makes
// one attempt and reports why it failed.
func TestProbeEndpointVerb(t *testing.T) {
	for _, args := range [][]string{nil, {"svc"}, {"--cert-sha256", "x"}, {"svc", "--cert-sha256", "x", "extra"}} {
		var buf bytes.Buffer
		if rc := runProbeEndpoint(args, &buf); rc != 2 || !strings.Contains(buf.String(), "usage:") {
			t.Errorf("%v: rc=%d %q", args, rc, buf.String())
		}
	}
	var buf bytes.Buffer
	if rc := runProbeEndpoint([]string{"no-such-broker", "--cert-sha256", "x", "--timeout", "0s"}, &buf); rc != 1 || buf.Len() == 0 {
		t.Errorf("an absent endpoint: rc=%d %q", rc, buf.String())
	}
	if rc := runInternal([]string{"probe-endpoint"}); rc != 2 {
		t.Errorf("yolo internal probe-endpoint: rc=%d, want 2 (usage)", rc)
	}
}
