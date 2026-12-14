package openauthclient

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
)

func TestRunTokenRejectsBroaderCredentialsAndSecretDiagnostics(t *testing.T) {
	for _, field := range []string{"refresh_token", "id_token", "expired", "missing-account"} {
		t.Run(field, func(t *testing.T) {
			socket := clientUnixSocket(t, func(s *hostservice.Session) {
				result := map[string]any{"access_token": "access-secret", "account_id": "account-1", "expires_at": time.Now().Add(time.Hour).UnixMilli(), "generation": 1}
				switch field {
				case "expired":
					result["expires_at"] = int64(1)
				case "missing-account":
					delete(result, "account_id")
				default:
					result[field] = "forbidden-secret"
				}
				s.Stderr("untrusted diagnostic access-secret forbidden-secret\n")
				_ = s.JSON(result)
			})
			var out, errs bytes.Buffer
			rc := RunToken(nil, func(string) string { return socket }, &out, &errs)
			if rc != 1 || out.Len() != 0 {
				t.Fatalf("rc=%d out=%s", rc, out.String())
			}
			for _, secret := range []string{"access-secret", "forbidden-secret"} {
				if strings.Contains(errs.String(), secret) {
					t.Fatal("diagnostic leaked secret")
				}
			}
		})
	}
}
