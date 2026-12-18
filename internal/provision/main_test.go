package provision

import (
	"os"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testutil"
)

// TestMainSharesYoloBinary pins the TestMain hook so every runStage call reuses one linked yolo
// binary instead of relinking ~35 MiB into t.TempDir() on every subcase.
func TestMainSharesYoloBinary(t *testing.T) {
	if !testutil.YoloBinarySharing() {
		t.Fatal("TestMain must call testutil.ShareYoloBinary, or each stage test links yolo itself")
	}
}

func TestMain(m *testing.M) {
	releaseBin := testutil.ShareYoloBinary()
	code := m.Run()
	releaseBin()
	os.Exit(code)
}
