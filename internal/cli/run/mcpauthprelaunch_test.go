package run

// mcpauthprelaunch_test.go pins HMA-D3 (docs/design/host-mcp-auth-delivery.md) at the pass itself:
// an expired live canonical record of a sign_in = "once" server is refreshed canonical-only (no
// native source, so Claude's store is never opened) before the host gate reads it, and a record
// the pass cannot refresh or that is dead starts nothing the gate could then mistake for usable.

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// preLaunchHost is the scratch host the pass runs against: its state dir, home, the composed
// config, and the slack identity the seeded records must carry to be the one-sign-in record.
type preLaunchHost struct {
	state, home, identity string
	cfg                   *jsonx.OrderedMap
	passes                []mcpauth.Share
}

func newPreLaunchHost(t *testing.T) *preLaunchHost {
	t.Helper()
	h := &preLaunchHost{state: t.TempDir(), home: t.TempDir()}
	t.Setenv("HOME", h.home)
	setHostHeaderGOOSForTest("linux")
	prevState := loopholes.StateDirFor
	loopholes.StateDirFor = func(string) string { return h.state }
	t.Cleanup(func() { loopholes.StateDirFor = prevState })
	decoded, err := jsonx.Decode([]byte(onceSlackUserConfig))
	if err != nil {
		t.Fatal(err)
	}
	h.cfg = decoded.(*jsonx.OrderedMap)
	share, err := HostHeaderShare(h.cfg, []*packload.Pack{shippedPack(t, "claude")}, h.home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(share.Once) != 1 || share.Once[0].Name != "slack" {
		t.Fatalf("the host share carries once = %+v, want slack alone", share.Once)
	}
	h.identity = share.Once[0].Identity
	return h
}

// seed writes rec as the one canonical record in the host's once store, under slack's identity.
func (h *preLaunchHost) seed(t *testing.T, rec mcpauth.Record) {
	t.Helper()
	store, err := mcpauth.NewOnceStore(filepath.Join(h.state, "once"))
	if err != nil {
		t.Fatal(err)
	}
	rec.Server, rec.Identity, rec.URL, rec.Generation = "slack", h.identity, "https://mcp.slack.com/mcp", 1
	rec.Entry = json.RawMessage(`{}`)
	if err := store.WithLock(func(f *mcpauth.CanonicalFile) error {
		f.Version = 1
		f.Records = []mcpauth.Record{rec}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// recordPreLaunchPass replaces the pass with one that records its share and returns passErr.
func (h *preLaunchHost) recordPreLaunchPass(t *testing.T, passErr error) {
	t.Helper()
	prev := onceBoundaryPass
	t.Cleanup(func() { onceBoundaryPass = prev })
	onceBoundaryPass = func(_ context.Context, _ string, share mcpauth.Share, _ func(string)) error {
		h.passes = append(h.passes, share)
		return passErr
	}
}

// expiredLive is a live record with a refresh token whose access token expired a minute ago.
func expiredLive() mcpauth.Record {
	return mcpauth.Record{State: "live", AccessToken: "at", RefreshToken: "rt", ExpiresAtMS: time.Now().Add(-time.Minute).UnixMilli()}
}

// THE DONE-WHEN: an expired live canonical record of a one-sign-in server gets a canonical-only
// refresh before the gate, with no native Claude source in the share. Deleting the pre-launch
// refresh, or handing it sources, fails here.
func TestPreLaunchRefreshesAnExpiredLiveOnceRecordCanonicalOnly(t *testing.T) {
	h := newPreLaunchHost(t)
	h.seed(t, expiredLive())
	h.recordPreLaunchPass(t, nil)

	pass := StartHostOncePreLaunch(h.cfg, []*packload.Pack{shippedPack(t, "claude")}, h.home, func(string) {})
	if pass == nil {
		t.Fatal("an expired live once record started no pre-launch refresh")
	}
	if got := pass.Names(); len(got) != 1 || got[0] != "slack" {
		t.Fatalf("the pass names %q, want slack", got)
	}
	if err := pass.Finish(); err != nil {
		t.Fatalf("the refresh pass failed: %v", err)
	}
	if len(h.passes) != 1 {
		t.Fatalf("the refresh ran %d passes, want one", len(h.passes))
	}
	share := h.passes[0]
	if share.Sources != nil {
		t.Fatalf("the pre-launch pass carried sources %+v; it must never open a native store", share.Sources)
	}
	if len(share.Once) != 1 || share.Once[0].Name != "slack" {
		t.Fatalf("the pre-launch pass carried once = %+v, want slack alone", share.Once)
	}
}

// An expired record the pass cannot refresh fails the pass closed: Finish reports the error, so the
// launch says the early refresh did not finish and the gate keeps the record unusable.
func TestPreLaunchFailsClosedWhenTheExpiredRecordCannotBeRefreshed(t *testing.T) {
	h := newPreLaunchHost(t)
	h.seed(t, expiredLive())
	refusal := errors.New("refresh token rejected")
	h.recordPreLaunchPass(t, refusal)

	pass := StartHostOncePreLaunch(h.cfg, []*packload.Pack{shippedPack(t, "claude")}, h.home, func(string) {})
	if pass == nil {
		t.Fatal("an expired live once record started no pre-launch refresh")
	}
	if err := pass.Finish(); !errors.Is(err, refusal) {
		t.Fatalf("Finish = %v, want the refusal %v", err, refusal)
	}
}

// A dead (revoked) record is not an expired live one: nothing is refreshed and no pass starts.
func TestPreLaunchStartsNothingForARevokedOnceRecord(t *testing.T) {
	h := newPreLaunchHost(t)
	rec := expiredLive()
	rec.State = "dead"
	h.seed(t, rec)
	h.recordPreLaunchPass(t, nil)

	if pass := StartHostOncePreLaunch(h.cfg, []*packload.Pack{shippedPack(t, "claude")}, h.home, func(string) {}); pass != nil {
		t.Fatalf("a revoked record started a pre-launch pass for %q", pass.Names())
	}
	if len(h.passes) != 0 {
		t.Fatalf("a revoked record ran %d passes, want none", len(h.passes))
	}
}

// c1: a warm live record whose access token has not expired starts no refresh, so a warm launch
// does no network I/O. The pass seam is the only route to the provider, so a recorded pass is the
// pin. Deleting the expiry test, or treating a warm record as expired, fails here.
func TestPreLaunchStartsNothingForAWarmUnexpiredOnceRecord(t *testing.T) {
	h := newPreLaunchHost(t)
	rec := expiredLive()
	rec.ExpiresAtMS = time.Now().Add(time.Hour).UnixMilli()
	h.seed(t, rec)
	h.recordPreLaunchPass(t, nil)

	if pass := StartHostOncePreLaunch(h.cfg, []*packload.Pack{shippedPack(t, "claude")}, h.home, func(string) {}); pass != nil {
		t.Fatalf("a warm unexpired record started a pre-launch pass for %q", pass.Names())
	}
	if len(h.passes) != 0 {
		t.Fatalf("a warm unexpired record ran %d passes, want none", len(h.passes))
	}
}

// c1: with no canonical store on disk there is nothing to refresh, so the launch starts no pass.
// Deleting the empty-names guard in StartHostOncePreLaunch, so a pass starts with nothing to
// refresh, fails here.
func TestPreLaunchStartsNothingWithoutACanonicalStore(t *testing.T) {
	h := newPreLaunchHost(t)
	h.recordPreLaunchPass(t, nil)

	if pass := StartHostOncePreLaunch(h.cfg, []*packload.Pack{shippedPack(t, "claude")}, h.home, func(string) {}); pass != nil {
		t.Fatalf("an absent canonical store started a pre-launch pass for %q", pass.Names())
	}
	if len(h.passes) != 0 {
		t.Fatalf("an absent canonical store ran %d passes, want none", len(h.passes))
	}
}
