import { formatDateTimeSec, formatValue } from "../../lib/format";
import type { AlertDetail, AlertState } from "../../lib/types";

const SEQUENCE: AlertState[] = ["pending", "firing", "recovering", "resolved"];

/**
 * The alert's state history as a horizontal track. Every recorded step is
 * shown (an alert can return from recovering to firing); steps not reached
 * yet are drawn as hollow placeholders.
 */
export function AlertTimeline({ detail }: { detail: AlertDetail }) {
  const last = detail.events.at(-1)?.to;
  const lastIdx = last ? SEQUENCE.indexOf(last) : -1;
  const upcoming = last === "resolved" ? [] : SEQUENCE.slice(lastIdx + 1);
  return (
    <ol className="timeline" aria-label="State timeline">
      {detail.events.map((e, i) => {
        const v = e.value === null ? null : formatValue(e.value, detail.unit);
        return (
          <li key={i} className="tl-step" data-state={e.to}>
            <span className="tl-dot" aria-hidden="true" />
            <span className="tl-state label">{e.to}</span>
            <time className="num tl-time" dateTime={e.at}>
              {formatDateTimeSec(e.at)}
            </time>
            <span className="num tl-value">
              {v ? (
                <>
                  {v.value}
                  {v.unit && <span className="unit">{v.unit}</span>}
                </>
              ) : (
                <span className="muted" title="Not known: the breach began before a server restart">
                  value not recorded
                </span>
              )}
            </span>
          </li>
        );
      })}
      {upcoming.map((s) => (
        <li key={s} className="tl-step tl-upcoming" data-state={s}>
          <span className="tl-dot" aria-hidden="true" />
          <span className="tl-state label">{s}</span>
          <span className="tl-time muted">not yet</span>
        </li>
      ))}
    </ol>
  );
}
