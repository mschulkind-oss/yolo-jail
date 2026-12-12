package run

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

func proxyLoopholeForUnsetTest() *loopholes.Loophole {
	return &loopholes.Loophole{
		Name: "flapboard", Pack: "flapboard",
		Settings: []loopholedecl.Setting{
			{Key: loopholedecl.SettingKeyHTTPProxyURL, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser, Default: ""},
			{Key: loopholedecl.SettingKeyHTTPProxyTokenFile, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser, Default: ""},
		},
		HTTPProxy: &loopholedecl.HTTPProxy{},
	}
}

func TestUnsetRequiredSettingsAreNamedWithTheCommandThatSetsThem(t *testing.T) {
	lp := proxyLoopholeForUnsetTest()
	supplied := jsonx.NewOrderedMap()
	supplied.Set("url", "http://127.0.0.1:8310")
	got := loopholes.UnsetRequiredSettings(lp, supplied)
	if len(got) != 1 || got[0] != "token_file" {
		t.Fatalf("UnsetRequiredSettings = %v, want [token_file]", got)
	}
	msg := UnsetSettingsMessage(lp, got)
	for _, want := range []string{"flapboard", "token_file", "yolo config set allow.flapboard.token_file <value> --user"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	supplied.Set("token_file", "/x/token")
	if got := loopholes.UnsetRequiredSettings(lp, supplied); len(got) != 0 {
		t.Fatalf("fully set settings reported unset: %v", got)
	}
}

func TestLoopholeWithoutRequiredSettingsIsNeverSkippedForThem(t *testing.T) {
	lp := &loopholes.Loophole{Name: "plain", Settings: []loopholedecl.Setting{
		{Key: "x", Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser, Default: ""}}}
	if skippedForUnsetSettings(lp, jsonx.NewOrderedMap()) {
		t.Fatal("a loophole with no required setting was skipped")
	}
	if !skippedForUnsetSettings(proxyLoopholeForUnsetTest(), jsonx.NewOrderedMap()) {
		t.Fatal("an http_proxy loophole with unset url/token_file was not skipped")
	}
}

// The skip is wired at every site that decides which daemons start.
func TestUnsetSettingsSkipIsCalledAtEveryStartSite(t *testing.T) {
	for _, c := range []struct{ file, fn string }{
		{"loopholesruntime.go", "prepareLoopholeSettingsForStart"},
		{"loopholesruntime.go", "startLoopholesMatching"},
		{"keeper.go", "hostServiceNamesFrom"},
	} {
		body := sourceFunction(t, c.file, c.fn)
		if !strings.Contains(body, "nsetRequiredSettings(") && !strings.Contains(body, "skippedForUnsetSettings(") {
			t.Errorf("%s does not skip loopholes with unset required settings", c.fn)
		}
	}
}
