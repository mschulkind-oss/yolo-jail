package awsec2

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

type tagSpecification struct {
	ResourceType string `json:"ResourceType"`
	Tags         []Tag  `json:"Tags"`
}

// takeTagSpecifications removes every caller occurrence, including equals-form flags.
// Only parsed, validated data is subsequently forwarded to the host CLI.
func takeTagSpecifications(args []string, fence config.AWSEC2Fence) ([]string, []tagSpecification, error) {
	clean := make([]string, 0, len(args))
	var specs []tagSpecification
	for i := 0; i < len(args); i++ {
		name, value, equals := strings.Cut(args[i], "=")
		if name != "--tag-specifications" {
			clean = append(clean, args[i])
			continue
		}
		var values []string
		if equals {
			values = []string{value}
		} else {
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				values = append(values, args[i])
			}
		}
		if len(values) == 0 {
			return nil, nil, fmt.Errorf("--tag-specifications requires a value; retry aws ec2 with inline JSON or shorthand tag specifications")
		}
		for _, raw := range values {
			// Keep the existing reserved-key refusal, including for malformed attempts.
			if err := checkForbiddenTagKeys(raw, fence.Tags); err != nil {
				return nil, nil, err
			}
			parsed, err := parseTagSpecifications(raw)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid --tag-specifications: %w; retry aws ec2 with inline JSON or shorthand tag specifications", err)
			}
			for _, spec := range parsed {
				for _, tag := range spec.Tags {
					if err := checkFenceTagKey(tag.Key, fence.Tags); err != nil {
						return nil, nil, err
					}
				}
			}
			specs = append(specs, parsed...)
		}
	}
	return clean, specs, nil
}

func withMandatoryTagSpecifications(argv []string, caller []tagSpecification, required []string, mandatory []Tag) (Result, error) {
	if len(caller) == 0 {
		// Preserve the established argv exactly when the caller supplied no specs.
		argv = append(argv, "--tag-specifications")
		for _, resource := range required {
			argv = append(argv, formatTagSpec(resource, mandatory))
		}
		return Result{Argv: argv}, nil
	}
	var merged []tagSpecification
	byResource := map[string]int{}
	for _, spec := range caller {
		index, ok := byResource[spec.ResourceType]
		if !ok {
			index = len(merged)
			byResource[spec.ResourceType] = index
			merged = append(merged, tagSpecification{ResourceType: spec.ResourceType, Tags: []Tag{}})
		}
		for _, tag := range spec.Tags {
			for _, existing := range merged[index].Tags {
				if existing.Key == tag.Key {
					return Result{}, fmt.Errorf("duplicate tag key %q for resource type %q; retry aws ec2 with each tag key specified once", tag.Key, spec.ResourceType)
				}
			}
			merged[index].Tags = append(merged[index].Tags, tag)
		}
	}
	for _, resource := range required {
		index, ok := byResource[resource]
		if !ok {
			index = len(merged)
			byResource[resource] = index
			merged = append(merged, tagSpecification{ResourceType: resource, Tags: []Tag{}})
		}
		merged[index].Tags = append(merged[index].Tags, mandatory...)
	}
	// JSON safely represents caller punctuation/quotes without shorthand reinterpretation.
	encoded, err := json.Marshal(merged)
	if err != nil {
		return Result{}, fmt.Errorf("encode merged tag specifications: %w", err)
	}
	return Result{Argv: append(argv, "--tag-specifications", string(encoded))}, nil
}

func parseTagSpecifications(raw string) ([]tagSpecification, error) {
	if !utf8.ValidString(raw) {
		return nil, fmt.Errorf("tag specifications must be valid UTF-8")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("empty specification")
	}
	if raw[0] != '[' && raw[0] != '{' {
		spec, err := parseShorthandTagSpecification(raw)
		if err != nil {
			return nil, err
		}
		return []tagSpecification{spec}, nil
	}
	objects := []json.RawMessage{json.RawMessage(raw)}
	if raw[0] == '[' {
		if err := json.Unmarshal([]byte(raw), &objects); err != nil {
			return nil, err
		}
	}
	if len(objects) == 0 {
		return nil, fmt.Errorf("empty specification list")
	}
	var specs []tagSpecification
	for _, object := range objects {
		fields, err := tagSpecJSONFields(object, "ResourceType", "Tags")
		if err != nil {
			return nil, err
		}
		var spec tagSpecification
		if err := tagSpecJSONString(fields["ResourceType"], &spec.ResourceType); err != nil {
			return nil, err
		}
		if spec.ResourceType == "" {
			return nil, fmt.Errorf("empty ResourceType")
		}
		var tags []json.RawMessage
		if string(fields["Tags"]) == "null" {
			return nil, fmt.Errorf("tag specification Tags must be an array")
		}
		if err := json.Unmarshal(fields["Tags"], &tags); err != nil {
			return nil, err
		}
		spec.Tags = []Tag{}
		for _, object := range tags {
			fields, err := tagSpecJSONFields(object, "Key", "Value")
			if err != nil {
				return nil, err
			}
			var tag Tag
			if err := tagSpecJSONString(fields["Key"], &tag.Key); err != nil {
				return nil, err
			}
			if err := tagSpecJSONString(fields["Value"], &tag.Value); err != nil {
				return nil, err
			}
			if tag.Key == "" {
				return nil, fmt.Errorf("empty tag Key")
			}
			spec.Tags = append(spec.Tags, tag)
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func tagSpecJSONString(raw json.RawMessage, target *string) error {
	if len(raw) == 0 || raw[0] != '"' {
		return fmt.Errorf("tag specification fields must be strings")
	}
	return json.Unmarshal(raw, target)
}

// Decode exactly the expected fields, rejecting duplicate/case-folded JSON keys.
func tagSpecJSONFields(raw json.RawMessage, first, second string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("expected tag specification object")
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok || (key != first && key != second) {
			return nil, fmt.Errorf("unknown tag specification field %q", token)
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate tag specification field %q", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if len(fields) != 2 {
		return nil, fmt.Errorf("tag specification requires %s and %s", first, second)
	}
	// Unmarshal also rejects trailing data for the single-object form.
	if !json.Valid(raw) {
		return nil, fmt.Errorf("invalid tag specification JSON")
	}
	return fields, nil
}

// This parser accepts the tag-specification shorthand shape only, not arbitrary
// AWS shorthand structures. Unsupported or ambiguous input is refused, never forwarded.
type tagSpecShorthandParser struct{ rest string }

func (p *tagSpecShorthandParser) consume(s string) bool {
	p.rest = strings.TrimSpace(p.rest)
	if !strings.HasPrefix(p.rest, s) {
		return false
	}
	p.rest = p.rest[len(s):]
	return true
}

func (p *tagSpecShorthandParser) field() (string, error) {
	p.rest = strings.TrimSpace(p.rest)
	key, rest, ok := strings.Cut(p.rest, "=")
	if !ok || strings.ContainsAny(key, ",{}[]\"'") {
		return "", fmt.Errorf("expected shorthand field assignment")
	}
	p.rest = rest
	return strings.TrimSpace(key), nil
}

func (p *tagSpecShorthandParser) scalar() (string, error) {
	p.rest = strings.TrimSpace(p.rest)
	if p.rest == "" {
		return "", nil
	}
	var value strings.Builder
	quote := byte(0)
	if p.rest[0] == '\'' || p.rest[0] == '"' {
		quote = p.rest[0]
		p.rest = p.rest[1:]
	}
	for len(p.rest) > 0 {
		c := p.rest[0]
		if quote != 0 && c == quote {
			p.rest = p.rest[1:]
			return value.String(), nil
		}
		if quote == 0 && strings.ContainsRune(",{}[]", rune(c)) {
			return strings.TrimSpace(value.String()), nil
		}
		p.rest = p.rest[1:]
		if c == '\\' {
			if len(p.rest) == 0 {
				return "", fmt.Errorf("unterminated shorthand escape")
			}
			c = p.rest[0]
			p.rest = p.rest[1:]
			if (quote == 0 && c != ',' && c != '\\') || (quote != 0 && c != quote && c != '\\') {
				return "", fmt.Errorf("unsupported shorthand escape; use JSON")
			}
		} else if quote == 0 && (c == '\'' || c == '"') {
			return "", fmt.Errorf("quote within unquoted shorthand value; use JSON")
		}
		value.WriteByte(c)
	}
	if quote != 0 {
		return "", fmt.Errorf("unterminated quoted shorthand value")
	}
	return strings.TrimSpace(value.String()), nil
}

func parseShorthandTagSpecification(raw string) (tagSpecification, error) {
	p := tagSpecShorthandParser{rest: raw}
	spec := tagSpecification{Tags: []Tag{}}
	seen := map[string]bool{}
	for {
		key, err := p.field()
		if err != nil {
			return tagSpecification{}, err
		}
		if seen[key] {
			return tagSpecification{}, fmt.Errorf("duplicate shorthand field %q", key)
		}
		seen[key] = true
		switch key {
		case "ResourceType":
			spec.ResourceType, err = p.scalar()
		case "Tags":
			if !p.consume("[") {
				return tagSpecification{}, fmt.Errorf("tag specification Tags must be a list")
			}
			if !p.consume("]") {
				for {
					tag, tagErr := p.tag()
					if tagErr != nil {
						return tagSpecification{}, tagErr
					}
					spec.Tags = append(spec.Tags, tag)
					if p.consume("]") {
						break
					}
					if !p.consume(",") {
						return tagSpecification{}, fmt.Errorf("expected comma between tags")
					}
				}
			}
		default:
			return tagSpecification{}, fmt.Errorf("unknown shorthand field %q", key)
		}
		if err != nil {
			return tagSpecification{}, err
		}
		if strings.TrimSpace(p.rest) == "" {
			break
		}
		if !p.consume(",") {
			return tagSpecification{}, fmt.Errorf("unexpected data after shorthand value")
		}
	}
	if len(seen) != 2 || spec.ResourceType == "" {
		return tagSpecification{}, fmt.Errorf("tag specification requires ResourceType and Tags")
	}
	return spec, nil
}

func (p *tagSpecShorthandParser) tag() (Tag, error) {
	if !p.consume("{") {
		return Tag{}, fmt.Errorf("expected tag object")
	}
	tag := Tag{}
	seen := map[string]bool{}
	for {
		key, err := p.field()
		if err != nil {
			return Tag{}, err
		}
		if seen[key] {
			return Tag{}, fmt.Errorf("duplicate tag field %q", key)
		}
		seen[key] = true
		value, err := p.scalar()
		if err != nil {
			return Tag{}, err
		}
		switch key {
		case "Key":
			tag.Key = value
		case "Value":
			tag.Value = value
		default:
			return Tag{}, fmt.Errorf("unknown tag field %q", key)
		}
		if p.consume("}") {
			break
		}
		if !p.consume(",") {
			return Tag{}, fmt.Errorf("expected comma between tag fields")
		}
	}
	if len(seen) != 2 || tag.Key == "" {
		return Tag{}, fmt.Errorf("tag requires nonempty Key and a Value")
	}
	return tag, nil
}
