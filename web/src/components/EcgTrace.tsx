// A thin ECG-style trace: one complex per batch of live events that actually
// arrived, scrolling left with the clock. When the stream stalls the trace
// is flat, because nothing arrived.

import { H, MID, tracePath, W } from "../lib/ecg";

export function EcgTrace({ beats, now, live }: { beats: number[]; now: number; live: boolean }) {
  return (
    <svg
      className="ecg"
      width={W}
      height={H}
      viewBox={`0 0 ${W} ${H}`}
      aria-hidden="true"
      data-live={live}
    >
      <path d={live ? tracePath(beats, now) : `M0 ${MID} L${W} ${MID}`} />
    </svg>
  );
}
