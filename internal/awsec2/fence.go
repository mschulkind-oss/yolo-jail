// Package awsec2 enforces host-side EC2 and SSM tag fences, shape/count/volume/TTL caps,
// and network/IAM/region pins for brokered aws-broker calls (YOLO-JAIL-102).
//
// All policy comes exclusively from user-scope `[aws_ec2_fences.<name>]` on the host.
// Pre-flight verification runs via the host's pinned AWS CLI before any mutation executes.
package awsec2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// Runner executes a host AWS CLI command (with pinned env/profile/region already applied)
// and returns its stdout, stderr, exit code, and transport error.
type Runner func(ctx context.Context, argv []string) (stdout, stderr []byte, exitCode int, err error)

// Result is the rewritten canonical argv after host fence enforcement and mandatory tag/network injection.
type Result struct {
	Argv []string
}

var (
	shorthandVolSizeRE = regexp.MustCompile(`VolumeSize\s*=\s*["']?(\d+)`)
	tagKeyRE           = regexp.MustCompile(`Key=([^,}\]]+)`)
)

// ApplyFenceEnv returns a copy of baseEnv with the fence's pinned AWS_PROFILE and
// AWS_REGION/AWS_DEFAULT_REGION applied (and static AWS_* credentials stripped when
// Profile is explicitly pinned).
func ApplyFenceEnv(baseEnv []string, fence config.AWSEC2Fence) []string {
	if fence.Profile == "" && fence.Region == "" {
		return append([]string(nil), baseEnv...)
	}
	drop := map[string]bool{}
	if fence.Profile != "" {
		drop["AWS_PROFILE"] = true
		drop["AWS_ACCESS_KEY_ID"] = true
		drop["AWS_SECRET_ACCESS_KEY"] = true
		drop["AWS_SESSION_TOKEN"] = true
	}
	if fence.Region != "" {
		drop["AWS_REGION"] = true
		drop["AWS_DEFAULT_REGION"] = true
	}
	env := make([]string, 0, len(baseEnv)+3)
	for _, entry := range baseEnv {
		if k, _, ok := strings.Cut(entry, "="); ok && drop[k] {
			continue
		}
		env = append(env, entry)
	}
	if fence.Profile != "" {
		env = append(env, "AWS_PROFILE="+fence.Profile)
	}
	if fence.Region != "" {
		env = append(env, "AWS_REGION="+fence.Region, "AWS_DEFAULT_REGION="+fence.Region)
	}
	return env
}

// Enforce validates and rewrites an EC2 or SSM canonical argv against the user's host fence.
// Read operations pass through unchanged after fence lookup; write operations run pre-flight
// ownership/quota verification and inject mandatory tags/network/TTL settings.
func Enforce(ctx context.Context, fence config.AWSEC2Fence, argv []string, runner Runner, now time.Time) (Result, error) {
	if len(argv) < 2 {
		return Result{}, errors.New("aws ec2/ssm fence: empty command")
	}
	service, sub := argv[0], argv[1]
	args := argv[2:]

	if service == "ec2" {
		switch sub {
		case "describe-instances", "describe-images", "describe-snapshots",
			"describe-instance-status", "get-console-output",
			"describe-subnets", "describe-security-groups":
			return Result{Argv: append([]string(nil), argv...)}, nil
		case "run-instances":
			return enforceRunInstances(ctx, fence, args, runner, now)
		case "start-instances":
			return enforceStartInstances(ctx, fence, args, runner)
		case "stop-instances", "terminate-instances":
			return enforceTaggedInstancesOp(ctx, fence, sub, args, runner)
		case "modify-instance-attribute":
			return enforceModifyInstanceAttribute(ctx, fence, args, runner)
		case "create-tags":
			return enforceCreateTags(ctx, fence, args, runner)
		case "create-image":
			return enforceCreateImage(ctx, fence, args, runner, now)
		case "register-image":
			return enforceRegisterImage(ctx, fence, args, runner, now)
		case "deregister-image":
			return enforceDeregisterImage(ctx, fence, args, runner)
		case "delete-snapshot":
			return enforceDeleteSnapshot(ctx, fence, args, runner)
		default:
			return Result{}, fmt.Errorf("ec2 %s is not permitted under fence %q", sub, fence.Name)
		}
	}

	if service == "ssm" {
		switch sub {
		case "get-command-invocation", "list-command-invocations":
			return Result{Argv: append([]string(nil), argv...)}, nil
		case "send-command":
			return enforceSSMSendCommand(ctx, fence, args, runner)
		case "start-session":
			return enforceSSMStartSession(ctx, fence, args, runner)
		default:
			return Result{}, fmt.Errorf("ssm %s is not permitted under fence %q", sub, fence.Name)
		}
	}

	return Result{}, fmt.Errorf("service %q is not governed by EC2/SSM fence %q", service, fence.Name)
}

func enforceRunInstances(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner, now time.Time) (Result, error) {
	if runner == nil {
		return Result{}, errors.New("host AWS runner unavailable for pre-flight quota check")
	}
	args, callerTags, err := takeTagSpecifications(args, fence)
	if err != nil {
		return Result{}, err
	}
	var (
		instanceType    string
		count           = 1
		subnetID        string
		sgIDs           []string
		iamProfile      string
		hasIAMProfile   bool
		shutdownBehav   string
		blockDeviceVals []string
	)
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			continue
		}
		name, val, hasEq := strings.Cut(args[i][2:], "=")
		readOne := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("--%s requires a value", name)
			}
			i++
			return args[i], nil
		}
		readList := func() []string {
			if hasEq {
				return strings.Split(val, ",")
			}
			var out []string
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				out = append(out, args[i])
			}
			return out
		}
		switch name {
		case "instance-type":
			v, err := readOne()
			if err != nil {
				return Result{}, err
			}
			instanceType = v
		case "count":
			v, err := readOne()
			if err != nil {
				return Result{}, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return Result{}, fmt.Errorf("ec2 run-instances --count must be a positive integer")
			}
			count = n
		case "subnet-id":
			v, err := readOne()
			if err != nil {
				return Result{}, err
			}
			subnetID = v
		case "security-group-ids":
			sgIDs = append(sgIDs, readList()...)
		case "iam-instance-profile":
			if hasIAMProfile {
				return Result{}, fmt.Errorf("duplicate flag --iam-instance-profile")
			}
			hasIAMProfile = true
			v, err := readOne()
			if err != nil {
				return Result{}, err
			}
			iamProfile = v
		case "instance-initiated-shutdown-behavior":
			v, err := readOne()
			if err != nil {
				return Result{}, err
			}
			shutdownBehav = v
		case "block-device-mappings":
			blockDeviceVals = append(blockDeviceVals, readList()...)
		}
	}

	// 1. Instance type allowlist
	if !slices.Contains(fence.InstanceTypes, instanceType) {
		return Result{}, fmt.Errorf("instance type %q is not in fence %q allowlist (%s)", instanceType, fence.Name, strings.Join(fence.InstanceTypes, ", "))
	}

	// 2. Count vs MaxInstances + live quota check
	if count > fence.MaxInstances {
		return Result{}, fmt.Errorf("requested --count %d exceeds fence %q max_instances (%d)", count, fence.Name, fence.MaxInstances)
	}
	existing, err := countTaggedNonTerminatedInstances(ctx, fence, runner)
	if err != nil {
		return Result{}, err
	}
	if existing+count > fence.MaxInstances {
		return Result{}, fmt.Errorf("launching %d instance(s) would exceed fence %q max_instances (%d existing + %d requested > %d); terminate an existing fenced instance first", count, fence.Name, existing, count, fence.MaxInstances)
	}

	// 3. EBS volume size cap
	for _, bdm := range blockDeviceVals {
		if err := checkBlockDeviceVolumeCap(bdm, fence.MaxVolumeGB); err != nil {
			return Result{}, fmt.Errorf("fence %q: %w", fence.Name, err)
		}
	}

	// 4. Subnet & security group pins
	out := append([]string{"ec2", "run-instances"}, args...)
	if subnetID == "" {
		out = append(out, "--subnet-id", fence.Subnets[0])
	} else if !slices.Contains(fence.Subnets, subnetID) {
		return Result{}, fmt.Errorf("subnet %q is not in fence %q allowlist (%s)", subnetID, fence.Name, strings.Join(fence.Subnets, ", "))
	}
	if len(sgIDs) == 0 {
		out = append(out, "--security-group-ids")
		out = append(out, fence.SecurityGroups...)
	} else {
		for _, sg := range sgIDs {
			if !slices.Contains(fence.SecurityGroups, sg) {
				return Result{}, fmt.Errorf("security group %q is not in fence %q allowlist (%s)", sg, fence.Name, strings.Join(fence.SecurityGroups, ", "))
			}
		}
	}

	// 5. IAM instance profile pin
	if iamProfile != "" {
		if len(fence.IAMInstanceProfiles) == 0 {
			return Result{}, fmt.Errorf("fence %q does not allow --iam-instance-profile (no iam_instance_profiles allowlisted)", fence.Name)
		}
		if !matchesIAMProfileAllowlist(iamProfile, fence.IAMInstanceProfiles) {
			return Result{}, fmt.Errorf("--iam-instance-profile %q is not in fence %q allowlist", iamProfile, fence.Name)
		}
	}

	// 6. Shutdown behavior pin
	if fence.ShutdownBehavior == "terminate" {
		if shutdownBehav == "" {
			out = append(out, "--instance-initiated-shutdown-behavior", "terminate")
		} else if shutdownBehav != "terminate" {
			return Result{}, fmt.Errorf("fence %q requires --instance-initiated-shutdown-behavior terminate (got %q)", fence.Name, shutdownBehav)
		}
	}

	// 7. Mandatory ownership tags + ExpiresAt TTL injected on host for both instance and volume.
	expiresAt := now.UTC().Add(fence.MaxTTL).Format(time.RFC3339)
	mandatoryTags := buildMandatoryTags(fence.Tags, expiresAt)
	return withMandatoryTagSpecifications(out, callerTags, []string{"instance", "volume"}, mandatoryTags)
}

func enforceStartInstances(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner) (Result, error) {
	ids := extractListFlagValues(args, "--instance-ids")
	if len(ids) == 0 {
		return Result{}, errors.New("ec2 start-instances requires --instance-ids")
	}
	if _, err := verifyInstancesOwned(ctx, fence, ids, runner); err != nil {
		return Result{}, err
	}
	existing, err := countTaggedNonTerminatedInstances(ctx, fence, runner)
	if err != nil {
		return Result{}, err
	}
	if existing > fence.MaxInstances {
		return Result{}, fmt.Errorf("fence %q already has %d non-terminated tagged instances (cap %d); terminate excess instances first", fence.Name, existing, fence.MaxInstances)
	}
	return Result{Argv: append([]string{"ec2", "start-instances"}, args...)}, nil
}

func enforceTaggedInstancesOp(ctx context.Context, fence config.AWSEC2Fence, sub string, args []string, runner Runner) (Result, error) {
	ids := extractListFlagValues(args, "--instance-ids")
	if len(ids) == 0 {
		return Result{}, fmt.Errorf("ec2 %s requires --instance-ids", sub)
	}
	if _, err := verifyInstancesOwned(ctx, fence, ids, runner); err != nil {
		return Result{}, err
	}
	return Result{Argv: append([]string{"ec2", sub}, args...)}, nil
}

func enforceModifyInstanceAttribute(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner) (Result, error) {
	var instanceID, instTypeRaw string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			continue
		}
		name, val, hasEq := strings.Cut(args[i][2:], "=")
		readOne := func() string {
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
		case "instance-id":
			instanceID = readOne()
		case "instance-type":
			instTypeRaw = readOne()
		}
	}
	if instanceID == "" {
		return Result{}, errors.New("ec2 modify-instance-attribute requires --instance-id")
	}
	if instTypeRaw != "" {
		instType := parseInstanceTypeAttribute(instTypeRaw)
		if !slices.Contains(fence.InstanceTypes, instType) {
			return Result{}, fmt.Errorf("instance type %q is not in fence %q allowlist (%s)", instType, fence.Name, strings.Join(fence.InstanceTypes, ", "))
		}
	}
	instances, err := verifyInstancesOwned(ctx, fence, []string{instanceID}, runner)
	if err != nil {
		return Result{}, err
	}
	if instances[0].State.Name != "stopped" {
		return Result{}, fmt.Errorf("instance %s is %q; ec2 modify-instance-attribute is allowed only on stopped fenced instances", instanceID, instances[0].State.Name)
	}
	return Result{Argv: append([]string{"ec2", "modify-instance-attribute"}, args...)}, nil
}

func enforceCreateTags(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner) (Result, error) {
	var resourceIDs []string
	var tagVals []string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			continue
		}
		name, val, hasEq := strings.Cut(args[i][2:], "=")
		readList := func() []string {
			if hasEq {
				return []string{val}
			}
			var out []string
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				out = append(out, args[i])
			}
			return out
		}
		switch name {
		case "resources":
			resourceIDs = append(resourceIDs, readList()...)
		case "tags":
			tagVals = append(tagVals, readList()...)
		}
	}
	if len(resourceIDs) == 0 {
		return Result{}, errors.New("ec2 create-tags requires --resources")
	}
	for _, tv := range tagVals {
		if err := checkForbiddenTagKeys(tv, fence.Tags); err != nil {
			return Result{}, err
		}
	}
	// Verify every target resource already carries the mandatory ownership tags.
	var instIDs, amiIDs, snapIDs, volIDs []string
	for _, id := range resourceIDs {
		switch {
		case strings.HasPrefix(id, "i-"):
			instIDs = append(instIDs, id)
		case strings.HasPrefix(id, "ami-"):
			amiIDs = append(amiIDs, id)
		case strings.HasPrefix(id, "snap-"):
			snapIDs = append(snapIDs, id)
		case strings.HasPrefix(id, "vol-"):
			volIDs = append(volIDs, id)
		default:
			return Result{}, fmt.Errorf("resource %q is not a supported tag-fenced EC2 resource", id)
		}
	}
	if len(instIDs) > 0 {
		if _, err := verifyInstancesOwned(ctx, fence, instIDs, runner); err != nil {
			return Result{}, err
		}
	}
	if len(amiIDs) > 0 {
		if err := verifyImagesOwned(ctx, fence, amiIDs, false, runner); err != nil {
			return Result{}, err
		}
	}
	if len(snapIDs) > 0 {
		if err := verifySnapshotsOwned(ctx, fence, snapIDs, runner); err != nil {
			return Result{}, err
		}
	}
	if len(volIDs) > 0 {
		if err := verifyVolumesOwned(ctx, fence, volIDs, runner); err != nil {
			return Result{}, err
		}
	}
	return Result{Argv: append([]string{"ec2", "create-tags"}, args...)}, nil
}

func enforceCreateImage(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner, now time.Time) (Result, error) {
	args, callerTags, err := takeTagSpecifications(args, fence)
	if err != nil {
		return Result{}, err
	}
	var instanceID, imageName string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			continue
		}
		name, val, hasEq := strings.Cut(args[i][2:], "=")
		readOne := func() string {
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
		case "instance-id":
			instanceID = readOne()
		case "name":
			imageName = readOne()

		}
	}
	if len(fence.AMINamePrefixes) == 0 {
		return Result{}, fmt.Errorf("fence %q does not allow ec2 create-image (no ami_name_prefixes configured)", fence.Name)
	}
	if !matchesAnyPrefix(imageName, fence.AMINamePrefixes) {
		return Result{}, fmt.Errorf("AMI name %q does not match fence %q ami_name_prefixes (%s)", imageName, fence.Name, strings.Join(fence.AMINamePrefixes, ", "))
	}
	if _, err := verifyInstancesOwned(ctx, fence, []string{instanceID}, runner); err != nil {
		return Result{}, err
	}
	expiresAt := now.UTC().Add(fence.MaxTTL).Format(time.RFC3339)
	mandatoryTags := buildMandatoryTags(fence.Tags, expiresAt)
	out := append([]string{"ec2", "create-image"}, args...)
	return withMandatoryTagSpecifications(out, callerTags, []string{"image", "snapshot"}, mandatoryTags)
}

func enforceDeregisterImage(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner) (Result, error) {
	id := extractSingleFlagValue(args, "--image-id")
	if id == "" {
		return Result{}, errors.New("ec2 deregister-image requires --image-id")
	}
	if err := verifyImagesOwned(ctx, fence, []string{id}, true, runner); err != nil {
		return Result{}, err
	}
	return Result{Argv: append([]string{"ec2", "deregister-image"}, args...)}, nil
}

func enforceDeleteSnapshot(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner) (Result, error) {
	id := extractSingleFlagValue(args, "--snapshot-id")
	if id == "" {
		return Result{}, errors.New("ec2 delete-snapshot requires --snapshot-id")
	}
	if err := verifySnapshotsOwned(ctx, fence, []string{id}, runner); err != nil {
		return Result{}, err
	}
	return Result{Argv: append([]string{"ec2", "delete-snapshot"}, args...)}, nil
}

func enforceSSMSendCommand(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner) (Result, error) {
	ids := extractListFlagValues(args, "--instance-ids")
	if len(ids) == 0 {
		return Result{}, errors.New("ssm send-command requires --instance-ids")
	}
	if _, err := verifyInstancesOwned(ctx, fence, ids, runner); err != nil {
		return Result{}, err
	}
	return Result{Argv: append([]string{"ssm", "send-command"}, args...)}, nil
}

func enforceSSMStartSession(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner) (Result, error) {
	targetID := extractSingleFlagValue(args, "--target")
	if targetID == "" {
		return Result{}, errors.New("ssm start-session requires --target")
	}
	if doc := extractSingleFlagValue(args, "--document-name"); doc != "" {
		if doc != "AWS-StartSSHSession" && doc != "AWS-StartPortForwardingSession" {
			return Result{}, fmt.Errorf("ssm start-session document %q is not allowed under fence %q (only AWS-StartSSHSession and AWS-StartPortForwardingSession are allowed)", doc, fence.Name)
		}
	}
	if _, err := verifyInstancesOwned(ctx, fence, []string{targetID}, runner); err != nil {
		return Result{}, err
	}
	return Result{Argv: append([]string{"ssm", "start-session"}, args...)}, nil
}

// --- AWS describe pre-flight helpers ---

// Tag is an AWS resource tag, including host-mandated ownership and expiry tags.
type Tag struct {
	Key   string `json:"Key"`
	Value string `json:"Value"`
}

// Internal describe responses use the same AWS tag wire shape.
type awsTag = Tag

type awsInstance struct {
	InstanceID string `json:"InstanceId"`
	State      struct {
		Name string `json:"Name"`
	} `json:"State"`
	Tags []awsTag `json:"Tags"`
}

type describeInstancesResp struct {
	Reservations []struct {
		Instances []awsInstance `json:"Instances"`
	} `json:"Reservations"`
}

func countTaggedNonTerminatedInstances(ctx context.Context, fence config.AWSEC2Fence, runner Runner) (int, error) {
	argv := []string{"ec2", "describe-instances", "--output", "json", "--filters",
		"Name=instance-state-name,Values=pending,running,stopping,stopped"}
	keys := sortedMapKeys(fence.Tags)
	for _, k := range keys {
		argv = append(argv, fmt.Sprintf("Name=tag:%s,Values=%s", k, fence.Tags[k]))
	}
	stdout, stderr, code, err := runner(ctx, argv)
	if err != nil {
		return 0, fmt.Errorf("pre-flight ec2 describe-instances failed: %w", err)
	}
	if code != 0 {
		return 0, fmt.Errorf("pre-flight ec2 describe-instances exited %d: %s", code, strings.TrimSpace(string(stderr)))
	}
	var resp describeInstancesResp
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return 0, fmt.Errorf("pre-flight ec2 describe-instances returned invalid JSON: %w", err)
	}
	count := 0
	for _, r := range resp.Reservations {
		count += len(r.Instances)
	}
	return count, nil
}

func verifyInstancesOwned(ctx context.Context, fence config.AWSEC2Fence, ids []string, runner Runner) ([]awsInstance, error) {
	if runner == nil {
		return nil, errors.New("host AWS runner unavailable for pre-flight ownership check")
	}
	argv := append([]string{"ec2", "describe-instances", "--output", "json", "--instance-ids"}, ids...)
	stdout, stderr, code, err := runner(ctx, argv)
	if err != nil {
		return nil, fmt.Errorf("pre-flight ec2 describe-instances failed: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("pre-flight ec2 describe-instances refused/failed (exit %d): %s", code, strings.TrimSpace(string(stderr)))
	}
	var resp describeInstancesResp
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return nil, fmt.Errorf("pre-flight ec2 describe-instances returned invalid JSON: %w", err)
	}
	found := map[string]awsInstance{}
	for _, r := range resp.Reservations {
		for _, inst := range r.Instances {
			found[inst.InstanceID] = inst
		}
	}
	ordered := make([]awsInstance, 0, len(ids))
	for _, id := range ids {
		inst, ok := found[id]
		if !ok {
			return nil, fmt.Errorf("instance %s not found; refused by fence %q", id, fence.Name)
		}
		if err := checkRequiredTags(id, inst.Tags, fence.Tags, fence.Name); err != nil {
			return nil, err
		}
		ordered = append(ordered, inst)
	}
	return ordered, nil
}

func verifyImagesOwned(ctx context.Context, fence config.AWSEC2Fence, ids []string, checkPrefix bool, runner Runner) error {
	if runner == nil {
		return errors.New("host AWS runner unavailable for pre-flight AMI ownership check")
	}
	argv := append([]string{"ec2", "describe-images", "--owners", "self", "--output", "json", "--image-ids"}, ids...)
	stdout, stderr, code, err := runner(ctx, argv)
	if err != nil {
		return fmt.Errorf("pre-flight ec2 describe-images failed: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("pre-flight ec2 describe-images failed (exit %d): %s", code, strings.TrimSpace(string(stderr)))
	}
	var resp struct {
		Images []struct {
			ImageID string   `json:"ImageId"`
			Name    string   `json:"Name"`
			Tags    []awsTag `json:"Tags"`
		} `json:"Images"`
	}
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return fmt.Errorf("pre-flight ec2 describe-images returned invalid JSON: %w", err)
	}
	found := map[string]struct {
		name string
		tags []awsTag
	}{}
	for _, img := range resp.Images {
		found[img.ImageID] = struct {
			name string
			tags []awsTag
		}{name: img.Name, tags: img.Tags}
	}
	for _, id := range ids {
		img, ok := found[id]
		if !ok {
			return fmt.Errorf("AMI %s not found (or not owned by self); refused by fence %q", id, fence.Name)
		}
		if checkPrefix && len(fence.AMINamePrefixes) > 0 && !matchesAnyPrefix(img.name, fence.AMINamePrefixes) {
			return fmt.Errorf("AMI %s name %q does not match fence %q ami_name_prefixes", id, img.name, fence.Name)
		}
		if err := checkRequiredTags(id, img.tags, fence.Tags, fence.Name); err != nil {
			return err
		}
	}
	return nil
}

func verifySnapshotsOwned(ctx context.Context, fence config.AWSEC2Fence, ids []string, runner Runner) error {
	if runner == nil {
		return errors.New("host AWS runner unavailable for pre-flight snapshot ownership check")
	}
	argv := append([]string{"ec2", "describe-snapshots", "--owner-ids", "self", "--output", "json", "--snapshot-ids"}, ids...)
	stdout, stderr, code, err := runner(ctx, argv)
	if err != nil {
		return fmt.Errorf("pre-flight ec2 describe-snapshots failed: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("pre-flight ec2 describe-snapshots failed (exit %d): %s", code, strings.TrimSpace(string(stderr)))
	}
	var resp struct {
		Snapshots []struct {
			SnapshotID string   `json:"SnapshotId"`
			Tags       []awsTag `json:"Tags"`
		} `json:"Snapshots"`
	}
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return fmt.Errorf("pre-flight ec2 describe-snapshots returned invalid JSON: %w", err)
	}
	found := map[string][]awsTag{}
	for _, snap := range resp.Snapshots {
		found[snap.SnapshotID] = snap.Tags
	}
	for _, id := range ids {
		tags, ok := found[id]
		if !ok {
			return fmt.Errorf("snapshot %s not found (or not owned by self); refused by fence %q", id, fence.Name)
		}
		if err := checkRequiredTags(id, tags, fence.Tags, fence.Name); err != nil {
			return err
		}
	}
	return nil
}

func verifyVolumesOwned(ctx context.Context, fence config.AWSEC2Fence, ids []string, runner Runner) error {
	if runner == nil {
		return errors.New("host AWS runner unavailable for pre-flight volume ownership check")
	}
	argv := append([]string{"ec2", "describe-volumes", "--output", "json", "--volume-ids"}, ids...)
	stdout, stderr, code, err := runner(ctx, argv)
	if err != nil {
		return fmt.Errorf("pre-flight ec2 describe-volumes failed: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("pre-flight ec2 describe-volumes failed (exit %d): %s", code, strings.TrimSpace(string(stderr)))
	}
	var resp struct {
		Volumes []struct {
			VolumeID string   `json:"VolumeId"`
			Tags     []awsTag `json:"Tags"`
		} `json:"Volumes"`
	}
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return fmt.Errorf("pre-flight ec2 describe-volumes returned invalid JSON: %w", err)
	}
	found := map[string][]awsTag{}
	for _, v := range resp.Volumes {
		found[v.VolumeID] = v.Tags
	}
	for _, id := range ids {
		tags, ok := found[id]
		if !ok {
			return fmt.Errorf("volume %s not found; refused by fence %q", id, fence.Name)
		}
		if err := checkRequiredTags(id, tags, fence.Tags, fence.Name); err != nil {
			return err
		}
	}
	return nil
}

func checkRequiredTags(resourceID string, actual []awsTag, required map[string]string, fenceName string) error {
	got := make(map[string]string, len(actual))
	for _, t := range actual {
		got[t.Key] = t.Value
	}
	for _, k := range sortedMapKeys(required) {
		if got[k] != required[k] {
			return fmt.Errorf("resource %s does not carry required ownership tag %s=%s (fence %q); mutation refused", resourceID, k, required[k], fenceName)
		}
	}
	return nil
}

func checkFenceTagKey(k string, ownership map[string]string) error {
	if k == "ExpiresAt" {
		return errors.New("jail may not set or modify reserved TTL tag \"ExpiresAt\"")
	}
	if _, isOwn := ownership[k]; isOwn {
		return fmt.Errorf("jail may not set or modify host-enforced ownership tag %q", k)
	}
	return nil
}

func checkForbiddenTagKeys(raw string, ownership map[string]string) error {
	forbidden := func(k string) error { return checkFenceTagKey(k, ownership) }
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
			return fmt.Errorf("invalid JSON in tag specification: %w", err)
		}
		if err := walkJSONTagKeys(parsed, forbidden); err != nil {
			return err
		}
		return nil
	}
	for _, m := range tagKeyRE.FindAllStringSubmatch(raw, -1) {
		k := strings.Trim(strings.TrimSpace(m[1]), `"'`)
		if err := forbidden(k); err != nil {
			return err
		}
	}
	return nil
}

func walkJSONTagKeys(v any, check func(string) error) error {
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if err := walkJSONTagKeys(item, check); err != nil {
				return err
			}
		}
	case map[string]any:
		if k, ok := x["Key"].(string); ok {
			if err := check(k); err != nil {
				return err
			}
		}
		for _, child := range x {
			if err := walkJSONTagKeys(child, check); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkBlockDeviceVolumeCap(raw string, maxGB int) error {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
			return fmt.Errorf("invalid JSON in --block-device-mappings: %w", err)
		}
		return walkJSONVolumeSizes(parsed, maxGB)
	}
	for _, m := range shorthandVolSizeRE.FindAllStringSubmatch(raw, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || n > maxGB {
			return fmt.Errorf("EBS VolumeSize=%s exceeds max_volume_gb (%d)", m[1], maxGB)
		}
	}
	return nil
}

func walkJSONVolumeSizes(v any, maxGB int) error {
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if err := walkJSONVolumeSizes(item, maxGB); err != nil {
				return err
			}
		}
	case map[string]any:
		if sz, ok := x["VolumeSize"]; ok {
			if f, ok := sz.(float64); ok && int(f) > maxGB {
				return fmt.Errorf("EBS VolumeSize=%d exceeds max_volume_gb (%d)", int(f), maxGB)
			}
		}
		for _, child := range x {
			if err := walkJSONVolumeSizes(child, maxGB); err != nil {
				return err
			}
		}
	}
	return nil
}

func matchesIAMProfileAllowlist(raw string, allowlist []string) bool {
	trimmed := strings.TrimSpace(raw)
	// Only the AWS shorthand `Name=<v>` / `Arn=<v>` and single-key JSON `{"Name":"<v>"}` /
	// `{"Arn":"<v>"}` are accepted. A bare name, or a JSON object with extra or unknown keys,
	// is refused even when its value is allowlisted.
	if strings.HasPrefix(trimmed, "Name=") {
		return slices.Contains(allowlist, strings.TrimPrefix(trimmed, "Name="))
	}
	if strings.HasPrefix(trimmed, "Arn=") {
		return slices.Contains(allowlist, strings.TrimPrefix(trimmed, "Arn="))
	}
	if strings.HasPrefix(trimmed, "{") {
		key, val, members, ok := singleJSONMember(trimmed)
		if !ok || members != 1 {
			return false
		}
		if key != "Name" && key != "Arn" {
			return false
		}
		return val != "" && slices.Contains(allowlist, val)
	}
	return false
}

// singleJSONMember walks a JSON object token by token and returns its last member's key and
// string value plus the total member count. Repeated member names are counted separately, so a
// duplicate key cannot collapse into a single map entry.
func singleJSONMember(raw string) (key, val string, members int, ok bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "", "", 0, false
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "", "", 0, false
		}
		k, isStr := tok.(string)
		if !isStr {
			return "", "", 0, false
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			return "", "", 0, false
		}
		key, val = k, v
		members++
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return "", "", 0, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", "", 0, false
	}
	return key, val, members, true
}

func parseInstanceTypeAttribute(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "Value=") {
		return strings.TrimPrefix(trimmed, "Value=")
	}
	if strings.HasPrefix(trimmed, "{") {
		var m map[string]string
		if json.Unmarshal([]byte(trimmed), &m) == nil && m["Value"] != "" {
			return m["Value"]
		}
	}
	return trimmed
}

func buildMandatoryTags(ownership map[string]string, expiresAt string) []awsTag {
	keys := sortedMapKeys(ownership)
	out := make([]awsTag, 0, len(keys)+1)
	for _, k := range keys {
		out = append(out, awsTag{Key: k, Value: ownership[k]})
	}
	out = append(out, awsTag{Key: "ExpiresAt", Value: expiresAt})
	return out
}

func formatTagSpec(resourceType string, tags []awsTag) string {
	parts := make([]string, 0, len(tags))
	for _, t := range tags {
		parts = append(parts, fmt.Sprintf("{Key=%s,Value=%s}", t.Key, t.Value))
	}
	return fmt.Sprintf("ResourceType=%s,Tags=[%s]", resourceType, strings.Join(parts, ","))
}

func matchesAnyPrefix(value string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(value, p) {
			return true
		}
	}
	return false
}

func extractListFlagValues(args []string, flag string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		name, val, hasEq := strings.Cut(args[i], "=")
		if name != flag {
			continue
		}
		if hasEq {
			out = append(out, strings.Split(val, ",")...)
		} else {
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				out = append(out, args[i])
			}
		}
	}
	return out
}

func extractSingleFlagValue(args []string, flag string) string {
	vals := extractListFlagValues(args, flag)
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// MandatoryTags returns deterministic ownership tags and the fence's maximum expiry.
func MandatoryTags(fence config.AWSEC2Fence, now time.Time) []Tag {
	return buildMandatoryTags(fence.Tags, now.UTC().Add(fence.MaxTTL).Format(time.RFC3339))
}

// EBSUploadSpec describes a host-executed upload; paths remain relative to the workspace.
type EBSUploadSpec struct {
	FileRelPath, ChangedFromRel, ParentSnapshotID, Description string
	VolumeSizeGiB                                              int64
	Concurrency, TimeoutMinutes                                int
}

// EnforceEBSUpload validates the upload shape and parent ownership before host file access.
func EnforceEBSUpload(ctx context.Context, fence config.AWSEC2Fence, argv []string, runner Runner, now time.Time) (EBSUploadSpec, []Tag, error) {
	var spec EBSUploadSpec
	if len(argv) < 2 || argv[0] != "ebs" || argv[1] != "upload-snapshot" {
		return spec, nil, errors.New("expected ebs upload-snapshot")
	}
	seen := map[string]bool{}
	for i := 2; i < len(argv); i++ {
		if !strings.HasPrefix(argv[i], "--") {
			return spec, nil, fmt.Errorf("unexpected positional argument %q", argv[i])
		}
		key, value, eq := strings.Cut(argv[i][2:], "=")
		if seen[key] {
			return spec, nil, fmt.Errorf("duplicate flag --%s", key)
		}
		seen[key] = true
		if !eq {
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "--") {
				return spec, nil, fmt.Errorf("--%s requires a value", key)
			}
			i++
			value = argv[i]
		}
		switch key {
		case "file", "changed-from":
			if value == "" || path.IsAbs(value) || strings.Contains(value, "file://") || strings.ContainsRune(value, 0) {
				return spec, nil, fmt.Errorf("--%s must be a non-empty workspace-relative path", key)
			}
			for _, part := range strings.Split(value, "/") {
				if part == ".." {
					return spec, nil, fmt.Errorf("--%s path traversal is not allowed", key)
				}
			}
			if path.Clean(value) == "." {
				return spec, nil, fmt.Errorf("--%s must name a file", key)
			}
			if key == "file" {
				spec.FileRelPath = path.Clean(value)
			} else {
				spec.ChangedFromRel = path.Clean(value)
			}
		case "parent-snapshot-id":
			if !snapshotIDRE.MatchString(value) {
				return spec, nil, errors.New("--parent-snapshot-id must be a snapshot ID (`snap-...`)")
			}
			spec.ParentSnapshotID = value
		case "description":
			spec.Description = value
		case "output":
			if value == "" {
				return spec, nil, errors.New("--output must be non-empty")
			}
		case "volume-size", "concurrency", "timeout":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n <= 0 || (key != "volume-size" && int64(int(n)) != n) {
				return spec, nil, fmt.Errorf("--%s must be a positive integer", key)
			}
			switch key {
			case "volume-size":
				spec.VolumeSizeGiB = n
			case "concurrency":
				spec.Concurrency = int(n)
			case "timeout":
				spec.TimeoutMinutes = int(n)
			}
		default:
			return spec, nil, fmt.Errorf("flag --%s is not allowed on ebs upload-snapshot", key)
		}
	}
	if spec.FileRelPath == "" {
		return spec, nil, errors.New("--file is required")
	}
	if spec.VolumeSizeGiB > 0 && spec.VolumeSizeGiB > int64(fence.MaxVolumeGB) {
		return spec, nil, fmt.Errorf("volume size %d exceeds max_volume_gb (%d)", spec.VolumeSizeGiB, fence.MaxVolumeGB)
	}
	if spec.ParentSnapshotID != "" {
		if err := verifySnapshotsOwned(ctx, fence, []string{spec.ParentSnapshotID}, runner); err != nil {
			return spec, nil, err
		}
	}
	return spec, MandatoryTags(fence, now), nil
}

var snapshotIDRE = regexp.MustCompile(`^snap-[0-9a-f]{8,17}$`)
var shorthandSnapshotRE = regexp.MustCompile(`SnapshotId\s*=\s*("[^"]*"|'[^']*'|[^,}\]\s]+)`)

func blockDeviceSnapshotIDs(raw string) ([]string, error) {
	var ids []string
	add := func(value string) error {
		if !snapshotIDRE.MatchString(value) {
			return fmt.Errorf("invalid block-device SnapshotId %q", value)
		}
		ids = append(ids, value)
		return nil
	}
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		var parsed any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			return nil, fmt.Errorf("invalid JSON in --block-device-mappings: %w", err)
		}
		var walk func(any) error
		walk = func(v any) error {
			switch x := v.(type) {
			case []any:
				for _, child := range x {
					if err := walk(child); err != nil {
						return err
					}
				}
			case map[string]any:
				for key, child := range x {
					if key == "SnapshotId" {
						value, ok := child.(string)
						if !ok {
							return errors.New("SnapshotId must be a string")
						}
						if err := add(value); err != nil {
							return err
						}
					} else if err := walk(child); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := walk(parsed); err != nil {
			return nil, err
		}
	} else {
		for _, match := range shorthandSnapshotRE.FindAllStringSubmatch(raw, -1) {
			if err := add(strings.Trim(match[1], "\"'")); err != nil {
				return nil, err
			}
		}
	}
	return ids, nil
}

func enforceRegisterImage(ctx context.Context, fence config.AWSEC2Fence, args []string, runner Runner, now time.Time) (Result, error) {
	args, callerTags, err := takeTagSpecifications(args, fence)
	if err != nil {
		return Result{}, err
	}
	var snapshots []string
	// Do not split equals-form JSON/shorthand on commas: each mapping must be parsed whole.
	for i := 0; i < len(args); i++ {
		key, value, eq := strings.Cut(args[i], "=")
		if key != "--block-device-mappings" {
			continue
		}
		var values []string
		if eq {
			values = []string{value}
		} else {
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				i++
				values = append(values, args[i])
			}
		}
		for _, value := range values {
			if err := checkBlockDeviceVolumeCap(value, fence.MaxVolumeGB); err != nil {
				return Result{}, err
			}
			ids, err := blockDeviceSnapshotIDs(value)
			if err != nil {
				return Result{}, err
			}
			snapshots = append(snapshots, ids...)
		}
	}
	if len(snapshots) == 0 {
		return Result{}, errors.New("register-image requires at least one SnapshotId in --block-device-mappings")
	}
	if err := verifySnapshotsOwned(ctx, fence, snapshots, runner); err != nil {
		return Result{}, err
	}
	out := append([]string{"ec2", "register-image"}, args...)
	return withMandatoryTagSpecifications(out, callerTags, []string{"image"}, MandatoryTags(fence, now))
}
