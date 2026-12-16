package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpsignin"
)

// A server this launch does not share as one-sign-in gets one remediation from `status` and
// from the header refusal: both read mcpsignin.NotOnceAdvice, so neither can drift.
func TestNotOnceRemediationIsOneSourceForStatusAndHeader(t *testing.T) {
	row := mcpsigninNotOnce("slack")
	next, _ := row["next_step"].(string)
	if next != "slack: "+mcpsignin.NotOnceAdvice("slack") {
		t.Fatalf("status next_step %q", next)
	}
	share := mcpauth.Share{Version: 1, Jail: "jail-x", Workspace: t.TempDir(), WrittenAt: time.Now()}
	_, err := mcpauthdaemon.HostHeader(context.Background(), t.TempDir(), share, "slack", nil)
	var refusal *mcpauthdaemon.HeaderRefusal
	if !errors.As(err, &refusal) || refusal.Code != 2 {
		t.Fatalf("header for a server not one-sign-in: %v", err)
	}
	if !strings.Contains(refusal.Message, mcpsignin.NotOnceAdvice("slack")) {
		t.Fatalf("header refusal %q does not carry the shared advice", refusal.Message)
	}
	if strings.Contains(refusal.Message, "\n") || strings.Contains(next, "\n") {
		t.Fatalf("remediation spans lines: %q / %q", refusal.Message, next)
	}
}
