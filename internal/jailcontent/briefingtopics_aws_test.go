package jailcontent

import (
	"strings"
	"testing"
)

func TestLoopholesTopicExplainsHostAWSProfileRouting(t *testing.T) {
	in := BriefingInput{
		Workspace: "/workspace",
		Loopholes: []Loophole{
			{Name: "aws-broker", ClientBin: "aws", Desc: "Run scoped S3 commands with the host AWS login."},
		},
	}
	topics := BriefingTopics(in)
	var body string
	for _, topic := range topics {
		if topic.File == "loopholes.md" {
			body = strings.Join(topic.Body, "\n")
		}
	}
	for _, want := range []string{
		"AWS profiles are routed on the host",
		"do not run `aws login` here",
		"yolo request aws read s3://<bucket>/",
		"yolo allow aws read s3://<bucket>/ --profile <name>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("loopholes topic missing %q:\n%s", want, body)
		}
	}
}
