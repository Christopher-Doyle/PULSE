import type { CSSProperties, ReactNode } from "react";
import "./arc-gauge.css";

/** The gauge sweeps 270°, starting at the lower left. */
const START = 225; // degrees clockwise from 12 o'clock
const SWEEP = 270;
const SIZE = 168;
const R = 72; // radius of the ring centre line

function polar(deg: number, r: number): [number, number] {
  const rad = ((deg - 90) * Math.PI) / 180;
  return [SIZE / 2 + r * Math.cos(rad), SIZE / 2 + r * Math.sin(rad)];
}

interface Props {
  label: string;
  /** 0–100, or null when there is no value. */
  value: number | null;
  readout: ReactNode;
  detail?: ReactNode;
  /** Alert thresholds (0–100) drawn as tick marks. */
  thresholds?: { value: number; label: string }[];
  stale?: boolean;
}

export function ArcGauge({ label, value, readout, detail, thresholds = [], stale }: Props) {
  const clamped = value === null ? 0 : Math.max(0, Math.min(100, value));
  const style = { "--gauge-deg": `${(clamped / 100) * SWEEP}deg` } as CSSProperties;
  const ticks = [0, 25, 50, 75, 100];
  return (
    <figure className={`gauge${stale ? " hatched" : ""}`} data-empty={value === null}>
      <div className="gauge-dial" style={style}>
        <div className="gauge-track" />
        <div className="gauge-fill" />
        <svg className="gauge-marks" viewBox={`0 0 ${SIZE} ${SIZE}`} aria-hidden="true">
          {ticks.map((t) => {
            const deg = START + (t / 100) * SWEEP;
            const [x1, y1] = polar(deg, R + 12);
            const [x2, y2] = polar(deg, R + 16);
            return <line key={t} className="gauge-tick" x1={x1} y1={y1} x2={x2} y2={y2} />;
          })}
          {thresholds.map((th) => {
            const deg = START + (Math.max(0, Math.min(100, th.value)) / 100) * SWEEP;
            const [x1, y1] = polar(deg, R - 11);
            const [x2, y2] = polar(deg, R + 16);
            return (
              <line key={th.label} className="gauge-threshold" x1={x1} y1={y1} x2={x2} y2={y2}>
                <title>{th.label}</title>
              </line>
            );
          })}
        </svg>
        <div className="gauge-readout">{readout}</div>
      </div>
      <figcaption>
        <span className="label">{label}</span>
        {detail && <span className="gauge-detail">{detail}</span>}
      </figcaption>
    </figure>
  );
}
