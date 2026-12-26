package awsclassify

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
)

type cwRow struct{ required, optional []string }

var cwRows = map[string]cwRow{
	"get-metric-statistics": {
		required: []string{"namespace", "metric-name", "start-time", "end-time", "period"},
		optional: []string{"statistics", "extended-statistics", "dimensions", "unit"},
	},
	"get-metric-data": {
		required: []string{"metric-data-queries", "start-time", "end-time"},
		optional: []string{"scan-by", "max-datapoints", "next-token"},
	},
	"list-metrics": {
		optional: []string{"namespace", "metric-name", "dimensions", "recently-active", "next-token"},
	},
}

var cwFlags = map[string]bool{
	"namespace": true, "metric-name": true, "start-time": true, "end-time": true,
	"period": true, "statistics": true, "extended-statistics": true, "dimensions": true,
	"unit": true, "metric-data-queries": true, "scan-by": true, "max-datapoints": true,
	"next-token": true, "recently-active": true,
}

var (
	cwNamespace  = regexp.MustCompile(`^[A-Za-z0-9._/#:-]{1,255}$`)
	cwMetricName = regexp.MustCompile(`^[A-Za-z0-9._:/ -]{1,255}$`)
	cwUnit       = regexp.MustCompile(`^[A-Za-z0-9/_ -]{1,64}$`)
	cwExtStat    = regexp.MustCompile(`^(p|iqm|tm|tc|ts|wm|pr)\(?[0-9.:%]*\)?$`)
	cwQueryID    = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]{0,254}$`)
	cwStatValue  = regexp.MustCompile(`^[A-Za-z0-9().%:_ -]{1,64}$`)
)

var cwStatistics = []string{"Average", "Maximum", "Minimum", "SampleCount", "Sum"}

const cwNext = "Use `aws cloudwatch get-metric-statistics`, `aws cloudwatch get-metric-data` or `aws cloudwatch list-metrics` with the supported query flags, or run the command on the host"

func cwUnsupported(answer callbroker.Answer) callbroker.Answer {
	return refused(answer, "unsupported", "unsupported CloudWatch query form or value", cwNext)
}

func classifyCloudWatch(answer callbroker.Answer, input callbroker.CLIInput) callbroker.Answer {
	argv := input.Argv
	if len(argv) < 2 {
		return cwUnsupported(answer)
	}
	op := argv[1]
	row, ok := cwRows[op]
	if !ok {
		return cwUnsupported(answer)
	}
	allowed := map[string]bool{}
	for _, name := range append(append([]string{}, row.required...), row.optional...) {
		allowed[name] = true
	}
	values := map[string][]string{}
	for i := 2; i < len(argv); {
		word := argv[i]
		i++
		if !strings.HasPrefix(word, "--") {
			return cwUnsupported(answer)
		}
		name, value, equal := strings.Cut(word[2:], "=")
		if !allowed[name] {
			return cwUnsupported(answer)
		}
		if _, exists := values[name]; exists {
			return cwUnsupported(answer)
		}
		operands := []string{}
		if equal {
			operands = append(operands, value)
		}
		list := name == "statistics" || name == "extended-statistics" || name == "dimensions"
		if list {
			for i < len(argv) && !strings.HasPrefix(argv[i], "--") {
				operands = append(operands, argv[i])
				i++
			}
		} else if !equal {
			if i == len(argv) || strings.HasPrefix(argv[i], "--") {
				return cwUnsupported(answer)
			}
			operands = append(operands, argv[i])
			i++
		}
		if len(operands) == 0 {
			return cwUnsupported(answer)
		}
		for _, v := range operands {
			if !ceBoundary(v) {
				return cwUnsupported(answer)
			}
		}
		values[name] = operands
	}
	for _, name := range row.required {
		if _, ok := values[name]; !ok {
			return cwUnsupported(answer)
		}
	}
	if op == "get-metric-statistics" {
		_, hasStats := values["statistics"]
		_, hasExt := values["extended-statistics"]
		if !hasStats && !hasExt {
			return cwUnsupported(answer)
		}
	}

	var startT, endT time.Time
	var namespaces []string
	canon := []string{"cloudwatch", op}
	for _, name := range append(append([]string{}, row.required...), row.optional...) {
		raw, present := values[name]
		if !present {
			continue
		}
		parsed, ns, ts, ok := cwValue(name, raw)
		if !ok {
			return cwUnsupported(answer)
		}
		for _, v := range parsed {
			if !ceBoundary(v) {
				return cwUnsupported(answer)
			}
		}
		if name == "start-time" {
			startT = ts
		} else if name == "end-time" {
			endT = ts
		}
		namespaces = append(namespaces, ns...)
		canon = append(canon, "--"+name)
		canon = append(canon, parsed...)
	}
	if !startT.IsZero() && !endT.IsZero() && !startT.Before(endT) {
		return cwUnsupported(answer)
	}

	// Two passes (AR-D4): workspace-approved roots first, then user-derived read-only defaults.
	matchedRoot, ok := cwMatchRoot(input.Roots, namespaces)
	if !ok {
		matchedRoot, ok = cwMatchRoot(input.DefaultReadOnlyRoots, namespaces)
	}
	if !ok {
		want := "cloudwatch://host-login"
		if len(namespaces) > 0 {
			want = "cloudwatch://" + namespaces[0] + "` (or `cloudwatch://host-login"
		}
		return refused(answer, "scope",
			"no approved CloudWatch root covers this query",
			"Add `"+want+"` to `call_roots.aws` (TOML) or `brokered.aws.roots` (JSONC) in this workspace's config, then run `yolo config apply` on the host")
	}

	canon = append(canon, "--output", "json", "--no-paginate")
	return read(answer, input, canon, "cloudwatch_query", matchedRoot+"/"+op, matchedRoot)
}

func cwMatchRoot(roots []string, namespaces []string) (string, bool) {
	// Collect unique namespaces referenced by the query.
	unique := map[string]bool{}
	for _, ns := range namespaces {
		if ns != "" {
			unique[ns] = true
		}
	}
	var hostLogin bool
	for _, root := range roots {
		if !strings.HasPrefix(root, "cloudwatch://") {
			continue
		}
		rest := strings.TrimPrefix(root, "cloudwatch://")
		if rest == "" || strings.HasSuffix(rest, "/") {
			continue
		}
		if rest == "host-login" {
			hostLogin = true
			continue
		}
		// A namespace-fenced root (e.g. cloudwatch://AWS/Bedrock) covers queries whose
		// referenced namespaces are non-empty and all equal to rest.
		if len(unique) == 1 && unique[rest] {
			return root, true
		}
	}
	if hostLogin {
		return "cloudwatch://host-login", true
	}
	return "", false
}

func cwValue(name string, raw []string) ([]string, []string, time.Time, bool) {
	switch name {
	case "statistics":
		out, ok := ceEnumList(raw, cwStatistics, len(cwStatistics))
		return out, nil, time.Time{}, ok
	case "extended-statistics":
		if len(raw) < 1 || len(raw) > 10 {
			return nil, nil, time.Time{}, false
		}
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if !cwExtStat.MatchString(v) {
				return nil, nil, time.Time{}, false
			}
			out = append(out, v)
		}
		return out, nil, time.Time{}, true
	case "dimensions":
		s, ok := cwDimensions(raw)
		return []string{s}, nil, time.Time{}, ok
	}
	if len(raw) != 1 {
		return nil, nil, time.Time{}, false
	}
	s := raw[0]
	switch name {
	case "namespace":
		if !cwNamespace.MatchString(s) || strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") || strings.Contains(s, "..") {
			return nil, nil, time.Time{}, false
		}
		return []string{s}, []string{s}, time.Time{}, true
	case "metric-name":
		return []string{s}, nil, time.Time{}, cwMetricName.MatchString(s)
	case "start-time", "end-time":
		ts, ok := cwTimestamp(s)
		return []string{s}, nil, ts, ok
	case "period":
		return []string{s}, nil, time.Time{}, ceNumber(s, 1, 86400*30)
	case "unit":
		return []string{s}, nil, time.Time{}, cwUnit.MatchString(s)
	case "scan-by":
		return []string{s}, nil, time.Time{}, s == "TimestampDescending" || s == "TimestampAscending"
	case "max-datapoints":
		return []string{s}, nil, time.Time{}, ceNumber(s, 1, 100800)
	case "recently-active":
		return []string{s}, nil, time.Time{}, s == "PT3H"
	case "next-token":
		ok := len(s) >= 1 && len(s) <= 8192
		for i := 0; i < len(s); i++ {
			ok = ok && s[i] >= 33 && s[i] <= 126
		}
		return []string{s}, nil, time.Time{}, ok
	case "metric-data-queries":
		canon, namespaces, ok := cwMetricDataQueries(s)
		return []string{canon}, namespaces, time.Time{}, ok
	}
	return nil, nil, time.Time{}, false
}

func cwTimestamp(s string) (time.Time, bool) {
	if ceDate.MatchString(s) {
		t, err := time.Parse("2006-01-02", s)
		return t, err == nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

type cwDim struct {
	Name  string `json:"Name"`
	Value string `json:"Value,omitempty"`
}

func cwDimensions(raw []string) (string, bool) {
	dims := []cwDim{}
	if strings.HasPrefix(strings.TrimSpace(raw[0]), "[") {
		if len(raw) != 1 {
			return "", false
		}
		v, err := ceJSON(raw[0])
		if err != nil {
			return "", false
		}
		list, ok := v.([]any)
		if !ok || len(list) == 0 || len(list) > 30 {
			return "", false
		}
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok || len(m) < 1 || len(m) > 2 {
				return "", false
			}
			n, nok := m["Name"].(string)
			if !nok || !ceLabel.MatchString(n) {
				return "", false
			}
			val := ""
			if rawVal, has := m["Value"]; has {
				vs, vok := rawVal.(string)
				if !vok || !ceLabel.MatchString(vs) {
					return "", false
				}
				val = vs
			} else if len(m) != 1 {
				return "", false
			}
			dims = append(dims, cwDim{Name: n, Value: val})
		}
	} else {
		if len(raw) == 0 || len(raw) > 30 {
			return "", false
		}
		for _, s := range raw {
			if !strings.HasPrefix(s, "Name=") {
				return "", false
			}
			rest := strings.TrimPrefix(s, "Name=")
			n, val, hasVal := strings.Cut(rest, ",Value=")
			if !ceLabel.MatchString(n) {
				return "", false
			}
			if hasVal && !ceLabel.MatchString(val) {
				return "", false
			}
			if !hasVal && strings.Contains(n, ",") {
				return "", false
			}
			dims = append(dims, cwDim{Name: n, Value: val})
		}
	}
	b, err := json.Marshal(dims)
	return string(b), err == nil
}

func cwMetricDataQueries(s string) (string, []string, bool) {
	v, err := ceJSON(s)
	if err != nil {
		return "", nil, false
	}
	list, ok := v.([]any)
	if !ok || len(list) == 0 || len(list) > 500 {
		return "", nil, false
	}
	var namespaces []string
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return "", nil, false
		}
		clean := map[string]any{}
		id, ok := m["Id"].(string)
		if !ok || !cwQueryID.MatchString(id) {
			return "", nil, false
		}
		clean["Id"] = id
		for k, val := range m {
			switch k {
			case "Id":
			case "Label":
				ls, ok := val.(string)
				if !ok || len(ls) > 256 || strings.ContainsAny(ls, "\x00\r\n") {
					return "", nil, false
				}
				clean["Label"] = ls
			case "ReturnData":
				b, ok := val.(bool)
				if !ok {
					return "", nil, false
				}
				clean["ReturnData"] = b
			case "Period":
				p, ok := cwJSONPositiveInt(val, 1, 86400*30)
				if !ok {
					return "", nil, false
				}
				clean["Period"] = p
			case "Expression":
				es, ok := val.(string)
				if !ok || len(es) == 0 || len(es) > 2048 || strings.ContainsAny(es, "\x00\r\n") {
					return "", nil, false
				}
				clean["Expression"] = es
			case "MetricStat":
				ms, ns, ok := cwMetricStat(val)
				if !ok {
					return "", nil, false
				}
				namespaces = append(namespaces, ns)
				clean["MetricStat"] = ms
			default:
				// Explicitly rejects AccountId and any unknown keys.
				return "", nil, false
			}
		}
		if _, hasMS := clean["MetricStat"]; !hasMS {
			if _, hasExpr := clean["Expression"]; !hasExpr {
				return "", nil, false
			}
		}
		out = append(out, clean)
	}
	b, err := json.Marshal(out)
	return string(b), namespaces, err == nil
}

func cwMetricStat(v any) (map[string]any, string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, "", false
	}
	clean := map[string]any{}
	metricMap, ok := m["Metric"].(map[string]any)
	if !ok {
		return nil, "", false
	}
	cleanMetric := map[string]any{}
	ns, ok := metricMap["Namespace"].(string)
	if !ok || !cwNamespace.MatchString(ns) || strings.HasPrefix(ns, "/") || strings.HasSuffix(ns, "/") || strings.Contains(ns, "..") {
		return nil, "", false
	}
	cleanMetric["Namespace"] = ns
	mn, ok := metricMap["MetricName"].(string)
	if !ok || !cwMetricName.MatchString(mn) {
		return nil, "", false
	}
	cleanMetric["MetricName"] = mn
	for k, val := range metricMap {
		switch k {
		case "Namespace", "MetricName":
		case "Dimensions":
			rawList, ok := val.([]any)
			if !ok || len(rawList) > 30 {
				return nil, "", false
			}
			dims := make([]cwDim, 0, len(rawList))
			for _, d := range rawList {
				dm, ok := d.(map[string]any)
				if !ok || len(dm) != 2 {
					return nil, "", false
				}
				dn, nok := dm["Name"].(string)
				dv, vok := dm["Value"].(string)
				if !nok || !vok || !ceLabel.MatchString(dn) || !ceLabel.MatchString(dv) {
					return nil, "", false
				}
				dims = append(dims, cwDim{Name: dn, Value: dv})
			}
			cleanMetric["Dimensions"] = dims
		default:
			return nil, "", false
		}
	}
	clean["Metric"] = cleanMetric

	period, ok := cwJSONPositiveInt(m["Period"], 1, 86400*30)
	if !ok {
		return nil, "", false
	}
	clean["Period"] = period

	stat, ok := m["Stat"].(string)
	if !ok || !cwStatValue.MatchString(stat) {
		return nil, "", false
	}
	clean["Stat"] = stat

	for k, val := range m {
		switch k {
		case "Metric", "Period", "Stat":
		case "Unit":
			u, ok := val.(string)
			if !ok || !cwUnit.MatchString(u) {
				return nil, "", false
			}
			clean["Unit"] = u
		default:
			return nil, "", false
		}
	}
	return clean, ns, true
}

func cwJSONPositiveInt(v any, min, max int) (int, bool) {
	num, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := num.String()
	if !ceNumber(s, min, max) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}
