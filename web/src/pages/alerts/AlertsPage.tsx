import { IconCheck, IconChevronDown, IconPencil, IconPlus, IconTrash } from "@tabler/icons-react";
import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useLive, useNow, useSession } from "../../app/contexts";
import { NoSignal } from "../../components/NoSignal";
import { AlertStateBadge } from "../../components/StatusBadge";
import { TypedConfirm } from "../../components/TypedConfirm";
import { api, ApiError } from "../../lib/api";
import { formatDateTime, formatDuration, formatValue } from "../../lib/format";
import type { AlertDetail, AlertRuleView, AlertView } from "../../lib/types";
import { AlertTimeline } from "./AlertTimeline";
import { RuleEditor } from "./RuleEditor";
import "./alerts.css";

const VIEWS = [
  { key: "open", label: "Open", state: "active" },
  { key: "resolved", label: "Resolved", state: "resolved" },
  { key: "all", label: "All", state: "" },
] as const;

export function AlertsPage() {
  const { session } = useSession();
  const readOnly = session?.read_only ?? true;
  const liveAlerts = useLive((s) => s.alerts);
  const devices = useLive((s) => s.devices);
  const [params, setParams] = useSearchParams();
  const viewKey = params.get("view") ?? "open";
  const view = VIEWS.find((v) => v.key === viewKey) ?? VIEWS[0];
  const deviceId = params.get("device") ?? "";

  const [alerts, setAlerts] = useState<AlertView[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);

  // Refetch when the view changes and whenever an alert transition arrives
  // on the live stream (the open list changes identity).
  useEffect(() => {
    let cancelled = false;
    api.alerts({ state: view.state || undefined, device_id: deviceId || undefined }).then(
      (r) => {
        if (cancelled) return;
        setAlerts(r.alerts);
        setError(null);
      },
      (err: unknown) => {
        if (!cancelled)
          setError(err instanceof ApiError ? err.message : "Alerts could not be loaded.");
      },
    );
    return () => {
      cancelled = true;
    };
  }, [view.state, deviceId, liveAlerts, reload]);

  const setParam = (k: string, v: string, dflt: string) => {
    const next = new URLSearchParams(params);
    if (v === dflt) next.delete(k);
    else next.set(k, v);
    setParams(next, { replace: true });
  };

  return (
    <div className="page alerts-page">
      <div className="page-header">
        <div>
          <h1>Alerts</h1>
          <p>
            An alert fires when a rule&apos;s threshold is breached for its full duration and
            resolves only after the value stays past the clear level.
          </p>
        </div>
      </div>

      <div className="alerts-filters">
        <div className="seg" role="group" aria-label="Show">
          {VIEWS.map((v) => (
            <button
              key={v.key}
              type="button"
              aria-pressed={v.key === view.key}
              onClick={() => setParam("view", v.key, "open")}
            >
              {v.label}
            </button>
          ))}
        </div>
        {deviceId && (
          <button type="button" className="chip" onClick={() => setParam("device", "", "")}>
            Device: {devices[deviceId]?.label ?? "unknown"}
            <span aria-hidden="true">×</span>
            <span className="sr-only">, clear the device filter</span>
          </button>
        )}
      </div>

      {error && (
        <p className="field-error" role="alert">
          {error}
        </p>
      )}
      {alerts === null && !error && <span className="label">Loading alerts</span>}
      {alerts?.length === 0 && (
        <NoSignal
          word={view.key === "open" ? "ALL CLEAR" : "NONE"}
          title={view.key === "open" ? "Nothing is firing" : "No alerts here yet"}
        >
          <p>
            {view.key === "open"
              ? "Every rule is within its thresholds."
              : "Alerts appear here once a rule fires."}
          </p>
        </NoSignal>
      )}
      {alerts && alerts.length > 0 && (
        <ol className="alert-list">
          {alerts.map((a) => (
            <li key={a.id}>
              <AlertCard alert={a} readOnly={readOnly} onChanged={() => setReload((n) => n + 1)} />
            </li>
          ))}
        </ol>
      )}

      <RulesPanel readOnly={readOnly} />
    </div>
  );
}

function AlertCard({
  alert: a,
  readOnly,
  onChanged,
}: {
  alert: AlertView;
  readOnly: boolean;
  onChanged: () => void;
}) {
  const now = useNow();
  const [open, setOpen] = useState(false);
  const [detail, setDetail] = useState<AlertDetail | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const value = (v: number | null) => {
    const f = formatValue(v, a.unit);
    return (
      <span className="num">
        {f.value}
        {f.unit && <span className="unit">{f.unit}</span>}
      </span>
    );
  };
  const end = a.ended_at ? Date.parse(a.ended_at) : now;
  // Whole seconds, or millisecond timestamps leave a fraction in the display.
  const lasted = Math.floor((end - Date.parse(a.fired_at ?? a.started_at)) / 1000);

  const toggle = () => {
    const next = !open;
    setOpen(next);
    if (next) {
      api.alert(a.id).then(setDetail, () => setError("The timeline could not be loaded."));
    }
  };

  const ack = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.acknowledgeAlert(a.id);
      onChanged();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Acknowledging failed.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <article className="alert-card panel" data-state={a.state} aria-labelledby={`al-${a.id}`}>
      <header className="alert-head">
        <AlertStateBadge state={a.state} />
        <h2 id={`al-${a.id}`} className="alert-title">
          {a.rule_name}
        </h2>
        <span className="alert-device">
          on <Link to={`/devices/${a.device_id}`}>{a.device_label}</Link>
          {a.synthetic && <span className="tag-synthetic">synthetic</span>}
        </span>
      </header>
      <p className="alert-sentence num">{a.sentence}</p>
      <dl className="alert-facts">
        <div>
          <dt className="label">Fired</dt>
          <dd className="num">{a.fired_at ? formatDateTime(a.fired_at) : "—"}</dd>
        </div>
        <div>
          <dt className="label">{a.ended_at ? "Lasted" : "Firing for"}</dt>
          <dd className="num">{formatDuration(lasted)}</dd>
        </div>
        <div>
          <dt className="label">Peak</dt>
          <dd>{value(a.peak_value)}</dd>
        </div>
        <div>
          <dt className="label">Last</dt>
          <dd>{value(a.last_value)}</dd>
        </div>
        <div>
          <dt className="label">Acknowledged</dt>
          <dd>
            {a.acknowledged_at ? (
              <>
                {a.acknowledged_by} <span className="num">{formatDateTime(a.acknowledged_at)}</span>
              </>
            ) : (
              "no"
            )}
          </dd>
        </div>
      </dl>
      <div className="alert-actions">
        <button type="button" className="btn btn-ghost" aria-expanded={open} onClick={toggle}>
          <IconChevronDown size={14} aria-hidden="true" className="chev" data-open={open} />
          Timeline
        </button>
        {!readOnly && !a.acknowledged_at && (
          <button type="button" className="btn" onClick={() => void ack()} disabled={busy}>
            <IconCheck size={14} aria-hidden="true" />
            Acknowledge
          </button>
        )}
        {error && (
          <p className="field-error" role="alert">
            {error}
          </p>
        )}
      </div>
      {open &&
        (detail ? <AlertTimeline detail={detail} /> : <span className="label">Loading</span>)}
    </article>
  );
}

function RulesPanel({ readOnly }: { readOnly: boolean }) {
  const devices = useLive((s) => s.devices);
  const [rules, setRules] = useState<AlertRuleView[] | null>(null);
  const [editing, setEditing] = useState<AlertRuleView | "new" | null>(null);
  const [deleting, setDeleting] = useState<AlertRuleView | null>(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    let cancelled = false;
    api.alertRules().then(
      (r) => {
        if (!cancelled) setRules(r.rules);
      },
      () => undefined,
    );
    return () => {
      cancelled = true;
    };
  }, [reload]);

  return (
    <section className="panel" aria-labelledby="rules-title">
      <div className="panel-header">
        <h2 id="rules-title" className="label">
          Rules
        </h2>
        {!readOnly && (
          <button type="button" className="btn btn-primary" onClick={() => setEditing("new")}>
            <IconPlus size={14} aria-hidden="true" /> New rule
          </button>
        )}
      </div>
      <div className="panel-body">
        {rules?.length === 0 && <p className="muted">No rules yet.</p>}
        {rules && rules.length > 0 && (
          // Focusable so the table can be scrolled sideways from the keyboard
          // when it is wider than a narrow screen.
          <div className="table-scroll" tabIndex={0} role="region" aria-label="Alert rules">
            <table className="table">
              <caption className="sr-only">Alert rules</caption>
              <thead>
                <tr>
                  <th scope="col">Rule</th>
                  <th scope="col">Applies to</th>
                  <th scope="col">Condition</th>
                  <th scope="col">Open</th>
                  {!readOnly && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {rules.map((r) => (
                  <tr key={r.id} data-disabled={!r.enabled}>
                    <td>
                      {r.name}
                      {!r.enabled && <span className="tag-off">off</span>}
                    </td>
                    <td>
                      {r.device_id
                        ? (devices[r.device_id]?.label ?? "unknown device")
                        : "every device"}
                    </td>
                    <td className="num rule-sentence">{r.sentence}</td>
                    <td className="num">{r.open_alerts}</td>
                    {!readOnly && (
                      <td className="row-actions">
                        <button
                          type="button"
                          className="btn btn-ghost btn-icon"
                          aria-label={`Edit ${r.name}`}
                          onClick={() => setEditing(r)}
                        >
                          <IconPencil size={14} aria-hidden="true" />
                        </button>
                        <button
                          type="button"
                          className="btn btn-ghost btn-icon"
                          aria-label={`Delete ${r.name}`}
                          onClick={() => setDeleting(r)}
                        >
                          <IconTrash size={14} aria-hidden="true" />
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
      {editing && (
        <RuleEditor
          rule={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            setReload((n) => n + 1);
          }}
        />
      )}
      <TypedConfirm
        open={deleting !== null}
        onOpenChange={(o) => {
          if (!o) setDeleting(null);
        }}
        title="Delete rule"
        phrase={deleting?.name ?? ""}
        action="Delete rule and its alerts"
        onConfirm={async () => {
          if (!deleting) return;
          await api.deleteAlertRule(deleting.id);
          setReload((n) => n + 1);
        }}
      >
        <p>
          This deletes the rule and every alert it has raised, including their timelines. It cannot
          be undone. To stop it alerting but keep the history, edit the rule and turn it off
          instead.
        </p>
      </TypedConfirm>
    </section>
  );
}
