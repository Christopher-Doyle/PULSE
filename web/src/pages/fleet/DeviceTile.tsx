import { IconAlertOctagon } from "@tabler/icons-react";
import { Link } from "react-router";
import { Sparkline } from "../../components/Sparkline";
import { DeviceStatusBadge } from "../../components/StatusBadge";
import { formatAge, formatValue } from "../../lib/format";
import type { SparkPoint } from "../../lib/live";
import type { DeviceView, DisplayStatus } from "../../lib/types";

const TILE_METRICS: [string, string][] = [
  ["cpu.utilisation", "CPU"],
  ["memory.utilisation", "RAM"],
  ["disk.utilisation", "Disk"],
];

interface Props {
  device: DeviceView;
  status: DisplayStatus;
  spark: Record<string, SparkPoint[]> | undefined;
  now: number;
}

export function DeviceTile({ device: d, status, spark, now }: Props) {
  const dim = status === "offline" || status === "stale";
  const age = d.last_seen ? (now - Date.parse(d.last_seen)) / 1000 : null;
  const headingId = `tile-${d.id}`;
  // Sparklines are 10 s buckets; join points closer than the liveness window.
  const maxGapMs = Math.max(d.liveness_window_sec, 25) * 1000;

  return (
    <article
      className={`tile panel${dim ? " hatched" : ""}`}
      data-status={status}
      aria-labelledby={headingId}
    >
      <header className="tile-head">
        <h2 id={headingId} className="tile-title">
          <Link to={`/devices/${d.id}`}>{d.label}</Link>
        </h2>
        <DeviceStatusBadge status={status} size="sm" />
      </header>
      <div className="tile-meta">
        <span className="num">{d.platform || "unknown"}</span>
        <span className={dim ? "tile-age tile-age-alarm" : "tile-age"}>
          {age === null ? (
            "never seen"
          ) : (
            <>
              last seen <span className="num">{formatAge(age)}</span> ago
            </>
          )}
        </span>
        {d.active_alerts > 0 && (
          <Link to={`/alerts?device=${d.id}`} className="tile-alerts">
            <IconAlertOctagon size={13} stroke={1.75} aria-hidden="true" />
            <span className="num">{d.active_alerts}</span> active
          </Link>
        )}
      </div>
      <dl className="tile-metrics">
        {TILE_METRICS.map(([metric, name]) => {
          const latest = d.latest[metric];
          const f = formatValue(latest?.value, "percent");
          return (
            <div key={metric} className="tile-metric">
              <dt className="label">{name}</dt>
              <dd>
                <Sparkline
                  points={spark?.[metric] ?? []}
                  now={now}
                  maxGapMs={maxGapMs}
                  label={`${name} over the last 10 minutes`}
                />
                <span className="num tile-value">
                  {f.value}
                  <span className="unit">{f.unit}</span>
                </span>
              </dd>
            </div>
          );
        })}
      </dl>
    </article>
  );
}
