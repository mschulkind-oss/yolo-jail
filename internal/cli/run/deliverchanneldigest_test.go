package run

// deliverchanneldigest_test.go pins the digest gate on deliverChannel (deliverChannelOutcome): a
// podman redelivery of an identical channel is a noop that skips the writes, while a missing,
// corrupt or stale marker, or a missing file, delivers fresh content. Apple Container never
// gates: its home is the jail's writable home, so its marker cannot be trusted.

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeliverChannelOutcomeFirstWriteChangesAndMarks(t *testing.T) {
	ws := t.TempDir()
	changed, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t))
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("the first delivery into an empty wsState reported noop")
	}
	marker, err := os.ReadFile(filepath.Join(ws, channelDeliveryMarker))
	if err != nil || len(marker) == 0 {
		t.Fatalf("the first delivery wrote no digest marker: %v", err)
	}
}

func TestDeliverChannelOutcomeIdenticalRedeliveryIsANoop(t *testing.T) {
	ws := t.TempDir()
	if _, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t)); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(ws, "yolo-user-env.sh")
	if err := os.WriteFile(sentinel, []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t))
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("an identical redelivery reported changed, want noop")
	}
	if got, _ := os.ReadFile(sentinel); string(got) != "sentinel" {
		t.Errorf("a noop rewrote the shared file: %q", got)
	}
}

func TestDeliverChannelOutcomeModifiedChannelDeliversFreshContent(t *testing.T) {
	ws := t.TempDir()
	if _, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t)); err != nil {
		t.Fatal(err)
	}
	changed, err := deliverChannelOutcome(ws, "podman", "", piUnprofiled(t))
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("a different channel reported noop, want changed")
	}
	fresh := t.TempDir()
	if _, err := deliverChannelOutcome(fresh, "podman", "", piUnprofiled(t)); err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(filepath.Join(fresh, "yolo-user-env.sh"))
	got, _ := os.ReadFile(filepath.Join(ws, "yolo-user-env.sh"))
	if string(got) != string(want) {
		t.Errorf("the redelivered shared file is not the fresh channel's:\n got %q\nwant %q", got, want)
	}
}

func TestDeliverChannelOutcomeMissingOrCorruptMarkerDeliversAndRepairsIt(t *testing.T) {
	cases := map[string]func(t *testing.T, marker string){
		"missing": func(t *testing.T, marker string) {
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
		},
		"corrupt": func(t *testing.T, marker string) {
			if err := os.WriteFile(marker, []byte("not a digest"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			if _, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t)); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(ws, channelDeliveryMarker)
			damage(t, marker)
			changed, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t))
			if err != nil {
				t.Fatal(err)
			}
			if !changed {
				t.Fatal("a damaged marker reported noop, want changed (fail open)")
			}
			if _, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t)); err != nil {
				t.Fatal(err)
			}
			again, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t))
			if err != nil {
				t.Fatal(err)
			}
			if again {
				t.Error("the redelivery did not repair the marker: the next identical delivery still changed")
			}
		})
	}
}

func TestDeliverChannelOutcomeMissingFileDelivers(t *testing.T) {
	ws := t.TempDir()
	if _, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ws, "yolo-user-env.sh")); err != nil {
		t.Fatal(err)
	}
	changed, err := deliverChannelOutcome(ws, "podman", "", piOnZai(t))
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("a deleted shared file with a matching marker reported noop, want changed")
	}
	if _, err := os.Stat(filepath.Join(ws, "yolo-user-env.sh")); err != nil {
		t.Errorf("the deleted shared file was not restored: %v", err)
	}
}

func TestDeliverChannelOutcomeAppleContainerAlwaysDelivers(t *testing.T) {
	ws := t.TempDir()
	for i := 1; i <= 2; i++ {
		changed, err := deliverChannelOutcome(ws, "container", "", piOnZai(t))
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Errorf("Apple Container delivery %d reported noop; it must always write", i)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, channelDeliveryMarker)); !os.IsNotExist(err) {
		t.Errorf("Apple Container wrote a digest marker into the jail's writable home: %v", err)
	}
}
