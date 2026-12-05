package compat

import (
	"reflect"
	"testing"
)

func TestSplitXargs(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{
			name:  "empty",
			input: "",
			want:  nil,
		},
		{
			name:  "whitespace only",
			input: "   \t\n  ",
			want:  nil,
		},
		{
			name:  "plain words",
			input: "alpha beta gamma",
			want:  []string{"alpha", "beta", "gamma"},
		},
		{
			name:  "single quotes preserving spaces",
			input: "sv -b --endpoint 'http://localhost:8080/v1' -v",
			want:  []string{"sv", "-b", "--endpoint", "http://localhost:8080/v1", "-v"},
		},
		{
			name:  "double quotes with spaces and escaped quote",
			input: `-b "hello world" --msg "said \"hi\""`,
			want:  []string{"-b", "hello world", "--msg", `said "hi"`},
		},
		{
			name:  "backslash escape outside quotes",
			input: `alpha\ beta gamma\ \ delta`,
			want:  []string{"alpha beta", "gamma  delta"},
		},
		{
			name:  "adjacent quoted and unquoted fragments",
			input: `foo'bar'"baz" qux`,
			want:  []string{"foobarbaz", "qux"},
		},
		{
			name:  "empty quoted arguments",
			input: `alpha "" beta '' gamma`,
			want:  []string{"alpha", "", "beta", "", "gamma"},
		},
		{
			name:  "sandvault args example from README",
			input: `-b --chrome --endpoint "http://127.0.0.1:9222" -vv`,
			want:  []string{"-b", "--chrome", "--endpoint", "http://127.0.0.1:9222", "-vv"},
		},
		{
			name:    "unclosed single quote",
			input:   "alpha 'beta gamma",
			wantErr: true,
		},
		{
			name:    "unclosed double quote",
			input:   `alpha "beta gamma`,
			wantErr: true,
		},
		{
			name:    "trailing backslash outside quotes",
			input:   `alpha beta\`,
			wantErr: true,
		},
		{
			name:    "trailing backslash inside double quotes",
			input:   `alpha "beta\`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SplitXargs(tc.input)
			if (err != nil) != tc.wantErr {
				t.Fatalf("SplitXargs(%q) error = %v, wantErr %v", tc.input, err, tc.wantErr)
			}
			if !tc.wantErr && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("SplitXargs(%q) = %#v, want %#v", tc.input, got, tc.want)
			}
		})
	}
}
