package run

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestActInterruptScopeRoutesSignalAndDisposesItsArm(t *testing.T) {
	outer := armInterruptScope(func(os.Signal) {})
	t.Cleanup(func() { outer.disarm() })
	launchArms.mu.Lock()
	baseline := len(launchArms.arms)
	signals := launchArms.sigs
	launchArms.mu.Unlock()
	if signals == nil {
		t.Fatal("outer arm did not install the in-process signal router")
	}

	act := &ActInterrupt{}
	entered := make(chan context.Context, 1)
	returned := make(chan os.Signal, 1)
	go func() {
		returned <- act.Scope(func(ctx context.Context) {
			entered <- ctx
			<-ctx.Done()
		})
	}()

	var scopeContext context.Context
	select {
	case scopeContext = <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("ActInterrupt.Scope did not enter its callback")
	}
	if scopeContext.Done() == nil {
		t.Fatal("scope callback received a context without cancellation")
	}
	launchArms.mu.Lock()
	active := len(launchArms.arms)
	launchArms.mu.Unlock()
	if active != baseline+1 {
		t.Fatalf("active launch-arm depth = %d, want baseline %d plus the scoped arm", active, baseline)
	}

	select {
	case signals <- syscall.SIGINT:
	case <-time.After(2 * time.Second):
		t.Fatal("could not feed SIGINT to the in-process launch signal router")
	}
	select {
	case <-scopeContext.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("routed SIGINT did not cancel the scope callback")
	}
	select {
	case sig := <-returned:
		if sig != syscall.SIGINT {
			t.Errorf("scope returned signal %v, want SIGINT", sig)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ActInterrupt.Scope did not return after its callback ended")
	}
	if !act.Interrupted() {
		t.Error("ActInterrupt did not retain the routed SIGINT")
	}
	launchArms.mu.Lock()
	remaining := len(launchArms.arms)
	launchArms.mu.Unlock()
	if remaining != baseline {
		t.Errorf("launch-arm depth after scope = %d, want baseline %d", remaining, baseline)
	}
}

func TestInterruptScopeFirstSIGINTInvokesFeedbackAndSecondSIGINTEscalates(t *testing.T) {
	outer := armInterruptScope(func(os.Signal) {})
	t.Cleanup(func() { outer.disarm() })
	launchArms.mu.Lock()
	baseline := len(launchArms.arms)
	signals := launchArms.sigs
	launchArms.mu.Unlock()
	if signals == nil {
		t.Fatal("outer arm did not install the in-process signal router")
	}

	reraised := make(chan os.Signal, 2)
	depthAtReraise := make(chan int, 2)
	prev := reraiseSignal
	reraiseSignal = func(s os.Signal) {
		launchArms.mu.Lock()
		depth := len(launchArms.arms)
		launchArms.mu.Unlock()
		depthAtReraise <- depth
		reraised <- s
	}
	t.Cleanup(func() { reraiseSignal = prev })

	entered := make(chan context.Context, 1)
	unblock := make(chan struct{})
	feedback := make(chan struct{}, 2)
	returned := make(chan os.Signal, 1)
	go func() {
		returned <- InterruptScopeWithFeedback(func(ctx context.Context) {
			entered <- ctx
			<-unblock
		}, func() {
			feedback <- struct{}{}
		})
	}()

	var scopeCtx context.Context
	select {
	case scopeCtx = <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("InterruptScopeWithFeedback did not enter its callback")
	}

	// First SIGINT: cancels ctx and invokes the immediate-feedback hook, without reraising.
	select {
	case signals <- syscall.SIGINT:
	case <-time.After(5 * time.Second):
		t.Fatal("could not send first SIGINT")
	}
	select {
	case <-scopeCtx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("first SIGINT did not cancel scope context")
	}
	select {
	case <-feedback:
	case <-time.After(5 * time.Second):
		t.Fatal("first SIGINT did not invoke immediate-feedback hook")
	}
	select {
	case s := <-reraised:
		t.Fatalf("first SIGINT unexpectedly reraised %v", s)
	default:
	}

	// Second SIGINT while fn is still unwinding: immediately disarms scope and reraises SIGINT.
	select {
	case signals <- syscall.SIGINT:
	case <-time.After(5 * time.Second):
		t.Fatal("could not send second SIGINT")
	}
	select {
	case s := <-reraised:
		if s != syscall.SIGINT {
			t.Errorf("second SIGINT reraised %v, want SIGINT", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second SIGINT did not escalate via reraiseSignal while fn was unwinding")
	}
	select {
	case depth := <-depthAtReraise:
		if depth != baseline {
			t.Errorf("launch-arm depth at reraiseSignal = %d, want baseline %d (scope arm disarmed)", depth, baseline)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing arm depth measurement")
	}

	close(unblock)
	select {
	case sig := <-returned:
		if sig != syscall.SIGINT {
			t.Errorf("scope returned %v, want SIGINT", sig)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("InterruptScopeWithFeedback did not return after fn unblocked")
	}
}
