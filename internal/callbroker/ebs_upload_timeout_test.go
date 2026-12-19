package callbroker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/awsec2"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func TestHandleEBSUploadReceivesLongDeadline(t *testing.T) {
	h, _, _, _ := testCallHandler(t)
	argv := []string{"ebs", "upload-snapshot", "--file", "disk.raw"}
	answer, err := json.Marshal(Answer{Version: "yolo.call-broker-classifier/1", Classification: &Classification{
		Argv: argv, StdinSHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		Reads: [][]Resource{{{Type: "location", ID: "ec2://bench"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// This fixture isolates timeout propagation from the write-approval policy.
	// It still traverses Handle, classification, dispatch and the host fence.
	h.classifier = fixtureClassifier(t, fmt.Sprintf("cat >/dev/null\nprintf '%%s' '%s'", answer))
	h.input.Source, h.classifier.Source = "aws", "aws"
	h.input.Roots = []string{"ec2://bench"}
	h.input.Resources = []loopholedecl.CallBrokerResource{{Type: "location"}}
	h.classifier.Roots, h.classifier.Resources = h.input.Roots, h.input.Resources
	h.loadAWSEC2Fences = func() (map[string]config.AWSEC2Fence, error) {
		return map[string]config.AWSEC2Fence{"bench": {Name: "bench", Tags: map[string]string{"Workspace": "bench"}, MaxTTL: 4 * time.Hour}}, nil
	}
	called := make(chan time.Duration, 1)
	h.ebsUpload = func(ctx context.Context, _ string, _ config.AWSEC2Fence, _ awsec2.EBSUploadSpec, _ []awsec2.Tag) (CLIResult, error) {
		deadline, ok := ctx.Deadline()
		if !ok {
			return CLIResult{}, fmt.Errorf("upload has no overall deadline")
		}
		called <- time.Until(deadline)
		return CLIResult{Stdout: []byte("uploaded")}, nil
	}
	_, call := selectedCLIFront(t, h.Handle)
	r := call(map[string]any{"op": "act", "argv": argv})
	if r.rc != 0 || r.out != "uploaded" {
		t.Fatalf("upload did not reach executor through Handle: %+v", r)
	}
	select {
	case remaining := <-called:
		if remaining <= time.Hour || remaining > 4*time.Hour {
			t.Fatalf("upload inherited a short or unbounded deadline: %v", remaining)
		}
	default:
		t.Fatal("upload executor was bypassed")
	}
}

func TestHandleLongBudgetIsOnlyForAWSUploadAct(t *testing.T) {
	for _, tc := range []struct {
		name, source, op string
		argv             []string
		want             time.Duration
	}{
		{"upload", "aws", "act", []string{"ebs", "upload-snapshot"}, 4 * time.Hour},
		{"evaluate", "aws", "evaluate", []string{"ebs", "upload-snapshot"}, 30 * time.Second},
		{"ask", "aws", "ask", []string{"ebs", "upload-snapshot"}, 30 * time.Second},
		{"ec2", "aws", "act", []string{"ec2", "describe-instances"}, 30 * time.Second},
		{"other-ebs", "aws", "act", []string{"ebs", "list-snapshot-blocks"}, 30 * time.Second},
		{"other-source", "other", "act", []string{"ebs", "upload-snapshot"}, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _, _ := testCallHandler(t)
			h.input.Source = tc.source
			budgets := make(chan time.Duration, 2)
			h.timers.Context = func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
				budgets <- d
				return context.WithTimeout(parent, d)
			}
			_, call := selectedCLIFront(t, h.Handle)
			call(map[string]any{"op": tc.op, "argv": tc.argv})
			select {
			case got := <-budgets:
				if got != tc.want {
					t.Fatalf("Handle budget %v, want %v", got, tc.want)
				}
			default:
				t.Fatal("Handle never set its call budget")
			}
		})
	}
}

func TestForwardCLIUploadConnectionOutlivesUploadBudget(t *testing.T) {
	for _, tc := range []struct {
		name, source, op string
		argv             []string
		want             time.Duration
	}{
		{"upload", "aws-broker", "act", []string{"ebs", "upload-snapshot"}, 4*time.Hour + 100*time.Second},
		{"ordinary", "aws-broker", "act", []string{"ec2", "describe-instances"}, 100 * time.Second},
		{"evaluate", "aws-broker", "evaluate", []string{"ebs", "upload-snapshot"}, 100 * time.Second},
		{"other-source", "tasks", "act", []string{"ebs", "upload-snapshot"}, 100 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			recorded := make(chan time.Time, 8)
			restoreDial, restoreNow := dialForward, forwardNow
			t.Cleanup(func() { dialForward, forwardNow = restoreDial, restoreNow })
			fixed := time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC)
			forwardNow = func() time.Time { return fixed }
			dialForward = func(string, time.Duration) (net.Conn, error) {
				return &deadlineRecorder{Conn: client, recorded: recorded}, nil
			}
			go func() {
				defer server.Close()
				if _, err := frameproto.ReadRequestBytes(server); err != nil {
					return
				}
				_, _ = frameproto.WriteFrame(server, frameproto.StreamStderr, []byte("progress\n"))
				_, _ = frameproto.WriteExit(server, 0)
			}()
			if rc := ForwardCLI(tc.source, tc.op, tc.argv, nil, &strings.Builder{}, &strings.Builder{}, func(string) string { return "endpoint" }); rc != 0 {
				t.Fatalf("forward rc=%d", rc)
			}
			close(recorded)
			count := 0
			for got := range recorded {
				count++
				if !got.Equal(fixed.Add(tc.want)) {
					t.Errorf("connection deadline %v, want %v", got, fixed.Add(tc.want))
				}
			}
			if count != 3 {
				t.Fatalf("want initial deadline and refresh after each frame, got %d", count)
			}
		})
	}
}
