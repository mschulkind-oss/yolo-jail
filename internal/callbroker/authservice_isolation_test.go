package callbroker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
)

// TestAuthServiceTwoWorkspaceIsolationAndLiveRevocation pins c5/c7 for call-broker: two workspaces
// hold the same launch-frozen grant, but only workspace A is granted live. Concurrent requests
// from B never reach the host token source, A keeps its token, and revoking A refuses its next
// request before any token fetch.
func TestAuthServiceTwoWorkspaceIsolationAndLiveRevocation(t *testing.T) {
	var mu sync.Mutex
	granted := map[string]bool{"/wa": true}
	orig := liveAuthServiceGrant
	liveAuthServiceGrant = func(workspace, _ string) error {
		mu.Lock()
		defer mu.Unlock()
		if !granted[workspace] {
			return errors.New("auth_service \"google-drive\" is not granted to " + workspace)
		}
		return nil
	}
	t.Cleanup(func() { liveAuthServiceGrant = orig })

	var calls atomic.Int64
	provider := func(context.Context, string) (string, error) {
		calls.Add(1)
		return testServiceToken, nil
	}
	launch := callbrokerinput.Launch{GrantedAuthServices: []string{"google-drive"}}
	a := &CLIHandler{workspace: "/wa", input: launch, serviceToken: provider}
	b := &CLIHandler{workspace: "/wb", input: launch, serviceToken: provider}

	var wg sync.WaitGroup
	var aOK, bLeaked atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if got, err := a.loadCredential(context.Background(), authServiceSpec(), nil); err == nil && got == testServiceToken {
				aOK.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			if got, err := b.loadCredential(context.Background(), authServiceSpec(), nil); err == nil || got != "" {
				bLeaked.Add(1)
			}
		}()
	}
	wg.Wait()
	if aOK.Load() != 16 {
		t.Fatalf("workspace A served %d/16 tokens", aOK.Load())
	}
	if bLeaked.Load() != 0 {
		t.Fatalf("workspace B received a credential in %d requests", bLeaked.Load())
	}
	if calls.Load() != 16 {
		t.Fatalf("provider calls = %d, want 16 (A only; B must never reach the token source)", calls.Load())
	}

	mu.Lock()
	delete(granted, "/wa")
	mu.Unlock()
	before := calls.Load()
	if got, err := a.loadCredential(context.Background(), authServiceSpec(), nil); err == nil || got != "" {
		t.Fatalf("revoked workspace A still received a credential: err=%v", err)
	}
	if calls.Load() != before {
		t.Fatal("revoked request fetched a token before refusing")
	}
}
