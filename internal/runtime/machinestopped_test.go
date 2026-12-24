package runtime

import "testing"

func TestPodmanMachinesStoppedOnlyWhenTheListProvesIt(t *testing.T) {
	for _, tc := range []struct {
		name, stdout string
		want         bool
	}{
		{"a stopped machine", `[{"Name":"podman-machine-default","Running":false,"Starting":false}]`, true},
		{"a stopped machine by state", `[{"Name":"m","State":"stopped"}]`, true},
		{"a running machine", `[{"Name":"m","Running":true}]`, false},
		{"a starting machine", `[{"Name":"m","Starting":true}]`, false},
		{"a running machine by state", `[{"Name":"m","State":"Running"}]`, false},
		{"one running among stopped", `[{"Name":"a"},{"Name":"b","Running":true}]`, false},
		{"default stopped while workload machine runs", `[{"Name":"podman-machine-default","Default":true,"Running":false},{"Name":"yolo-workloads","Default":false,"Running":true}]`, true},
		{"default running while another is stopped", `[{"Name":"podman-machine-default","Default":true,"Running":true},{"Name":"yolo-workloads","Default":false,"Running":false}]`, false},
		{"no machine", `[]`, false},
		{"empty output", ``, false},
		{"unparseable output", `Cannot connect to Podman`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := PodmanMachinesStopped(tc.stdout); got != tc.want {
				t.Errorf("PodmanMachinesStopped(%q) = %v, want %v", tc.stdout, got, tc.want)
			}
		})
	}
}
