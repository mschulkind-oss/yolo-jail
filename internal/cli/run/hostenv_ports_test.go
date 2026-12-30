package run

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func hostEnvPortConfig(t *testing.T, envName string, jail int) *jsonx.OrderedMap {
	t.Helper()
	val, err := jsonx.Decode([]byte(`{"machine":{"ports":[{"host_env":"` + envName + `","jail":3000}]}}`))
	if err != nil {
		t.Fatalf("jsonx.Decode: %v", err)
	}
	return val.(*jsonx.OrderedMap)
}

func TestHostEnvPublishPortsResolutionAndSkipNotice(t *testing.T) {
	cfg := hostEnvPortConfig(t, "WK_PORT_VNC", 3000)

	t.Run("resolves to loopback when env var is a valid port", func(t *testing.T) {
		var errBuf bytes.Buffer
		opts := Options{
			Stderr: &errBuf,
			Getenv: func(k string) string {
				if k == "WK_PORT_VNC" {
					return "14823"
				}
				return ""
			},
		}
		got := opts.publishPorts(cfg)
		if len(got) != 1 || got[0] != "127.0.0.1:14823:3000" {
			t.Fatalf("publishPorts = %#v, want [127.0.0.1:14823:3000]", got)
		}
		if errBuf.Len() != 0 {
			t.Fatalf("expected no stderr notice when env is set, got %q", errBuf.String())
		}
		briefingPorts, _ := briefingReadablePortsFor("bridge", cfg, nil, opts.Getenv)
		if len(briefingPorts) != 1 || briefingPorts[0] != "127.0.0.1:14823:3000" {
			t.Fatalf("briefingReadablePortsFor = %#v, want [127.0.0.1:14823:3000]", briefingPorts)
		}
	})

	t.Run("skips with single loud notice when unset", func(t *testing.T) {
		var errBuf bytes.Buffer
		opts := Options{
			Stderr: &errBuf,
			Getenv: func(string) string { return "" },
		}
		got1 := opts.publishPorts(cfg)
		got2 := opts.publishPorts(cfg)
		if len(got1) != 0 || len(got2) != 0 {
			t.Fatalf("expected no resolved ports when unset, got %#v / %#v", got1, got2)
		}
		msg := errBuf.String()
		if !strings.Contains(msg, "Skipping published port jail:3000") || !strings.Contains(msg, "WK_PORT_VNC is unset") {
			t.Fatalf("unexpected stderr notice: %q", msg)
		}
		if strings.Count(msg, "Skipping published port") != 1 {
			t.Fatalf("expected deduplicated single notice, got %q", msg)
		}
	})

	t.Run("skips with notice when env var is invalid port", func(t *testing.T) {
		var errBuf bytes.Buffer
		opts := Options{
			Stderr: &errBuf,
			Getenv: func(string) string { return "notaport" },
		}
		got := opts.publishPorts(cfg)
		if len(got) != 0 {
			t.Fatalf("expected no resolved ports for invalid env, got %#v", got)
		}
		if !strings.Contains(errBuf.String(), "is not a valid port") {
			t.Fatalf("unexpected stderr notice: %q", errBuf.String())
		}
	})
}
