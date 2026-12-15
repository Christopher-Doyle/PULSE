import { Link, useSearchParams } from "react-router";
import { useLive, useNow, useSession } from "../../app/contexts";
import { NoSignal } from "../../components/NoSignal";
import { displayStatus } from "../../lib/live";
import type { DisplayStatus } from "../../lib/types";
import { DeviceTile } from "./DeviceTile";
import "./fleet.css";

const FILTERS: { value: DisplayStatus | "all"; label: string }[] = [
  { value: "all", label: "All" },
  { value: "healthy", label: "Healthy" },
  { value: "degraded", label: "Degraded" },
  { value: "offline", label: "Offline" },
  { value: "starting", label: "Starting" },
];

export function FleetPage() {
  const now = useNow();
  const loaded = useLive((s) => s.loaded);
  const error = useLive((s) => s.error);
  const devices = useLive((s) => s.devices);
  const order = useLive((s) => s.order);
  const spark = useLive((s) => s.spark);
  const stream = useLive((s) => s.stream);
  const synthetic = useLive((s) => s.synthetic);
  const { session } = useSession();
  const [params, setParams] = useSearchParams();
  const filter = (params.get("status") ?? "all") as DisplayStatus | "all";

  if (!loaded) {
    return error ? (
      <div className="page">
        <NoSignal word="NO SIGNAL" title="The fleet could not be loaded">
          <p>{error}</p>
        </NoSignal>
      </div>
    ) : (
      <div className="page">
        <span className="label">Loading fleet</span>
      </div>
    );
  }

  const rows = order.flatMap((id) => {
    const d = devices[id];
    return d ? [{ d, status: displayStatus(d, stream, now) }] : [];
  });
  const counts = new Map<string, number>();
  for (const r of rows) counts.set(r.status, (counts.get(r.status) ?? 0) + 1);
  const shown = filter === "all" ? rows : rows.filter((r) => r.status === filter);

  if (rows.length === 0) {
    return (
      <div className="page">
        <NoSignal
          word="NO DEVICES"
          title="No devices are reporting yet"
          action={
            session?.read_only ? undefined : (
              <Link className="btn btn-primary" to="/settings#agents">
                Register a device
              </Link>
            )
          }
        >
          <p>
            Install the PULSE agent on a machine and register it with a one-time token from
            Settings. Its first samples appear here within a few seconds.
          </p>
        </NoSignal>
      </div>
    );
  }

  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>Fleet</h1>
          <p>
            <span className="num">{rows.length}</span> devices
            {synthetic && ", all of them synthetic demo devices"}
          </p>
        </div>
        <div className="chips" role="group" aria-label="Filter by status">
          {FILTERS.filter(
            (f) => f.value === "all" || counts.has(f.value) || f.value === filter,
          ).map((f) => (
            <button
              key={f.value}
              type="button"
              className="chip"
              aria-pressed={filter === f.value}
              onClick={() =>
                setParams(f.value === "all" ? {} : { status: f.value }, { replace: true })
              }
            >
              {f.label}
              <span className="num">
                {f.value === "all" ? rows.length : (counts.get(f.value) ?? 0)}
              </span>
            </button>
          ))}
        </div>
      </div>
      {stream === "stale" && (
        <p className="stale-banner" role="alert">
          The live stream has stopped. Values below are the last ones received and may be out of
          date.
        </p>
      )}
      {shown.length === 0 ? (
        <p className="muted">No devices match this filter.</p>
      ) : (
        <div className="fleet-grid">
          {shown.map(({ d, status }) => (
            <DeviceTile key={d.id} device={d} status={status} spark={spark[d.id]} now={now} />
          ))}
        </div>
      )}
    </div>
  );
}
