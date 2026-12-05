package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestStoreMaintenanceValueFailsOpen(t *testing.T) {
	empty := jsonx.NewOrderedMap()
	if !storeMaintenanceValue(empty) {
		t.Fatal("absent store_maintenance must default to true")
	}
	if storeMaintenanceValue(decode(t, `{"store_maintenance":false}`)) {
		t.Fatal("explicit false must turn it off")
	}
	if !storeMaintenanceValue(decode(t, `{"store_maintenance":"no"}`)) {
		t.Fatal("an unreadable value leaves the default alone")
	}
}

func TestValidateStoreMaintenanceScope(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"store_maintenance":false}`)

	errs, _ := ValidateConfig(decode(t, `{"store_maintenance":false}`), ws, nil)
	if joined := strings.Join(errs, "\n"); !strings.Contains(joined, "only your own config can set this") {
		t.Fatalf("workspace store_maintenance errors = %v, want user-scope-only refusal", errs)
	}
	if !WorkspaceUserScopeOnlyKey(storeMaintenanceKey) {
		t.Fatal("store_maintenance must be a user-scope-only key")
	}
	for _, body := range []string{`{"store_maintenance":true}`, `{"store_maintenance":false}`, `{}`} {
		if errs, _ = ValidateConfig(decode(t, body), t.TempDir(), nil); len(errs) != 0 {
			t.Errorf("ValidateConfig(%s) errors = %v", body, errs)
		}
	}
	errs, _ = ValidateConfig(decode(t, `{"store_maintenance":"no"}`), t.TempDir(), nil)
	if joined := strings.Join(errs, "\n"); !strings.Contains(joined, "expected true or false") {
		t.Fatalf("type errors = %v", errs)
	}
}
