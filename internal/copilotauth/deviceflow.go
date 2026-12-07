package copilotauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	GitHubDeviceFlowClientID = "Iv1.b507a08c87ecfe98"
	GitHubDeviceFlowScope    = "read:user"
)

// DeviceCodeResponse is the response from GitHub's /login/device/code endpoint.
type DeviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// DeviceFlowClient runs GitHub's OAuth Device Flow against github.com or a
// GitHub Enterprise Server domain.
type DeviceFlowClient struct {
	// DeviceCodeURL and AccessTokenURL override the GitHub endpoints for tests.
	DeviceCodeURL  string
	AccessTokenURL string
	Client         *http.Client
	// Wait pauses between polls. Defaults to a context-aware timer.
	Wait func(ctx context.Context, d time.Duration) error
}

func (c DeviceFlowClient) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: DefaultUpstreamTimeout}
}

func (c DeviceFlowClient) wait(ctx context.Context, d time.Duration) error {
	if c.Wait != nil {
		return c.Wait(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c DeviceFlowClient) deviceCodeURL(enterpriseDomain string) string {
	if c.DeviceCodeURL != "" {
		return c.DeviceCodeURL
	}
	domain := "github.com"
	if enterpriseDomain != "" {
		domain = enterpriseDomain
	}
	return "https://" + domain + "/login/device/code"
}

func (c DeviceFlowClient) accessTokenURL(enterpriseDomain string) string {
	if c.AccessTokenURL != "" {
		return c.AccessTokenURL
	}
	domain := "github.com"
	if enterpriseDomain != "" {
		domain = enterpriseDomain
	}
	return "https://" + domain + "/login/oauth/access_token"
}

// RequestDeviceCode initiates the GitHub Device Flow and returns the user code
// and verification URI to display to the operator.
func (c DeviceFlowClient) RequestDeviceCode(ctx context.Context, enterpriseDomain string) (DeviceCodeResponse, error) {
	payload, err := json.Marshal(map[string]string{
		"client_id": GitHubDeviceFlowClientID,
		"scope":     GitHubDeviceFlowScope,
	})
	if err != nil {
		return DeviceCodeResponse{}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, DefaultUpstreamTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.deviceCodeURL(enterpriseDomain), bytes.NewReader(payload))
	if err != nil {
		return DeviceCodeResponse{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", CopilotHeaders["User-Agent"])

	resp, err := c.client().Do(req)
	if err != nil {
		return DeviceCodeResponse{}, fmt.Errorf("request GitHub device code: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxStateReadBytes))
	if err != nil {
		return DeviceCodeResponse{}, fmt.Errorf("read GitHub device code response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return DeviceCodeResponse{}, fmt.Errorf("GitHub device code endpoint returned HTTP %d", resp.StatusCode)
	}

	var decoded DeviceCodeResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return DeviceCodeResponse{}, fmt.Errorf("decode GitHub device code response: %w", err)
	}
	if decoded.DeviceCode == "" || decoded.UserCode == "" || decoded.VerificationURI == "" {
		return DeviceCodeResponse{}, errors.New("GitHub device code response omitted required fields")
	}
	return decoded, nil
}

type accessTokenPollResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	Interval         int    `json:"interval"`
}

// PollAccessToken polls GitHub's /login/oauth/access_token until an access
// token is granted, the device code expires, authorization is denied, or ctx is
// cancelled.
func (c DeviceFlowClient) PollAccessToken(ctx context.Context, enterpriseDomain string, code DeviceCodeResponse) (string, error) {
	interval := time.Duration(code.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	expiresIn := time.Duration(code.ExpiresIn) * time.Second
	if expiresIn <= 0 {
		expiresIn = 15 * time.Minute
	}

	pollCtx, cancel := context.WithTimeout(ctx, expiresIn)
	defer cancel()

	payload, err := json.Marshal(map[string]string{
		"client_id":   GitHubDeviceFlowClientID,
		"device_code": code.DeviceCode,
		"grant_type":  "urn:ietf:params:oauth:grant-type:device_code",
	})
	if err != nil {
		return "", err
	}

	endpoint := c.accessTokenURL(enterpriseDomain)
	for {
		if err := c.wait(pollCtx, interval); err != nil {
			if errors.Is(pollCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				return "", errors.New("GitHub device code expired; run `yolo copilot-auth login` again")
			}
			return "", err
		}

		reqCtx, reqCancel := context.WithTimeout(pollCtx, DefaultUpstreamTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			reqCancel()
			return "", err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", CopilotHeaders["User-Agent"])

		resp, err := c.client().Do(req)
		if err != nil {
			reqCancel()
			if errors.Is(pollCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				return "", errors.New("GitHub device code expired; run `yolo copilot-auth login` again")
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("poll GitHub access token: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxStateReadBytes))
		resp.Body.Close()
		reqCancel()
		if readErr != nil {
			return "", fmt.Errorf("read GitHub access token response: %w", readErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("GitHub access token endpoint returned HTTP %d", resp.StatusCode)
		}

		var decoded accessTokenPollResponse
		if err := json.Unmarshal(body, &decoded); err != nil {
			return "", fmt.Errorf("decode GitHub access token response: %w", err)
		}
		if decoded.AccessToken != "" {
			return decoded.AccessToken, nil
		}
		switch decoded.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			if decoded.Interval > 0 {
				interval = time.Duration(decoded.Interval) * time.Second
			} else {
				interval += 5 * time.Second
			}
			continue
		case "expired_token":
			return "", errors.New("GitHub device code expired; run `yolo copilot-auth login` again")
		case "access_denied":
			return "", errors.New("GitHub device authorization was denied")
		case "":
			return "", errors.New("GitHub access token response omitted access_token")
		default:
			if decoded.ErrorDescription != "" {
				return "", fmt.Errorf("GitHub device flow failed (%s): %s", decoded.Error, decoded.ErrorDescription)
			}
			return "", fmt.Errorf("GitHub device flow failed: %s", decoded.Error)
		}
	}
}

// RunDeviceFlow requests a device code, invokes notify so the caller can
// display the user code and verification URI, and polls for the OAuth token.
func (c DeviceFlowClient) RunDeviceFlow(ctx context.Context, enterpriseDomain string, notify func(DeviceCodeResponse)) (string, error) {
	code, err := c.RequestDeviceCode(ctx, enterpriseDomain)
	if err != nil {
		return "", err
	}
	if notify != nil {
		notify(code)
	}
	return c.PollAccessToken(ctx, enterpriseDomain, code)
}
