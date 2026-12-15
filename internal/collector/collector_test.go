package collector

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/metrics"
)

func TestCPUPercentFromCounterDeltas(t *testing.T) {
	prev := CPUTimes{User: 100, System: 50, Idle: 800, Iowait: 50}
	cur := CPUTimes{User: 130, System: 60, Idle: 850, Iowait: 60} // 100 s elapsed, 60 idle
	p, ok := CPUPercent(prev, cur)
	if !ok || math.Abs(p-40) > 1e-9 {
		t.Fatalf("got %v %v; want 40", p, ok)
	}
}

func TestCPUPercentRefusesEmptyOrResetIntervals(t *testing.T) {
	a := CPUTimes{User: 10, Idle: 90}
	if _, ok := CPUPercent(a, a); ok {
		t.Fatal("zero interval must not produce a reading")
	}
	if _, ok := CPUPercent(a, CPUTimes{User: 1, Idle: 2}); ok {
		t.Fatal("counters going backwards must not produce a reading")
	}
	if _, ok := CPUPercent(a, CPUTimes{User: 10, Idle: 80, System: 20}); ok {
		t.Fatal("idle going backwards must not produce a reading")
	}
}

func TestCPUPercentIsClamped(t *testing.T) {
	p, ok := CPUPercent(CPUTimes{}, CPUTimes{User: 10})
	if !ok || p != 100 {
		t.Fatalf("fully busy = %v %v", p, ok)
	}
	p, ok = CPUPercent(CPUTimes{}, CPUTimes{Idle: 10})
	if !ok || p != 0 {
		t.Fatalf("fully idle = %v %v", p, ok)
	}
}

func TestUsedPercent(t *testing.T) {
	if p, ok := UsedPercent(3, 4); !ok || p != 75 {
		t.Fatalf("3/4 = %v %v", p, ok)
	}
	if _, ok := UsedPercent(0, 0); ok {
		t.Fatal("a zero total is unknown, not 0 %")
	}
	if _, ok := UsedPercent(5, 4); ok {
		t.Fatal("used above total is inconsistent")
	}
	if p, ok := UsedPercent(0, 4); !ok || p != 0 {
		t.Fatal("a real zero stays a zero")
	}
}

type fake struct {
	cpu      []CPUTimes
	cpuErr   error
	memUsed  uint64
	memTotal uint64
	diskErr  error
	path     string
}

func (f *fake) CPUTimes(context.Context) (CPUTimes, error) {
	if f.cpuErr != nil {
		return CPUTimes{}, f.cpuErr
	}
	c := f.cpu[0]
	if len(f.cpu) > 1 {
		f.cpu = f.cpu[1:]
	}
	return c, nil
}

func (f *fake) Memory(context.Context) (uint64, uint64, error) { return f.memUsed, f.memTotal, nil }

func (f *fake) Disk(_ context.Context, path string) (uint64, uint64, error) {
	f.path = path
	if f.diskErr != nil {
		return 0, 0, f.diskErr
	}
	return 60, 100, nil
}

func names(t *testing.T, c *Collector, at time.Time) []string {
	t.Helper()
	s, err := c.Collect(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = x.Name
	}
	return out
}

func TestFirstCollectIsCPUWarmUp(t *testing.T) {
	f := &fake{cpu: []CPUTimes{{User: 1, Idle: 9}, {User: 3, Idle: 17}}, memUsed: 1, memTotal: 4}
	c := New(f, "/data")
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if !c.WarmingUp() {
		t.Fatal("a new collector is warming up")
	}
	first := names(t, c, at)
	if strings.Contains(strings.Join(first, " "), metrics.CPUUtilisation) {
		t.Fatalf("warm-up produced a CPU sample: %v", first)
	}
	if len(first) != 6 || f.path != "/data" {
		t.Fatalf("first = %v, volume %q", first, f.path)
	}
	second, _ := c.Collect(context.Background(), at.Add(5*time.Second))
	if second[0].Name != metrics.CPUUtilisation || math.Abs(second[0].Value-20) > 1e-9 {
		t.Fatalf("second = %+v", second[0])
	}
	// Sequence numbers keep increasing across calls; timestamps are UTC.
	if second[0].Seq != 7 || second[0].ObservedAt.Location() != time.UTC {
		t.Fatalf("seq %d at %v", second[0].Seq, second[0].ObservedAt)
	}
	if second[4].Labels["volume"] != "/data" {
		t.Fatalf("disk labels = %v", second[4].Labels)
	}
}

func TestAFailingSourceContributesNothing(t *testing.T) {
	f := &fake{cpuErr: errors.New("denied"), memUsed: 1, memTotal: 0, diskErr: errors.New("no such volume")}
	s, err := New(f, "Z:\\").Collect(context.Background(), time.Now())
	if len(s) != 0 {
		t.Fatalf("samples = %+v; a failing or unknown source must produce none", s)
	}
	if err == nil || !strings.Contains(err.Error(), "cpu: denied") || !strings.Contains(err.Error(), `disk Z:\: no such volume`) {
		t.Fatalf("err = %v", err)
	}
}

func TestLongVolumeLabelsFitTheServerLimit(t *testing.T) {
	long := "/" + strings.Repeat("a", 100)
	if got := volumeLabel(long); len(got) > 64 || !strings.HasSuffix(got, "aaa") {
		t.Fatalf("label %q (%d bytes)", got, len(got))
	}
}

// The real host, read without privileges. This also checks that what the
// System source returns passes the collector's own consistency rules.
func TestSystemSourceReadsTheHost(t *testing.T) {
	c := New(System{}, DefaultVolume())
	ctx := context.Background()
	if _, err := c.Collect(ctx, time.Now()); err != nil {
		t.Fatalf("collect: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	s, err := c.Collect(ctx, time.Now())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	got := map[string]float64{}
	for _, x := range s {
		got[x.Name] = x.Value
	}
	for _, m := range []string{metrics.MemoryUtilisation, metrics.DiskUtilisation, metrics.MemoryTotal, metrics.DiskTotal} {
		if _, ok := got[m]; !ok {
			t.Errorf("missing %s in %v", m, got)
		}
	}
	if got[metrics.MemoryTotal] <= 0 || got[metrics.DiskTotal] <= 0 {
		t.Errorf("totals = %v", got)
	}
}
