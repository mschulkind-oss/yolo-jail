package config

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func decodePortTable(t *testing.T, rawJSON string) *jsonx.OrderedMap {
	t.Helper()
	val, err := jsonx.Decode([]byte(rawJSON))
	if err != nil {
		t.Fatalf("jsonx.Decode(%s): %v", rawJSON, err)
	}
	m, ok := val.(*jsonx.OrderedMap)
	if !ok {
		t.Fatalf("expected OrderedMap, got %T", val)
	}
	return m
}

func TestValidateReadablePortListHostEnv(t *testing.T) {
	valid := []any{
		decodePortTable(t, `{"host_env":"WK_PORT_VNC","jail":3000}`),
		decodePortTable(t, `{"host_env":"WK_PORT_CDP","jail":9222,"address":"127.0.0.1","protocol":"tcp"}`),
	}
	if errs := validateReadablePortList(valid, "ports"); len(errs) != 0 {
		t.Fatalf("unexpected validation errors: %v", errs)
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "both host and host_env",
			raw:  `{"host":8080,"host_env":"WK_PORT_VNC","jail":3000}`,
			want: "set either 'host' or 'host_env', not both",
		},
		{
			name: "neither host nor host_env",
			raw:  `{"jail":3000}`,
			want: "required (or set 'host_env')",
		},
		{
			name: "invalid env var name",
			raw:  `{"host_env":"123-BAD","jail":3000}`,
			want: "expected an environment variable name",
		},
		{
			name: "empty env var name",
			raw:  `{"host_env":"","jail":3000}`,
			want: "expected an environment variable name",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := validateReadablePortList([]any{decodePortTable(t, tc.raw)}, "ports")
			if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), tc.want) {
				t.Fatalf("errs = %v, want substring %q", errs, tc.want)
			}
		})
	}
}

func TestResolvePublishPortSpecHostEnv(t *testing.T) {
	m := decodePortTable(t, `{"host_env":"WK_PORT_VNC","jail":3000}`)

	spec, ok, reason := ResolvePublishPortSpec(m, func(k string) string {
		if k == "WK_PORT_VNC" {
			return "14823"
		}
		return ""
	})
	if !ok || reason != "" || spec != "127.0.0.1:14823:3000" {
		t.Fatalf("got (%q, %v, %q), want (\"127.0.0.1:14823:3000\", true, \"\")", spec, ok, reason)
	}

	m.Set("address", "0.0.0.0")
	m.Set("protocol", "udp")
	spec, ok, reason = ResolvePublishPortSpec(m, func(string) string { return "14823" })
	if !ok || reason != "" || spec != "0.0.0.0:14823:3000/udp" {
		t.Fatalf("explicit addr/proto: got (%q, %v, %q)", spec, ok, reason)
	}

	spec, ok, reason = ResolvePublishPortSpec(m, func(string) string { return "" })
	if ok || spec != "" || !strings.Contains(reason, "WK_PORT_VNC is unset") {
		t.Fatalf("unset: got (%q, %v, %q)", spec, ok, reason)
	}

	spec, ok, reason = ResolvePublishPortSpec(m, func(string) string { return "99999" })
	if ok || spec != "" || !strings.Contains(reason, "not a valid port") {
		t.Fatalf("invalid port: got (%q, %v, %q)", spec, ok, reason)
	}
}
