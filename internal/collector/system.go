package collector

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

// System reads the local host through gopsutil. Every call it makes is
// available to an ordinary user account.
type System struct{}

// CPUTimes returns the aggregate CPU time counters.
func (System) CPUTimes(ctx context.Context) (CPUTimes, error) {
	ts, err := cpu.TimesWithContext(ctx, false)
	if err != nil {
		return CPUTimes{}, err
	}
	if len(ts) == 0 {
		return CPUTimes{}, errors.New("no cpu counters reported")
	}
	t := ts[0]
	return CPUTimes{User: t.User, System: t.System, Idle: t.Idle, Nice: t.Nice, Iowait: t.Iowait,
		Irq: t.Irq, Softirq: t.Softirq, Steal: t.Steal}, nil
}

// Memory returns used and total physical memory in bytes.
func (System) Memory(ctx context.Context) (uint64, uint64, error) {
	v, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return 0, 0, err
	}
	return v.Used, v.Total, nil
}

// Disk returns used and total bytes of the volume holding path.
func (System) Disk(ctx context.Context, path string) (uint64, uint64, error) {
	u, err := disk.UsageWithContext(ctx, path)
	if err != nil {
		return 0, 0, err
	}
	return u.Used, u.Total, nil
}

// DefaultVolume is the system volume: the system drive on Windows and the
// root file system elsewhere.
func DefaultVolume() string {
	if runtime.GOOS == "windows" {
		d := os.Getenv("SystemDrive")
		if d == "" {
			d = "C:"
		}
		return d + `\`
	}
	return string(filepath.Separator)
}
