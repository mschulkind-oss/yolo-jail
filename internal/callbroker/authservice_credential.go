package callbroker

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// liveAuthServiceGrant re-resolves a workspace's auth_service grant on each live request; a
// variable so a test can stand in for the host config and approval record.
var liveAuthServiceGrant = config.LiveAuthServiceGrant

// loadCredential is the one credential read for an HTTP binding. An auth_service source is
// fetched only after the live allow decision, and only when the launch froze a grant for it
// (GS-D5, default off). The token is returned to the caller alone: it never enters the launch
// input, a pending record, classifier input, or an audit event, and no error below names it.
func (h *CLIHandler) loadCredential(ctx context.Context, spec loopholedecl.CallBrokerHTTPCredential, approvedPaths []string) (string, error) {
	if spec.Source != loopholedecl.CallBrokerHTTPCredentialAuthService {
		return loadHTTPCredential(spec, approvedPaths)
	}
	if !slices.Contains(h.input.GrantedAuthServices, spec.Key) {
		return "", ungrantedAuthServiceError(spec.Key, h.input.AuthServiceApprovalPath)
	}
	// Live re-resolution (GS-D5): an `yolo config apply` revocation refuses the next request.
	if err := liveAuthServiceGrant(h.workspace, spec.Key); err != nil {
		return "", err
	}
	if h.serviceToken == nil {
		return "", errors.New("yolo has no host token source for this pack's auth service, so nothing was sent. This is a yolo bug. Start the jail again and report it at the issues page with yolo --version")
	}
	value, err := h.serviceToken(ctx, spec.Key)
	if err != nil {
		// The provider's own error text is not repeated: a refresh failure may echo token material.
		return "", fmt.Errorf("yolo could not get a token for auth service %q, so nothing was sent. Check its registration with `yolo config set auth_services.%s.type oauth2 --user` on the host, then send the request again", spec.Key, spec.Key)
	}
	if err := checkHTTPCredentialValue(value, spec.Prefix); err != nil {
		return "", err
	}
	return value, nil
}

// ungrantedAuthServiceError names the two host commands that grant the service, the same ones
// config.CheckAuthServiceGrant prints at the workspace gate.
func ungrantedAuthServiceError(service, approvalPath string) error {
	next := fmt.Sprintf("add %q to [requests].auth_services with `yolo request auth_services %s` and allow it in your user config with `yolo allow auth_services on_request %s`, then relaunch", service, service, service)
	if approvalPath != "" {
		next += " (the workspace approval record is " + approvalPath + ")"
	}
	return fmt.Errorf("auth_service %q is not granted to this workspace (default-off), so nothing was sent; %s", service, next)
}
