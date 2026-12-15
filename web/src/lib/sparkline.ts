import type { SparkPoint } from "./live";

/**
 * SVG path for a sparkline. Consecutive points further apart than maxGapMs
 * start a new segment, so missing data is drawn as a break, never bridged.
 */
export function sparkPath(
  points: SparkPoint[],
  opts: {
    from: number;
    to: number;
    min: number;
    max: number;
    width: number;
    height: number;
    maxGapMs: number;
  },
): string {
  const { from, to, min, max, width, height, maxGapMs } = opts;
  const span = Math.max(1, to - from);
  const range = max - min || 1;
  let d = "";
  let prev: number | null = null;
  for (const p of points) {
    if (p.t < from || p.t > to) continue;
    const x = ((p.t - from) / span) * width;
    const y = height - ((Math.min(max, Math.max(min, p.v)) - min) / range) * height;
    const cmd = prev === null || p.t - prev > maxGapMs ? "M" : "L";
    d += `${cmd}${x.toFixed(1)} ${y.toFixed(1)}`;
    prev = p.t;
  }
  return d;
}
