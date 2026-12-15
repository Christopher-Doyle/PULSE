// Dot-matrix empty states, drawn procedurally: a 5×7 matrix font and a
// flatline trace. No illustrations are downloaded.

import type { ReactNode } from "react";
import { matrixDots } from "../lib/matrix";
import "./no-signal.css";

const PITCH = 6; // px between dot centres
const R = 2;

interface Props {
  /** Short dot-matrix word(s), e.g. "NO SIGNAL". */
  word: string;
  title: string;
  children?: ReactNode;
  action?: ReactNode;
}

export function NoSignal({ word, title, children, action }: Props) {
  const { dots, cols } = matrixDots(word);
  const w = cols * PITCH;
  const traceY = 7 * PITCH + 18;
  const h = traceY + 8;
  const trace: [number, number][] = [];
  for (let x = 0; x <= w; x += PITCH / 2) trace.push([x, traceY]);
  return (
    <div className="no-signal" role="status">
      <svg
        className="no-signal-art"
        viewBox={`${-R} ${-R} ${w + 2 * R} ${h}`}
        width={Math.min(w + 2 * R, 480)}
        aria-hidden="true"
      >
        {dots.map(([x, y]) => (
          <circle key={`${x}-${y}`} cx={x * PITCH} cy={y * PITCH} r={R} />
        ))}
        {trace.map(([x, y]) => (
          <circle key={`t${x}`} className="flat" cx={x} cy={y} r={1.2} />
        ))}
      </svg>
      <h2>{title}</h2>
      {children && <div className="no-signal-text">{children}</div>}
      {action && <div className="no-signal-action">{action}</div>}
    </div>
  );
}
