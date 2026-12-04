package ghbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func scopedReadFixture(t *testing.T, userTOML, sourceRead string, grants ...brokerscope.Grant) (*Broker, string, *[]string) {
	t.Helper()
	home := resolvedDir(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_USER_LAYER", "")
	if userTOML != "" {
		writeGHUserConfig(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), userTOML)
	}
	ws := filepath.Join(home, "workspace")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sf := brokerscope.File{
		Version:   brokerscope.FileVersion,
		Source:    Source,
		LaunchID:  "scoped-launch",
		PID:       os.Getpid(),
		Container: "scoped-container",
		Workspace: ws,
		Repos:     []string{"o/r"},
		Grants:    grants,
	}
	declHash := sha256Hex("github-decl")
	inputHash := sha256Hex("github-input")
	path, err := brokerscope.Write(sf)
	if err != nil {
		t.Fatal(err)
	}
	snap := brokerscope.PolicySnapshot{
		Version: brokerscope.PolicySnapshotVersion,
		Binding: brokerscope.PolicyBinding{
			Source:          Source,
			Workspace:       ws,
			LaunchID:        sf.LaunchID,
			DeclarationHash: declHash,
			InputDigest:     inputHash,
		},
		Sequence: 1,
		Model:    "scoped/1",
		Roots:    []string{"o/r"},
		Asks: brokerscope.WorkspaceAsks{
			SourceRead: sourceRead,
			Requests:   json.RawMessage(`{}`),
			Scopes:     []brokerscope.WorkspaceAskScope{},
		},
	}
	ref, err := brokerscope.PreparePolicyLocked(sf, snap)
	if err != nil {
		t.Fatal(err)
	}
	sf.PolicySnapshot = ref
	if _, err := brokerscope.Write(sf); err != nil {
		t.Fatal(err)
	}
	start := "scoped-start"
	a, err := BindAuthority(path, sf, start)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })

	var calls []string
	log := brokeraudit.Open(paths.BrokerAuditLog(), nil)
	b := &Broker{
		authority: a,
		delivery:  &logRequestDelivery{log: &bytes.Buffer{}},
		scope:     scopeOfFile(sf),
		workspace: ws,
		startID:   start,
		store: &brokerstore.Store{
			Dir:               paths.BrokerSourceDir(Source),
			Source:            Source,
			PublishRecords:    true,
			Revalidate:        a.Revalidate,
			Entries:           RequestEntries,
			NativeTimedPolicy: true,
			Audit:             StoreAudit(log),
		},
		audit:     log,
		log:       &bytes.Buffer{},
		now:       time.Now,
		waitLimit: 40 * time.Millisecond,
		execute: func(_ context.Context, argv []string, _ []byte, out, _ func([]byte)) RunResult {
			calls = append(calls, strings.Join(argv, " "))
			if len(argv) >= 2 && argv[0] == "api" && strings.Contains(argv[1], "/issues/") {
				out([]byte(`{"number":17,"pull_request":{}}`))
			}
			return RunResult{Exit: 0}
		},
	}
	return b, paths.JailShortHash(sf.Container), &calls
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestGitHubBuiltRights(t *testing.T) {
	t.Run("C7l", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			userTOML   string
			sourceRead string
		}{
			{
				name:       "read-ask",
				userTOML:   "packs = [\"github\"]\n[allow.github]\non_request = [\"read\"]\n",
				sourceRead: "ask",
			},
			{
				name:       "read-never",
				userTOML:   "packs = [\"github\"]\n[allow.github]\nnever = [\"read\"]\n",
				sourceRead: "true",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, jail, calls := scopedReadFixture(t, tc.userTOML, tc.sourceRead)
				if _, _, err := b.store.AddWorking(brokerstore.WorkingEntry{
					Workspace: b.workspace,
					Repo:      "github.com/o/r",
					Kind:      brokerstore.WorkingPR,
					Resource:  "#17",
					By:        GrantCreatePR,
				}); err != nil {
					t.Fatal(err)
				}
				commentReq := Request{Argv: []string{"pr", "comment", "17", "--body", "hi", "-R", "o/r"}, Repo: "o/r"}

				// 1. yolo access evaluate is read-only and sends zero provider reads.
				var evalOut, evalErr bytes.Buffer
				evalReq := commentReq
				evalReq.Op, evalReq.Version, evalReq.Mode = "evaluate", AccessProtocolVersion, "evaluate"
				if code := b.ServeContext(context.Background(), evalReq, jail, func(p []byte) { evalOut.Write(p) }, func(p []byte) { evalErr.Write(p) }); code != 0 {
					t.Fatalf("evaluate code=%d err=%q", code, evalErr.String())
				}
				var ev evaluation
				if err := json.Unmarshal(evalOut.Bytes(), &ev); err != nil || ev.Verdict != "asks" {
					t.Fatalf("evaluate=%s err=%v", evalOut.String(), err)
				}
				if len(*calls) != 0 {
					t.Fatalf("evaluate sent provider calls: %v", *calls)
				}

				// 2. act files a withheld-write request without sending a provider read.
				var actOut, actErr bytes.Buffer
				if code := b.ServeContext(context.Background(), commentReq, jail, func(p []byte) { actOut.Write(p) }, func(p []byte) { actErr.Write(p) }); code != ExitTempFail {
					t.Fatalf("act code=%d want=%d out=%q err=%q", code, ExitTempFail, actOut.String(), actErr.String())
				}
				if len(*calls) != 0 {
					t.Fatalf("act before answer sent provider calls: %v", *calls)
				}
				reqs, _, err := b.store.List()
				if err != nil || len(reqs) != 1 {
					t.Fatalf("requests=%+v err=%v", reqs, err)
				}
				if len(reqs[0].CallWrites) != 1 || reqs[0].CallWrites[0].Role != brokerstore.RoleWithheldWrite {
					t.Fatalf("expected RoleWithheldWrite, got %+v", reqs[0].CallWrites)
				}

				// 3. Once answered, the bound argv runs with zero provider reads.
				if _, err := b.store.Decide(reqs[0].ID, "pending", brokerstore.Decision{}); err != nil {
					t.Fatal(err)
				}
				actOut.Reset()
				actErr.Reset()
				if code := b.ServeContext(context.Background(), commentReq, jail, func(p []byte) { actOut.Write(p) }, func(p []byte) { actErr.Write(p) }); code != 0 {
					t.Fatalf("post-once code=%d err=%q", code, actErr.String())
				}
				if len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "pr comment") {
					t.Fatalf("expected only the write dispatch (zero provider reads), got %v", *calls)
				}
			})
		}
	})

	t.Run("read-ask-and-never-mediations", func(t *testing.T) {
		// Read = ask: evaluate reports asks, act holds and runs after once.
		b, jail, calls := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\non_request = [\"read\"]\n", "ask")
		readReq := Request{Argv: []string{"pr", "view", "17", "-R", "o/r"}, Repo: "o/r"}
		evalReq := readReq
		evalReq.Op, evalReq.Version, evalReq.Mode = "evaluate", AccessProtocolVersion, "evaluate"
		var evalOut bytes.Buffer
		if code := b.ServeContext(context.Background(), evalReq, jail, func(p []byte) { evalOut.Write(p) }, func([]byte) {}); code != 0 {
			t.Fatalf("evaluate read code=%d", code)
		}
		var ev evaluation
		if err := json.Unmarshal(evalOut.Bytes(), &ev); err != nil || ev.Verdict != "asks" {
			t.Fatalf("evaluate read=%s err=%v", evalOut.String(), err)
		}
		if len(*calls) != 0 {
			t.Fatalf("evaluate read ran gh: %v", *calls)
		}

		// File via yolo access --ask (still dispatches nothing).
		askReq := readReq
		askReq.Op, askReq.Version, askReq.Mode = "ask", AccessProtocolVersion, "ask"
		var askOut bytes.Buffer
		if code := b.ServeContext(context.Background(), askReq, jail, func(p []byte) { askOut.Write(p) }, func([]byte) {}); code != 0 {
			t.Fatalf("ask read code=%d", code)
		}
		if err := json.Unmarshal(askOut.Bytes(), &ev); err != nil || ev.Verdict != "asks" || ev.RequestID == "" {
			t.Fatalf("ask read=%s err=%v", askOut.String(), err)
		}
		if len(*calls) != 0 {
			t.Fatalf("ask read ran gh: %v", *calls)
		}

		// Approve once, then act runs the read.
		if _, err := b.store.Decide(ev.RequestID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		var errOut bytes.Buffer
		if code := b.ServeContext(context.Background(), readReq, jail, func([]byte) {}, func(p []byte) { errOut.Write(p) }); code != 0 {
			t.Fatalf("act read after once code=%d err=%q", code, errOut.String())
		}
		if len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "pr view") {
			t.Fatalf("expected pr view dispatch, got %v", *calls)
		}

		// Read = never: refused with zero provider calls.
		bNever, jailNever, callsNever := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\nnever = [\"read\"]\n", "true")
		var neverCalled atomic.Int32
		bNever.execute = func(_ context.Context, _ []string, _ []byte, _, _ func([]byte)) RunResult {
			neverCalled.Add(1)
			return RunResult{Exit: 0}
		}
		if code := bNever.ServeContext(context.Background(), readReq, jailNever, func([]byte) {}, func([]byte) {}); code != ExitNoPerm {
			t.Fatalf("read=never act code=%d want=%d", code, ExitNoPerm)
		}
		if neverCalled.Load() != 0 || len(*callsNever) != 0 {
			t.Fatalf("read=never ran gh")
		}
	})
}

// A snapshot launch's daemon publishes its consumer proof from the real Main handler path
// (bindDaemonAuthority) and from nowhere else: binding an authority alone, as approval does,
// writes none. Deleting the publish call in bindDaemonAuthority fails this.
func TestDaemonPublishesSnapshotConsumerProof(t *testing.T) {
	seed, _, _ := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\non_request = [\"read\"]\n", "ask")
	path := seed.authority.path
	sf, err := brokerscope.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = seed.authority.Close()
	if _, err := brokerscope.ReadSnapshotConsumerLocked(sf, sf.PolicySnapshot.DeclarationHash, sf.PolicySnapshot.InputDigest); err == nil {
		t.Fatal("binding an authority must not publish consumer proof")
	}
	b, cleanup := newBroker(sf, sf.Workspace, &bytes.Buffer{})
	t.Cleanup(cleanup)
	var stderr bytes.Buffer
	if err := b.bindDaemonAuthority(context.Background(), path, sf, &stderr); err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	bound, err := brokerscope.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := brokerscope.ReadSnapshotConsumerLocked(bound, bound.PolicySnapshot.DeclarationHash, bound.PolicySnapshot.InputDigest)
	if err != nil || proof.Start != b.startID || proof.BrokerPID != os.Getpid() {
		t.Fatalf("daemon proof missing or not its own: %+v %v", proof, err)
	}
}
