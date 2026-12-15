import { IconPencil, IconPlus, IconTrash } from "@tabler/icons-react";
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useLive, useSession } from "../../app/contexts";
import { NoSignal } from "../../components/NoSignal";
import { CheckStateBadge } from "../../components/StatusBadge";
import { TypedConfirm } from "../../components/TypedConfirm";
import { api, ApiError } from "../../lib/api";
import {
  checkState,
  explainFailure,
  fromLive,
  fromStored,
  medianLatency,
  mergeChecks,
  trailingFailures,
  type CheckPoint,
  type CheckState,
} from "../../lib/checks";
import { formatDateTimeSec } from "../../lib/format";
import type { CheckPayload, ServiceTargetView } from "../../lib/types";
import { CheckStrip } from "./CheckStrip";
import { TargetEditor } from "./TargetEditor";
import "./checks.css";

/** Results drawn per target: 30 minutes at the agent's 30 s period. */
const SLOTS = 60;
const NO_LIVE: CheckPayload[] = [];
const RANK: Record<CheckState, number> = { down: 0, waiting: 1, up: 2, off: 3 };

export function ChecksPage() {
  const { session } = useSession();
  const readOnly = session?.read_only ?? true;
  const [targets, setTargets] = useState<ServiceTargetView[] | null>(null);
  const [history, setHistory] = useState<Record<string, CheckPoint[]>>({});
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);
  const [editing, setEditing] = useState<ServiceTargetView | "new" | null>(null);
  const [deleting, setDeleting] = useState<ServiceTargetView | null>(null);
  const live = useLive((s) => s.checks);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const r = await api.serviceTargets();
        const lists = await Promise.all(r.targets.map((t) => api.checks(t.id, SLOTS)));
        if (cancelled) return;
        const h: Record<string, CheckPoint[]> = {};
        r.targets.forEach((t, i) => (h[t.id] = (lists[i]?.checks ?? []).map(fromStored)));
        setTargets(r.targets);
        setHistory(h);
        setError(null);
      } catch (err) {
        if (!cancelled)
          setError(err instanceof ApiError ? err.message : "Service checks could not be loaded.");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [reload]);

  const rows = useMemo(() => {
    if (!targets) return [];
    return targets
      .map((t) => {
        const points = mergeChecks(
          history[t.id] ?? [],
          (live[t.id] ?? NO_LIVE).map(fromLive),
          SLOTS,
        );
        const latest = points.at(-1);
        return { t, points, latest, state: checkState(t, latest) };
      })
      .sort((a, b) => RANK[a.state] - RANK[b.state] || a.t.name.localeCompare(b.t.name));
  }, [targets, history, live]);

  const counts = rows.reduce<Record<CheckState, number>>(
    (c, r) => ({ ...c, [r.state]: c[r.state] + 1 }),
    { up: 0, down: 0, waiting: 0, off: 0 },
  );

  return (
    <div className="page checks-page">
      <div className="page-header">
        <div>
          <h1>Service checks</h1>
          <p>
            Each agent sends a GET request to its targets every 30 seconds. An agent probes a URL
            only if it is also listed in that agent&apos;s allowlist file.
          </p>
        </div>
        {!readOnly && (
          <button type="button" className="btn btn-primary" onClick={() => setEditing("new")}>
            <IconPlus size={14} aria-hidden="true" /> Add check
          </button>
        )}
      </div>

      {error && (
        <p className="field-error" role="alert">
          {error}
        </p>
      )}
      {targets === null && !error && <span className="label">Loading service checks</span>}
      {targets?.length === 0 && (
        <NoSignal word="NO CHECKS" title="Nothing is being probed">
          <p>
            {readOnly
              ? "No service checks are configured."
              : "Add a check to have an agent watch an HTTP health endpoint, such as a NAS web interface or a local Git server."}
          </p>
        </NoSignal>
      )}

      {rows.length > 0 && (
        <>
          <p className="checks-summary" aria-live="polite">
            <span data-state={counts.down > 0 ? "down" : undefined}>{counts.down} down</span>
            <span data-state="up">{counts.up} up</span>
            {counts.waiting > 0 && <span>{counts.waiting} without a result yet</span>}
            {counts.off > 0 && <span>{counts.off} off</span>}
          </p>
          <ol className="check-list">
            {rows.map(({ t, points, latest, state }) => (
              <li key={t.id}>
                <TargetCard
                  t={t}
                  points={points}
                  latest={latest}
                  state={state}
                  readOnly={readOnly}
                  onEdit={() => setEditing(t)}
                  onDelete={() => setDeleting(t)}
                />
              </li>
            ))}
          </ol>
        </>
      )}

      {editing && (
        <TargetEditor
          target={editing === "new" ? null : editing}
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
        title="Delete check"
        phrase={deleting?.name ?? ""}
        action="Delete check and its history"
        onConfirm={async () => {
          if (!deleting) return;
          await api.deleteServiceTarget(deleting.id);
          setReload((n) => n + 1);
        }}
      >
        <p>
          This deletes the check and every result it has recorded. It cannot be undone. To pause it
          but keep the history, edit the check and turn it off instead.
        </p>
      </TypedConfirm>
    </div>
  );
}

function TargetCard({
  t,
  points,
  latest,
  state,
  readOnly,
  onEdit,
  onDelete,
}: {
  t: ServiceTargetView;
  points: CheckPoint[];
  latest: CheckPoint | undefined;
  state: CheckState;
  readOnly: boolean;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const failing = trailingFailures(points);
  const passed = points.filter((p) => p.success).length;
  const median = medianLatency(points);
  const rate = t.success_rate_1h;
  const stripLabel =
    points.length === 0
      ? "No results yet"
      : `Last ${points.length} results: ${passed} passed, ${points.length - passed} failed` +
        (median !== null ? `, median latency ${median} ms` : "");
  return (
    <article className="check-card panel" data-state={state} aria-labelledby={`ck-${t.id}`}>
      <header className="check-head">
        <CheckStateBadge state={state} />
        <h2 id={`ck-${t.id}`} className="check-title">
          {t.name}
        </h2>
        <span className="check-device">
          from <Link to={`/devices/${t.device_id}`}>{t.device_label}</Link>
          {t.synthetic && <span className="tag-synthetic">synthetic</span>}
          {t.allow_local && <span className="tag-off">local network</span>}
        </span>
        {!readOnly && (
          <span className="check-actions">
            <button
              type="button"
              className="btn btn-ghost btn-icon"
              aria-label={`Edit ${t.name}`}
              onClick={onEdit}
            >
              <IconPencil size={14} aria-hidden="true" />
            </button>
            <button
              type="button"
              className="btn btn-ghost btn-icon"
              aria-label={`Delete ${t.name}`}
              onClick={onDelete}
            >
              <IconTrash size={14} aria-hidden="true" />
            </button>
          </span>
        )}
      </header>
      <p className="check-url num">{t.url}</p>
      <div className="check-body">
        <CheckStrip points={points} slots={SLOTS} label={stripLabel} />
        <dl className="check-facts">
          <div>
            <dt className="label">Latest</dt>
            <dd className="num">
              {latest
                ? latest.success
                  ? `${latest.status ?? ""} in ${latest.latency ?? "?"} ms`
                  : (latest.error || "failed").replace("_", " ")
                : "—"}
            </dd>
          </div>
          <div>
            <dt className="label">Last hour</dt>
            <dd className="num">
              {rate === null ? "—" : `${(rate * 100).toFixed(rate === 1 ? 0 : 1)} %`}
            </dd>
          </div>
          <div>
            <dt className="label">Median</dt>
            <dd className="num">{median === null ? "—" : `${median} ms`}</dd>
          </div>
          <div>
            <dt className="label">Checked</dt>
            <dd className="num">{latest ? formatDateTimeSec(latest.at) : "—"}</dd>
          </div>
        </dl>
      </div>
      {state === "down" && latest && (
        <p className="check-why" role="note">
          {failing > 1 && <strong className="num">{failing} failures in a row. </strong>}
          {explainFailure(latest, t.device_label)}
        </p>
      )}
    </article>
  );
}
