package loopholes

import "testing"

func TestRuntimeArgsWithJailDaemonsToleratesNilJailEnv(t *testing.T) {
	var s Set
	from := []*Loophole{
		{
			Name:    "synthetic-http-proxy",
			Enabled: true,
			JailEnv: nil,
		},
	}
	args := s.RuntimeArgsWithJailDaemons(from, "podman", nil)
	if len(args) != 0 {
		t.Fatalf("RuntimeArgsWithJailDaemons with nil JailEnv = %v, want empty", args)
	}
}
