import * as Dialog from "@radix-ui/react-dialog";
import {
  IconAlertOctagon,
  IconDownload,
  IconKey,
  IconPencil,
  IconTrash,
  IconX,
} from "@tabler/icons-react";
import { useState, type FormEvent } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { useLive, useLiveStore, useNow, useSession } from "../../app/contexts";
import { ArcGauge } from "../../components/ArcGauge";
import { HistoryChart } from "../../components/HistoryChart";
import { NoSignal } from "../../components/NoSignal";
import { DeviceStatusBadge } from "../../components/StatusBadge";
import { TokenReveal } from "../../components/TokenReveal";
import { registerCommand } from "../../lib/agentCommand";
import { TypedConfirm } from "../../components/TypedConfirm";
import { api, ApiError } from "../../lib/api";
import { autoResolution, MAX_RANGE, RANGES, rangeMs } from "../../lib/chart";
import { formatAge, formatBytes, formatDateTime, formatValue } from "../../lib/format";
import { displayStatus } from "../../lib/live";
import type { DeviceView, RegistrationTokenView, Resolution } from "../../lib/types";
import { useSeries } from "../../lib/useSeries";
import { useThresholds, type Threshold } from "../../lib/useThresholds";
import "./device.css";

const RESOLUTIONS: { value: Resolution | "auto"; label: string }[] = [
  { value: "auto", label: "Auto" },
  { value: "raw", label: "Raw" },
  { value: "1m", label: "1 min" },
  { value: "1h", label: "1 hour" },
];

const CHARTS: { metric: string; title: string }[] = [
  { metric: "cpu.utilisation", title: "CPU" },
  { metric: "memory.utilisation", title: "Memory" },
  { metric: "disk.utilisation", title: "Disk" },
];

export function DevicePage() {
  const { id = "" } = useParams();
  const loaded = useLive((s) => s.loaded);
  const device = useLive((s) => s.devices[id]);

  if (!loaded) {
    return (
      <div className="page">
        <span className="label">Loading device</span>
      </div>
    );
  }
  if (!device) {
    return (
      <div className="page">
        <NoSignal word="NO DEVICE" title="This device does not exist">
          <p>
            It may have been deleted. <Link to="/">Back to the fleet</Link>
          </p>
        </NoSignal>
      </div>
    );
  }
  return <DeviceDetail key={device.id} device={device} />;
}

function DeviceDetail({ device: d }: { device: DeviceView }) {
  const now = useNow();
  const stream = useLive((s) => s.stream);
  const { session } = useSession();
  const status = displayStatus(d, stream, now);
  const stale = status === "offline" || status === "stale";
  const age = d.last_seen ? (now - Date.parse(d.last_seen)) / 1000 : null;

  const [params, setParams] = useSearchParams();
  const range = rangeMs(params.get("range"));
  const rangeKey = RANGES.find((r) => r.ms === range)?.key ?? "1h";
  const resParam = (params.get("res") ?? "auto") as Resolution | "auto";
  const resolution: Resolution =
    resParam !== "auto" && MAX_RANGE[resParam] >= range ? resParam : autoResolution(range);
  const setParam = (k: string, v: string, dflt: string) => {
    const next = new URLSearchParams(params);
    if (v === dflt) next.delete(k);
    else next.set(k, v);
    setParams(next, { replace: true });
  };

  // Charts refresh on a cadence that suits the range, aligned so every chart
  // asks for the same window.
  const refreshMs = Math.max(15_000, range / 60);
  const to = Math.floor(now / refreshMs) * refreshMs;
  const from = to - range;

  const thresholds = useThresholds(d.id);
  const latest = (m: string) => d.latest[m]?.value ?? null;
  const pct = (m: string) => {
    const f = formatValue(latest(m), "percent");
    return (
      <span className="num">
        {f.value}
        <span className="unit">{f.unit}</span>
      </span>
    );
  };
  const bytesOf = (used: string, total: string) => {
    const u = latest(used);
    const t = latest(total);
    if (u === null || t === null) return undefined;
    const fu = formatBytes(u);
    const ft = formatBytes(t);
    return (
      <span className="num">
        {fu.value}
        <span className="unit">{fu.unit}</span> of {ft.value}
        <span className="unit">{ft.unit}</span>
      </span>
    );
  };

  return (
    <div className="page device-page">
      <div className="page-header">
        <div className="device-title">
          <p className="crumb">
            <Link to="/">Fleet</Link> /
          </p>
          <div className="device-name-row">
            <h1>{d.label}</h1>
            <DeviceStatusBadge status={status} />
            {d.active_alerts > 0 && (
              <Link to={`/alerts?device=${d.id}`} className="device-alerts">
                <IconAlertOctagon size={15} stroke={1.75} aria-hidden="true" />
                <span className="num">{d.active_alerts}</span>
                {d.active_alerts === 1 ? " open alert" : " open alerts"}
              </Link>
            )}
          </div>
        </div>
        {!session?.read_only && <DeviceActions device={d} />}
      </div>

      <dl className="device-facts panel">
        <Fact label="Last seen">
          {age === null ? (
            "never"
          ) : (
            <span className={stale ? "danger" : undefined}>
              <span className="num">{formatAge(age)}</span> ago
            </span>
          )}
        </Fact>
        <Fact label="Uptime 24 h">{d.uptime_24h_pct === null ? "—" : pct2(d.uptime_24h_pct)}</Fact>
        <Fact label="Platform">
          <span className="num">{d.platform || "unknown"}</span>
        </Fact>
        <Fact label="Sample interval">
          <span className="num">
            {d.sample_interval_sec}
            <span className="unit">s</span>
          </span>
        </Fact>
        <Fact label="Agent">
          {d.agent ? (
            <span className="num">
              {d.agent.version} · {d.agent.state}
            </span>
          ) : (
            "no report yet"
          )}
        </Fact>
        <Fact label="Agent buffer">
          {d.agent ? (
            <span className={d.agent.buffer_depth > 0 ? "warning" : undefined}>
              <span className="num">{d.agent.buffer_depth}</span> queued,{" "}
              <span className="num">{d.agent.dropped_samples}</span> dropped
            </span>
          ) : (
            "—"
          )}
        </Fact>
        <Fact label="Registered">
          <span className="num">{formatDateTime(d.created_at)}</span>
        </Fact>
      </dl>

      <section className="gauges" aria-label="Current readings">
        <ArcGauge
          label="CPU"
          value={latest("cpu.utilisation")}
          readout={pct("cpu.utilisation")}
          thresholds={thresholds["cpu.utilisation"]}
          stale={stale}
        />
        <ArcGauge
          label="Memory"
          value={latest("memory.utilisation")}
          readout={pct("memory.utilisation")}
          detail={bytesOf("memory.used", "memory.total")}
          thresholds={thresholds["memory.utilisation"]}
          stale={stale}
        />
        <ArcGauge
          label="Disk"
          value={latest("disk.utilisation")}
          readout={pct("disk.utilisation")}
          detail={bytesOf("disk.used", "disk.total")}
          thresholds={thresholds["disk.utilisation"]}
          stale={stale}
        />
      </section>

      <div className="history-controls">
        <h2>History</h2>
        <div className="seg" role="group" aria-label="Time range">
          {RANGES.map((r) => (
            <button
              key={r.key}
              type="button"
              aria-pressed={r.key === rangeKey}
              onClick={() => setParam("range", r.key, "1h")}
            >
              {r.label}
            </button>
          ))}
        </div>
        <div className="seg" role="group" aria-label="Resolution">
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
                onClick={() => setParam("res", r.value, "auto")}
              >
                {r.label}
              </button>
            );
          })}
        </div>
      </div>

      <div className="charts">
        {CHARTS.map((c) => (
          <DeviceChart
            key={c.metric}
            deviceId={d.id}
            metric={c.metric}
            title={c.title}
            resolution={resolution}
            from={from}
            to={to}
            thresholds={thresholds[c.metric]}
          />
        ))}
      </div>
    </div>
  );
}

function pct2(v: number) {
  return (
    <span className="num">
      {v.toFixed(2)}
      <span className="unit">%</span>
    </span>
  );
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="fact">
      <dt className="label">{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

interface ChartProps {
  deviceId: string;
  metric: string;
  title: string;
  resolution: Resolution;
  from: number;
  to: number;
  thresholds?: Threshold[];
}

function DeviceChart({ deviceId, metric, title, resolution, from, to, thresholds }: ChartProps) {
  const { series, error, loading } = useSeries(deviceId, metric, resolution, from, to);
  return (
    <div className="chart-wrap">
      <HistoryChart
        title={title}
        series={series}
        from={from}
        to={to}
        unit="percent"
        domain={[0, 100]}
        thresholds={thresholds}
        loading={loading && !series}
        error={error}
      />
      <a
        className="btn btn-ghost chart-export"
        href={api.exportUrl(deviceId, metric, resolution, new Date(from), new Date(to))}
        download
      >
        <IconDownload size={14} aria-hidden="true" />
        CSV<span className="sr-only"> of {title} history</span>
      </a>
    </div>
  );
}

function DeviceActions({ device: d }: { device: DeviceView }) {
  const store = useLiveStore();
  const navigate = useNavigate();
  const [renaming, setRenaming] = useState(false);
  const [label, setLabel] = useState(d.label);
  const [renameError, setRenameError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [reregistering, setReregistering] = useState(false);

  const rename = async (e: FormEvent) => {
    e.preventDefault();
    setRenameError(null);
    try {
      const updated = await api.renameDevice(d.id, label.trim());
      store.updateDevice(updated);
      setRenaming(false);
    } catch (err) {
      setRenameError(
        err instanceof ApiError ? (err.fieldError("label") ?? err.message) : "Rename failed.",
      );
    }
  };

  return (
    <div className="device-actions">
      {renaming ? (
        <form className="rename" onSubmit={(e) => void rename(e)}>
          <label className="sr-only" htmlFor="rename-input">
            Device name
          </label>
          <input
            id="rename-input"
            className="input"
            value={label}
            maxLength={64}
            onChange={(e) => setLabel(e.target.value)}
            aria-invalid={renameError ? true : undefined}
            aria-describedby={renameError ? "rename-error" : undefined}
            autoFocus
          />
          <button type="submit" className="btn btn-primary">
            Save name
          </button>
          <button
            type="button"
            className="btn"
            onClick={() => {
              setRenaming(false);
              setLabel(d.label);
              setRenameError(null);
            }}
          >
            Cancel
          </button>
          {renameError && (
            <p id="rename-error" className="field-error" role="alert">
              {renameError}
            </p>
          )}
        </form>
      ) : (
        <button type="button" className="btn" onClick={() => setRenaming(true)}>
          <IconPencil size={14} aria-hidden="true" /> Rename
        </button>
      )}
      <button type="button" className="btn" onClick={() => setReregistering(true)}>
        <IconKey size={14} aria-hidden="true" /> Re-register agent
      </button>
      <ReregisterDialog device={d} open={reregistering} onOpenChange={setReregistering} />
      <button type="button" className="btn btn-danger" onClick={() => setDeleting(true)}>
        <IconTrash size={14} aria-hidden="true" /> Delete
      </button>
      <TypedConfirm
        open={deleting}
        onOpenChange={setDeleting}
        title="Delete device"
        phrase={d.label}
        action="Delete device and its history"
        onConfirm={async () => {
          await api.deleteDevice(d.id, d.label);
          store.removeDevice(d.id);
          void navigate("/", { replace: true });
        }}
      >
        <p>
          This removes <strong>{d.label}</strong>, its agent token and all of its stored samples,
          rollups and health checks. It cannot be undone. The agent on that machine will stop being
          accepted until it is registered again.
        </p>
      </TypedConfirm>
    </div>
  );
}

/**
 * Issues a registration token bound to this device, for the agent command
 * that gives the device a new credential while keeping its history. Only a
 * token bound to the device can do that.
 */
function ReregisterDialog({
  device: d,
  open,
  onOpenChange,
}: {
  device: DeviceView;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [fresh, setFresh] = useState<RegistrationTokenView | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const change = (next: boolean) => {
    if (!next) {
      setFresh(null);
      setError(null);
    }
    onOpenChange(next);
  };

  const create = async () => {
    setBusy(true);
    setError(null);
    try {
      setFresh(await api.createRegistrationToken(d.id));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "The token could not be created.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog.Root open={open} onOpenChange={change}>
      <Dialog.Portal>
        <Dialog.Overlay className="scrim" />
        <Dialog.Content className="sheet panel">
          <div className="panel-header">
            <Dialog.Title asChild>
              <h2 className="label">Re-register agent</h2>
            </Dialog.Title>
            <Dialog.Close className="btn btn-ghost btn-icon" aria-label="Close">
              <IconX size={16} aria-hidden="true" />
            </Dialog.Close>
          </div>
          <div className="panel-body confirm-body">
            <Dialog.Description asChild>
              <div className="confirm-text">
                <p>
                  Gives the agent on <strong>{d.label}</strong> a new credential and keeps the
                  device&rsquo;s history. Use it after reinstalling the agent or when its token was
                  refused. The old credential stops working as soon as the command runs.
                </p>
                <p className="muted">
                  The token works once, only for this device, and expires after 15 minutes.
                </p>
              </div>
            </Dialog.Description>
            {error && (
              <p className="field-error" role="alert">
                {error}
              </p>
            )}
            {fresh?.token ? (
              <TokenReveal
                token={fresh.token}
                command={registerCommand(fresh.token, true)}
                expiresAt={fresh.expires_at}
              />
            ) : (
              <div className="confirm-actions">
                <Dialog.Close className="btn">Cancel</Dialog.Close>
                <button
                  type="button"
                  className="btn btn-primary"
                  onClick={() => void create()}
                  disabled={busy}
                >
                  {busy ? "Creating…" : "Create token for this device"}
                </button>
              </div>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
