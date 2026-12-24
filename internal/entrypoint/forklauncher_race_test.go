package entrypoint

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestForkLauncherSerializesConcurrentMaterialize(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	stubBinDir := filepath.Join(tmp, "stubs")
	capturesDir := filepath.Join(tmp, "captures")
	stampsDir := filepath.Join(home, ".yolo", "stamps")
	keysDir := filepath.Join(home, ".yolo", "keys")
	for _, d := range []string{stubBinDir, capturesDir, stampsDir, keysDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	matLog := filepath.Join(tmp, "materialize.log")
	stubYolo := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "internal" ] && [ "$2" = "capture-materialize" ]; then
    shift 2
    verify=0
    home_arg=""
    key_arg=""
    for a in "$@"; do
        case "$a" in
            --verify-installed) verify=1 ;;
            --home=*) home_arg="${a#--home=}" ;;
            --key=*) key_arg="${a#--key=}" ;;
        esac
    done
    if [ "$verify" = "1" ]; then
        [ -x "$home_arg/.local/bin/tillr-item" ] && [ -f "$home_arg/.local/lib/yolo-programs/tillr-item/tillr-drain/drain/payload" ]
        exit $?
    fi
    printf 'materialize\n' >> %q
    mkdir -p "$home_arg/.local/lib/yolo-programs/tillr-item/tillr-drain/drain" "$home_arg/.local/bin"
    i=0
    while [ "$i" -lt 20 ]; do
        printf 'data-%%s\n' "$i" > "$home_arg/.local/lib/yolo-programs/tillr-item/tillr-drain/drain/f-$i"
        i=$((i + 1))
    done
    printf 'ok\n' > "$home_arg/.local/lib/yolo-programs/tillr-item/tillr-drain/drain/payload"
    printf '#!/bin/sh\necho ok:%%s\n' "$key_arg" > "$home_arg/.local/bin/tillr-item"
    chmod 0755 "$home_arg/.local/bin/tillr-item"
    mkdir -p %q
    printf '%%s\n' "$key_arg" > %q
    exit 0
fi
exit 0
`, matLog, keysDir, filepath.Join(keysDir, "tillr-item"))
	if err := os.WriteFile(filepath.Join(stubBinDir, "yolo"), []byte(stubYolo), 0o755); err != nil {
		t.Fatal(err)
	}

	body := strings.Join(sourceAgentLauncherSegments(
		&packdecl.Install{
			Kind:     packdecl.InstallKindSource,
			Bin:      "tillr-item",
			ForkedBy: "tillr",
			Produces: []string{".local/lib/yolo-programs/tillr-item", ".local/bin/tillr-item"},
		},
		ForkDelivery{Key: "k-race"},
		stampsDir,
		keysDir,
		filepath.Join(home, "receipts.jsonl"),
		capturesDir,
		true,
		launcherServers{},
		nil,
	), "")

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, workers)
	outs := make([]string, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			cmd := exec.Command("bash", "-c", body, "tillr-item")
			cmd.Env = append(os.Environ(),
				"PATH="+stubBinDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"HOME="+home,
			)
			out, err := cmd.CombinedOutput()
			outs[idx] = string(out)
			errs[idx] = err
		}(i)
	}
	close(start)
	wg.Wait()

	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v\n%s", i, errs[i], outs[i])
		}
		if !strings.Contains(outs[i], "ok:k-race") {
			t.Fatalf("worker %d output = %q, want ok:k-race", i, outs[i])
		}
	}

	logBytes, err := os.ReadFile(matLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(logBytes), "materialize\n"); count != 1 {
		t.Fatalf("capture-materialize ran %d times across %d concurrent callers, want 1\nlog:\n%s", count, workers, string(logBytes))
	}

	lockPath := filepath.Join(keysDir, "tillr-item.materialize.lock")
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("materialization lock %s still exists after callers finished (err=%v)", lockPath, err)
	}
}

func TestForkLauncherDropsMaterializeLockOnFailure(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	stubBinDir := filepath.Join(tmp, "stubs")
	capturesDir := filepath.Join(tmp, "captures")
	stampsDir := filepath.Join(home, ".yolo", "stamps")
	keysDir := filepath.Join(home, ".yolo", "keys")
	for _, d := range []string{stubBinDir, capturesDir, stampsDir, keysDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	failFlag := filepath.Join(tmp, "fail-once")
	if err := os.WriteFile(failFlag, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubYolo := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "internal" ] && [ "$2" = "capture-materialize" ]; then
    shift 2
    verify=0
    home_arg=""
    key_arg=""
    for a in "$@"; do
        case "$a" in
            --verify-installed) verify=1 ;;
            --home=*) home_arg="${a#--home=}" ;;
            --key=*) key_arg="${a#--key=}" ;;
        esac
    done
    if [ "$verify" = "1" ]; then
        [ -x "$home_arg/.local/bin/tillr-item" ]
        exit $?
    fi
    if [ -e %q ]; then
        rm -f %q
        exit 1
    fi
    mkdir -p "$home_arg/.local/bin"
    printf '#!/bin/sh\necho recovered:%%s\n' "$key_arg" > "$home_arg/.local/bin/tillr-item"
    chmod 0755 "$home_arg/.local/bin/tillr-item"
    exit 0
fi
exit 0
`, failFlag, failFlag)
	if err := os.WriteFile(filepath.Join(stubBinDir, "yolo"), []byte(stubYolo), 0o755); err != nil {
		t.Fatal(err)
	}

	body := strings.Join(sourceAgentLauncherSegments(
		&packdecl.Install{
			Kind:     packdecl.InstallKindSource,
			Bin:      "tillr-item",
			ForkedBy: "tillr",
			Produces: []string{".local/bin/tillr-item"},
		},
		ForkDelivery{Key: "k-recover"},
		stampsDir,
		keysDir,
		filepath.Join(home, "receipts.jsonl"),
		capturesDir,
		true,
		launcherServers{},
		nil,
	), "")

	env := append(os.Environ(),
		"PATH="+stubBinDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+home,
	)

	// First invocation fails inside capture-materialize and must release the lock via EXIT trap.
	cmd1 := exec.Command("bash", "-c", body, "tillr-item")
	cmd1.Env = env
	if out, err := cmd1.CombinedOutput(); err == nil {
		t.Fatalf("expected first invocation to fail, got success:\n%s", out)
	}
	lockPath := filepath.Join(keysDir, "tillr-item.materialize.lock")
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("lock %s was not removed after failed materialization (err=%v)", lockPath, err)
	}

	// Second invocation must immediately acquire the lock and succeed.
	cmd2 := exec.Command("bash", "-c", body, "tillr-item")
	cmd2.Env = env
	out2, err := cmd2.CombinedOutput()
	if err != nil {
		t.Fatalf("second invocation failed: %v\n%s", err, out2)
	}
	if !strings.Contains(string(out2), "recovered:k-recover") {
		t.Fatalf("second invocation output = %q, want recovered:k-recover", string(out2))
	}
}
