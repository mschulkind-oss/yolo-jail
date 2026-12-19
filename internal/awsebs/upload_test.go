package awsebs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

var testCredentials = Credentials{"access", "secret", "session"}

func TestSignRequestCanonicalHeaders(t *testing.T) {
	req, err := http.NewRequest(http.MethodPut, "https://ebs.us-east-1.amazonaws.com/snapshots/snap-test/blocks/0?z=%2F&a=last&space=a+b&a-=punct&a=first", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Amz-Checksum", "abc=")
	req.Header.Set("X-Amz-Checksum-Algorithm", "SHA256")
	req.Header.Set("X-Amz-Data-Length", "524288")
	req.Header.Set("X-Amz-ChangedBlocksCount", "2")
	req.Header["X-Amz-Meta-Test"] = []string{"  one \t two  ", "three"}
	now := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := SignRequest(req, []byte("payload"), "us-east-1", testCredentials, now); err != nil {
		t.Fatal(err)
	}
	want := "AWS4-HMAC-SHA256 Credential=access/20240102/us-east-1/ebs/aws4_request, SignedHeaders=host;x-amz-changedblockscount;x-amz-checksum;x-amz-checksum-algorithm;x-amz-content-sha256;x-amz-data-length;x-amz-date;x-amz-meta-test;x-amz-security-token, Signature=a55564fe517452aa1ff627c057bdd7a812b06c5784bb03545c6c51c295971ea5"
	// Fixed vector computed independently from an explicit canonical request.
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization:\n%s\nwant:\n%s", got, want)
	}
	if req.Header.Get("X-Amz-Date") != "20240102T030405Z" || req.Header.Get("X-Amz-Security-Token") != "session" {
		t.Fatalf("signing headers: %v", req.Header)
	}
	digest := sha256.Sum256([]byte("payload"))
	if req.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(digest[:]) {
		t.Fatal("payload digest mismatch")
	}
	if err := SignRequest(req, nil, "us-east-1", Credentials{"access", "secret", ""}, now); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("X-Amz-Security-Token") != "" || strings.Contains(req.Header.Get("Authorization"), "x-amz-security-token") {
		t.Fatal("stale session token retained")
	}
}

func TestSignRequestCanonicalPathAndQuery(t *testing.T) {
	sign := func(rawURL string) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := SignRequest(req, nil, "us-east-1", testCredentials, time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
		return req.Header.Get("Authorization")
	}
	if sign("https://example.com/a%20b/%2F?b=two+words&a=2&a=1") != sign("https://example.com/a%20b/%2F?a=1&b=two%20words&a=2") {
		t.Fatal("query ordering or space encoding changes signature")
	}
	if sign("https://example.com/a%20b/%2F") == sign("https://example.com/a%20b//") {
		t.Fatal("escaped slash treated as path separator")
	}
	if sign("https://example.com") != sign("https://example.com/") {
		t.Fatal("empty path is not canonical slash")
	}
}

type uploadFixture struct {
	t              *testing.T
	server         *httptest.Server
	mu             sync.Mutex
	start          map[string]json.RawMessage
	blocks         map[int64][]byte
	completedCount string
	listTokens     []string
	parentPages    bool
	putStatuses    []int
	attempts       int
}

func newUploadFixture(t *testing.T) *uploadFixture {
	t.Helper()
	f := &uploadFixture{t: t, blocks: make(map[int64][]byte)}
	f.server = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(f.server.Close)
	return f
}

func (f *uploadFixture) serveHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
		w.WriteHeader(500)
		return
	}
	digest := sha256.Sum256(body)
	if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(digest[:]) {
		f.t.Error("bad signed payload hash")
	}
	if !strings.Contains(r.Header.Get("Authorization"), "/us-east-1/ebs/aws4_request, SignedHeaders=host;") {
		f.t.Error("missing EBS authorization")
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/snapshots":
		if err := json.Unmarshal(body, &f.start); err != nil {
			f.t.Error(err)
		}
		fmt.Fprint(w, `{"SnapshotId":"snap-new","BlockSize":524288,"VolumeSize":1,"Status":"pending"}`)
	case r.Method == http.MethodGet && r.URL.Path == "/snapshots/snap-parent/blocks":
		if !f.parentPages {
			f.t.Error("unexpected parent block listing")
		}
		token := r.URL.Query().Get("nextToken")
		f.listTokens = append(f.listTokens, token)
		switch token {
		case "":
			fmt.Fprint(w, `{"Blocks":[{"BlockIndex":0}],"NextToken":"page +/2"}`)
		case "page +/2":
			fmt.Fprint(w, `{"Blocks":[{"BlockIndex":2}]}`)
		default:
			f.t.Errorf("unexpected token %q", token)
			w.WriteHeader(400)
		}
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/snapshots/snap-new/blocks/"):
		f.attempts++
		if len(body) != BlockSize || r.Header.Get("X-Amz-Data-Length") != strconv.Itoa(BlockSize) {
			f.t.Error("wrong block length")
		}
		if r.Header.Get("X-Amz-Checksum") != base64.StdEncoding.EncodeToString(digest[:]) || r.Header.Get("X-Amz-Checksum-Algorithm") != "SHA256" {
			f.t.Error("bad block checksum")
		}
		if r.Header.Get("Content-Type") != "application/octet-stream" {
			f.t.Error("wrong block content type")
		}
		if !strings.Contains(r.Header.Get("Authorization"), "x-amz-checksum;") || !strings.Contains(r.Header.Get("Authorization"), "x-amz-data-length;") {
			f.t.Error("unsigned block headers")
		}
		if len(f.putStatuses) > 0 {
			status := f.putStatuses[0]
			f.putStatuses = f.putStatuses[1:]
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
		}
		index, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/snapshots/snap-new/blocks/"), 10, 64)
		if err != nil {
			f.t.Error(err)
		}
		f.blocks[index] = body
		fmt.Fprint(w, `{}`)
	case r.Method == http.MethodPost && r.URL.Path == "/snapshots/completion/snap-new":
		f.completedCount = r.Header.Get("X-Amz-ChangedBlocksCount")
		if f.completedCount != strconv.Itoa(len(f.blocks)) {
			f.t.Errorf("completion count %q does not match %d written blocks", f.completedCount, len(f.blocks))
		}
		if len(body) != 0 || r.ContentLength != 0 {
			f.t.Error("CompleteSnapshot must have no body")
		}
		for _, key := range []string{"X-Amz-Changedblocks-Count", "X-Amz-Checksum", "X-Amz-Checksum-Algorithm", "X-Amz-Checksum-Aggregation-Method"} {
			if r.Header.Get(key) != "" {
				f.t.Errorf("unexpected completion header %s", key)
			}
		}
		verifyCompleteSnapshotSignature(f.t, r)
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"Status":"completed"}`)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		w.WriteHeader(400)
	}
}

func imageRequest(t *testing.T, f *uploadFixture, image []byte) UploadRequest {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "image.raw"), image, 0o600); err != nil {
		t.Fatal(err)
	}
	return UploadRequest{WorkspaceRoot: dir, FileRelPath: "image.raw", Region: "us-east-1", Credentials: testCredentials, EndpointURL: f.server.URL, HTTPClient: f.server.Client(), Tags: []Tag{{"Owner", "fence-owner"}, {"ExpiresAt", "2027-01-01T00:00:00Z"}}}
}

func TestUploadSparseBlocks(t *testing.T) {
	f := newUploadFixture(t)
	image := make([]byte, 2*BlockSize+3)
	image[0], image[2*BlockSize] = 17, 23
	in := imageRequest(t, f, image)
	in.Description, in.TimeoutMinutes = "test image", 60
	var progress bytes.Buffer
	in.Progress = &progress
	got, err := Upload(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := UploadResult{"snap-new", 1, BlockSize, 3, 2, 1, "completed"}
	if got != want {
		t.Fatalf("result: %+v, want %+v", got, want)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.blocks) != 2 || f.blocks[0][0] != 17 || f.blocks[2][0] != 23 || !allZero(f.blocks[2][3:]) {
		t.Fatal("wrong uploaded blocks or partial-block padding")
	}
	if f.completedCount != "2" {
		t.Fatalf("completion count: %q", f.completedCount)
	}
	var tags []Tag
	if err := json.Unmarshal(f.start["Tags"], &tags); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tags, in.Tags) {
		t.Fatalf("fence tags lost: %+v", tags)
	}
	if string(f.start["VolumeSize"]) != "1" || string(f.start["Description"]) != `"test image"` || string(f.start["Timeout"]) != "60" {
		t.Fatalf("start body: %v", f.start)
	}
	if _, ok := f.start["ParentSnapshotId"]; ok {
		t.Fatal("unexpected parent")
	}
	if !strings.Contains(progress.String(), "2 blocks uploaded, 1 skipped") {
		t.Fatalf("progress: %s", progress.String())
	}
}

func TestUploadParentSnapshotClearsAllocatedZeroBlocks(t *testing.T) {
	f := newUploadFixture(t)
	f.parentPages = true
	image := make([]byte, 4*BlockSize)
	image[BlockSize] = 99
	in := imageRequest(t, f, image)
	in.ParentSnapshotID = "snap-parent"
	got, err := Upload(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.BlocksUploaded != 3 || got.BlocksSkipped != 1 {
		t.Fatalf("result: %+v", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !reflect.DeepEqual(f.listTokens, []string{"", "page +/2"}) {
		t.Fatalf("pagination: %v", f.listTokens)
	}
	if len(f.blocks) != 3 || len(f.blocks[0]) != BlockSize || !allZero(f.blocks[0]) || len(f.blocks[2]) != BlockSize || !allZero(f.blocks[2]) || f.blocks[1][0] != 99 {
		t.Fatal("parent allocated blocks not faithfully cleared")
	}
	if string(f.start["ParentSnapshotId"]) != `"snap-parent"` || f.completedCount != "3" {
		t.Fatal("parent or completion missing")
	}
}

func TestUploadChangedFromLocalDiff(t *testing.T) {
	f := newUploadFixture(t)
	old := make([]byte, 2*BlockSize)
	old[0], old[BlockSize] = 7, 9
	image := make([]byte, 3*BlockSize+1)
	image[0], image[3*BlockSize] = 7, 11
	in := imageRequest(t, f, image)
	if err := os.WriteFile(filepath.Join(in.WorkspaceRoot, "previous.raw"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	in.ChangedFromRel, in.ParentSnapshotID = "previous.raw", "snap-parent"
	got, err := Upload(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.BlocksUploaded != 2 || got.BlocksSkipped != 2 || got.BlocksTotal != 4 {
		t.Fatalf("result: %+v", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.listTokens) != 0 || len(f.blocks) != 2 || len(f.blocks[1]) != BlockSize || !allZero(f.blocks[1]) || f.blocks[3][0] != 11 {
		t.Fatal("local diff did not skip unchanged, clear old, or zero-pad previous EOF")
	}
	if f.completedCount != "2" {
		t.Fatal("wrong changed count")
	}
}

func TestUploadVolumeValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		volume int64
		cap    int
		size   int64
	}{
		{"explicit cap", 3, 2, 0},
		{"default cap", DefaultMaxVolumeGB + 1, 0, 0},
		{"derived cap", 0, 1, gib + 1},
		{"undersized", 1, 3, gib + 1},
		{"negative", -1, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUploadFixture(t)
			in := imageRequest(t, f, nil)
			file, err := os.OpenFile(filepath.Join(in.WorkspaceRoot, in.FileRelPath), os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := file.Truncate(tc.size); err != nil {
				file.Close()
				t.Fatal(err)
			}
			file.Close()
			in.VolumeSizeGiB, in.MaxVolumeGB = tc.volume, tc.cap
			if _, err := Upload(context.Background(), in); err == nil || !strings.Contains(err.Error(), "fence cap") {
				t.Fatalf("expected size refusal, got %v", err)
			}
			if f.start != nil {
				t.Fatal("size refusal contacted StartSnapshot")
			}
		})
	}
}

func TestOpenConfinedWorkspaceFile(t *testing.T) {
	outer := t.TempDir()
	workspace := filepath.Join(outer, "workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(outer, "escape")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "outside-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "inside"), []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inside", filepath.Join(workspace, "inside-link")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "../escape", "nested/../../escape", "/etc/passwd", "file:///etc/passwd", "bad\x00path", "outside-link", "."} {
		t.Run(fmt.Sprintf("%q", path), func(t *testing.T) {
			file, _, err := openConfinedWorkspaceFile(workspace, path)
			if file != nil {
				file.Close()
			}
			if err == nil {
				t.Fatalf("accepted %q", path)
			}
		})
	}
	for _, path := range []string{"inside", "inside-link"} {
		file, info, err := openConfinedWorkspaceFile(workspace, path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(file)
		file.Close()
		if err != nil || string(data) != "inside" || !info.Mode().IsRegular() {
			t.Fatalf("confined read: %q, %v", data, err)
		}
	}
}

func TestUploadConfinesBothImagePaths(t *testing.T) {
	for _, previous := range []bool{false, true} {
		f := newUploadFixture(t)
		in := imageRequest(t, f, []byte{1})
		if previous {
			in.ChangedFromRel = "../escape"
		} else {
			in.FileRelPath = "../escape"
		}
		if _, err := Upload(context.Background(), in); err == nil {
			t.Fatal("upload bypassed confined opening")
		}
		if f.start != nil {
			t.Fatal("unconfined input contacted StartSnapshot")
		}
	}
}

func TestUploadRetriesTransientStatus(t *testing.T) {
	for _, status := range []int{429, 500, 502, 503, 504} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f := newUploadFixture(t)
			f.putStatuses = []int{status, 200}
			in := imageRequest(t, f, []byte{1})
			got, err := Upload(context.Background(), in)
			if err != nil {
				t.Fatal(err)
			}
			if got.BlocksUploaded != 1 || f.attempts != 2 || f.completedCount != "1" {
				t.Fatalf("result %+v, attempts %d, completed %q", got, f.attempts, f.completedCount)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUploadRetriesTransientTransport(t *testing.T) {
	f := newUploadFixture(t)
	in := imageRequest(t, f, []byte{1})
	base := f.server.Client().Transport
	var puts atomic.Int64
	in.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut && puts.Add(1) == 1 {
			return nil, io.ErrUnexpectedEOF
		}
		return base.RoundTrip(r)
	})}
	got, err := Upload(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.BlocksUploaded != 1 || puts.Load() != 2 {
		t.Fatalf("result %+v, attempts %d", got, puts.Load())
	}
}

func TestUploadCancellationStopsRetriesAndCompletion(t *testing.T) {
	f := newUploadFixture(t)
	in := imageRequest(t, f, []byte{1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	base := f.server.Client().Transport
	in.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut {
			cancel()
			return nil, io.ErrUnexpectedEOF
		}
		return base.RoundTrip(r)
	})}
	if _, err := Upload(ctx, in); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if f.completedCount != "" {
		t.Fatal("completed after cancellation")
	}
}

func TestUploadFatalPutDoesNotComplete(t *testing.T) {
	f := newUploadFixture(t)
	f.putStatuses = []int{403}
	in := imageRequest(t, f, []byte{1})
	if _, err := Upload(context.Background(), in); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected fatal failure: %v", err)
	}
	if f.attempts != 1 || f.completedCount != "" {
		t.Fatal("retried fatal error or completed incomplete snapshot")
	}
}

func TestResolveRegionFenceAndEnvironment(t *testing.T) {
	for _, tc := range []struct {
		env   []string
		fence config.AWSEC2Fence
		want  string
	}{
		{[]string{"AWS_REGION=environment", "AWS_DEFAULT_REGION=default"}, config.AWSEC2Fence{Region: "pinned"}, "pinned"},
		{[]string{"AWS_REGION=environment", "AWS_DEFAULT_REGION=default"}, config.AWSEC2Fence{}, "environment"},
		{[]string{"AWS_REGION=", "AWS_DEFAULT_REGION=default"}, config.AWSEC2Fence{}, "default"},
	} {
		got, err := ResolveRegion(context.Background(), tc.env, tc.fence)
		if err != nil || got != tc.want {
			t.Fatalf("region %q, %v; want %q", got, err, tc.want)
		}
	}
}

func TestLoadCredentialsAndRegionUseFenceEnv(t *testing.T) {
	dir := t.TempDir()
	// Offline CLI fixture asserts that pinned profiles strip ambient credentials.
	script := `#!/bin/sh
if [ "$AWS_PROFILE" != "pinned" ] || [ -n "$AWS_ACCESS_KEY_ID$AWS_SECRET_ACCESS_KEY$AWS_SESSION_TOKEN" ]; then exit 2; fi
if [ "$*" = "configure export-credentials --format process" ]; then
  [ "$AWS_REGION" = "pinned-region" ] && [ "$AWS_DEFAULT_REGION" = "pinned-region" ] || exit 3
  printf '%s' '{"AccessKeyId":"resolved","SecretAccessKey":"secret","SessionToken":"token"}'
elif [ "$*" = "configure get region" ]; then
  printf '%s\n' 'configured-region'
else
  exit 4
fi
`
	if err := os.WriteFile(filepath.Join(dir, "aws"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	env := []string{"PATH=" + dir, "AWS_PROFILE=ambient", "AWS_ACCESS_KEY_ID=ambient", "AWS_SECRET_ACCESS_KEY=ambient", "AWS_SESSION_TOKEN=ambient", "AWS_REGION=ambient", "AWS_DEFAULT_REGION=ambient"}
	creds, err := LoadCredentials(context.Background(), env, config.AWSEC2Fence{Profile: "pinned", Region: "pinned-region"})
	if err != nil || creds != (Credentials{"resolved", "secret", "token"}) {
		t.Fatalf("credentials %+v, %v", creds, err)
	}
	region, err := ResolveRegion(context.Background(), []string{"PATH=" + dir}, config.AWSEC2Fence{Profile: "pinned"})
	if err != nil || region != "configured-region" {
		t.Fatalf("region %q, %v", region, err)
	}
}

func TestUploadConcurrencyBounds(t *testing.T) {
	for _, tc := range []struct {
		name            string
		requested, want int
	}{
		{"explicit", 2, 2},
		{"default", 0, DefaultConcurrency},
		{"minimum", -1, 1},
		{"maximum", MaxConcurrency + 10, MaxConcurrency},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUploadFixture(t)
			image := make([]byte, (tc.want+1)*BlockSize)
			for index := 0; index < len(image); index += BlockSize {
				image[index] = 1
			}
			in := imageRequest(t, f, image)
			in.Concurrency = tc.requested
			var active, peak atomic.Int64
			var once sync.Once
			reached := make(chan struct{})
			base := f.server.Client().Transport
			in.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPut {
					return base.RoundTrip(r)
				}
				current := active.Add(1)
				defer active.Add(-1)
				for old := peak.Load(); current > old; old = peak.Load() {
					if peak.CompareAndSwap(old, current) {
						break
					}
				}
				if current >= int64(tc.want) {
					once.Do(func() { close(reached) })
				}
				select {
				case <-reached:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				return base.RoundTrip(r)
			})}
			// The deadline is a hang guard; passing depends on all workers reaching
			// the barrier, never on beating an elapsed-time threshold.
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			got, err := Upload(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			if peak.Load() != int64(tc.want) || got.BlocksUploaded != int64(tc.want+1) {
				t.Fatalf("peak %d, want %d; result %+v", peak.Load(), tc.want, got)
			}
		})
	}
}

func TestUploadRetryLimit(t *testing.T) {
	f := newUploadFixture(t)
	f.putStatuses = []int{503, 503, 503, 503, 503, 503}
	in := imageRequest(t, f, []byte{1})
	if _, err := Upload(context.Background(), in); err == nil {
		t.Fatal("retry exhaustion unexpectedly succeeded")
	}
	if f.attempts != 6 || f.completedCount != "" {
		t.Fatalf("attempts %d, completion %q", f.attempts, f.completedCount)
	}
}

type failingResponseBody struct{}

func (failingResponseBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (failingResponseBody) Close() error             { return nil }

func TestUploadRetriesTransientResponseRead(t *testing.T) {
	f := newUploadFixture(t)
	in := imageRequest(t, f, []byte{1})
	base := f.server.Client().Transport
	var puts atomic.Int64
	in.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut && puts.Add(1) == 1 {
			return &http.Response{StatusCode: http.StatusOK, Body: failingResponseBody{}, Header: make(http.Header)}, nil
		}
		return base.RoundTrip(r)
	})}
	if _, err := Upload(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if puts.Load() != 2 || f.completedCount != "1" {
		t.Fatalf("attempts %d, completion %q", puts.Load(), f.completedCount)
	}
}

// Verify the actual wire request against an explicit AWS canonical request,
// independently of SignRequest's header selection and canonicalization code.
func verifyCompleteSnapshotSignature(t *testing.T, r *http.Request) {
	t.Helper()
	const signed = "host;x-amz-changedblockscount;x-amz-content-sha256;x-amz-date;x-amz-security-token"
	emptyHash := fmt.Sprintf("%x", sha256.Sum256(nil))
	stamp := r.Header.Get("X-Amz-Date")
	if len(stamp) != 16 {
		t.Errorf("invalid signing date %q", stamp)
		return
	}
	canonical := "POST\n" + r.URL.EscapedPath() + "\n\nhost:" + r.Host +
		"\nx-amz-changedblockscount:" + r.Header.Get("X-Amz-ChangedBlocksCount") +
		"\nx-amz-content-sha256:" + emptyHash + "\nx-amz-date:" + stamp +
		"\nx-amz-security-token:session\n\n" + signed + "\n" + emptyHash
	scope := stamp[:8] + "/us-east-1/ebs/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + fmt.Sprintf("%x", sha256.Sum256([]byte(canonical)))
	mac := func(key []byte, value string) []byte {
		h := hmac.New(sha256.New, key)
		_, _ = io.WriteString(h, value)
		return h.Sum(nil)
	}
	key := []byte("AWS4secret")
	for _, value := range []string{stamp[:8], "us-east-1", "ebs", "aws4_request"} {
		key = mac(key, value)
	}
	want := "AWS4-HMAC-SHA256 Credential=access/" + scope + ", SignedHeaders=" + signed + ", Signature=" + hex.EncodeToString(mac(key, toSign))
	if r.Header.Get("Authorization") != want {
		t.Errorf("CompleteSnapshot signature mismatch: got %q, want %q", r.Header.Get("Authorization"), want)
	}
}

func TestUploadSurfacesSanitizedAWSJSONErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
		absent     []string
	}{
		{"validation", `{"Message":"Missing required ChangedBlocksCount","Reason":"INVALID_PARAMETER_VALUE","Other":"untrusted-other-field"}`, []string{`Message="Missing required ChangedBlocksCount"`, `Reason="INVALID_PARAMETER_VALUE"`}, []string{"untrusted-other-field"}},
		{"sanitized", `{"message":"access secret session\n\u001b[31m\u202e","reason":"BAD\rVALUE"}`, []string{`Message="[REDACTED] [REDACTED] [REDACTED]\n\x1b[31m\u202e"`, `Reason="BAD\rVALUE"`}, []string{"secret", "session", "\n", "\r", "\x1b", "\u202e"}},
		{"invalid-json", `not-json SECRET-BODY`, nil, []string{"SECRET-BODY"}},
		{"oversized", `{"Message":"` + strings.Repeat("x", 64<<10) + `"}`, nil, []string{"xxx"}},
		{"bounded-field", `{"Message":"` + strings.Repeat("x", 2000) + `"}`, []string{"..."}, []string{strings.Repeat("x", 513)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUploadFixture(t)
			in := imageRequest(t, f, []byte{1})
			base := in.HTTPClient.Transport
			in.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/snapshots/completion/snap-new" {
					return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
				}
				return base.RoundTrip(r)
			})}
			_, err := Upload(context.Background(), in)
			if err == nil || !strings.Contains(err.Error(), "EBS POST /snapshots/completion/snap-new returned HTTP 400") {
				t.Fatalf("missing operation/status: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err, want)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(err.Error(), absent) {
					t.Errorf("error %q contains unsafe/unwanted %q", err, absent)
				}
			}
		})
	}
}

func TestUploadDefaultHTTPClientBoundsEachRequest(t *testing.T) {
	f := newUploadFixture(t)
	in := imageRequest(t, f, []byte{1})
	in.HTTPClient = nil
	base := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = base })
	var requests atomic.Int64
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > time.Minute {
			t.Errorf("EBS request has no per-request 60s timeout: %v %v", deadline, ok)
		}
		requests.Add(1)
		return base.RoundTrip(r)
	})
	if _, err := Upload(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 3 {
		t.Fatalf("want start, put, complete, got %d requests", requests.Load())
	}
}
