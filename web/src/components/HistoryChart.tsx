import { useId } from "react";
import {
  Area,
  CartesianGrid,
  ComposedChart,
  Line,
  ReferenceArea,
  ReferenceLine,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { formatClock, formatDateTime, formatValue } from "../lib/format";
import { toRows, type ChartRow } from "../lib/chart";
import type { Series } from "../lib/types";
import "./history-chart.css";

interface Props {
  title: string;
  series: Series | undefined;
  from: number;
  to: number;
  unit: string;
  /** Fixed y domain (percent metrics use 0–100). */
  domain?: [number, number];
  thresholds?: { value: number; label: string }[];
  loading?: boolean;
  error?: string | null;
}

export function HistoryChart({
  title,
  series,
  from,
  to,
  unit,
  domain,
  thresholds = [],
  loading,
  error,
}: Props) {
  const hatch = useId().replace(/:/g, "");
  const rows = series ? toRows(series) : [];
  const short = to - from <= 36 * 3600_000;
  const tickFmt = (v: number) => (short ? formatClock(v).slice(0, 5) : formatDateTime(v));
  const gaps = series?.gaps ?? [];
  const warmups = series?.annotations.filter((a) => a.kind === "warmup") ?? [];
  const empty = !loading && !error && series && series.points.length === 0;

  return (
    <section className="history panel" aria-label={`${title} history`}>
      <header className="history-head">
        <h3 className="label">{title}</h3>
        <span className="history-legend">
          {gaps.length > 0 && (
            <span>
              <span className="legend-swatch legend-gap" aria-hidden="true" /> no data
            </span>
          )}
          {warmups.length > 0 && (
            <span>
              <span className="legend-swatch legend-warmup" aria-hidden="true" /> agent warm-up,
              excluded
            </span>
          )}
          {series && series.resolution !== "raw" && (
            <span>
              <span className="legend-swatch legend-band" aria-hidden="true" /> min–max per bucket
            </span>
          )}
        </span>
      </header>
      <div
        className="history-plot"
        data-state={loading ? "loading" : error ? "error" : empty ? "empty" : "ok"}
      >
        {error ? (
          <p className="history-note field-error">{error}</p>
        ) : empty ? (
          <p className="history-note muted">No samples in this range.</p>
        ) : (
          <ComposedChart
            data={rows}
            responsive
            style={{ width: "100%", height: "100%" }}
            margin={{ top: 8, right: short ? 16 : 40, bottom: 0, left: 0 }}
          >
            <defs>
              <pattern
                id={hatch}
                width="6"
                height="6"
                patternUnits="userSpaceOnUse"
                patternTransform="rotate(45)"
              >
                <line x1="0" y1="0" x2="0" y2="6" className="hatch-line" />
              </pattern>
            </defs>
            <CartesianGrid vertical={false} />
            <XAxis
              dataKey="t"
              type="number"
              scale="time"
              domain={[from, to]}
              allowDataOverflow
              tickFormatter={tickFmt}
              minTickGap={48}
              tickLine={false}
              axisLine={false}
            />
            <YAxis
              width={unit === "percent" ? 44 : 72}
              domain={domain ?? ["auto", "auto"]}
              tickFormatter={(v: number) => {
                if (unit === "percent") return v.toFixed(0);
                // Ticks can straddle a unit boundary (MiB and GiB), so each
                // carries its own unit.
                const f = formatValue(v, unit);
                return f.unit ? `${f.value} ${f.unit}` : f.value;
              }}
              tickLine={false}
              axisLine={false}
            />
            {gaps.map((g) => (
              <ReferenceArea
                key={`g${g.from}`}
                x1={Date.parse(g.from)}
                x2={Date.parse(g.to)}
                fill={`url(#${hatch})`}
                fillOpacity={1}
                ifOverflow="hidden"
                className="history-gap"
              />
            ))}
            {warmups.map((a) => (
              <ReferenceArea
                key={`w${a.from}`}
                x1={Date.parse(a.from)}
                x2={Date.parse(a.to)}
                ifOverflow="hidden"
                className="history-warmup"
              />
            ))}
            {thresholds.map((th) => (
              <ReferenceLine
                key={th.label}
                y={th.value}
                className="history-threshold"
                ifOverflow="hidden"
              />
            ))}
            <Area
              dataKey="band"
              isAnimationActive={false}
              className="history-band"
              activeDot={false}
            />
            <Line
              dataKey="avg"
              dot={false}
              isAnimationActive={false}
              className="history-line"
              strokeWidth={1.5}
            />
            <Tooltip
              isAnimationActive={false}
              cursor={{ className: "history-cursor" }}
              content={({ active, payload }) => {
                const row = payload?.[0]?.payload as ChartRow | undefined;
                if (!active || !row || row.avg === null) return null;
                const f = formatValue(row.avg, unit);
                return (
                  <div className="tip">
                    <time className="num">{formatDateTime(row.t)}</time>
                    <span className="num">
                      {f.value}
                      <span className="unit">{f.unit}</span>
                    </span>
                  </div>
                );
              }}
            />
          </ComposedChart>
        )}
      </div>
    </section>
  );
}
