import { IconDownload } from "@tabler/icons-react";
import { useEffect, useState } from "react";
import { useSearchParams } from "react-router";
import { useLive, useNow } from "../../app/contexts";
import { HistoryChart } from "../../components/HistoryChart";
import { NoSignal } from "../../components/NoSignal";
import { api } from "../../lib/api";
import { autoResolution, MAX_RANGE, RANGES, rangeMs, seriesStats } from "../../lib/chart";
import { formatValue, type Formatted } from "../../lib/format";
import type { MetricDefinition, Resolution } from "../../lib/types";
import { useSeries } from "../../lib/useSeries";
import "./explorer.css";

const RESOLUTIONS: { value: Resolution | "auto"; label: string }[] = [
  { value: "auto", label: "Auto" },
  { value: "raw", label: "Raw" },
  { value: "1m", label: "1 min" },
  { value: "1h", label: "1 hour" },
];

const DEFAULT_METRIC = "cpu.utilisation";

export function ExplorerPage() {
  const now = useNow();
  const order = useLive((s) => s.order);
  const devices = useLive((s) => s.devices);
  const loaded = useLive((s) => s.loaded);
  const [defs, setDefs] = useState<MetricDefinition[]>([]);
  const [params, setParams] = useSearchParams();

  useEffect(() => {
    let cancelled = false;
    api.definitions().then(
      (r) => {
        if (!cancelled) setDefs(r.definitions);
      },
      () => undefined,
    );
    return () => {
      cancelled = true;
    };
  }, []);

  const deviceId = params.get("device") ?? order[0] ?? "";
  const metric = params.get("metric") ?? DEFAULT_METRIC;
  const def = defs.find((d) => d.name === metric);
  const unit = def?.unit ?? (metric.endsWith(".utilisation") ? "percent" : "");
  const range = rangeMs(params.get("range"));
  const rangeKey = RANGES.find((r) => r.ms === range)?.key ?? "1h";
  const resParam = (params.get("res") ?? "auto") as Resolution | "auto";
  const resolution: Resolution =
    resParam !== "auto" && MAX_RANGE[resParam] >= range ? resParam : autoResolution(range);

  const set = (k: string, v: string, dflt?: string) => {
    const next = new URLSearchParams(params);
    if (v === dflt) next.delete(k);
    else next.set(k, v);
    setParams(next, { replace: true });
  };

  // Align the window so the chart, stats and export agree.
  const refreshMs = Math.max(15_000, range / 60);
  const to = Math.floor(now / refreshMs) * refreshMs;
  const from = to - range;

  if (loaded && order.length === 0) {
    return (
      <div className="page">
        <NoSignal word="NO DATA" title="There is nothing to explore yet">
          <p>Register a device in Settings; its history appears here once it reports.</p>
        </NoSignal>
      </div>
    );
  }

  return (
    <div className="page explorer">
      <div className="page-header">
        <div>
          <h1>Explorer</h1>
          <p>Any stored metric for one device, with its raw or rolled-up history.</p>
        </div>
      </div>
      <form className="explorer-query panel" onSubmit={(e) => e.preventDefault()}>
        <label className="field">
          <span className="label">Device</span>
          <select
            className="input"
            value={deviceId}
            onChange={(e) => set("device", e.target.value)}
          >
            {order.map((id) => (
              <option key={id} value={id}>
                {devices[id]?.label ?? id}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span className="label">Metric</span>
          <select
            className="input num"
            value={metric}
            onChange={(e) => set("metric", e.target.value, DEFAULT_METRIC)}
          >
            {(defs.length ? defs : [{ name: metric } as MetricDefinition]).map((d) => (
              <option key={d.name} value={d.name}>
                {d.name}
              </option>
            ))}
          </select>
        </label>
        <div className="field">
          <span className="label" id="range-label">
            Range
          </span>
          <div className="seg" role="group" aria-labelledby="range-label">
            {RANGES.map((r) => (
              <button
                key={r.key}
                type="button"
                aria-pressed={r.key === rangeKey}
                onClick={() => set("range", r.key, "1h")}
              >
                {r.label}
              </button>
            ))}
          </div>
        </div>
        <div className="field">
          <span className="label" id="res-label">
            Resolution
          </span>
          <div className="seg" role="group" aria-labelledby="res-label">
            {RESOLUTIONS.map((r) => {
              const allowed = r.value === "auto" || MAX_RANGE[r.value] >= range;
              return (
                <button
                  key={r.value}
                  type="button"
                  aria-pressed={
                    r.value === "auto" ? resParam === "auto" : resParam === r.value && allowed
                  }
                  disabled={!allowed}
                  title={allowed ? undefined : "Not available for this range"}
                  onClick={() => set("res", r.value, "auto")}
                >
                  {r.label}
                </button>
              );
            })}
          </div>
        </div>
      </form>
      {def?.description && <p className="metric-desc muted">{def.description}</p>}
      {deviceId && (
        <ExplorerResult
          deviceId={deviceId}
          metric={metric}
          unit={unit}
          resolution={resolution}
          from={from}
          to={to}
          title={`${metric} on ${devices[deviceId]?.label ?? "device"}`}
        />
      )}
    </div>
  );
}

interface ResultProps {
  deviceId: string;
  metric: string;
  unit: string;
  resolution: Resolution;
  from: number;
  to: number;
  title: string;
}

function ExplorerResult({ deviceId, metric, unit, resolution, from, to, title }: ResultProps) {
  const { series, error, loading } = useSeries(deviceId, metric, resolution, from, to);
  const stats = series ? seriesStats(series) : null;
  const f = (v: number | null): Formatted => formatValue(v, unit);
  return (
    <>
      <HistoryChart
        title={title}
        series={series}
        from={from}
        to={to}
        unit={unit}
        domain={unit === "percent" ? [0, 100] : undefined}
        loading={loading && !series}
        error={error}
      />
      <div className="explorer-foot">
        {stats && (
          <dl className="explorer-stats" aria-label="Statistics for this range">
            <Stat label="Min" v={f(stats.min)} />
            <Stat label="Mean" v={f(stats.mean)} />
            <Stat label="Max" v={f(stats.max)} />
            <Stat label="Samples" v={{ value: stats.samples.toLocaleString("en-GB"), unit: "" }} />
            <Stat
              label="Coverage"
              v={{ value: (stats.coverage * 100).toFixed(1), unit: "%" }}
              warn={stats.coverage < 0.99}
            />
          </dl>
        )}
        <a
          className="btn"
          href={api.exportUrl(deviceId, metric, resolution, new Date(from), new Date(to))}
          download
        >
          <IconDownload size={14} aria-hidden="true" />
          Export CSV
        </a>
      </div>
    </>
  );
}

function Stat({ label, v, warn }: { label: string; v: Formatted; warn?: boolean }) {
  return (
    <div>
      <dt className="label">{label}</dt>
      <dd className={warn ? "num warning" : "num"}>
        {v.value}
        {v.unit && <span className="unit">{v.unit}</span>}
      </dd>
    </div>
  );
}
