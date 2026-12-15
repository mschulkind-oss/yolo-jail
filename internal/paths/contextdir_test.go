package paths

import "testing"

func TestExpandContextDir(t *testing.T) {
	const ctx = "/Users/Shared/yolo-staged/ctx/yolo-proj-123"
	cases := []struct {
		name string
		in   string
		dir  string
		want string
	}{
		{name: "plain path", in: "$YOLO_CONTEXT_DIR/flapboard-token", dir: ctx, want: ctx + "/flapboard-token"},
		{name: "braced path", in: "${YOLO_CONTEXT_DIR}/flapboard-token", dir: ctx, want: ctx + "/flapboard-token"},
		{name: "exact plain", in: "$YOLO_CONTEXT_DIR", dir: ctx, want: ctx},
		{name: "exact braced", in: "${YOLO_CONTEXT_DIR}", dir: ctx, want: ctx},
		{name: "multiple occurrences", in: "$YOLO_CONTEXT_DIR/a:${YOLO_CONTEXT_DIR}/b", dir: ctx, want: ctx + "/a:" + ctx + "/b"},
		{name: "longer identifier untouched", in: "$YOLO_CONTEXT_DIR_EXTRA/file", dir: ctx, want: "$YOLO_CONTEXT_DIR_EXTRA/file"},
		{name: "other var untouched", in: "$HOME/.token:$YOLO_CONTEXT_DIR/t", dir: ctx, want: "$HOME/.token:" + ctx + "/t"},
		{name: "dollar literal untouched", in: "p@$$word/$YOLO_CONTEXT_DIR/x", dir: ctx, want: "p@$$word/" + ctx + "/x"},
		{name: "empty dir is no-op", in: "$YOLO_CONTEXT_DIR/file", dir: "", want: "$YOLO_CONTEXT_DIR/file"},
		{name: "no match fast path", in: "/ctx/flapboard-token", dir: ctx, want: "/ctx/flapboard-token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExpandContextDir(tc.in, tc.dir); got != tc.want {
				t.Errorf("ExpandContextDir(%q, %q) = %q, want %q", tc.in, tc.dir, got, tc.want)
			}
		})
	}
}
