package awsec2

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

type testTagSpec struct {
	ResourceType string `json:"ResourceType"`
	Tags         []Tag  `json:"Tags"`
}

func tagSpecCommand(t *testing.T, action string, extra ...string) (Result, error) {
	t.Helper()
	argv := []string{"ec2", action}
	runner := Runner(func(_ context.Context, _ []string) ([]byte, []byte, int, error) {
		return fakeDescribeInstances([]awsInstance{{InstanceID: "i-11111111", Tags: []Tag{{Key: "ManagedBy", Value: "yolo-jail"}, {Key: "Workspace", Value: "bench"}}}}), nil, 0, nil
	})
	switch action {
	case "run-instances":
		argv = append(argv, "--image-id", "ami-01234567", "--instance-type", "c7i.4xlarge")
	case "create-image":
		argv = append(argv, "--instance-id", "i-11111111", "--name", "bench-ami-test")
	case "register-image":
		argv = append(argv, "--name", "bench-ami-test", "--block-device-mappings", "Ebs={SnapshotId=snap-01234567}")
		runner = snapshotOwnershipRunner(t, "snap-01234567")
	default:
		t.Fatalf("unknown action %s", action)
	}
	return Enforce(context.Background(), testFence(), append(argv, extra...), runner, time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC))
}

func mergedTagSpecs(t *testing.T, argv []string) map[string]map[string]string {
	t.Helper()
	var specs []testTagSpec
	flags := 0
	for i, arg := range argv {
		if strings.HasPrefix(arg, "--tag-specifications=") {
			t.Fatalf("raw equals flag survived: %q", argv)
		}
		if arg != "--tag-specifications" {
			continue
		}
		flags++
		if i+1 >= len(argv) {
			t.Fatal("missing tag specification")
		}
		if err := json.Unmarshal([]byte(argv[i+1]), &specs); err != nil {
			t.Fatalf("expected canonical JSON tag specs: %v; argv=%q", err, argv)
		}
	}
	if flags != 1 {
		t.Fatalf("expected one merged flag, got %d: %q", flags, argv)
	}
	got := map[string]map[string]string{}
	for _, spec := range specs {
		if _, exists := got[spec.ResourceType]; exists {
			t.Fatalf("duplicate resource type %s", spec.ResourceType)
		}
		got[spec.ResourceType] = map[string]string{}
		for _, tag := range spec.Tags {
			if _, exists := got[spec.ResourceType][tag.Key]; exists {
				t.Fatalf("duplicate tag key %s", tag.Key)
			}
			got[spec.ResourceType][tag.Key] = tag.Value
		}
	}
	return got
}

func TestEnforceMergesCallerTagSpecifications(t *testing.T) {
	for _, action := range []string{"run-instances", "create-image", "register-image"} {
		resource := "instance"
		required := []string{"instance", "volume"}
		if action == "create-image" {
			resource = "image"
			required = []string{"image", "snapshot"}
		}
		if action == "register-image" {
			resource = "image"
			required = []string{"image"}
		}
		shorthand := "ResourceType=" + resource + ",Tags=[{Key=expiration_date,Value=2026-12-21},{Key=Name,Value=my-box}]"
		object := `{"ResourceType":"` + resource + `","Tags":[{"Key":"expiration_date","Value":"2026-12-21"},{"Key":"Name","Value":"my-box"}]}`
		for _, tc := range []struct {
			name string
			args []string
		}{
			{"shorthand", []string{"--tag-specifications", shorthand}},
			{"JSON-array", []string{"--tag-specifications", "[" + object + "]"}},
			{"JSON-object", []string{"--tag-specifications", object}},
			{"equals-shorthand", []string{"--tag-specifications=" + shorthand}},
			{"equals-JSON", []string{"--tag-specifications=[" + object + "]"}},
			{"repeated-flags", []string{"--tag-specifications", shorthand, "--tag-specifications", "ResourceType=" + resource + ",Tags=[{Key=extra,Value=retained}]"}},
			{"multiple-resources", []string{"--tag-specifications", shorthand, "ResourceType=network-interface,Tags=[{Key=Name,Value=nic}]", "ResourceType=" + required[len(required)-1] + ",Tags=[{Key=extra,Value=retained}]"}},
			{"JSON-multiple-resources", []string{"--tag-specifications", "[" + object + `,{"ResourceType":"network-interface","Tags":[{"Key":"Name","Value":"nic"}]}]`}},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				res, err := tagSpecCommand(t, action, tc.args...)
				if err != nil {
					t.Fatal(err)
				}
				got := mergedTagSpecs(t, res.Argv)
				for key, value := range map[string]string{"expiration_date": "2026-12-21", "Name": "my-box"} {
					if got[resource][key] != value {
						t.Fatalf("caller %s lost: %v", key, got)
					}
				}
				for _, typ := range required {
					for key, value := range map[string]string{"ManagedBy": "yolo-jail", "Workspace": "bench", "ExpiresAt": "2026-12-18T02:00:00Z"} {
						if got[typ][key] != value {
							t.Fatalf("mandatory %s/%s lost: %v", typ, key, got)
						}
					}
				}
				if strings.Contains(tc.name, "multiple-resources") && got["network-interface"]["Name"] != "nic" {
					t.Fatalf("non-mandatory resource lost: %v", got)
				}
				if tc.name == "multiple-resources" && got[required[len(required)-1]]["extra"] != "retained" {
					t.Fatalf("required resource caller tag lost: %v", got)
				}
				if tc.name == "repeated-flags" && got[resource]["extra"] != "retained" {
					t.Fatalf("repeated flag caller tag lost: %v", got)
				}
			})
		}
	}
}

func TestEnforceTagSpecificationsRefuseReservedAndMalformed(t *testing.T) {
	for _, action := range []string{"run-instances", "create-image", "register-image"} {
		for _, raw := range []string{
			`ResourceType=instance,Tags=[{Key=ManagedBy,Value=other}]`,
			`ResourceType=instance,Tags=[{Key=ManagedBy,Value=yolo-jail}]`,
			`ResourceType=instance,Tags=[{Key=Name,Value=ok},{Key=Name,Value=other}]`,
			`ResourceType=instance,Tags=[{Key=ManagedBy,Value=other},{Key=ManagedBy,Value=yolo-jail}]`,
			`ResourceType=instance,Tags=[{Key="Workspace",Value=other}]`,
			`ResourceType=instance,Tags=[{Key=ExpiresAt,Value=never}]`,
			`[{"ResourceType":"instance","Tags":[{"Key":"\u004danagedBy","Value":"other"}]}]`,
			`{"ResourceType":"instance","Tags":[{"Key":"Name","Key":"ManagedBy","Value":"other"}]}`,
			`{"ResourceType":"instance","Tags":[{"Key":"ManagedBy","Key":"Name","Value":"other"}]}`,
			`{"ResourceType":"instance","Tags":[],"Tags":[{"Key":"Name","Value":"ok"}]}`,
			`ResourceType=instance,Tags=[{Key=Name,Value=box}`,
			`ResourceType=instance,Tags=[{Key=Name,Value=box}]garbage`,
			`ResourceType=instance,Tags=[{Key=Name,Value="unterminated}]`,
			`ResourceType=instance,Tags=[{Key=Name,Value=box,Unknown=x}]`,
			`ResourceType=instance,Tags=[{Key=Name,Key=Other,Value=box}]`,
			`ResourceType=instance,ResourceType=volume,Tags=[]`,
			`ResourceType=instance`, `Tags=[]`, `garbage`, `file://tags.json`, ``,
			`[{"ResourceType":"instance","Tags":[{"Key":"Name","Value":4}]}]`,
			`{"ResourceType":"instance","Tags":[{"key":"Name","Value":"box"}]}`,
			`{"ResourceType":"instance","Tags":[{"Key":"Name"}]}`,
			`{"ResourceType":"instance","Tags":null}`, `[]`, `null`,
			`[{"ResourceType":"instance","Tags":[]}] trailing`,
		} {
			for _, equals := range []bool{false, true} {
				args := []string{"--tag-specifications", raw}
				if equals {
					args = []string{"--tag-specifications=" + raw}
				}
				t.Run(action+"/"+strings.Join(args, " "), func(t *testing.T) {
					res, err := tagSpecCommand(t, action, args...)
					if err == nil || len(res.Argv) != 0 {
						t.Fatalf("expected fail-closed refusal, got %q, %v", res.Argv, err)
					}
				})
			}
		}
		t.Run(action+"/missing-value", func(t *testing.T) {
			if _, err := tagSpecCommand(t, action, "--tag-specifications"); err == nil {
				t.Fatal("missing value accepted")
			}
		})
	}
}

func TestEnforceTagSpecificationsPreservesSpecialValues(t *testing.T) {
	for _, raw := range []string{
		`ResourceType=instance,Tags=[{Key=Name,Value="my, box [a] = 'ok'"},{Key=empty,Value=}]`,
		`Tags=[{Value='my, box [a] = \'ok\'',Key=Name},{Value="",Key=empty}],ResourceType=instance`,
		`[{"ResourceType":"instance","Tags":[{"Key":"Name","Value":"my, box [a] = 'ok'"},{"Key":"empty","Value":""}]}]`,
	} {
		res, err := tagSpecCommand(t, "run-instances", "--tag-specifications", raw)
		if err != nil {
			t.Fatal(err)
		}
		got := mergedTagSpecs(t, res.Argv)
		if got["instance"]["Name"] != "my, box [a] = 'ok'" {
			t.Fatalf("value changed: %v", got)
		}
		if value, ok := got["instance"]["empty"]; !ok || value != "" {
			t.Fatalf("empty value lost: %v", got)
		}
	}
}

func TestEnforceNoCallerTagSpecificationsUnchanged(t *testing.T) {
	for _, action := range []string{"run-instances", "create-image", "register-image"} {
		res, err := tagSpecCommand(t, action)
		if err != nil {
			t.Fatal(err)
		}
		required := []string{"instance", "volume"}
		if action == "create-image" {
			required = []string{"image", "snapshot"}
		}
		if action == "register-image" {
			required = []string{"image"}
		}
		want := []string{"--tag-specifications"}
		for _, typ := range required {
			want = append(want, "ResourceType="+typ+",Tags=[{Key=ManagedBy,Value=yolo-jail},{Key=Workspace,Value=bench},{Key=ExpiresAt,Value=2026-12-18T02:00:00Z}]")
		}
		if !reflect.DeepEqual(res.Argv[len(res.Argv)-len(want):], want) {
			t.Fatalf("injection changed: %q", res.Argv)
		}
	}
}
