package check

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcoremcp"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestAgentCoreWebSearchCheckReport(t *testing.T) {
	allPacks := packload.Embedded()
	var bedrockPack *packload.Pack
	for _, p := range allPacks {
		if p.Name == "bedrock" {
			bedrockPack = p
			break
		}
	}
	if bedrockPack == nil {
		t.Fatal("shipped bedrock pack not found")
	}
	loaded := []*packload.Pack{bedrockPack}

	t.Run("unset_notes_without_failing_or_warning", func(t *testing.T) {
		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o := &Options{Getenv: func(string) string { return "" }}
		o.agentCoreWebSearchReport(r, loaded, jsonx.NewOrderedMap(), config.NewHydratedEnv())
		got := stripANSI(buf.String())
		if r.failed != 0 || r.warned != 0 {
			t.Errorf("unset gateway: failed=%d warned=%d, want 0/0:\n%s", r.failed, r.warned, got)
		}
		if !strings.Contains(got, agentcoremcp.GatewayEnvVar) {
			t.Errorf("unset gateway note missing %s:\n%s", agentcoremcp.GatewayEnvVar, got)
		}
	})

	t.Run("malformed_url_fails_naming_pattern", func(t *testing.T) {
		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o := &Options{Getenv: func(k string) string {
			if k == agentcoremcp.GatewayEnvVar {
				return "https://example.com/mcp"
			}
			return ""
		}}
		o.agentCoreWebSearchReport(r, loaded, jsonx.NewOrderedMap(), config.NewHydratedEnv())
		got := stripANSI(buf.String())
		if r.failed != 1 {
			t.Errorf("malformed gateway: failed=%d, want 1:\n%s", r.failed, got)
		}
		if !strings.Contains(got, agentcoremcp.GatewayURLPattern) {
			t.Errorf("malformed gateway failure missing pattern %s:\n%s", agentcoremcp.GatewayURLPattern, got)
		}
	})

	t.Run("valid_url_reports_ok_with_host_and_region", func(t *testing.T) {
		var buf bytes.Buffer
		r := newReporter(&buf, false)
		hydrated := config.NewHydratedEnv()
		hydrated.SetPublic(agentcoremcp.GatewayEnvVar,
			"https://gateway-abc.gateway.bedrock-agentcore.eu-west-1.amazonaws.com/mcp",
			config.EnvPlace{})
		o := &Options{Getenv: func(string) string { return "" }}
		o.agentCoreWebSearchReport(r, loaded, jsonx.NewOrderedMap(), hydrated)
		got := stripANSI(buf.String())
		if r.failed != 0 || r.warned != 0 {
			t.Errorf("valid gateway: failed=%d warned=%d, want 0/0:\n%s", r.failed, r.warned, got)
		}
		if !strings.Contains(got, "gateway-abc.gateway.bedrock-agentcore.eu-west-1.amazonaws.com") ||
			!strings.Contains(got, "eu-west-1") {
			t.Errorf("valid gateway ok missing host/region:\n%s", got)
		}
	})

	t.Run("disabled_preset_is_silent", func(t *testing.T) {
		var buf bytes.Buffer
		r := newReporter(&buf, false)
		merged := jsonx.NewOrderedMap()
		mcp := jsonx.NewOrderedMap()
		mcp.Set("agentcore-web-search", "off")
		merged.Set("mcp_servers", mcp)
		o := &Options{Getenv: func(string) string { return "https://bad.example/mcp" }}
		o.agentCoreWebSearchReport(r, loaded, merged, config.NewHydratedEnv())
		if buf.Len() != 0 || r.failed != 0 {
			t.Errorf("disabled preset must be silent, got failed=%d output=%q", r.failed, buf.String())
		}
	})
}
