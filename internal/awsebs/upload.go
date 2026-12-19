package awsebs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	BlockSize          = 512 * 1024
	DefaultConcurrency = 16
	MaxConcurrency     = 32
	DefaultMaxVolumeGB = 200
	gib                = int64(1024 * 1024 * 1024)
)

type Tag struct{ Key, Value string }

type UploadRequest struct {
	WorkspaceRoot    string
	FileRelPath      string
	ChangedFromRel   string
	ParentSnapshotID string
	VolumeSizeGiB    int64
	MaxVolumeGB      int
	Description      string
	TimeoutMinutes   int
	Concurrency      int
	// Tags carries the caller's mandatory fence tags and ExpiresAt.
	Tags        []Tag
	Region      string
	Credentials Credentials
	EndpointURL string
	HTTPClient  *http.Client
	Progress    io.Writer
}

type UploadResult struct {
	SnapshotID     string `json:"SnapshotId"`
	VolumeSize     int64  `json:"VolumeSize"`
	BlockSize      int    `json:"BlockSize"`
	BlocksTotal    int64  `json:"BlocksTotal"`
	BlocksUploaded int64  `json:"BlocksUploaded"`
	BlocksSkipped  int64  `json:"BlocksSkipped"`
	Status         string `json:"Status"`
}

func openConfinedWorkspaceFile(workspaceRoot, relPath string) (*os.File, os.FileInfo, error) {
	if relPath == "" || filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "file://") || strings.ContainsRune(relPath, 0) {
		return nil, nil, fmt.Errorf("invalid workspace file %q; provide a workspace-relative regular file", relPath)
	}
	for _, segment := range strings.Split(filepath.ToSlash(relPath), "/") {
		if segment == ".." {
			return nil, nil, fmt.Errorf("workspace traversal is not allowed; provide a file inside the workspace")
		}
	}
	root, err := os.OpenRoot(workspaceRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("open workspace: %w; check the workspace directory", err)
	}
	defer root.Close()
	file, err := root.Open(relPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open workspace file %q: %w; choose a readable file confined to the workspace", relPath, err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, fmt.Errorf("stat workspace file: %w; choose a readable regular file", err)
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, fmt.Errorf("workspace file %q is not a regular file; choose a raw image file", relPath)
	}
	return file, info, nil
}

// Upload streams a raw image into a new EBS snapshot. The caller supplies the
// fence's credentials, region and mandatory tags; this package does not infer policy.
func Upload(ctx context.Context, in UploadRequest) (UploadResult, error) {
	var result UploadResult
	file, info, err := openConfinedWorkspaceFile(in.WorkspaceRoot, in.FileRelPath)
	if err != nil {
		return result, err
	}
	defer file.Close()
	var previous *os.File
	if in.ChangedFromRel != "" {
		previous, _, err = openConfinedWorkspaceFile(in.WorkspaceRoot, in.ChangedFromRel)
		if err != nil {
			return result, err
		}
		defer previous.Close()
	}
	derived := info.Size() / gib
	if info.Size()%gib != 0 {
		derived++
	}
	if derived < 1 {
		derived = 1
	}
	if in.VolumeSizeGiB == 0 {
		in.VolumeSizeGiB = derived
	}
	capGB := in.MaxVolumeGB
	if capGB <= 0 {
		capGB = DefaultMaxVolumeGB
	}
	if in.VolumeSizeGiB < derived || in.VolumeSizeGiB > int64(capGB) {
		return result, fmt.Errorf("volume size %d GiB must be at least %d GiB and at most the fence cap %d GiB; choose a smaller image or a permitted volume size", in.VolumeSizeGiB, derived, capGB)
	}
	if in.TimeoutMinutes != 0 && (in.TimeoutMinutes < 10 || in.TimeoutMinutes > 4320) {
		return result, fmt.Errorf("snapshot timeout must be 10..4320 minutes; choose a timeout in that range")
	}
	if in.ParentSnapshotID != "" && !validSnapshotID(in.ParentSnapshotID) {
		return result, fmt.Errorf("invalid parent snapshot ID; provide a snap- identifier")
	}
	if in.Region == "" || in.Credentials.AccessKeyID == "" || in.Credentials.SecretAccessKey == "" {
		return result, fmt.Errorf("EBS upload requires a region and credentials; resolve the AWS fence credentials first")
	}
	if in.Concurrency == 0 {
		in.Concurrency = DefaultConcurrency
	}
	if in.Concurrency < 1 {
		in.Concurrency = 1
	}
	if in.Concurrency > MaxConcurrency {
		in.Concurrency = MaxConcurrency
	}
	if in.EndpointURL == "" {
		in.EndpointURL = "https://ebs." + in.Region + ".amazonaws.com"
	}
	endpoint, err := url.Parse(in.EndpointURL)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.User != nil {
		return result, fmt.Errorf("invalid EBS endpoint; supply an HTTP(S) endpoint without query, fragment or credentials")
	}
	client := in.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	api := ebsClient{endpoint: strings.TrimRight(in.EndpointURL, "/"), region: in.Region, creds: in.Credentials, http: client}
	// Collect parent allocation before creating a snapshot so a list failure does
	// not leave an unnecessary incomplete snapshot behind.
	var parentBlocks map[int64]bool
	if previous == nil && in.ParentSnapshotID != "" {
		parentBlocks, err = api.listBlocks(ctx, in.ParentSnapshotID)
		if err != nil {
			return result, err
		}
	}
	start := struct {
		VolumeSize       int64
		ParentSnapshotID string `json:"ParentSnapshotId,omitempty"`
		Tags             []Tag
		Description      string `json:",omitempty"`
		Timeout          int    `json:",omitempty"`
	}{in.VolumeSizeGiB, in.ParentSnapshotID, in.Tags, in.Description, in.TimeoutMinutes}
	body, err := json.Marshal(start)
	if err != nil {
		return result, err
	}
	if err := api.request(ctx, http.MethodPost, "/snapshots", body, nil, &result, false); err != nil {
		return result, err
	}
	if !validSnapshotID(result.SnapshotID) || result.BlockSize != BlockSize || result.VolumeSize != in.VolumeSizeGiB {
		return result, fmt.Errorf("EBS StartSnapshot returned an invalid ID, block size or volume size; inspect the incomplete snapshot before retrying")
	}
	result.BlocksTotal = info.Size() / BlockSize
	if info.Size()%BlockSize != 0 {
		result.BlocksTotal++
	}
	if in.Progress != nil {
		fmt.Fprintf(in.Progress, "Uploading %d blocks to %s\n", result.BlocksTotal, result.SnapshotID)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type block struct {
		index int64
		data  []byte
	}
	jobs := make(chan block)
	var workers sync.WaitGroup
	var firstErr error
	var failOnce sync.Once
	fail := func(err error) { failOnce.Do(func() { firstErr = err; cancel() }) }
	var uploaded atomic.Int64
	for range in.Concurrency {
		workers.Go(func() {
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				digest := sha256.Sum256(job.data)
				headers := http.Header{}
				headers.Set("Content-Type", "application/octet-stream")
				headers.Set("X-Amz-Data-Length", strconv.Itoa(BlockSize))
				headers.Set("X-Amz-Checksum", base64.StdEncoding.EncodeToString(digest[:]))
				headers.Set("X-Amz-Checksum-Algorithm", "SHA256")
				path := "/snapshots/" + result.SnapshotID + "/blocks/" + strconv.FormatInt(job.index, 10)
				if err := api.request(ctx, http.MethodPut, path, job.data, headers, nil, true); err != nil {
					fail(err)
					return
				}
				uploaded.Add(1)
			}
		})
	}
produce:
	for index := int64(0); index < result.BlocksTotal; index++ {
		if ctx.Err() != nil {
			break
		}
		data, err := readBlock(file, index)
		if err != nil {
			fail(err)
			break
		}
		skip := false
		if previous != nil {
			old, err := readBlock(previous, index)
			if err != nil {
				fail(err)
				break
			}
			skip = bytes.Equal(data, old)
		} else {
			skip = allZero(data) && !parentBlocks[index]
		}
		if skip {
			result.BlocksSkipped++
			continue
		}
		select {
		case jobs <- block{index, data}:
		case <-ctx.Done():
			break produce
		}
	}
	close(jobs)
	workers.Wait()
	result.BlocksUploaded = uploaded.Load()
	if firstErr != nil {
		return result, firstErr
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	headers := http.Header{}
	// CompleteSnapshot requires ChangedBlocksCount in a header, with no hyphen
	// between Blocks and Count. The aggregate checksum headers are optional.
	headers.Set("X-Amz-ChangedBlocksCount", strconv.FormatInt(result.BlocksUploaded, 10))
	var completed struct{ Status string }
	if err := api.request(ctx, http.MethodPost, "/snapshots/completion/"+result.SnapshotID, nil, headers, &completed, false); err != nil {
		return result, err
	}
	result.Status = completed.Status
	if in.Progress != nil {
		fmt.Fprintf(in.Progress, "%s: %d blocks uploaded, %d skipped (%s)\n", result.SnapshotID, result.BlocksUploaded, result.BlocksSkipped, result.Status)
	}
	return result, nil
}

func validSnapshotID(id string) bool {
	if !strings.HasPrefix(id, "snap-") || len(id) == 5 {
		return false
	}
	for _, c := range id[5:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func readBlock(file *os.File, index int64) ([]byte, error) {
	data := make([]byte, BlockSize)
	if _, err := file.ReadAt(data, index*BlockSize); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read image block %d: %w; check the image remains readable", index, err)
	}
	return data, nil
}

func allZero(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}

type ebsClient struct {
	endpoint, region string
	creds            Credentials
	http             *http.Client
}

func (api *ebsClient) listBlocks(ctx context.Context, parent string) (map[int64]bool, error) {
	blocks := make(map[int64]bool)
	seenTokens := make(map[string]bool)
	token := ""
	for {
		path := "/snapshots/" + parent + "/blocks"
		if token != "" {
			path += "?nextToken=" + url.QueryEscape(token)
		}
		var page struct {
			Blocks    []struct{ BlockIndex int64 }
			NextToken string
		}
		if err := api.request(ctx, http.MethodGet, path, nil, nil, &page, false); err != nil {
			return nil, err
		}
		for _, block := range page.Blocks {
			blocks[block.BlockIndex] = true
		}
		if page.NextToken == "" {
			return blocks, nil
		}
		if seenTokens[page.NextToken] {
			return nil, fmt.Errorf("EBS repeated a pagination token; retry listing the parent snapshot")
		}
		seenTokens[page.NextToken] = true
		token = page.NextToken
	}
}

// request retries only idempotent block PUTs, up to five retries after the first
// attempt. Start/complete are never replayed after an ambiguous transport error.
func (api *ebsClient) request(ctx context.Context, method, path string, body []byte, headers http.Header, out any, retry bool) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, api.endpoint+path, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("build EBS request: %w; check the endpoint URL", err)
		}
		if headers != nil {
			req.Header = headers.Clone()
		}
		if req.Header.Get("Content-Type") == "" && len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		if err := SignRequest(req, body, api.region, api.creds, time.Now()); err != nil {
			return err
		}
		response, err := api.http.Do(req)
		shouldRetry := false
		if err != nil {
			shouldRetry = transientTransportError(err)
		} else {
			shouldRetry = response.StatusCode == 429 || response.StatusCode == 500 || response.StatusCode == 502 || response.StatusCode == 503 || response.StatusCode == 504
			if response.StatusCode >= 200 && response.StatusCode < 300 {
				if out != nil {
					err = json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(out)
				} else {
					_, err = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<20))
				}
				response.Body.Close()
				if err == nil {
					return nil
				}
				shouldRetry = transientTransportError(err)
				err = fmt.Errorf("read EBS %s response: %w", method, err)
			} else {
				detail := api.errorDetail(response.Body)
				response.Body.Close()
				err = fmt.Errorf("EBS %s %s returned HTTP %d%s", method, req.URL.Path, response.StatusCode, detail)
			}
		}
		if !retry || !shouldRetry || attempt >= 5 {
			return fmt.Errorf("%w; check AWS access and the snapshot state before retrying", err)
		}
		timer := time.NewTimer((100 * time.Millisecond) << attempt)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func transientTransportError(err error) bool {
	var netErr net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		(errors.As(err, &netErr) && netErr.Timeout())
}

// errorDetail exposes only the API's diagnostic fields, never the raw body or
// headers. Bound the body and fields, redact signing credentials, and quote
// non-ASCII/control bytes so a remote error cannot inject terminal commands.
func (api *ebsClient) errorDetail(body io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(body, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return ""
	}
	var response struct{ Message, Reason string }
	if json.Unmarshal(data, &response) != nil {
		return ""
	}
	var fields []string
	for _, field := range []struct{ name, value string }{{"Message", response.Message}, {"Reason", response.Reason}} {
		value := field.value
		for _, credential := range []string{api.creds.AccessKeyID, api.creds.SecretAccessKey, api.creds.SessionToken} {
			if credential != "" {
				value = strings.ReplaceAll(value, credential, "[REDACTED]")
			}
		}
		if value == "" {
			continue
		}
		if len(value) > 512 {
			value = value[:512] + "..."
		}
		fields = append(fields, field.name+"="+strconv.QuoteToASCII(value))
	}
	if len(fields) == 0 {
		return ""
	}
	return ": " + strings.Join(fields, ", ")
}
