package modelmenu

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestTheCancelOfRunCatalogEndsItsGrandchild verifies that cancelling the caller's context
// ends the catalog's grandchild without sending an interrupt.
func TestTheCancelOfRunCatalogEndsItsGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	program := filepath.Join(t.TempDir(), "catalog")
	procgrouptest.WriteProgram(t, program, h, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, err = runCatalogCtx(ctx, []string{program}, nil, nil)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, cancel, done)
	if err == nil {
		t.Fatal("a cancelled catalog run returned no error")
	}
}
