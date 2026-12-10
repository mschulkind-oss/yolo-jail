package paths

import "testing"

func TestLoopholeInertEnvFoldsTheLoopholeName(t *testing.T) {
	for in, want := range map[string]string{
		"serial":         "YOLO_LOOPHOLE_INERT_SERIAL",
		"host-processes": "YOLO_LOOPHOLE_INERT_HOST_PROCESSES",
		"macos-log":      "YOLO_LOOPHOLE_INERT_MACOS_LOG",
		"--":             "",
	} {
		if got := LoopholeInertEnv(in); got != want {
			t.Errorf("LoopholeInertEnv(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoopholeNoGrantEnvFoldsTheLoopholeName(t *testing.T) {
	for in, want := range map[string]string{
		"journal":        "YOLO_LOOPHOLE_NO_GRANT_JOURNAL",
		"serial":         "YOLO_LOOPHOLE_NO_GRANT_SERIAL",
		"host-processes": "YOLO_LOOPHOLE_NO_GRANT_HOST_PROCESSES",
		"macos-log":      "YOLO_LOOPHOLE_NO_GRANT_MACOS_LOG",
		"--":             "",
	} {
		if got := LoopholeNoGrantEnv(in); got != want {
			t.Errorf("LoopholeNoGrantEnv(%q) = %q, want %q", in, got, want)
		}
	}
}
