package cli

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

func TestParseCPUPressureAvg10(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       float64
		ok         bool
	}{
		{"real", "some avg10=87.05 avg60=40.10 avg300=12.00 total=123456\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n", 87.05, true},
		{"no some line", "full avg10=5.00 avg60=0 avg300=0 total=0\n", 0, false},
		{"non numeric", "some avg10=abc avg60=0\n", 0, false},
		{"empty", "", 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := parseCPUPressureAvg10([]byte(c.body))
			if ok != c.ok || got != c.want {
				t.Errorf("= %v, %v; want %v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

func pressureSeams(t *testing.T, body func() ([]byte, error)) (*time.Time, *int) {
	t.Helper()
	now := time.Unix(1000, 0)
	reads := 0
	oldRead, oldNow := hostPressureRead, hostPressureNow
	hostPressureRead = func() ([]byte, error) { reads++; return body() }
	hostPressureNow = func() time.Time { return now }
	t.Cleanup(func() { hostPressureRead, hostPressureNow = oldRead, oldNow })
	return &now, &reads
}

func TestHostPressureHintThresholdAndTiming(t *testing.T) {
	psi := "some avg10=87.05 avg60=0 avg300=0 total=0\n"
	now, reads := pressureSeams(t, func() ([]byte, error) { return []byte(psi), nil })
	var h hostPressure
	if got := h.hint(HostContentionHintAfter - time.Second); got != "" || *reads != 0 {
		t.Errorf("hint before %v = %q (reads %d)", HostContentionHintAfter, got, *reads)
	}
	if got := h.hint(HostContentionHintAfter); got != "host CPU busy (PSI 87%)" {
		t.Errorf("hint = %q", got)
	}
	psi = "some avg10=10.00 avg60=0 avg300=0 total=0\n"
	h.hint(time.Minute)
	if *reads != 1 {
		t.Errorf("sampled %d times inside the cache window", *reads)
	}
	*now = now.Add(hostPressureSampleEvery)
	if got := h.hint(time.Minute); got != "" || *reads != 2 {
		t.Errorf("below threshold hint = %q (reads %d); want cleared", got, *reads)
	}
	psi = "some avg10=25.00 avg60=0 avg300=0 total=0\n"
	*now = now.Add(hostPressureSampleEvery)
	if got := h.hint(time.Minute); !strings.Contains(got, "PSI 25%") {
		t.Errorf("at threshold hint = %q", got)
	}
}

func TestHostPressureUnavailableIsSilent(t *testing.T) {
	pressureSeams(t, func() ([]byte, error) { return nil, errors.New("absent") })
	var h hostPressure
	if got := h.hint(time.Hour); got != "" {
		t.Errorf("hint = %q", got)
	}
	if _, ok := h.avg10(); ok {
		t.Error("unavailable sample reported ok")
	}
}

func TestPanelHintRendersOnHeartbeatOnlyWhenSet(t *testing.T) {
	var buf strings.Builder
	p := progress.Config{Plain: true}.StartPanel(&buf)
	defer p.Done()
	p.AddItem("x", "")
	base := p.HeartbeatLine(time.Now())
	p.SetHint("host CPU busy (PSI 87%)")
	if got := p.HeartbeatLine(time.Now()); !strings.HasSuffix(got, " — host CPU busy (PSI 87%)") {
		t.Errorf("heartbeat = %q", got)
	}
	p.SetHint("")
	if got := p.HeartbeatLine(time.Now()); got != base {
		t.Errorf("cleared heartbeat %q != %q", got, base)
	}
}
