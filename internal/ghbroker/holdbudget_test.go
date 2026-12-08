package ghbroker

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

func TestScopedHoldExecutionBudget(t *testing.T) {
	t.Run("D12", func(t *testing.T) {
		b, jail, calls := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\non_request = [\"read\"]\n", "ask")

		var mu sync.Mutex
		var phaseCancels []context.CancelFunc
		var phaseBudgets []time.Duration
		var execErr error
		var execDeadline time.Time
		var execRemaining time.Duration
		var execOK bool

		pollCh := make(chan time.Time, 4)
		expireCh := make(chan time.Time)
		filedCh := make(chan struct{})
		var once sync.Once

		b.delivery = &notifyDelivery{onRequest: func(_ brokerstore.Request) {
			once.Do(func() { close(filedCh) })
		}}
		b.timers = holdTimers{
			Expire: func(_ time.Duration) (<-chan time.Time, func()) {
				return expireCh, func() {}
			},
			Poll: func() (<-chan time.Time, func()) {
				return pollCh, func() {}
			},
			Context: func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithTimeout(parent, d)
				mu.Lock()
				phaseBudgets = append(phaseBudgets, d)
				phaseCancels = append(phaseCancels, cancel)
				mu.Unlock()
				return ctx, cancel
			},
		}
		b.execute = func(ctx context.Context, argv []string, _ []byte, _, _ func([]byte)) RunResult {
			execErr = ctx.Err()
			execDeadline, execOK = ctx.Deadline()
			if execOK {
				execRemaining = time.Until(execDeadline)
			}
			*calls = append(*calls, argv[0])
			return RunResult{Exit: 0}
		}

		req := Request{Argv: []string{"pr", "comment", "17", "--body", "hi", "-R", "o/r"}, Repo: "o/r"}
		done := make(chan int, 1)
		go func() {
			var out, errOut bytes.Buffer
			done <- b.ServeContext(context.Background(), req, jail, func(p []byte) { out.Write(p) }, func(p []byte) { errOut.Write(p) })
		}()

		<-filedCh
		// Exhaust/cancel the decide budget while the hold is waiting, simulating a late answer
		// after the decide phase used up its budget.
		mu.Lock()
		if len(phaseCancels) < 1 {
			mu.Unlock()
			t.Fatal("expected decide budget context")
		}
		phaseCancels[0]()
		mu.Unlock()

		reqs, _, err := b.store.List()
		if err != nil || len(reqs) != 1 {
			t.Fatalf("requests=%+v err=%v", reqs, err)
		}
		if _, err := b.store.Decide(reqs[0].ID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		pollCh <- time.Now()

		code := <-done
		if code != 0 {
			t.Fatalf("post-answer execution failed with exhausted decideCtx: code=%d", code)
		}
		if execErr != nil {
			t.Fatalf("expected live fresh execution context, got %v", execErr)
		}
		if !execOK || execRemaining < 25*time.Second {
			t.Fatalf("expected fresh ~30s execution deadline, got %v (ok=%v)", execRemaining, execOK)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(phaseBudgets) != 2 || phaseBudgets[0] != decideBudget || phaseBudgets[1] != executeBudget {
			t.Fatalf("expected [decideBudget, executeBudget], got %v", phaseBudgets)
		}
	})
}

type notifyDelivery struct {
	onRequest func(brokerstore.Request)
}

func (d *notifyDelivery) Ready() bool { return true }
func (d *notifyDelivery) Request(_ context.Context, q brokerstore.Request) error {
	if d.onRequest != nil {
		d.onRequest(q)
	}
	return nil
}
