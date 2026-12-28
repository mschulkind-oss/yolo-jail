package brokerscope

import (
	"context"
	"os"
	"reflect"
	"testing"
)

// A live apply that drops a repository drops the remote names that named it.
func TestReplacingAScopeNarrowsItsApprovedRemotes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := File{Source: "git", LaunchID: "abc", PID: os.Getpid(), Form: FormRemoteURL,
		Repos:           []string{"https://h/a", "https://h/b"},
		ApprovedRemotes: []ApprovedRemote{{Name: "a", Repo: "https://h/a"}, {Name: "b", Repo: "https://h/b"}}}
	path, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := ReplaceScopeContext(context.Background(), path, f, []string{"https://h/b"}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []ApprovedRemote{{Name: "b", Repo: "https://h/b"}}; !reflect.DeepEqual(got.ApprovedRemotes, want) {
		t.Fatalf("remotes %+v, want %+v", got.ApprovedRemotes, want)
	}
}
