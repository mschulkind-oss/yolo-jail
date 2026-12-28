package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

func buildTestTarGz(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar WriteHeader(%s): %v", name, err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("tar Write(%s): %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestSharedArtifactsPublicFetchROMountCowRefusalAndSessionPinPrune(t *testing.T) {
	requireJail(t)

	// Isolate ~/.local/share/yolo-jail from the machine's shared store so
	// artifact downloads, consumers.json, pins, and prune assertions never touch
	// developer state.
	home := os.Getenv("HOME")
	yoloStore := filepath.Join(home, ".local", "share", "yolo-jail")
	if err := os.RemoveAll(yoloStore); err != nil {
		t.Fatalf("removing shared yolo store symlink %s: %v", yoloStore, err)
	}
	if err := os.MkdirAll(yoloStore, 0o755); err != nil {
		t.Fatalf("creating private yolo store %s: %v", yoloStore, err)
	}

	const modelPayload = "synthetic-shared-weights-v1\n"
	archiveBytes, digest := buildTestTarGz(t, map[string]string{
		"weights/model.bin": modelPayload,
	})
	badDigest := strings.Repeat("0", 64)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"artifacts":[{"ref":"pub/weights@v1","url":"%s/weights.tar.gz","sha256":"%s","format":"tar.gz"}]}`, "http://"+r.Host, digest)
		case "/weights.tar.gz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ws := writeProject(t, fmt.Sprintf(`{
  "network": {"mode": "bridge"},
  "artifact_catalogs": [
    {"name": "pub", "url": "%s/catalog.json"}
  ],
  "artifacts": [
    {
      "ref": "pub/weights@v1",
      "url": "%s/weights.tar.gz",
      "sha256": "%s",
      "format": "tar.gz",
      "mode": "ro"
    },
    {
      "ref": "pub/bad-digest@v1",
      "url": "%s/weights.tar.gz",
      "sha256": "%s",
      "format": "tar.gz",
      "mode": "ro"
    }
  ]
}`, srv.URL, srv.URL, digest, srv.URL, badDigest))

	// 1. Public HTTP(S) catalog & artifact classification requires zero approval.
	listRes := runYoloCLI(t, ws, "artifacts", "list", "--json")
	if listRes.rc != 0 {
		t.Fatalf("artifacts list rc=%d\n%s", listRes.rc, listRes.combined())
	}
	var listed struct {
		Catalogs []struct {
			Name          string `json:"name"`
			TrustClass    string `json:"trust_class"`
			NeedsApproval bool   `json:"needs_approval"`
		} `json:"catalogs"`
		Artifacts []struct {
			Ref           string `json:"ref"`
			TrustClass    string `json:"trust_class"`
			NeedsApproval bool   `json:"needs_approval"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(listRes.stdout), &listed); err != nil {
		t.Fatalf("unmarshal artifacts list: %v\n%s", err, listRes.stdout)
	}
	if len(listed.Catalogs) != 1 || listed.Catalogs[0].TrustClass != "public" || listed.Catalogs[0].NeedsApproval {
		t.Fatalf("unexpected catalog classification: %+v", listed.Catalogs)
	}
	if len(listed.Artifacts) < 1 || listed.Artifacts[0].TrustClass != "public" || listed.Artifacts[0].NeedsApproval {
		t.Fatalf("unexpected artifact classification: %+v", listed.Artifacts)
	}

	// 2. SHA-256 verification rejects a mismatched digest and deletes staging.
	badRes := runYoloCLI(t, ws, "artifacts", "ensure", "pub/bad-digest@v1")
	if badRes.rc == 0 {
		t.Fatalf("expected sha256 mismatch to fail, got rc=0:\n%s", badRes.combined())
	}
	if !strings.Contains(badRes.combined(), "sha256 digest mismatch") {
		t.Fatalf("expected sha256 mismatch message, got:\n%s", badRes.combined())
	}

	// 3. Public artifact ensure succeeds with zero approval prompt and caches bytes.
	ensureRes := runYoloCLI(t, ws, "artifacts", "ensure", "pub/weights@v1", "--json")
	if ensureRes.rc != 0 {
		t.Fatalf("artifacts ensure rc=%d\n%s", ensureRes.rc, ensureRes.combined())
	}
	var ensured struct {
		Digest     string `json:"digest"`
		TrustClass string `json:"trust_class"`
		SizeBytes  int64  `json:"size_bytes"`
		Exposure   struct {
			Mode string `json:"mode"`
			Path string `json:"path"`
		} `json:"exposure"`
	}
	if err := json.Unmarshal([]byte(ensureRes.stdout), &ensured); err != nil {
		t.Fatalf("unmarshal artifacts ensure: %v\n%s", err, ensureRes.stdout)
	}
	if ensured.Digest != digest || ensured.TrustClass != "public" || ensured.Exposure.Mode != "ro" {
		t.Fatalf("unexpected ensure response: %+v", ensured)
	}

	// 4. Real jail mounts /var/lib/yolo-artifacts/ro read-only with the verified artifact.
	jailOut := runYolo(t, ws, strings.Join([]string{
		`echo "ENV_DIR=$YOLO_SHARED_ARTIFACTS_DIR"`,
		`echo "MODEL=$(cat /var/lib/yolo-artifacts/ro/sha256/` + digest + `/weights/model.bin)"`,
		`echo "RO_CHECK=$(touch /var/lib/yolo-artifacts/ro/nope 2>/dev/null && echo WRITABLE || echo REFUSED)"`,
	}, "; "))
	if jailOut.rc != 0 {
		t.Fatalf("runYolo ro check rc=%d\n%s", jailOut.rc, jailOut.combined())
	}
	for _, want := range []string{
		"ENV_DIR=" + paths.JailSharedArtifactsDir,
		"MODEL=" + strings.TrimSpace(modelPayload),
		"RO_CHECK=REFUSED",
	} {
		if !strings.Contains(jailOut.combined(), want) {
			t.Errorf("jail output missing %q:\n%s", want, jailOut.combined())
		}
	}

	// 5. COW exposure: probe tier capabilities for a writable workspace target.
	// When block cloning is unsupported, cow must fail closed naming cloning-capable
	// tiers and exact upfront byte cost, and --allow-full-copy must record
	// per-consumer byte attribution. When block cloning IS supported (e.g. btrfs/APFS),
	// cow must succeed natively with cloned=true.
	cowTarget := filepath.Join(ws, "cow-weights")
	tiersRes := runYoloCLI(t, ws, "artifacts", "tiers", "--json", "--target", ws)
	if tiersRes.rc != 0 {
		t.Fatalf("artifacts tiers rc=%d\n%s", tiersRes.rc, tiersRes.combined())
	}
	var tiersPayload struct {
		Tiers []sharedartifacts.TierCapability `json:"tiers"`
	}
	if err := json.Unmarshal([]byte(tiersRes.stdout), &tiersPayload); err != nil {
		t.Fatalf("unmarshal artifacts tiers: %v\n%s", err, tiersRes.stdout)
	}
	if len(tiersPayload.Tiers) == 0 {
		t.Fatalf("expected at least one tier capability, got none")
	}

	if !tiersPayload.Tiers[0].CopyOnWrite {
		cowFail := runYoloCLI(t, ws, "artifacts", "ensure", "pub/weights@v1", "--mode", "cow", "--target", cowTarget, "--json")
		if cowFail.rc == 0 {
			t.Fatalf("expected cow without --allow-full-copy to fail closed on %s, got rc=0:\n%s",
				tiersPayload.Tiers[0].Filesystem, cowFail.combined())
		}
		var refusalPayload struct {
			Error      string                           `json:"error"`
			CowRefusal *sharedartifacts.CowRefusalError `json:"cow_refusal"`
		}
		if err := json.Unmarshal([]byte(cowFail.stdout), &refusalPayload); err != nil {
			t.Fatalf("unmarshal cow refusal: %v\n%s", err, cowFail.combined())
		}
		if refusalPayload.CowRefusal == nil || refusalPayload.CowRefusal.RequiredBytes != int64(len(modelPayload)) {
			t.Fatalf("unexpected cow refusal payload: %+v (want RequiredBytes=%d)", refusalPayload.CowRefusal, len(modelPayload))
		}
		if !strings.Contains(cowFail.stderr, "cloning-capable tiers:") {
			t.Errorf("cow refusal stderr missing cloning-capable tiers:\n%s", cowFail.stderr)
		}

		// Explicit --allow-full-copy succeeds and attributes copied bytes to the workspace consumer.
		cowCopy := runYoloCLI(t, ws, "artifacts", "ensure", "pub/weights@v1", "--mode", "cow", "--target", cowTarget, "--allow-full-copy", "--json")
		if cowCopy.rc != 0 {
			t.Fatalf("artifacts ensure --allow-full-copy rc=%d\n%s", cowCopy.rc, cowCopy.combined())
		}
		statusRes := runYoloCLI(t, ws, "artifacts", "status", "--json")
		if statusRes.rc != 0 {
			t.Fatalf("artifacts status rc=%d\n%s", statusRes.rc, statusRes.combined())
		}
		var stPayload struct {
			Consumers map[string]sharedartifacts.ConsumerUsage `json:"consumers"`
		}
		if err := json.Unmarshal([]byte(statusRes.stdout), &stPayload); err != nil {
			t.Fatalf("unmarshal artifacts status: %v\n%s", err, statusRes.stdout)
		}
		if usage, ok := stPayload.Consumers[ws]; !ok || usage.BytesCopied != int64(len(modelPayload)) || usage.Copies != 1 {
			t.Fatalf("unexpected per-consumer accounting for %q: %+v (all=%+v)", ws, usage, stPayload.Consumers)
		}
	} else {
		cowOK := runYoloCLI(t, ws, "artifacts", "ensure", "pub/weights@v1", "--mode", "cow", "--target", cowTarget, "--json")
		if cowOK.rc != 0 {
			t.Fatalf("native cow ensure rc=%d\n%s", cowOK.rc, cowOK.combined())
		}
	}

	// 6. Session-pin protection prevents `yolo prune` from evicting a running jail's artifact.
	artifactsRoot := paths.SharedArtifactsDir()
	st := sharedartifacts.NewStore(sharedartifacts.TierConfig{DefaultRoot: artifactsRoot})
	if err := st.Pin("running-jail-accept", digest); err != nil {
		t.Fatalf("Store.Pin: %v", err)
	}

	readyFile := filepath.Join(ws, ".jail-ready")
	stopFile := filepath.Join(ws, ".jail-stop")
	jailDone := make(chan result, 1)
	go func() {
		jailDone <- runYolo(t, ws, strings.Join([]string{
			`touch "$PWD/.jail-ready"`,
			`while [ ! -e "$PWD/.jail-stop" ]; do sleep 0.05; done`,
			`cat /var/lib/yolo-artifacts/ro/sha256/` + digest + `/weights/model.bin`,
		}, "; "))
	}()

	// Wait on the readiness file (generous 60s guard turns a hang into a red test).
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := os.Stat(readyFile); err == nil {
			break
		}
		select {
		case res := <-jailDone:
			t.Fatalf("running jail exited before signaling ready (rc=%d):\n%s", res.rc, res.combined())
		default:
		}
		if time.Now().After(deadline) {
			_ = os.WriteFile(stopFile, []byte("stop\n"), 0o644)
			t.Fatalf("timed out waiting for running jail readiness file %s", readyFile)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Run `yolo prune` and a 1-byte cap prune pass while the jail holds the pin.
	pruneCLI := runYoloCLI(t, ws, "prune")
	if pruneCLI.rc != 0 {
		_ = os.WriteFile(stopFile, []byte("stop\n"), 0o644)
		t.Fatalf("yolo prune rc=%d\n%s", pruneCLI.rc, pruneCLI.combined())
	}
	reapPinned, err := prune.PruneSharedArtifacts(sharedartifacts.TierConfig{DefaultRoot: artifactsRoot}, 1, true)
	if err != nil {
		_ = os.WriteFile(stopFile, []byte("stop\n"), 0o644)
		t.Fatalf("PruneSharedArtifacts while pinned: %v", err)
	}
	if len(reapPinned.EvictedDigests) != 0 || reapPinned.PinnedSkipped == 0 {
		_ = os.WriteFile(stopFile, []byte("stop\n"), 0o644)
		t.Fatalf("expected pinned artifact to be protected from prune, got %+v", reapPinned)
	}

	// Signal the running jail to read the still-present artifact and exit cleanly.
	if err := os.WriteFile(stopFile, []byte("stop\n"), 0o644); err != nil {
		t.Fatalf("writing stop file: %v", err)
	}
	liveRes := <-jailDone
	if liveRes.rc != 0 || !strings.Contains(liveRes.combined(), strings.TrimSpace(modelPayload)) {
		t.Fatalf("running jail failed reading pinned artifact after prune (rc=%d):\n%s", liveRes.rc, liveRes.combined())
	}

	// After unpinning, a cap=1 prune pass evicts the now-unpinned artifact.
	if err := st.UnpinJail("running-jail-accept"); err != nil {
		t.Fatalf("Store.UnpinJail: %v", err)
	}
	reapUnpinned, err := prune.PruneSharedArtifacts(sharedartifacts.TierConfig{DefaultRoot: artifactsRoot}, 1, true)
	if err != nil {
		t.Fatalf("PruneSharedArtifacts after unpin: %v", err)
	}
	if len(reapUnpinned.EvictedDigests) != 1 || reapUnpinned.EvictedDigests[0] != digest {
		t.Fatalf("expected unpinned artifact %s to be evicted, got %+v", digest, reapUnpinned)
	}
}
