// Path geometry for the status-strip heartbeat trace.

const WINDOW_MS = 30_000;
export const W = 160;
export const H = 24;
export const MID = 15;

function complex(x: number): string {
  // P wave, QRS spike, T wave — about 9 px wide.
  return [
    `L${x - 5} ${MID}`,
    `L${x - 4} ${MID - 1.5}`,
    `L${x - 3} ${MID}`,
    `L${x - 1.5} ${MID + 2}`,
    `L${x} ${MID - 11}`,
    `L${x + 1.5} ${MID + 4}`,
    `L${x + 2.5} ${MID}`,
    `L${x + 4} ${MID - 2}`,
    `L${x + 5.5} ${MID}`,
  ].join(" ");
}

export function tracePath(beats: number[], now: number): string {
  const xs: number[] = [];
  for (const b of beats) {
    const age = now - b;
    if (age < 0 || age > WINDOW_MS) continue;
    const x = W - 6 - (age / WINDOW_MS) * (W - 12);
    // Merge complexes that would overlap.
    if (xs.length && Math.abs((xs[xs.length - 1] ?? 0) - x) < 11) continue;
    xs.push(x);
  }
  xs.sort((a, b) => a - b);
  return `M0 ${MID} ` + xs.map(complex).join(" ") + ` L${W} ${MID}`;
}
