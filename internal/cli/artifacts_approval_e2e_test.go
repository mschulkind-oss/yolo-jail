package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// privateApprovalKey is the grant key of the private artifact the end-to-end tests drive: a ref,
// so the refusal and the record both name it.
const privateApprovalKey = "corp/weights@1"

// privateApprovalPayload is what the fake fetch writes for the private artifact.
var privateApprovalPayload = []byte("private-approved-artifact")

// privateApprovalDeclaration is a workspace that declares the private artifact and no request. It
// requires authentication, so it is private and needs approval; a workspace config cannot name a
// host file path, so the URL is HTTPS.
func privateApprovalDeclaration() string {
	sum := sha256.Sum256(privateApprovalPayload)
	return "[[artifacts]]\nref = \"" + privateApprovalKey + "\"\nurl = \"https://weights.example.com/private/weights.bin\"\nsha256 = \"" +
		hex.EncodeToString(sum[:]) + "\"\nrequires_auth = true\n"
}

// privateApprovalRequested is the declaration plus the workspace's request for it.
func privateApprovalRequested() string {
	return privateApprovalDeclaration() + "[requests]\nartifacts = [\"" + privateApprovalKey + "\"]\n"
}

// privateApprovalHarness is the real CLI path with only the store's fetch faked: the counter
// counts downloads, so a refused ensure is proven to stop before Store.Fetch.
type privateApprovalHarness struct {
	fx      namedVerbFixture
	fetches *atomic.Int32
	opts    artifactsCLIOptions
}

func newPrivateApprovalHarness(t *testing.T, project, fragment string) privateApprovalHarness {
	t.Helper()
	fx := newNamedVerbFixture(t, project, fragment)
	opts, err := loadArtifactsCLIOptions()
	if err != nil {
		t.Fatalf("load artifact options: %v", err)
	}
	tiers := sharedartifacts.TierConfig{DefaultRoot: filepath.Join(t.TempDir(), "default")}
	st := sharedartifacts.NewStore(tiers)
	st.RetryDelays = nil
	var fetches atomic.Int32
	st.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		fetches.Add(1)
		_, err := dst.Write(privateApprovalPayload)
		return err
	}
	opts.Tiers = tiers
	opts.Store = st
	return privateApprovalHarness{fx: fx, fetches: &fetches, opts: opts}
}

// ensure runs `yolo artifacts ensure <key>` through artifactsMain, the production dispatch.
func (h privateApprovalHarness) ensure(t *testing.T) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	rc := artifactsMain([]string{"ensure", privateApprovalKey}, &out, &errw, h.opts)
	return rc, out.String(), errw.String()
}

// recordApproval runs the real config.RecordApproval over the workspace's effective config, the
// writer `yolo config apply` uses to persist the host-only approval record.
func (h privateApprovalHarness) recordApproval(t *testing.T) {
	t.Helper()
	wsCfg, err := config.LoadReadableConfig(h.fx.workspace, false, nil)
	if err != nil {
		t.Fatalf("read workspace config: %v", err)
	}
	if err := config.RecordApproval(h.fx.workspace, wsCfg, nil); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
}

// assertRefusedBeforeFetch pins the refusal: rc 1, all three exact next-step commands on stderr,
// and no Store.Fetch.
func (h privateApprovalHarness) assertRefusedBeforeFetch(t *testing.T, before int32) {
	t.Helper()
	rc, out, errs := h.ensure(t)
	if rc != 1 {
		t.Fatalf("ensure rc=%d, want refusal (1): stdout=%q stderr=%q", rc, out, errs)
	}
	for _, want := range []string{
		"yolo request artifacts " + privateApprovalKey,
		"yolo allow artifacts on_request " + privateApprovalKey,
		"yolo config apply",
	} {
		if !strings.Contains(errs, want) {
			t.Fatalf("refusal lacks %q: %q", want, errs)
		}
	}
	if got := h.fetches.Load(); got != before {
		t.Fatalf("refused ensure fetched: fetches %d, want %d", got, before)
	}
}

// TestPrivateArtifactApprovalEndToEnd drives the whole grant through the production verbs and the
// real RecordApproval: request, allow, refusal before the record, persisted record, then approved
// materialization.
func TestPrivateArtifactApprovalEndToEnd(t *testing.T) {
	h := newPrivateApprovalHarness(t, privateApprovalDeclaration(), "")
	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "artifacts", privateApprovalKey})
	})
	if rc != 0 {
		t.Fatalf("request rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	rc, out, errs = captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "artifacts", "on_request", privateApprovalKey})
	})
	if rc != 0 {
		t.Fatalf("allow rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, h.fx.userConfig); !strings.Contains(got, `on_request = ["`+privateApprovalKey+`"]`) {
		t.Fatalf("user ceiling lacks the on_request grant:\n%s", got)
	}

	h.assertRefusedBeforeFetch(t, 0)

	h.recordApproval(t)
	info, err := os.Stat(config.ApprovalArtifactsPath(h.fx.workspace))
	if err != nil {
		t.Fatalf("approval record not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("approval record mode %v, want 0600", info.Mode().Perm())
	}

	var out2, errs2 bytes.Buffer
	if rc := artifactsMain([]string{"ensure", privateApprovalKey, "--json"}, &out2, &errs2, h.opts); rc != 0 {
		t.Fatalf("approved ensure rc=%d stdout=%q stderr=%q", rc, out2.String(), errs2.String())
	}
	if got := h.fetches.Load(); got != 1 {
		t.Fatalf("approved ensure fetches=%d, want 1", got)
	}
	var resp struct {
		Digest   string `json:"digest"`
		Exposure struct {
			Path string `json:"path"`
		} `json:"exposure"`
	}
	if err := json.Unmarshal(out2.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal ensure --json: %v\n%s", err, out2.String())
	}
	sum := sha256.Sum256(privateApprovalPayload)
	if resp.Digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("materialized digest %s, want the artifact's", resp.Digest)
	}
	if !containsPayloadFile(t, resp.Exposure.Path) {
		t.Fatalf("no materialized file under %q holds the approved payload", resp.Exposure.Path)
	}
}

// TestPrivateArtifactRevocationPrunesAndRestoresRefusal pins that dropping the request, or adding
// never, then re-running RecordApproval prunes the grant and restores the refusal.
func TestPrivateArtifactRevocationPrunesAndRestoresRefusal(t *testing.T) {
	t.Run("dropped request", func(t *testing.T) {
		h := newPrivateApprovalHarness(t, privateApprovalRequested(), "")
		recordAllowedArtifact(t, h)
		rc, _, errs := h.ensure(t)
		if rc != 0 {
			t.Fatalf("approved ensure rc=%d stderr=%q", rc, errs)
		}
		if err := os.WriteFile(h.fx.project, []byte(privateApprovalDeclaration()), 0o600); err != nil {
			t.Fatal(err)
		}
		h.recordApproval(t)
		if approved, err := config.ReadApprovedArtifacts(h.fx.workspace); err != nil || len(approved) != 0 {
			t.Fatalf("revoked grant still recorded: approved=%v err=%v", approved, err)
		}
		h.assertRefusedBeforeFetch(t, 1)
	})
	t.Run("added never", func(t *testing.T) {
		h := newPrivateApprovalHarness(t, privateApprovalRequested(), "")
		recordAllowedArtifact(t, h)
		if rc, _, errs := h.ensure(t); rc != 0 {
			t.Fatalf("approved ensure rc=%d stderr=%q", rc, errs)
		}
		rc, _, errs := captureStd(t, func() int {
			return registry["allow"]([]string{"allow", "artifacts", "never", privateApprovalKey})
		})
		if rc != 0 {
			t.Fatalf("allow never rc=%d stderr=%q", rc, errs)
		}
		h.recordApproval(t)
		h.assertRefusedBeforeFetch(t, 1)
	})
}

// TestPrivateArtifactNeverOverridesAlwaysInCLI pins that a never entry refuses a key the user also
// lists under always, end to end through the gate.
func TestPrivateArtifactNeverOverridesAlwaysInCLI(t *testing.T) {
	h := newPrivateApprovalHarness(t, privateApprovalRequested(), "")
	if err := os.WriteFile(h.fx.userConfig, []byte("packs = [\"git\", \"github\"]\n[allow.artifacts]\nalways = [\""+privateApprovalKey+"\"]\nnever = [\""+privateApprovalKey+"\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.recordApproval(t)
	h.assertRefusedBeforeFetch(t, 0)
}

// TestPrivateArtifactRecordVersionFailsClosedInCLI pins that a record with a missing or unsupported
// version makes `yolo artifacts ensure` fail closed before any fetch.
func TestPrivateArtifactRecordVersionFailsClosedInCLI(t *testing.T) {
	for _, body := range []string{
		`{"approved":["` + privateApprovalKey + `"]}`,
		`{"version":2,"approved":["` + privateApprovalKey + `"]}`,
	} {
		h := newPrivateApprovalHarness(t, privateApprovalRequested(), "")
		recordAllowedArtifact(t, h)
		if err := os.WriteFile(config.ApprovalArtifactsPath(h.fx.workspace), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		rc, out, errs := h.ensure(t)
		if rc != 1 || !strings.Contains(errs, "failing closed") {
			t.Fatalf("record %s: rc=%d stdout=%q stderr=%q, want fail-closed refusal", body, rc, out, errs)
		}
		if got := h.fetches.Load(); got != 0 {
			t.Fatalf("record %s fetched %d times", body, got)
		}
	}
}

// containsPayloadFile reports whether a regular file under root holds exactly the approved payload.
func containsPayloadFile(t *testing.T, root string) bool {
	t.Helper()
	found := false
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if got, rerr := os.ReadFile(path); rerr == nil && bytes.Equal(got, privateApprovalPayload) {
			found = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %q: %v", root, err)
	}
	return found
}

// recordAllowedArtifact runs the real allow and RecordApproval steps so the artifact is approved
// for the workspace, with no seeded record. The workspace's request is already in its config.
func recordAllowedArtifact(t *testing.T, h privateApprovalHarness) {
	t.Helper()
	if rc, out, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "artifacts", "on_request", privateApprovalKey})
	}); rc != 0 {
		t.Fatalf("allow rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	h.recordApproval(t)
}
