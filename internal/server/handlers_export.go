package server

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
)

// csvSafe neutralises spreadsheet formula injection: a cell starting with
// = + - @ or a control character is prefixed with a quote.
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + s
	}
	return s
}

// exportMetrics streams a range-limited series as CSV (PU-F08). The file
// name is built only from validated parameters, never from raw input.
func (s *Server) exportMetrics(w http.ResponseWriter, r *http.Request) error {
	q, err := s.parseSeriesQuery(r)
	if err != nil {
		return err
	}
	ser, err := s.loadSeries(r, q)
	if err != nil {
		return err
	}
	name := "pulse-" + strings.ReplaceAll(q.def.Name, ".", "-") + "-" + q.resolution + "-" + q.from.Format("20060102T150405Z") + ".csv"
	if q.dev.Synthetic {
		name = "pulse-synthetic-" + strings.TrimPrefix(name, "pulse-")
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"device_id", "device_label", "metric", "unit", "resolution", "bucket_start_utc", "avg", "min", "max", "count", "synthetic"})
	label := csvSafe(q.dev.Label)
	syn := strconv.FormatBool(q.dev.Synthetic)
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, p := range ser.Points {
		_ = cw.Write([]string{q.dev.ID, label, q.def.Name, q.def.Unit, q.resolution, p.T.UTC().Format("2006-01-02T15:04:05.000Z"),
			f(p.Avg), f(p.Min), f(p.Max), strconv.FormatInt(p.Count, 10), syn})
	}
	cw.Flush()
	return nil
}
