package config

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const awsEC2FencesConfigKey = "aws_ec2_fences"

var (
	awsEC2FenceNameRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	awsEC2InstanceTypeRE  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,15}\.[a-z0-9]{1,16}$`)
	awsEC2SubnetIDRE      = regexp.MustCompile(`^subnet-[0-9a-f]{8,17}$`)
	awsEC2SecurityGroupRE = regexp.MustCompile(`^sg-[0-9a-f]{8,17}$`)
	awsEC2RegionRE        = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
	awsEC2TagTokenRE      = regexp.MustCompile(`^[A-Za-z0-9._:/@+-]{1,128}$`)
	awsEC2AMIPrefixRE     = regexp.MustCompile(`^[A-Za-z0-9()./_-]{1,64}$`)
	awsEC2ProfileRE       = regexp.MustCompile(`^[A-Za-z0-9._:/@+-]{1,128}$`)
)

var knownAWSEC2FenceKeys = set(
	"tags",
	"instance_types",
	"max_instances",
	"max_volume_gb",
	"max_ttl",
	"subnets",
	"security_groups",
	"iam_instance_profiles",
	"ami_name_prefixes",
	"shutdown_behavior",
	"profile",
	"region",
)

// AWSEC2Fence is one validated user-scope `[aws_ec2_fences.<name>]` host policy.
// It defines the non-overridable guardrails that the host aws-broker enforces on
// EC2 and SSM calls for workspaces declaring `ec2://<name>` in `call_roots.aws`.
type AWSEC2Fence struct {
	Name                string
	Tags                map[string]string
	InstanceTypes       []string
	MaxInstances        int
	MaxVolumeGB         int
	MaxTTL              time.Duration
	Subnets             []string
	SecurityGroups      []string
	IAMInstanceProfiles []string
	AMINamePrefixes     []string
	ShutdownBehavior    string
	Profile             string
	Region              string
}

func awsEC2FencesUserOnlyRefusal(unsetFlag string) string {
	return "only your own config can define `[aws_ec2_fences.<name>]` (it holds host-enforced EC2/SSM tag fences, shape caps, and network pins). " +
		"Define it in " + paths.UserConfigDisplayPath() + " with:\n" +
		"    yolo config set aws_ec2_fences.<name>.max_instances 4 --user\n" +
		"Then remove it from this file with:\n" +
		"    yolo config unset aws_ec2_fences " + unsetFlag
}

// ParseAWSEC2Fences validates and parses `aws_ec2_fences` from a config map.
func ParseAWSEC2Fences(cfg *jsonx.OrderedMap) (map[string]AWSEC2Fence, []string) {
	if cfg == nil {
		return nil, nil
	}
	raw, present := cfg.Get(awsEC2FencesConfigKey)
	if !present || raw == nil {
		return nil, nil
	}
	table, ok := asMap(raw)
	if !ok {
		return nil, []string{"config." + awsEC2FencesConfigKey + ": expected a table of named EC2/SSM fences (`[aws_ec2_fences.<name>]`)"}
	}
	var errs []string
	fences := make(map[string]AWSEC2Fence, table.Len())
	names := table.Keys()
	sort.Strings(names)
	for _, name := range names {
		prefix := "config." + awsEC2FencesConfigKey + "." + name
		if !awsEC2FenceNameRE.MatchString(name) {
			errs = append(errs, prefix+": fence name must match `^[a-z0-9][a-z0-9._-]{0,62}$`")
			continue
		}
		entryRaw, _ := table.Get(name)
		entry, ok := asMap(entryRaw)
		if !ok {
			errs = append(errs, prefix+": expected a table")
			continue
		}
		fence, entryErrs := parseOneAWSEC2Fence(name, prefix, entry)
		errs = append(errs, entryErrs...)
		if len(entryErrs) == 0 {
			fences[name] = fence
		}
	}
	return fences, errs
}

func parseOneAWSEC2Fence(name, prefix string, entry *jsonx.OrderedMap) (AWSEC2Fence, []string) {
	var errs []string
	for _, k := range entry.Keys() {
		if _, ok := knownAWSEC2FenceKeys[k]; !ok {
			errs = append(errs, fmt.Sprintf("%s.%s: unknown key", prefix, k))
		}
	}
	fence := AWSEC2Fence{Name: name}

	// tags (required, non-empty map[string]string)
	if raw, ok := entry.Get("tags"); !ok || raw == nil {
		errs = append(errs, prefix+`: missing required key "tags" (mandatory ownership tags)`)
	} else if tagMap, ok := asMap(raw); !ok || tagMap.Len() == 0 {
		errs = append(errs, prefix+".tags: expected a non-empty table of ownership tag key/value strings")
	} else {
		fence.Tags = make(map[string]string, tagMap.Len())
		for _, tk := range tagMap.Keys() {
			if tk == "ExpiresAt" {
				errs = append(errs, prefix+".tags.ExpiresAt: reserved for broker-injected TTL (configure `max_ttl` instead)")
				continue
			}
			if !awsEC2TagTokenRE.MatchString(tk) {
				errs = append(errs, fmt.Sprintf("%s.tags.%s: tag key must match `%s`", prefix, tk, awsEC2TagTokenRE.String()))
				continue
			}
			tvRaw, _ := tagMap.Get(tk)
			tv, ok := tvRaw.(string)
			if !ok || !awsEC2TagTokenRE.MatchString(tv) {
				errs = append(errs, fmt.Sprintf("%s.tags.%s: tag value must be a string matching `%s`", prefix, tk, awsEC2TagTokenRE.String()))
				continue
			}
			fence.Tags[tk] = tv
		}
	}

	// instance_types (required, non-empty)
	fence.InstanceTypes = parseValidatedStringList(entry, prefix, "instance_types", true, awsEC2InstanceTypeRE, "EC2 instance type (e.g. `c7i.4xlarge`)", &errs)

	// max_instances (required, 1..64)
	fence.MaxInstances = parseBoundedInt(entry, prefix, "max_instances", 1, 64, &errs)

	// max_volume_gb (required, 1..16384)
	fence.MaxVolumeGB = parseBoundedInt(entry, prefix, "max_volume_gb", 1, 16384, &errs)

	// max_ttl (required, 1m..24h)
	if raw, ok := entry.Get("max_ttl"); !ok || raw == nil {
		errs = append(errs, prefix+`: missing required key "max_ttl" (e.g. "4h")`)
	} else if s, ok := raw.(string); !ok || strings.TrimSpace(s) == "" {
		errs = append(errs, prefix+`.max_ttl: expected a duration string such as "4h" or "8h"`)
	} else {
		d, err := time.ParseDuration(strings.TrimSpace(s))
		if err != nil || d < time.Minute || d > 24*time.Hour {
			errs = append(errs, prefix+".max_ttl: must be a valid Go duration between 1m and 24h")
		} else {
			fence.MaxTTL = d
		}
	}

	// subnets (required, non-empty)
	fence.Subnets = parseValidatedStringList(entry, prefix, "subnets", true, awsEC2SubnetIDRE, "subnet ID (`subnet-...`)", &errs)

	// security_groups (required, non-empty)
	fence.SecurityGroups = parseValidatedStringList(entry, prefix, "security_groups", true, awsEC2SecurityGroupRE, "security group ID (`sg-...`)", &errs)

	// iam_instance_profiles (optional)
	fence.IAMInstanceProfiles = parseValidatedStringList(entry, prefix, "iam_instance_profiles", false, awsEC2ProfileRE, "IAM instance profile name or ARN", &errs)

	// ami_name_prefixes (optional)
	fence.AMINamePrefixes = parseValidatedStringList(entry, prefix, "ami_name_prefixes", false, awsEC2AMIPrefixRE, "AMI name prefix", &errs)

	// shutdown_behavior (optional: "" or "terminate")
	if raw, ok := entry.Get("shutdown_behavior"); ok && raw != nil {
		s, ok := raw.(string)
		if !ok || (s != "" && s != "terminate") {
			errs = append(errs, prefix+`.shutdown_behavior: must be "" or "terminate"`)
		} else {
			fence.ShutdownBehavior = s
		}
	}

	// profile (optional)
	if raw, ok := entry.Get("profile"); ok && raw != nil {
		s, ok := raw.(string)
		if !ok || (s != "" && (!awsEC2ProfileRE.MatchString(s) || strings.HasPrefix(s, "-"))) {
			errs = append(errs, prefix+".profile: must be a valid AWS profile name")
		} else {
			fence.Profile = s
		}
	}

	// region (optional)
	if raw, ok := entry.Get("region"); ok && raw != nil {
		s, ok := raw.(string)
		if !ok || (s != "" && !awsEC2RegionRE.MatchString(s)) {
			errs = append(errs, prefix+`.region: must be a valid AWS region such as "us-east-1"`)
		} else {
			fence.Region = s
		}
	}

	return fence, errs
}

func parseValidatedStringList(entry *jsonx.OrderedMap, prefix, key string, required bool, re *regexp.Regexp, desc string, errs *[]string) []string {
	raw, ok := entry.Get(key)
	if !ok || raw == nil {
		if required {
			*errs = append(*errs, fmt.Sprintf("%s: missing required key %q", prefix, key))
		}
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		*errs = append(*errs, fmt.Sprintf("%s.%s: expected a list of strings", prefix, key))
		return nil
	}
	if required && len(list) == 0 {
		*errs = append(*errs, fmt.Sprintf("%s.%s: must contain at least one %s", prefix, key, desc))
		return nil
	}
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for i, item := range list {
		s, ok := item.(string)
		if !ok || strings.HasPrefix(s, "-") || !re.MatchString(s) {
			*errs = append(*errs, fmt.Sprintf("%s.%s[%d]: expected a valid %s", prefix, key, i, desc))
			continue
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func parseBoundedInt(entry *jsonx.OrderedMap, prefix, key string, minVal, maxVal int, errs *[]string) int {
	raw, ok := entry.Get(key)
	if !ok || raw == nil {
		*errs = append(*errs, fmt.Sprintf("%s: missing required key %q", prefix, key))
		return 0
	}
	i64, ok := jsonx.AsInt(raw)
	if !ok {
		*errs = append(*errs, fmt.Sprintf("%s.%s: expected an integer between %d and %d", prefix, key, minVal, maxVal))
		return 0
	}
	n := int(i64)
	if n < minVal || n > maxVal {
		*errs = append(*errs, fmt.Sprintf("%s.%s: must be between %d and %d", prefix, key, minVal, maxVal))
		return 0
	}
	return n
}

func validateAWSEC2Fences(cfg *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	wsCfg, wsErr := loadValidationWorkspaceConfig(workspace, edit...)
	if wsErr == nil && wsCfg != nil {
		if wsValue, atWorkspace := wsCfg.Get(awsEC2FencesConfigKey); atWorkspace && wsValue != nil {
			add(errs, "config."+awsEC2FencesConfigKey+": "+awsEC2FencesUserOnlyRefusal("--project"))
		}
	}
	_, parseErrs := ParseAWSEC2Fences(cfg)
	for _, e := range parseErrs {
		add(errs, e)
	}
}

// LoadUserAWSEC2Fences reads validated `[aws_ec2_fences.<name>]` entries from the host
// user config ONLY (never from workspace config). Missing user config returns nil, nil.
func LoadUserAWSEC2Fences() (map[string]AWSEC2Fence, error) {
	userCfg, err := loadUserConfigOnly()
	if err != nil {
		return nil, err
	}
	if userCfg == nil {
		return nil, nil
	}
	fences, errs := ParseAWSEC2Fences(userCfg)
	if len(errs) > 0 {
		return nil, fmt.Errorf("invalid host user aws_ec2_fences config: %s", strings.Join(errs, "; "))
	}
	return fences, nil
}

func loadUserConfigOnly() (*jsonx.OrderedMap, error) {
	return UserScopeConfig(true, func(string) {})
}
