package httpauthproxy

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// This is an offline model of the agreed, not-yet-implemented Flapboard v1
// receiver contract. It is deliberately test-only, never a Yolo trust policy.
func fakeFlapboardV1Identity(r *http.Request) (map[string]string, int) {
	switch r.Header.Get("Authorization") {
	case "Bearer synthetic-direct-client-token":
		return nil, http.StatusOK // ordinary authority ignores all jail metadata
	case "Bearer synthetic-host-integration-token":
	default:
		return nil, http.StatusUnauthorized
	}
	present := false
	values := map[string]string{}
	for _, key := range []string{"X-Flapboard-Jail-ID", "X-Flapboard-Workspace-Name", "X-Yolo-Jail-ID", "X-Yolo-Workspace-Name"} {
		headers := r.Header.Values(key)
		if len(headers) == 0 {
			continue
		}
		present = true
		if len(headers) != 1 {
			return nil, http.StatusBadRequest
		}
		values[key] = headers[0]
	}
	if !present {
		return nil, http.StatusOK
	}
	resolve := func(canonical, alias string) (string, bool) {
		c, hasC := values[canonical]
		a, hasA := values[alias]
		if hasC && hasA && c != a {
			return "", false
		}
		if hasC {
			return c, true
		}
		return a, true
	}
	jail, ok := resolve("X-Flapboard-Jail-ID", "X-Yolo-Jail-ID")
	if !ok || !regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`).MatchString(jail) {
		return nil, http.StatusBadRequest
	}
	workspace, ok := resolve("X-Flapboard-Workspace-Name", "X-Yolo-Workspace-Name")
	if !ok || utf8.RuneCountInString(workspace) > 128 {
		return nil, http.StatusBadRequest
	}
	for _, ch := range workspace {
		if !unicode.IsPrint(ch) || unicode.IsControl(ch) {
			return nil, http.StatusBadRequest
		}
	}
	// The optional label is display-only. X-Actor remains a separate claimed actor.
	return map[string]string{"host_id": "host-integration", "jail_id": jail, "workspace_name": workspace}, http.StatusOK
}

func TestFlapboardV1OfflineMetadataContract(t *testing.T) {
	for _, tc := range []struct {
		name, token string
		headers     http.Header
		status      int
		jail        string
	}{
		{"canonical", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"jail-1"}}, 200, "jail-1"},
		{"legacy alias", "synthetic-host-integration-token", http.Header{"X-Yolo-Jail-Id": {"jail-1"}, "X-Yolo-Workspace-Name": {"display"}}, 200, "jail-1"},
		{"matching aliases", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"jail-1"}, "X-Yolo-Jail-Id": {"jail-1"}}, 200, "jail-1"},
		{"jail alias conflict", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"jail-1"}, "X-Yolo-Jail-Id": {"forged"}}, 400, ""},
		{"label alias conflict", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"jail-1"}, "X-Flapboard-Workspace-Name": {"one"}, "X-Yolo-Workspace-Name": {"two"}}, 400, ""},
		{"duplicate", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"jail-1", "jail-1"}}, 400, ""},
		{"malformed", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"bad/id"}}, 400, ""},
		{"too long", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {strings.Repeat("a", 129)}}, 400, ""},
		{"partial", "synthetic-host-integration-token", http.Header{"X-Flapboard-Workspace-Name": {"display"}}, 400, ""},
		{"label control", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"jail-1"}, "X-Flapboard-Workspace-Name": {"bad\tlabel"}}, 400, ""},
		{"label too long", "synthetic-host-integration-token", http.Header{"X-Flapboard-Jail-Id": {"jail-1"}, "X-Flapboard-Workspace-Name": {strings.Repeat("a", 129)}}, 400, ""},
		{"absent metadata", "synthetic-host-integration-token", nil, 200, ""},
		{"ordinary token ignores malformed metadata", "synthetic-direct-client-token", http.Header{"X-Flapboard-Jail-Id": {"bad/id", "duplicate"}}, 200, ""},
		{"missing bearer", "", nil, 401, ""},
		{"wrong bearer", "wrong", nil, 401, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, "http://offline.invalid/v1/projects", nil)
			req.Header = tc.headers.Clone()
			if req.Header == nil {
				req.Header = http.Header{}
			}
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			identity, status := fakeFlapboardV1Identity(req)
			if status != tc.status || identity["jail_id"] != tc.jail {
				t.Fatalf("status/identity = %d/%v, want %d/%q", status, identity, tc.status, tc.jail)
			}
			if tc.jail != "" && identity["host_id"] != "host-integration" {
				t.Fatal("host identity did not come from named token")
			}
		})
	}
}
