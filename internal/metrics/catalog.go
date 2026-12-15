// Package metrics holds the built-in metric catalogue. The database table
// metric_definition is the runtime allowlist; this package mirrors the
// built-in rows so collectors and the demo source use the same names and
// units without a database round trip.
package metrics

// Metric names.
const (
	CPUUtilisation    = "cpu.utilisation"
	MemoryUtilisation = "memory.utilisation"
	MemoryUsed        = "memory.used"
	MemoryTotal       = "memory.total"
	DiskUtilisation   = "disk.utilisation"
	DiskUsed          = "disk.used"
	DiskTotal         = "disk.total"
)

// Units.
const (
	UnitPercent = "percent"
	UnitBytes   = "bytes"
	UnitCount   = "count"
)

// Definition describes one allowed metric.
type Definition struct {
	Name        string   `json:"name"`
	Unit        string   `json:"unit"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Min         *float64 `json:"min_value"`
	Max         *float64 `json:"max_value"`
}

func ptr(v float64) *float64 { return &v }

// Builtin returns the built-in definitions in display order.
func Builtin() []Definition {
	return []Definition{
		{CPUUtilisation, UnitPercent, "gauge", "System-wide CPU busy time over the sample interval, derived from counter deltas.", ptr(0), ptr(100)},
		{MemoryUtilisation, UnitPercent, "gauge", "Used physical memory divided by total physical memory.", ptr(0), ptr(100)},
		{MemoryUsed, UnitBytes, "gauge", "Physical memory in use.", ptr(0), nil},
		{MemoryTotal, UnitBytes, "gauge", "Total physical memory.", ptr(0), nil},
		{DiskUtilisation, UnitPercent, "gauge", "Used space on the explicitly selected volume divided by its total size.", ptr(0), ptr(100)},
		{DiskUsed, UnitBytes, "gauge", "Used space on the selected volume.", ptr(0), nil},
		{DiskTotal, UnitBytes, "gauge", "Total size of the selected volume.", ptr(0), nil},
	}
}

// Primary lists the three headline utilisation metrics shown on gauges.
func Primary() []string {
	return []string{CPUUtilisation, MemoryUtilisation, DiskUtilisation}
}
