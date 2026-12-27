package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

// TestMaterializeKeyReadsTheMaterializeReceiptForTheBin pins the receipt-based key extraction
// that checkMaterialized uses in place of the retired `Unpacked ... from saved copy` stderr line.
// It runs on Linux: the macOS launches that call it cannot.
func TestMaterializeKeyReadsTheMaterializeReceiptForTheBin(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".yolo", "receipts.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"kind":"capture","bin":"other","resolved":"aaaaaaaaaaaaaaaa","act":"materialize"}` + "\n" +
		`{"kind":"capture","bin":"tool","resolved":"bbbbbbbbbbbbbbbb","act":"record"}` + "\n" +
		`{"kind":"capture","bin":"tool","resolved":"cccccccccccccccc","act":"materialize"}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	recs, err := entrypoint.ReadCaptureReceipts(path)
	if err != nil {
		t.Fatal(err)
	}
	if key, ok := materializeKey(recs, "tool"); !ok || key != "cccccccccccccccc" {
		t.Errorf("materializeKey(tool) = %q, %v; want the tool's materialize key", key, ok)
	}
	if _, ok := materializeKey(recs, "missing"); ok {
		t.Errorf("materializeKey(missing) found a receipt for a bin that was never materialized")
	}
}
