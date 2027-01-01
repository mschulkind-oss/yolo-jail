package entrypoint

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
)

// preBootTraceparent is a valid W3C traceparent, so jailtrace.Open writes a real trace file.
const preBootTraceparent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

// TestMainEmitsThePreBootRecordsOnTheTraceFile invokes Main itself, with a launch traceparent and
// a jail home, and reads the records back from the trace file it wrote. The boot table is emptied
// and the exec stubbed, so Main runs its real pre-boot path and returns at the exec.
func TestMainEmitsThePreBootRecordsOnTheTraceFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("JAIL_HOME", home)
	t.Setenv(jailtrace.Env, preBootTraceparent)
	t.Setenv(SessionIDEnv, "")
	t.Setenv(JailMainEnv, "")

	savedTable, savedExec := bootStepsTable, sysExec
	bootStepsTable = func() []bootStep { return nil }
	sysExec = func(string, []string, []string) error { return nil }
	t.Cleanup(func() { bootStepsTable, sysExec = savedTable, savedExec })

	if err := Main([]string{"true"}); err != nil {
		t.Fatalf("Main: %v", err)
	}

	traceID, _ := jailtrace.TraceID(preBootTraceparent)
	f, err := os.Open(filepath.Join(home, filepath.FromSlash(jailtrace.SourceRel(traceID))))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := map[string][]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var rec struct {
			K    string `json:"k"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("trace line %q: %v", sc.Text(), err)
		}
		got[rec.Name] = append(got[rec.Name], rec.K)
	}
	if k := got["entrypoint.main_started"]; len(k) != 1 || k[0] != "mark" {
		t.Errorf("entrypoint.main_started records = %v, want one mark", k)
	}
	if k := got["entrypoint.pre_boot"]; len(k) != 2 || k[0] != "start" || k[1] != "end" {
		t.Errorf("entrypoint.pre_boot records = %v, want start then end", k)
	}
}
