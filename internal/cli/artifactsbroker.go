package cli

// artifactsbroker.go is `yolo artifacts list` and `ensure` in a jail whose shared-artifact broker
// answers (docs/design/shared-data-artifacts.md SDA-D3): the host reads the config and writes the
// store, and the jail reads the result through its read-only mount of that store.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// artifactsDialTimeout bounds one connection to the broker. An ensure itself has no bound: it lasts
// as long as the host's download, and Ctrl-C ends it.
const artifactsDialTimeout = 10 * time.Second

// artifactsBrokerEndpoint is where this jail's artifact broker is published, "" on a host and in a
// jail that has none. The live directory answers first, and is asked at every call.
func artifactsBrokerEndpoint() string {
	if !config.InJail() {
		return ""
	}
	return svcendpoint.ResolveEndpoint(sharedartifacts.BrokerName, os.Getenv(paths.SharedArtifactsEndpointEnv))
}

// brokerServes names the subcommands the broker answers in a jail.
func brokerServes(sub string) bool { return sub == "list" || sub == "ls" || sub == "ensure" }

// askArtifactsBroker sends one request and decodes the answer into dst; the broker's own refusal is
// the error.
func askArtifactsBroker(endpoint, method, route string, body, dst any) error {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(raw)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The host is a placeholder: the client dials the endpoint file whatever the URL says.
	req, err := http.NewRequestWithContext(ctx, method, "http://shared-artifacts"+route, payload)
	if err != nil {
		return err
	}
	client := sharedartifacts.NewLoopbackTLSClient(endpoint, artifactsDialTimeout)
	client.Timeout = 0
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("interrupted")
		}
		return fmt.Errorf("could not reach the artifact broker: %w; run `yolo config apply` on the host to see its state", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var refused struct {
			Message string `json:"message"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&refused); err != nil || refused.Message == "" {
			return fmt.Errorf("the artifact broker answered HTTP %d; run `yolo config apply` on the host to see its state", resp.StatusCode)
		}
		return fmt.Errorf("%s", termsafe.Visible(refused.Message))
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return fmt.Errorf("the artifact broker's answer does not decode: %w", err)
	}
	return nil
}

func brokerArtifactsList(out, errw io.Writer, endpoint string, jsonOut bool) int {
	var resp struct {
		Catalogs  []config.ArtifactCatalogConfig `json:"catalogs"`
		Artifacts []artifactListItem             `json:"artifacts"`
	}
	if err := askArtifactsBroker(endpoint, http.MethodGet, "/v1/list", nil, &resp); err != nil {
		fmt.Fprintf(errw, "yolo artifacts list: %v\n", err)
		return 1
	}
	return printArtifactsList(out, resp.Catalogs, resp.Artifacts, jsonOut)
}

func brokerArtifactsEnsure(out, errw io.Writer, endpoint string, req sharedartifacts.BrokerEnsureRequest, jsonOut bool) int {
	var resp sharedartifacts.BrokerEnsureResponse
	err := askArtifactsBroker(endpoint, http.MethodPost, "/v1/ensure", req, &resp)
	if err == nil {
		err = sharedartifacts.ValidateDigest(resp.Digest)
	}
	if err != nil {
		fmt.Fprintf(errw, "yolo artifacts ensure: %v\n", err)
		return 1
	}
	return printArtifactsEnsured(out, req.Ref,
		sharedartifacts.EnsureResult{Digest: resp.Digest, Tier: resp.Tier, SizeBytes: resp.SizeBytes,
			CacheHit: resp.CacheHit, TrustClass: resp.TrustClass},
		sharedartifacts.ExposeResult{Mode: sharedartifacts.ModeRO, Path: jailArtifactPath(resp.Tier, resp.Digest)}, jsonOut)
}

// jailArtifactPath is where the jail sees an artifact, by its tier and digest. The broker's own path
// is the host's and names nothing in the jail. The tier folders are the launch's mounts
// (sharedArtifactsPlan.containerMountArgs).
func jailArtifactPath(tier sharedartifacts.TierName, digest string) string {
	root := paths.JailSharedArtifactsDir
	if tier == sharedartifacts.TierFast || tier == sharedartifacts.TierCold {
		root = path.Join(root, string(tier))
	}
	return path.Join(root, "sha256", digest)
}
