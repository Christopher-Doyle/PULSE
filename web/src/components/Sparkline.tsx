import { useId } from "react";
import type { SparkPoint } from "../lib/live";
import { sparkPath } from "../lib/sparkline";

interface Props {
  points: SparkPoint[];
  now: number;
  windowMs?: number;
  min?: number;
  max?: number;
  /** Longest spacing still drawn as a continuous line. */
  maxGapMs: number;
  width?: number;
  height?: number;
  label: string;
}

/** A compact percent history: a filled trace on a fixed scale so tiles are
 * comparable, with gaps left open. */
export function Sparkline({
  points,
  now,
  windowMs = 10 * 60_000,
  min = 0,
  max = 100,
  maxGapMs,
  width = 120,
  height = 24,
  label,
}: Props) {
  const clip = useId();
  const d = sparkPath(points, { from: now - windowMs, to: now, min, max, width, height, maxGapMs });
  return (
    <svg
      className="spark"
      width={width}
      height={height}
      viewBox={`0 0 ${width} ${height}`}
      preserveAspectRatio="none"
      role="img"
      aria-label={label}
    >
      <defs>
        <clipPath id={clip}>
          <rect width={width} height={height} />
        </clipPath>
      </defs>
      <line className="spark-mid" x1="0" x2={width} y1={height / 2} y2={height / 2} />
      <path d={d} clipPath={`url(#${clip})`} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}
