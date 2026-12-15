import type { Resolution, Series } from "./types";

export interface ChartRow {
  t: number;
  avg: number | null;
  band: [number, number] | null;
}

/**
 * Chart rows from a series. A null row is inserted at the start of every gap
 * so the line and band break there instead of joining across missing data.
 */
export function toRows(s: Series): ChartRow[] {
  const rows: ChartRow[] = s.points.map((p) => ({
    t: Date.parse(p.t),
    avg: p.avg,
    band: s.resolution === "raw" ? null : [p.min, p.max],
  }));
  for (const g of s.gaps) rows.push({ t: Date.parse(g.from), avg: null, band: null });
  rows.sort((a, b) => a.t - b.t);
  return rows;
}

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

export const RANGES: { key: string; label: string; ms: number }[] = [
  { key: "15m", label: "15 m", ms: 15 * MIN },
  { key: "1h", label: "1 h", ms: HOUR },
  { key: "6h", label: "6 h", ms: 6 * HOUR },
  { key: "24h", label: "24 h", ms: DAY },
  { key: "7d", label: "7 d", ms: 7 * DAY },
  { key: "30d", label: "30 d", ms: 30 * DAY },
];

/** The longest range the server accepts at each resolution. */
export const MAX_RANGE: Record<Resolution, number> = { raw: DAY, "1m": 7 * DAY, "1h": 30 * DAY };

/** Resolution chosen by "auto": raw up to an hour, minutes up to two days. */
export function autoResolution(rangeMs: number): Resolution {
  if (rangeMs <= HOUR) return "raw";
  if (rangeMs <= 2 * DAY) return "1m";
  return "1h";
}

export function rangeMs(key: string | null): number {
  return RANGES.find((r) => r.key === key)?.ms ?? HOUR;
}
