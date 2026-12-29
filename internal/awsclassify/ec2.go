package awsclassify

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
)

var (
	ec2FenceNameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	ec2InstanceIDRE   = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)
	ec2ImageIDRE      = regexp.MustCompile(`^ami-[0-9a-f]{8,17}$`)
	ec2SnapshotIDRE   = regexp.MustCompile(`^snap-[0-9a-f]{8,17}$`)
	ec2VolumeIDRE     = regexp.MustCompile(`^vol-[0-9a-f]{8,17}$`)
	ec2SubnetIDRE     = regexp.MustCompile(`^subnet-[0-9a-f]{8,17}$`)
	ec2InstanceTypeRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,15}\.[a-z0-9]{1,16}$`)
	ssmDocumentNameRE = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,128}$`)
	// ec2ClientTokenRE bounds the EC2 idempotency token on run-instances: 1 to 64 ASCII
	// letters, digits, underscores or hyphens. Anything else is refused.
	ec2ClientTokenRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// ec2IAMProfileRE bounds --iam-instance-profile on run-instances to the single-key AWS
	// shorthand `Name=<v>` / `Arn=<v>` or the single-key JSON `{"Name":"<v>"}` / `{"Arn":"<v>"}`.
	// The value alphabet excludes quotes, whitespace, control characters and a leading dash.
	ec2IAMProfileRE = regexp.MustCompile(`^(?:(?:Name|Arn)=[A-Za-z0-9._:/@+][A-Za-z0-9._:/@+-]{0,127}|\{"(?:Name|Arn)":"[A-Za-z0-9._:/@+][A-Za-z0-9._:/@+-]{0,127}"\})$`)
)

// ec2Flags are the `--` flags permitted on brokered `aws ec2` commands.
// Global credential/profile/region/endpoint/cli-input flags are intentionally absent
// and refused as credential-route changes.
var ec2Flags = map[string]bool{
	"instance-ids":                         true,
	"instance-id":                          true,
	"image-ids":                            true,
	"image-id":                             true,
	"snapshot-ids":                         true,
	"snapshot-id":                          true,
	"subnet-ids":                           true,
	"subnet-id":                            true,
	"group-ids":                            true,
	"security-group-ids":                   true,
	"filters":                              true,
	"owners":                               true,
	"owner-ids":                            true,
	"max-results":                          true,
	"include-all-instances":                true,
	"latest":                               true,
	"instance-type":                        true,
	"count":                                true,
	"iam-instance-profile":                 true,
	"block-device-mappings":                true,
	"user-data":                            true,
	"tag-specifications":                   true,
	"instance-initiated-shutdown-behavior": true,
	"key-name":                             true,
	"metadata-options":                     true,
	"ebs-optimized":                        true,
	"no-ebs-optimized":                     true,
	"resources":                            true,
	"tags":                                 true,
	"name":                                 true,
	"description":                          true,
	"no-reboot":                            true,
	"reboot":                               true,
	"output":                               true,
	"query":                                true,
	"no-cli-pager":                         true,
	"architecture":                         true,
	"root-device-name":                     true,
	"virtualization-type":                  true,
	"ena-support":                          true,
	"no-ena-support":                       true,
	"sriov-net-support":                    true,
	"boot-mode":                            true,
	"imds-support":                         true,
	"client-token":                         true,
}

var ebsUploadFlags = map[string]bool{
	"file":               true,
	"parent-snapshot-id": true,
	"changed-from":       true,
	"volume-size":        true,
	"description":        true,
	"concurrency":        true,
	"timeout":            true,
	"output":             true,
}

var registerImageFlags = map[string]bool{
	"name":                  true,
	"description":           true,
	"architecture":          true,
	"root-device-name":      true,
	"virtualization-type":   true,
	"ena-support":           true,
	"no-ena-support":        true,
	"sriov-net-support":     true,
	"boot-mode":             true,
	"imds-support":          true,
	"block-device-mappings": true,
	"tag-specifications":    true,
	"output":                true,
}

// ssmFlags are the `--` flags permitted on brokered `aws ssm` commands.
// `--targets` is intentionally omitted so wildcards are refused.
var ssmFlags = map[string]bool{
	"instance-ids":      true,
	"instance-id":       true,
	"target":            true,
	"command-id":        true,
	"document-name":     true,
	"parameters":        true,
	"reason":            true,
	"comment":           true,
	"timeout-seconds":   true,
	"execution-timeout": true,
	"details":           true,
	"max-results":       true,
	"output":            true,
	"query":             true,
}

// parseEC2FenceRoot selects only an effective root; an explicit selector never adds authority.
// Precedence (AR-D4): an explicit YOLO_AWS_FENCE may name any workspace or default fence; with
// it unset, exactly one workspace fence wins over default fences; otherwise a sole default
// fence is selected, and anything ambiguous still requires YOLO_AWS_FENCE.
func parseEC2FenceRoot(input callbroker.CLIInput) (fenceName, rootID string, errMsg string) {
	workspace := ec2FenceNames(input.Roots)
	var defaults []string
	for _, name := range ec2FenceNames(input.DefaultReadOnlyRoots) {
		if !slices.Contains(workspace, name) {
			defaults = append(defaults, name)
		}
	}
	effective := append(append([]string(nil), workspace...), defaults...)
	sort.Strings(effective)
	if len(effective) == 0 {
		return "", "", "no approved ec2://<fence> root is configured for this workspace"
	}
	if input.AWSFence != "" {
		if !ec2FenceNameRE.MatchString(input.AWSFence) || !slices.Contains(effective, input.AWSFence) {
			return "", "", "YOLO_AWS_FENCE does not select a configured EC2 fence; configured fences: " + strings.Join(effective, ", ")
		}
		return input.AWSFence, "ec2://" + input.AWSFence, ""
	}
	if len(workspace) == 1 {
		return workspace[0], "ec2://" + workspace[0], ""
	}
	if len(workspace) == 0 && len(defaults) == 1 {
		return defaults[0], "ec2://" + defaults[0], ""
	}
	return "", "", "multiple ec2://<fence> roots are configured; select one explicitly with YOLO_AWS_FENCE; configured fences: " + strings.Join(effective, ", ")
}

// ec2FenceNames lists the distinct valid ec2://<fence> names in roots, sorted.
func ec2FenceNames(roots []string) []string {
	seen := map[string]bool{}
	var found []string
	for _, raw := range roots {
		if !strings.HasPrefix(raw, "ec2://") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(raw, "ec2://"), "/")
		if ec2FenceNameRE.MatchString(name) && !seen[name] {
			seen[name] = true
			found = append(found, name)
		}
	}
	sort.Strings(found)
	return found
}

func ec2FenceNextStep(input callbroker.CLIInput) string {
	names := []string{}
	for _, raw := range input.Roots {
		name := strings.TrimSuffix(strings.TrimPrefix(raw, "ec2://"), "/")
		if strings.HasPrefix(raw, "ec2://") && ec2FenceNameRE.MatchString(name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "Request an EC2 fence root with `yolo request aws read ec2://<fence>` and define `[aws_ec2_fences.<fence>]` in host user config"
	}
	sort.Strings(names)
	return "Run `YOLO_AWS_FENCE=" + names[0] + " aws ...` to select a configured fence (YOLO_AWS_FENCE=<fence> aws ...)."
}

func classifyEC2(answer callbroker.Answer, input callbroker.CLIInput) callbroker.Answer {
	argv := input.Argv
	if len(argv) < 2 {
		return unsupported(answer, "an ec2 subcommand is required")
	}
	fenceName, fenceRoot, errMsg := parseEC2FenceRoot(input)
	if errMsg != "" {
		return refused(answer, "scope", errMsg,
			ec2FenceNextStep(input))
	}
	sub := argv[1]
	args := argv[2:]

	// Read-only EC2 operations.
	switch sub {
	case "describe-instances", "describe-images", "describe-snapshots",
		"describe-instance-status", "get-console-output",
		"describe-subnets", "describe-security-groups":
		if err := validateEC2ReadArgs(sub, args); err != nil {
			return unsupported(answer, err.Error())
		}
		canon := append([]string{"ec2", sub}, args...)
		return ec2Read(answer, input, canon, fenceRoot, sub)
	}

	// Tag-fenced EC2 mutations.
	switch sub {
	case "run-instances":
		if err := validateEC2RunInstancesArgs(args); err != nil {
			return unsupported(answer, err.Error())
		}
		canon := append([]string{"ec2", sub}, args...)
		return ec2Write(answer, input, canon, "ec2_mutate", fenceRoot+"/run-instances",
			ec2RunInstancesSummary(args, fenceName), fenceRoot)

	case "start-instances", "stop-instances", "terminate-instances":
		ids, formatting, err := parseEC2InstanceMutationArgs(args)
		if err != nil {
			return unsupported(answer, fmt.Sprintf("ec2 %s: %s", sub, err.Error()))
		}
		canon := append([]string{"ec2", sub, "--instance-ids"}, ids...)
		canon = append(canon, formatting...)
		return ec2InstanceWrites(answer, input, canon, "ec2_mutate", ids,
			func(id string) string { return fmt.Sprintf("%s %s under host fence %s", sub, id, fenceName) }, fenceRoot)

	case "modify-instance-attribute":
		id, err := validateEC2ModifyInstanceAttributeArgs(args)
		if err != nil {
			return unsupported(answer, "ec2 modify-instance-attribute: "+err.Error())
		}
		canon := append([]string{"ec2", sub}, args...)
		return ec2InstanceWrites(answer, input, canon, "ec2_mutate", []string{id},
			func(id string) string {
				return fmt.Sprintf("modify stopped instance %s under host fence %s", id, fenceName)
			}, fenceRoot)

	case "create-tags":
		ids, err := validateEC2CreateTagsArgs(args)
		if err != nil {
			return unsupported(answer, "ec2 create-tags: "+err.Error())
		}
		canon := append([]string{"ec2", sub}, args...)
		return ec2CreateTagsWrites(answer, input, canon, ids, fenceName, fenceRoot)

	case "create-image":
		id, name, err := validateEC2CreateImageArgs(args)
		if err != nil {
			return unsupported(answer, "ec2 create-image: "+err.Error())
		}
		canon := append([]string{"ec2", sub}, args...)
		return ec2InstanceWrites(answer, input, canon, "ec2_mutate", []string{id},
			func(id string) string {
				return fmt.Sprintf("create AMI %s from instance %s under host fence %s", name, id, fenceName)
			}, fenceRoot)

	case "register-image":
		vals, err := parseImageUploadFlags(args, registerImageFlags)
		if err != nil {
			return unsupported(answer, "ec2 register-image: "+err.Error())
		}
		for _, key := range []string{"name", "block-device-mappings"} {
			if len(vals[key]) == 0 || vals[key][0] == "" {
				return unsupported(answer, "--"+key+" is required")
			}
		}
		return ec2Write(answer, input, append([]string{"ec2", sub}, args...), "ec2_mutate", fenceRoot+"/register-image/"+vals["name"][0],
			fmt.Sprintf("register AMI %s under host fence %s", vals["name"][0], fenceName), fenceRoot)

	case "deregister-image":
		id, err := parseSingleRequiredIDFlag(args, "--image-id", ec2ImageIDRE, "AMI ID (`ami-...`)")
		if err != nil {
			return unsupported(answer, "ec2 deregister-image: "+err.Error())
		}
		canon := []string{"ec2", "deregister-image", "--image-id", id}
		return ec2Write(answer, input, canon, "ec2_mutate", fenceRoot+"/deregister-image/"+id,
			fmt.Sprintf("deregister AMI %s under host fence %s", id, fenceName), fenceRoot)

	case "delete-snapshot":
		id, err := parseSingleRequiredIDFlag(args, "--snapshot-id", ec2SnapshotIDRE, "snapshot ID (`snap-...`)")
		if err != nil {
			return unsupported(answer, "ec2 delete-snapshot: "+err.Error())
		}
		canon := []string{"ec2", "delete-snapshot", "--snapshot-id", id}
		return ec2Write(answer, input, canon, "ec2_mutate", fenceRoot+"/delete-snapshot/"+id,
			fmt.Sprintf("delete snapshot %s under host fence %s", id, fenceName), fenceRoot)
	}

	return unsupported(answer, "ec2 "+safe(sub)+" is not enabled by the aws pack (only read describes and tag-fenced lifecycle operations are allowed)")
}

func classifySSM(answer callbroker.Answer, input callbroker.CLIInput) callbroker.Answer {
	argv := input.Argv
	if len(argv) < 2 {
		return unsupported(answer, "an ssm subcommand is required")
	}
	fenceName, fenceRoot, errMsg := parseEC2FenceRoot(input)
	if errMsg != "" {
		return refused(answer, "scope", errMsg,
			ec2FenceNextStep(input))
	}
	sub := argv[1]
	args := argv[2:]

	switch sub {
	case "get-command-invocation", "list-command-invocations":
		if err := validateSSMReadArgs(sub, args); err != nil {
			return unsupported(answer, "ssm "+sub+": "+err.Error())
		}
		canon := append([]string{"ssm", sub}, args...)
		return ssmRead(answer, input, canon, fenceRoot, sub)

	case "send-command":
		ids, docName, err := validateSSMSendCommandArgs(args)
		if err != nil {
			return unsupported(answer, "ssm send-command: "+err.Error())
		}
		canon := append([]string{"ssm", sub}, args...)
		return ec2InstanceWrites(answer, input, canon, "ssm_send_command", ids,
			func(id string) string {
				return fmt.Sprintf("run SSM document %q on %s under host fence %s", docName, id, fenceName)
			}, fenceRoot)

	case "start-session":
		targetID, docName, err := validateSSMStartSessionArgs(args)
		if err != nil {
			return unsupported(answer, "ssm start-session: "+err.Error())
		}
		canon := append([]string{"ssm", sub}, args...)
		summary := fmt.Sprintf("start SSM session on %s under host fence %s", targetID, fenceName)
		if docName != "" {
			summary = fmt.Sprintf("start SSM session (%s) on %s under host fence %s", docName, targetID, fenceName)
		}
		ans := ec2InstanceWrites(answer, input, canon, "ssm_start_session", []string{targetID},
			func(string) string { return summary }, fenceRoot)
		if ans.Classification != nil {
			ans.Classification.StreamStdin = true
		}
		return ans
	}

	return unsupported(answer, "ssm "+safe(sub)+" is not enabled by the aws pack (only start-session, send-command, get-command-invocation, and list-command-invocations are allowed)")
}

func ec2Read(answer callbroker.Answer, input callbroker.CLIInput, canon []string, fenceRoot, sub string) callbroker.Answer {
	chain := []callbroker.Resource{
		{Type: "ec2_resource", ID: fenceRoot + "/" + sub},
		{Type: "location", ID: fenceRoot},
	}
	if input.Version == typedProtocolVersion {
		answer.Classification = callbroker.NewReadClassification(canon, input.StdinSHA256, callbroker.Read{Cell: "ec2_read", Chain: chain})
	} else {
		answer.Classification = &callbroker.Classification{
			Argv:        canon,
			StdinSHA256: input.StdinSHA256,
			Reads:       [][]callbroker.Resource{chain},
		}
	}
	return answer
}

func ssmRead(answer callbroker.Answer, input callbroker.CLIInput, canon []string, fenceRoot, sub string) callbroker.Answer {
	chain := []callbroker.Resource{
		{Type: "ssm_command", ID: fenceRoot + "/" + sub},
		{Type: "location", ID: fenceRoot},
	}
	if input.Version == typedProtocolVersion {
		answer.Classification = callbroker.NewReadClassification(canon, input.StdinSHA256, callbroker.Read{Cell: "ssm_read", Chain: chain})
	} else {
		answer.Classification = &callbroker.Classification{
			Argv:        canon,
			StdinSHA256: input.StdinSHA256,
			Reads:       [][]callbroker.Resource{chain},
		}
	}
	return answer
}

func ec2RunInstancesSummary(args []string, fenceName string) string {
	var parts []string
	var instanceType, count, imageID, volGB string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, val, hasEq := strings.Cut(arg, "=")
		nextVal := func() string {
			if hasEq {
				return val
			}
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch name {
		case "--instance-type":
			instanceType = nextVal()
		case "--count":
			count = nextVal()
		case "--image-id":
			imageID = nextVal()
		case "--block-device-mappings":
			raw := nextVal()
			if idx := strings.Index(raw, "VolumeSize="); idx >= 0 {
				rest := raw[idx+len("VolumeSize="):]
				end := strings.IndexAny(rest, ",} ]")
				if end >= 0 {
					rest = rest[:end]
				}
				if rest != "" {
					volGB = rest + "GB"
				}
			}
		}
	}
	if instanceType != "" {
		parts = append(parts, instanceType)
	}
	if count != "" {
		parts = append(parts, "count "+count)
	}
	if imageID != "" {
		parts = append(parts, imageID)
	}
	if volGB != "" {
		parts = append(parts, volGB)
	}
	if len(parts) > 0 {
		return fmt.Sprintf("ec2 run-instances (%s) under host fence %s", strings.Join(parts, ", "), fenceName)
	}
	return fmt.Sprintf("ec2 run-instances under host fence %s", fenceName)
}

func ec2InstanceResourceID(fenceRoot, instanceID string) string {
	return fenceRoot + "/instance/" + instanceID
}

func ec2InstanceWrites(answer callbroker.Answer, input callbroker.CLIInput, canon []string, capability string, ids []string, summary func(string) string, fenceRoot string) callbroker.Answer {
	writes := make([]callbroker.Write, 0, len(ids))
	for _, id := range ids {
		writes = append(writes, callbroker.Write{
			Cell: capability,
			Chain: []callbroker.Resource{
				{Type: "ec2_instance", ID: ec2InstanceResourceID(fenceRoot, id)},
				{Type: "location", ID: fenceRoot},
			},
			Description: summary(id),
		})
	}
	answer.Classification = &callbroker.Classification{
		Argv:        canon,
		StdinSHA256: input.StdinSHA256,
		Writes:      writes,
	}
	return answer
}

func ec2CreateTagsWrites(answer callbroker.Answer, input callbroker.CLIInput, canon, ids []string, fenceName, fenceRoot string) callbroker.Answer {
	writes := make([]callbroker.Write, 0, len(ids))
	for _, id := range ids {
		resType, resID := "ec2_resource", fenceRoot+"/create-tags/"+id
		if ec2InstanceIDRE.MatchString(id) {
			resType, resID = "ec2_instance", ec2InstanceResourceID(fenceRoot, id)
		}
		writes = append(writes, callbroker.Write{
			Cell: "ec2_mutate",
			Chain: []callbroker.Resource{
				{Type: resType, ID: resID},
				{Type: "location", ID: fenceRoot},
			},
			Description: fmt.Sprintf("tag EC2 resource %s under host fence %s", id, fenceName),
		})
	}
	answer.Classification = &callbroker.Classification{
		Argv:        canon,
		StdinSHA256: input.StdinSHA256,
		Writes:      writes,
	}
	return answer
}

var ec2InstanceIDInOutputRE = regexp.MustCompile(`\bi-[0-9a-f]{8,17}\b`)

// extractEC2Joined parses post-execution `aws ec2 run-instances` stdout so instances
// created by this workspace join its broker working set as `ec2_instance` resources.
func extractEC2Joined(answer callbroker.Answer, input callbroker.CLIInput) callbroker.Answer {
	if input.Execution == nil || input.Execution.ExitCode != 0 {
		return answer
	}
	if len(input.Argv) < 2 || input.Argv[0] != "ec2" || input.Argv[1] != "run-instances" {
		return answer
	}
	_, fenceRoot, errMsg := parseEC2FenceRoot(input)
	if errMsg != "" {
		return answer
	}
	ids := extractRunInstancesIDs(input.Execution.Stdout)
	for _, id := range ids {
		answer.Joined = append(answer.Joined, callbroker.JoinedResource{
			Cell: "ec2_mutate",
			Chain: []callbroker.Resource{
				{Type: "ec2_instance", ID: ec2InstanceResourceID(fenceRoot, id)},
				{Type: "location", ID: fenceRoot},
			},
		})
	}
	return answer
}

func extractRunInstancesIDs(stdout string) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if !ec2InstanceIDRE.MatchString(id) || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	var parsed struct {
		Instances []struct {
			InstanceID string `json:"InstanceId"`
		} `json:"Instances"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err == nil && len(parsed.Instances) > 0 {
		for _, inst := range parsed.Instances {
			add(inst.InstanceID)
		}
		return ids
	}
	for _, match := range ec2InstanceIDInOutputRE.FindAllString(stdout, -1) {
		add(match)
	}
	return ids
}

func ec2Write(answer callbroker.Answer, input callbroker.CLIInput, canon []string, capability, resourceID, summary, fenceRoot string) callbroker.Answer {
	resType := "ec2_resource"
	if capability == "ssm_send_command" || capability == "ssm_start_session" {
		resType = "ssm_command"
	}
	answer.Classification = &callbroker.Classification{
		Argv:        canon,
		StdinSHA256: input.StdinSHA256,
		Writes: []callbroker.Write{{
			Cell:        capability,
			Chain:       []callbroker.Resource{{Type: resType, ID: resourceID}, {Type: "location", ID: fenceRoot}},
			Description: summary,
		}},
	}
	return answer
}

func isFileURI(s string) bool {
	return strings.HasPrefix(s, "file://") || strings.HasPrefix(s, "fileb://")
}

func rejectControlOrFileURI(arg string) error {
	for i := 0; i < len(arg); i++ {
		if arg[i] < 0x20 && arg[i] != '\n' && arg[i] != '\t' {
			return fmt.Errorf("control characters are not permitted in arguments")
		}
	}
	if isFileURI(arg) {
		return fmt.Errorf("file:// and fileb:// URIs are not permitted from the jail (host filesystem paths cannot be read by aws-broker)")
	}
	if strings.HasPrefix(arg, "--") {
		if _, val, hasEq := strings.Cut(arg[2:], "="); hasEq && isFileURI(val) {
			return fmt.Errorf("file:// and fileb:// URIs are not permitted from the jail (host filesystem paths cannot be read by aws-broker)")
		}
	}
	return nil
}

func validateEC2ReadArgs(sub string, args []string) error {
	allowed := map[string]bool{"output": true, "query": true}
	switch sub {
	case "describe-instances":
		allowed["instance-ids"] = true
		allowed["filters"] = true
		allowed["max-results"] = true
	case "describe-images":
		allowed["image-ids"] = true
		allowed["owners"] = true
		allowed["filters"] = true
		allowed["max-results"] = true
	case "describe-snapshots":
		allowed["snapshot-ids"] = true
		allowed["owner-ids"] = true
		allowed["filters"] = true
		allowed["max-results"] = true
	case "describe-instance-status":
		allowed["instance-ids"] = true
		allowed["filters"] = true
		allowed["include-all-instances"] = true
		allowed["max-results"] = true
	case "get-console-output":
		allowed["instance-id"] = true
		allowed["latest"] = true
	case "describe-subnets":
		allowed["subnet-ids"] = true
		allowed["filters"] = true
		allowed["max-results"] = true
	case "describe-security-groups":
		allowed["group-ids"] = true
		allowed["filters"] = true
		allowed["max-results"] = true
	}
	for _, arg := range args {
		if err := rejectControlOrFileURI(arg); err != nil {
			return err
		}
		if strings.HasPrefix(arg, "--") {
			name, val, hasEq := strings.Cut(arg[2:], "=")
			if !allowed[name] {
				return fmt.Errorf("flag --%s is not allowed on ec2 %s", safe(name), sub)
			}
			if hasEq {
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
		} else if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("short flag %s is not allowed on ec2 %s", safe(arg), sub)
		}
	}
	return nil
}

func validateEC2RunInstancesArgs(args []string) error {
	allowed := map[string]bool{
		"image-id":                             true,
		"instance-type":                        true,
		"count":                                true,
		"subnet-id":                            true,
		"security-group-ids":                   true,
		"iam-instance-profile":                 true,
		"block-device-mappings":                true,
		"user-data":                            true,
		"tag-specifications":                   true,
		"instance-initiated-shutdown-behavior": true,
		"metadata-options":                     true,
		"ebs-optimized":                        true,
		"no-ebs-optimized":                     true,
		"output":                               true,
		"query":                                true,
		"client-token":                         true,
	}
	hasImageID := false
	hasInstanceType := false
	hasClientToken := false
	hasIAMProfile := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if err := rejectControlOrFileURI(arg); err != nil {
			return err
		}
		if !strings.HasPrefix(arg, "--") {
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("short flag %s is not allowed on ec2 run-instances", safe(arg))
			}
			continue
		}
		name, val, hasEq := strings.Cut(arg[2:], "=")
		if !allowed[name] {
			return fmt.Errorf("flag --%s is not allowed on ec2 run-instances", safe(name))
		}
		if hasEq {
			if err := rejectControlOrFileURI(val); err != nil {
				return err
			}
		}
		switch name {
		case "image-id":
			if !hasEq {
				if i+1 >= len(args) {
					return fmt.Errorf("--image-id requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
			if !ec2ImageIDRE.MatchString(val) {
				return fmt.Errorf("--image-id must be an AMI ID (`ami-...`)")
			}
			hasImageID = true
		case "instance-type":
			if !hasEq {
				if i+1 >= len(args) {
					return fmt.Errorf("--instance-type requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
			if !ec2InstanceTypeRE.MatchString(val) {
				return fmt.Errorf("--instance-type must be a valid EC2 instance type")
			}
			hasInstanceType = true
		case "count":
			if !hasEq {
				if i+1 >= len(args) {
					return fmt.Errorf("--count requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
			// AWS supports N or MIN:MAX; only positive integer N is allowed from the jail.
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > 64 {
				return fmt.Errorf("--count must be a positive integer")
			}
		case "subnet-id":
			if !hasEq {
				if i+1 >= len(args) {
					return fmt.Errorf("--subnet-id requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
			if !ec2SubnetIDRE.MatchString(val) {
				return fmt.Errorf("--subnet-id must be a subnet ID (`subnet-...`)")
			}
		case "client-token":
			if hasClientToken {
				return fmt.Errorf("duplicate flag --client-token")
			}
			hasClientToken = true
			if !hasEq {
				// A separated value that looks like a flag is a missing value, never a token.
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
					return fmt.Errorf("--client-token requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
			if !ec2ClientTokenRE.MatchString(val) {
				return fmt.Errorf("--client-token must be 1 to 64 characters from A-Z, a-z, 0-9, '_' or '-'")
			}
		case "iam-instance-profile":
			if hasIAMProfile {
				return fmt.Errorf("duplicate flag --iam-instance-profile")
			}
			hasIAMProfile = true
			if !hasEq {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
					return fmt.Errorf("--iam-instance-profile requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
			if strings.Contains(val, "file://") || strings.Contains(val, "fileb://") {
				return fmt.Errorf("--iam-instance-profile must not be a file:// URI")
			}
			if !ec2IAMProfileRE.MatchString(val) {
				return fmt.Errorf("--iam-instance-profile must be Name=<name>, Arn=<arn>, or single-key JSON {\"Name\":...} / {\"Arn\":...}")
			}
		}
	}
	if !hasImageID {
		return fmt.Errorf("ec2 run-instances requires --image-id")
	}
	if !hasInstanceType {
		return fmt.Errorf("ec2 run-instances requires --instance-type")
	}
	return nil
}

func validateEC2ModifyInstanceAttributeArgs(args []string) (string, error) {
	allowed := map[string]bool{
		"instance-id":      true,
		"instance-type":    true,
		"user-data":        true,
		"ebs-optimized":    true,
		"no-ebs-optimized": true,
		"output":           true,
		"query":            true,
	}
	var instanceID string
	attrCount := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if err := rejectControlOrFileURI(arg); err != nil {
			return "", err
		}
		if !strings.HasPrefix(arg, "--") {
			if strings.HasPrefix(arg, "-") {
				return "", fmt.Errorf("short flag %s is not allowed", safe(arg))
			}
			continue
		}
		name, val, hasEq := strings.Cut(arg[2:], "=")
		if !allowed[name] {
			return "", fmt.Errorf("flag --%s is not allowed on modify-instance-attribute (only --instance-type, --user-data, --ebs-optimized)", safe(name))
		}
		if hasEq {
			if err := rejectControlOrFileURI(val); err != nil {
				return "", err
			}
		}
		switch name {
		case "instance-id":
			if !hasEq {
				if i+1 >= len(args) {
					return "", fmt.Errorf("--instance-id requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return "", err
				}
			}
			if !ec2InstanceIDRE.MatchString(val) {
				return "", fmt.Errorf("--instance-id must be an instance ID (`i-...`)")
			}
			instanceID = val
		case "instance-type", "user-data", "ebs-optimized", "no-ebs-optimized":
			attrCount++
		}
	}
	if instanceID == "" {
		return "", fmt.Errorf("--instance-id is required")
	}
	if attrCount == 0 {
		return "", fmt.Errorf("at least one allowed attribute (--instance-type, --user-data, --ebs-optimized) is required")
	}
	return instanceID, nil
}

func validateEC2CreateTagsArgs(args []string) ([]string, error) {
	var ids []string
	hasTags := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if err := rejectControlOrFileURI(arg); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(arg, "--") {
			return nil, fmt.Errorf("unexpected positional argument %s", safe(arg))
		}
		name, val, hasEq := strings.Cut(arg[2:], "=")
		if hasEq {
			if err := rejectControlOrFileURI(val); err != nil {
				return nil, err
			}
		}
		switch name {
		case "resources":
			if hasEq {
				if !isTaggableEC2ResourceID(val) {
					return nil, fmt.Errorf("unsupported resource ID %s (allowed: i-*, ami-*, snap-*, vol-*)", safe(val))
				}
				ids = append(ids, val)
			} else {
				for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					if err := rejectControlOrFileURI(args[i]); err != nil {
						return nil, err
					}
					if !isTaggableEC2ResourceID(args[i]) {
						return nil, fmt.Errorf("unsupported resource ID %s (allowed: i-*, ami-*, snap-*, vol-*)", safe(args[i]))
					}
					ids = append(ids, args[i])
				}
			}
		case "tags":
			hasTags = true
			if !hasEq {
				for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					if err := rejectControlOrFileURI(args[i]); err != nil {
						return nil, err
					}
				}
			}
		case "output", "query":
			if !hasEq && i+1 < len(args) {
				i++
				if err := rejectControlOrFileURI(args[i]); err != nil {
					return nil, err
				}
			}
		default:
			return nil, fmt.Errorf("flag --%s is not allowed on create-tags", safe(name))
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("--resources is required")
	}
	if !hasTags {
		return nil, fmt.Errorf("--tags is required")
	}
	return ids, nil
}

func isTaggableEC2ResourceID(id string) bool {
	return ec2InstanceIDRE.MatchString(id) || ec2ImageIDRE.MatchString(id) ||
		ec2SnapshotIDRE.MatchString(id) || ec2VolumeIDRE.MatchString(id)
}

func validateEC2CreateImageArgs(args []string) (string, string, error) {
	allowed := map[string]bool{
		"instance-id":        true,
		"name":               true,
		"description":        true,
		"no-reboot":          true,
		"reboot":             true,
		"tag-specifications": true,
		"output":             true,
		"query":              true,
	}
	var instanceID, imageName string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if err := rejectControlOrFileURI(arg); err != nil {
			return "", "", err
		}
		if !strings.HasPrefix(arg, "--") {
			if strings.HasPrefix(arg, "-") {
				return "", "", fmt.Errorf("short flag %s is not allowed", safe(arg))
			}
			continue
		}
		name, val, hasEq := strings.Cut(arg[2:], "=")
		if !allowed[name] {
			return "", "", fmt.Errorf("flag --%s is not allowed on create-image", safe(name))
		}
		if hasEq {
			if err := rejectControlOrFileURI(val); err != nil {
				return "", "", err
			}
		}
		switch name {
		case "instance-id":
			if !hasEq {
				if i+1 >= len(args) {
					return "", "", fmt.Errorf("--instance-id requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return "", "", err
				}
			}
			if !ec2InstanceIDRE.MatchString(val) {
				return "", "", fmt.Errorf("--instance-id must be an instance ID (`i-...`)")
			}
			instanceID = val
		case "name":
			if !hasEq {
				if i+1 >= len(args) {
					return "", "", fmt.Errorf("--name requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return "", "", err
				}
			}
			if val == "" || strings.HasPrefix(val, "-") {
				return "", "", fmt.Errorf("--name must be non-empty")
			}
			imageName = val
		}
	}
	if instanceID == "" {
		return "", "", fmt.Errorf("--instance-id is required")
	}
	if imageName == "" {
		return "", "", fmt.Errorf("--name is required")
	}
	return instanceID, imageName, nil
}

func validateSSMReadArgs(sub string, args []string) error {
	allowed := map[string]bool{
		"command-id":  true,
		"instance-id": true,
		"output":      true,
		"query":       true,
	}
	if sub == "list-command-invocations" {
		allowed["details"] = true
		allowed["max-results"] = true
	}
	for _, arg := range args {
		if err := rejectControlOrFileURI(arg); err != nil {
			return err
		}
		if strings.HasPrefix(arg, "--") {
			name, val, hasEq := strings.Cut(arg[2:], "=")
			if !allowed[name] {
				return fmt.Errorf("flag --%s is not allowed on ssm %s", safe(name), sub)
			}
			if hasEq {
				if err := rejectControlOrFileURI(val); err != nil {
					return err
				}
			}
		} else if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("short flag %s is not allowed on ssm %s", safe(arg), sub)
		}
	}
	return nil
}

func validateSSMSendCommandArgs(args []string) ([]string, string, error) {
	allowed := map[string]bool{
		"instance-ids":      true,
		"document-name":     true,
		"parameters":        true,
		"comment":           true,
		"timeout-seconds":   true,
		"execution-timeout": true,
		"output":            true,
		"query":             true,
	}
	var ids []string
	var docName string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if err := rejectControlOrFileURI(arg); err != nil {
			return nil, "", err
		}
		if !strings.HasPrefix(arg, "--") {
			if strings.HasPrefix(arg, "-") {
				return nil, "", fmt.Errorf("short flag %s is not allowed", safe(arg))
			}
			continue
		}
		name, val, hasEq := strings.Cut(arg[2:], "=")
		if !allowed[name] {
			return nil, "", fmt.Errorf("flag --%s is not allowed on ssm send-command (use --instance-ids, never --targets)", safe(name))
		}
		if hasEq {
			if err := rejectControlOrFileURI(val); err != nil {
				return nil, "", err
			}
		}
		switch name {
		case "instance-ids":
			if hasEq {
				for _, part := range strings.Split(val, ",") {
					if !ec2InstanceIDRE.MatchString(part) {
						return nil, "", fmt.Errorf("--instance-ids requires EC2 instance IDs (`i-...`)")
					}
					ids = append(ids, part)
				}
			} else {
				for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					if err := rejectControlOrFileURI(args[i]); err != nil {
						return nil, "", err
					}
					if !ec2InstanceIDRE.MatchString(args[i]) {
						return nil, "", fmt.Errorf("--instance-ids requires EC2 instance IDs (`i-...`)")
					}
					ids = append(ids, args[i])
				}
			}
		case "document-name":
			if !hasEq {
				if i+1 >= len(args) {
					return nil, "", fmt.Errorf("--document-name requires a value")
				}
				i++
				val = args[i]
				if err := rejectControlOrFileURI(val); err != nil {
					return nil, "", err
				}
			}
			if !ssmDocumentNameRE.MatchString(val) {
				return nil, "", fmt.Errorf("invalid --document-name")
			}
			docName = val
		}
	}
	if len(ids) == 0 {
		return nil, "", fmt.Errorf("--instance-ids is required (explicit instance IDs only; --targets is refused)")
	}
	if docName == "" {
		return nil, "", fmt.Errorf("--document-name is required")
	}
	return ids, docName, nil
}

var allowedSSMStartSessionDocs = map[string]bool{
	"AWS-StartSSHSession":            true,
	"AWS-StartPortForwardingSession": true,
}

func validateSSMStartSessionArgs(args []string) (string, string, error) {
	allowed := map[string]bool{
		"target":        true,
		"document-name": true,
		"parameters":    true,
		"reason":        true,
	}
	var targetID string
	var docName string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if err := rejectControlOrFileURI(arg); err != nil {
			return "", "", err
		}
		if !strings.HasPrefix(arg, "--") {
			if strings.HasPrefix(arg, "-") {
				return "", "", fmt.Errorf("short flag %s is not allowed", safe(arg))
			}
			continue
		}
		name, val, hasEq := strings.Cut(arg[2:], "=")
		if !allowed[name] {
			return "", "", fmt.Errorf("flag --%s is not allowed on ssm start-session", safe(name))
		}
		if hasEq {
			if err := rejectControlOrFileURI(val); err != nil {
				return "", "", err
			}
		}
		readOne := func() (string, error) {
			if hasEq {
				if err := rejectControlOrFileURI(val); err != nil {
					return "", err
				}
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("--%s requires a value", name)
			}
			i++
			if err := rejectControlOrFileURI(args[i]); err != nil {
				return "", err
			}
			return args[i], nil
		}
		switch name {
		case "target":
			v, err := readOne()
			if err != nil {
				return "", "", err
			}
			if !ec2InstanceIDRE.MatchString(v) {
				return "", "", fmt.Errorf("--target requires an EC2 instance ID (`i-...`)")
			}
			targetID = v
		case "document-name":
			v, err := readOne()
			if err != nil {
				return "", "", err
			}
			if !allowedSSMStartSessionDocs[v] {
				return "", "", fmt.Errorf("--document-name %q is not allowed on ssm start-session (only AWS-StartSSHSession and AWS-StartPortForwardingSession are allowed)", safe(v))
			}
			docName = v
		case "parameters", "reason":
			if _, err := readOne(); err != nil {
				return "", "", err
			}
		}
	}
	if targetID == "" {
		return "", "", fmt.Errorf("--target is required (EC2 instance ID `i-...`)")
	}
	return targetID, docName, nil
}

// parseEC2InstanceMutationArgs keeps formatting separate from the instance list so
// output options cannot add mutation targets or change the authorization metadata.
func parseEC2InstanceMutationArgs(args []string) (ids, formatting []string, err error) {
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		name, value, hasEq := strings.Cut(args[i], "=")
		if name == "-o" {
			name = "--output"
		}
		if seen[name] {
			return nil, nil, fmt.Errorf("repeated %s is not supported", safe(name))
		}
		seen[name] = true
		switch name {
		case "--instance-ids":
			if hasEq {
				ids = append(ids, value)
			} else {
				for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					ids = append(ids, args[i])
				}
			}
			if len(ids) == 0 {
				return nil, nil, fmt.Errorf("--instance-ids requires at least one instance ID (`i-...`)")
			}
			for _, id := range ids {
				if !ec2InstanceIDRE.MatchString(id) {
					return nil, nil, fmt.Errorf("--instance-ids requires an instance ID (`i-...`)")
				}
			}
		case "--output", "--query":
			if !hasEq {
				if i+1 >= len(args) {
					return nil, nil, fmt.Errorf("%s requires a value", name)
				}
				i++
				value = args[i]
			}
			if value == "" || strings.HasPrefix(value, "-") {
				return nil, nil, fmt.Errorf("%s requires a non-empty value that does not start with -", name)
			}
			if err := rejectControlOrFileURI(value); err != nil {
				return nil, nil, err
			}
			if name == "--output" {
				switch value {
				case "json", "text", "table", "yaml", "yaml-stream":
				default:
					return nil, nil, fmt.Errorf("--output must be json, text, table, yaml or yaml-stream")
				}
			}
			formatting = append(formatting, name, value)
		case "--no-cli-pager":
			if hasEq {
				return nil, nil, fmt.Errorf("--no-cli-pager takes no value")
			}
			formatting = append(formatting, name)
		default:
			return nil, nil, fmt.Errorf("only --instance-ids, --output (-o), --query and --no-cli-pager are accepted")
		}
	}
	if len(ids) == 0 {
		return nil, nil, fmt.Errorf("--instance-ids requires at least one instance ID (`i-...`)")
	}
	return ids, formatting, nil
}

func parseRequiredIDListFlag(args []string, flagName string, re *regexp.Regexp, desc string) ([]string, error) {
	var ids []string
	seen := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if err := rejectControlOrFileURI(arg); err != nil {
			return nil, err
		}
		name, val, hasEq := strings.Cut(arg, "=")
		if name != flagName {
			return nil, fmt.Errorf("only %s is accepted", flagName)
		}
		if seen {
			return nil, fmt.Errorf("repeated %s is not supported", flagName)
		}
		seen = true
		if hasEq {
			if !re.MatchString(val) {
				return nil, fmt.Errorf("%s requires %s", flagName, desc)
			}
			ids = append(ids, val)
		} else {
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				if !re.MatchString(args[i]) {
					return nil, fmt.Errorf("%s requires %s", flagName, desc)
				}
				ids = append(ids, args[i])
			}
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s requires at least one %s", flagName, desc)
	}
	return ids, nil
}

func parseSingleRequiredIDFlag(args []string, flagName string, re *regexp.Regexp, desc string) (string, error) {
	ids, err := parseRequiredIDListFlag(args, flagName, re, desc)
	if err != nil {
		return "", err
	}
	if len(ids) != 1 {
		return "", fmt.Errorf("%s takes exactly one %s", flagName, desc)
	}
	return ids[0], nil
}

// parseImageUploadFlags keeps these creation commands closed to positional arguments,
// duplicate options, file URIs and AWS CLI input indirection.
func parseImageUploadFlags(args []string, allowed map[string]bool) (map[string][]string, error) {
	vals := map[string][]string{}
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			return nil, fmt.Errorf("unexpected positional argument %q", args[i])
		}
		key, val, eq := strings.Cut(args[i][2:], "=")
		if !allowed[key] {
			return nil, fmt.Errorf("flag --%s is not allowed", key)
		}
		if _, seen := vals[key]; seen {
			return nil, fmt.Errorf("duplicate flag --%s", key)
		}
		if key == "ena-support" || key == "no-ena-support" {
			if eq {
				return nil, fmt.Errorf("--%s takes no value", key)
			}
			vals[key] = nil
			continue
		}
		var values []string
		if eq {
			values = []string{val}
		} else {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return nil, fmt.Errorf("--%s requires a value", key)
			}
			i++
			values = []string{args[i]}
			if key == "block-device-mappings" || key == "tag-specifications" {
				for i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
					i++
					values = append(values, args[i])
				}
			}
		}
		for _, value := range values {
			if err := rejectControlOrFileURI(value); err != nil {
				return nil, err
			}
			if value == "" {
				return nil, fmt.Errorf("--%s must be non-empty", key)
			}
		}
		vals[key] = values
	}
	return vals, nil
}

func classifyEBS(answer callbroker.Answer, input callbroker.CLIInput) callbroker.Answer {
	if len(input.Argv) < 2 || input.Argv[1] != "upload-snapshot" {
		return unsupported(answer, "only ebs upload-snapshot is enabled")
	}
	fenceName, fenceRoot, msg := parseEC2FenceRoot(input)
	if msg != "" {
		return refused(answer, "scope", msg, ec2FenceNextStep(input))
	}
	vals, err := parseImageUploadFlags(input.Argv[2:], ebsUploadFlags)
	if err != nil {
		return unsupported(answer, "ebs upload-snapshot: "+err.Error())
	}
	if len(vals["file"]) == 0 {
		return unsupported(answer, "--file is required")
	}
	for _, key := range []string{"file", "changed-from"} {
		if len(vals[key]) == 0 {
			continue
		}
		value := vals[key][0]
		if path.IsAbs(value) || strings.Contains(value, "file://") || strings.ContainsRune(value, 0) {
			return unsupported(answer, "--"+key+" must be a workspace-relative path")
		}
		for _, part := range strings.Split(value, "/") {
			if part == ".." {
				return unsupported(answer, "--"+key+" must not traverse outside the workspace")
			}
		}
		if path.Clean(value) == "." {
			return unsupported(answer, "--"+key+" must name a file")
		}
	}
	if v := vals["parent-snapshot-id"]; len(v) > 0 && !ec2SnapshotIDRE.MatchString(v[0]) {
		return unsupported(answer, "--parent-snapshot-id must be a snapshot ID (`snap-...`)")
	}
	for _, key := range []string{"volume-size", "concurrency", "timeout"} {
		if v := vals[key]; len(v) > 0 {
			n, err := strconv.ParseInt(v[0], 10, 64)
			if err != nil || n <= 0 {
				return unsupported(answer, "--"+key+" must be a positive integer")
			}
		}
	}
	return ec2Write(answer, input, append([]string(nil), input.Argv...), "ec2_mutate", fenceRoot+"/ebs-upload/"+path.Clean(vals["file"][0]),
		fmt.Sprintf("upload EBS snapshot from %s under host fence %s", vals["file"][0], fenceName), fenceRoot)
}
