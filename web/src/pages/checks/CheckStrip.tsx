import { formatClock, formatDateTimeSec } from "../../lib/format";
import type { CheckPoint } from "../../lib/checks";

interface Props {
  points: CheckPoint[];
  /** Slots drawn; the newest result is at the right edge. */
  slots: number;
  label: string;
}

const W = 6;
const GAP = 2;
const H = 36;

/**
 * Recent results as a strip of bars, newest on the right. A pass rises to
 * at most two thirds of the height, in proportion to its latency against
 * the slowest pass shown; a failure fills the height in the danger colour.
 * Empty slots are a flat line.
 */
export function CheckStrip({ points, slots, label }: Props) {
  const width = slots * (W + GAP) - GAP;
  const offset = slots - points.length;
  const slowest = Math.max(1, ...points.filter((p) => p.success).map((p) => p.latency ?? 0));
  const first = points[0];
  const last = points.at(-1);
  return (
    <figure className="check-strip-wrap">
      <svg
        className="check-strip"
        viewBox={`0 0 ${width} ${H}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={label}
      >
        {Array.from({ length: Math.max(0, offset) }, (_, i) => (
          <rect
            key={`e${i}`}
            className="cs-empty"
            x={i * (W + GAP)}
            y={H - 2}
            width={W}
            height={2}
          />
        ))}
        {points.map((p, i) => {
          const x = (offset + i) * (W + GAP);
          if (!p.success) {
            return (
              <rect key={p.at} className="cs-fail" x={x} y={0} width={W} height={H}>
                <title>{`${formatDateTimeSec(p.at)}: failed (${p.error || "error"})`}</title>
              </rect>
            );
          }
          const h = 4 + ((H * 2) / 3) * Math.min(1, (p.latency ?? 0) / slowest);
          return (
            <rect key={p.at} className="cs-pass" x={x} y={H - h} width={W} height={h}>
              <title>{`${formatDateTimeSec(p.at)}: ${p.status ?? ""} in ${p.latency ?? "?"} ms`}</title>
            </rect>
          );
        })}
      </svg>
      {first && last && (
        <figcaption className="check-strip-axis num" aria-hidden="true">
          <span>{formatClock(first.at)}</span>
          <span>{formatClock(last.at)}</span>
        </figcaption>
      )}
    </figure>
  );
}
