import { IconKey, IconMoon, IconSun } from "@tabler/icons-react";
import { useEffect, useState, type FormEvent } from "react";
import { useLive, useNow, useSession } from "../../app/contexts";
import { setTheme, useTheme } from "../../app/theme";
import { CopyButton } from "../../components/CopyButton";
import { TypedConfirm } from "../../components/TypedConfirm";
import { api, ApiError } from "../../lib/api";
import { formatBytes, formatDateTime, formatDuration } from "../../lib/format";
import type { RegistrationTokenView, SettingsView } from "../../lib/types";
import "./settings.css";

export function SettingsPage() {
  const { session } = useSession();
  const readOnly = session?.read_only ?? true;
  const [settings, setSettings] = useState<SettingsView | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    api.settings().then(
      (s) => {
        if (!cancelled) setSettings(s);
      },
      (err: unknown) => {
        if (!cancelled)
          setError(err instanceof ApiError ? err.message : "Settings could not be loaded.");
      },
    );
    return () => {
      cancelled = true;
    };
  }, []);

  return (
    <div className="page settings-page">
      <div className="page-header">
        <div>
          <h1>Settings</h1>
          {readOnly && <p>This is a read-only demo session, so changes are disabled.</p>}
        </div>
      </div>
      <Registration readOnly={readOnly} />
      {error && (
        <p className="field-error" role="alert">
          {error}
        </p>
      )}
      {settings && (
        <Retention
          key={JSON.stringify(settings)}
          settings={settings}
          readOnly={readOnly}
          onSaved={setSettings}
        />
      )}
      <Appearance />
      {settings && !readOnly && (
        <Purge
          onPurged={() => {
            api.settings().then(setSettings, () => undefined);
          }}
        />
      )}
    </div>
  );
}

function Registration({ readOnly }: { readOnly: boolean }) {
  const now = useNow();
  const devices = useLive((s) => s.devices);
  const [tokens, setTokens] = useState<RegistrationTokenView[]>([]);
  const [fresh, setFresh] = useState<RegistrationTokenView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (readOnly) return;
    let cancelled = false;
    api.registrationTokens().then(
      (r) => {
        if (!cancelled) setTokens(r.tokens);
      },
      () => undefined,
    );
    return () => {
      cancelled = true;
    };
  }, [readOnly]);

  const create = async () => {
    setBusy(true);
    setError(null);
    try {
      const t = await api.createRegistrationToken();
      setFresh(t);
      setTokens((prev) => [{ ...t, token: undefined }, ...prev]);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "The token could not be created.");
    } finally {
      setBusy(false);
    }
  };

  const command = fresh?.token
    ? `pulse-agent register --server ${window.location.origin} --token ${fresh.token}`
    : "";

  return (
    <section className="panel" id="agents" aria-labelledby="agents-title">
      <div className="panel-header">
        <h2 id="agents-title" className="label">
          Register a device
        </h2>
      </div>
      <div className="panel-body settings-section">
        <p className="lede">
          Each device runs the PULSE agent, which needs a one-time registration token. A token works
          once and expires after 15 minutes; the agent then receives its own credential.
        </p>
        {readOnly ? (
          <p className="muted">Registration is turned off in the demo.</p>
        ) : (
          <div>
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => void create()}
              disabled={busy}
            >
              <IconKey size={14} aria-hidden="true" />
              {busy ? "Creating…" : "Create registration token"}
            </button>
          </div>
        )}
        {error && (
          <p className="field-error" role="alert">
            {error}
          </p>
        )}
        {fresh?.token && (
          <div className="token-reveal" role="status">
            <p>
              <strong>Copy this command now.</strong> The token is shown only once and cannot be
              retrieved later.
            </p>
            <pre className="num token-command">{command}</pre>
            <div className="token-actions">
              <CopyButton text={command} label="Copy command" />
              <CopyButton text={fresh.token} label="Copy token only" />
              <button type="button" className="btn btn-ghost" onClick={() => setFresh(null)}>
                Done
              </button>
            </div>
            <p className="muted">
              Expires <span className="num">{formatDateTime(fresh.expires_at)}</span>.
            </p>
          </div>
        )}
        {tokens.length > 0 && (
          <table className="table">
            <caption className="sr-only">Registration tokens</caption>
            <thead>
              <tr>
                <th scope="col">Created</th>
                <th scope="col">State</th>
                <th scope="col">Device</th>
              </tr>
            </thead>
            <tbody>
              {tokens.slice(0, 10).map((t) => {
                const expired = !t.used_at && Date.parse(t.expires_at) <= now;
                const left = (Date.parse(t.expires_at) - now) / 1000;
                return (
                  <tr key={t.id}>
                    <td className="num">{formatDateTime(t.created_at)}</td>
                    <td>
                      {t.used_at ? (
                        <span className="tok tok-used">used</span>
                      ) : expired ? (
                        <span className="tok tok-expired">expired</span>
                      ) : (
                        <span className="tok tok-open">
                          unused, <span className="num">{formatDuration(left)}</span> left
                        </span>
                      )}
                    </td>
                    <td>{t.device_id ? (devices[t.device_id]?.label ?? "deleted device") : "—"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>
    </section>
  );
}

type RetentionForm = {
  retention_raw_hours: string;
  retention_minute_days: string;
  retention_hour_days: string;
  disk_quota_mb: string;
  default_sample_interval_sec: string;
};

const FIELDS: { key: keyof RetentionForm; label: string; unit: string; hint: string }[] = [
  {
    key: "retention_raw_hours",
    label: "Raw samples",
    unit: "hours",
    hint: "Every sample as reported, 1–168 h.",
  },
  {
    key: "retention_minute_days",
    label: "Minute rollups",
    unit: "days",
    hint: "Per-minute min, max and mean; also health checks. 1–90 d.",
  },
  {
    key: "retention_hour_days",
    label: "Hour rollups",
    unit: "days",
    hint: "Per-hour min, max and mean, 1–3650 d.",
  },
  {
    key: "disk_quota_mb",
    label: "Disk quota",
    unit: "MiB",
    hint: "New samples are refused above this size until usage falls below 95 %.",
  },
  {
    key: "default_sample_interval_sec",
    label: "Default sample interval",
    unit: "seconds",
    hint: "For newly registered agents, 1–60 s.",
  },
];

function Retention({
  settings: s,
  readOnly,
  onSaved,
}: {
  settings: SettingsView;
  readOnly: boolean;
  onSaved: (s: SettingsView) => void;
}) {
  const [form, setForm] = useState<RetentionForm>({
    retention_raw_hours: String(s.retention_raw_hours),
    retention_minute_days: String(s.retention_minute_days),
    retention_hour_days: String(s.retention_hour_days),
    disk_quota_mb: String(s.disk_quota_mb),
    default_sample_interval_sec: String(s.default_sample_interval_sec),
  });
  const [errors, setErrors] = useState<Partial<Record<keyof RetentionForm, string>>>({});
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const num = (k: keyof RetentionForm) => Number.parseInt(form[k], 10) || 0;
  const p = s.storage.projection;
  const projected =
    p.per_raw_hour * num("retention_raw_hours") +
    p.per_minute_day * num("retention_minute_days") +
    p.per_hour_day * num("retention_hour_days");
  const quota = num("disk_quota_mb") * 1024 * 1024;
  const used = s.storage.database_bytes;
  const dirty = FIELDS.some((f) => form[f.key] !== String(s[f.key]));

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErrors({});
    setStatus(null);
    try {
      const next = await api.updateSettings({
        retention_raw_hours: num("retention_raw_hours"),
        retention_minute_days: num("retention_minute_days"),
        retention_hour_days: num("retention_hour_days"),
        disk_quota_mb: num("disk_quota_mb"),
        default_sample_interval_sec: num("default_sample_interval_sec"),
      });
      onSaved(next);
    } catch (err) {
      if (err instanceof ApiError) {
        const fe: Partial<Record<keyof RetentionForm, string>> = {};
        for (const f of FIELDS) {
          const m = err.fieldError(f.key);
          if (m) fe[f.key] = m;
        }
        setErrors(fe);
        setStatus(Object.keys(fe).length ? "Fix the highlighted fields." : err.message);
      } else {
        setStatus("Settings could not be saved.");
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="panel" aria-labelledby="retention-title">
      <div className="panel-header">
        <h2 id="retention-title" className="label">
          Retention and storage
        </h2>
      </div>
      <div className="panel-body settings-section">
        <StorageBar
          used={used}
          projected={projected}
          quota={quota}
          exceeded={s.storage.quota_exceeded}
        />
        <dl className="storage-counts">
          <Count label="Database" value={formatBytes(used)} />
          <Count
            label="Raw samples"
            value={{ value: s.storage.raw_samples.toLocaleString("en-GB"), unit: "" }}
          />
          <Count
            label="Rollup rows"
            value={{ value: s.storage.rollups.toLocaleString("en-GB"), unit: "" }}
          />
          <Count
            label="Health checks"
            value={{ value: s.storage.health_checks.toLocaleString("en-GB"), unit: "" }}
          />
        </dl>
        <form className="retention-form" onSubmit={(e) => void save(e)} noValidate>
          <fieldset disabled={readOnly || busy}>
            <legend className="sr-only">Retention settings</legend>
            {FIELDS.map((f) => (
              <label key={f.key} className="field">
                <span>{f.label}</span>
                <span className="input-unit">
                  <input
                    className="input num"
                    inputMode="numeric"
                    value={form[f.key]}
                    onChange={(e) => setForm({ ...form, [f.key]: e.target.value })}
                    aria-invalid={errors[f.key] ? true : undefined}
                    aria-describedby={`${f.key}-hint`}
                  />
                  <span className="unit">{f.unit}</span>
                </span>
                <span id={`${f.key}-hint`} className={errors[f.key] ? "field-error" : "hint"}>
                  {errors[f.key] ?? f.hint}
                </span>
              </label>
            ))}
          </fieldset>
          {!readOnly && (
            <div className="form-actions">
              <button type="submit" className="btn btn-primary" disabled={!dirty || busy}>
                {busy ? "Saving…" : "Save retention"}
              </button>
              {status && (
                <p className="field-error" role="alert">
                  {status}
                </p>
              )}
            </div>
          )}
        </form>
      </div>
    </section>
  );
}

function Count({ label, value }: { label: string; value: { value: string; unit: string } }) {
  return (
    <div>
      <dt className="label">{label}</dt>
      <dd className="num">
        {value.value}
        {value.unit && <span className="unit">{value.unit}</span>}
      </dd>
    </div>
  );
}

/** Current size and the steady-state projection against the quota. */
function StorageBar({
  used,
  projected,
  quota,
  exceeded,
}: {
  used: number;
  projected: number;
  quota: number;
  exceeded: boolean;
}) {
  const scale = Math.max(quota, projected, used, 1);
  const pct = (v: number) => `${Math.min(100, (v / scale) * 100).toFixed(2)}%`;
  const over = projected > quota;
  const fp = formatBytes(projected);
  const fq = formatBytes(quota);
  return (
    <div className="storage">
      <p className="storage-summary">
        Projected steady-state size{" "}
        <strong className="num">
          {fp.value}
          <span className="unit">{fp.unit}</span>
        </strong>{" "}
        of a{" "}
        <span className="num">
          {fq.value}
          <span className="unit">{fq.unit}</span>
        </span>{" "}
        quota.{" "}
        {over ? (
          <span className="danger">
            Above the quota: new samples would be refused before every tier fills. Shorten retention
            or raise the quota.
          </span>
        ) : (
          <span className="muted">
            An estimate for the current devices once every tier has filled.
          </span>
        )}
      </p>
      <div
        className="storage-track"
        role="img"
        aria-label={`Used ${formatBytes(used).value} ${formatBytes(used).unit}, projected ${fp.value} ${fp.unit}, quota ${fq.value} ${fq.unit}`}
      >
        <div className="storage-projected" data-over={over} style={{ width: pct(projected) }} />
        <div className="storage-used" style={{ width: pct(used) }} />
        <div className="storage-quota" style={{ left: pct(quota) }} />
      </div>
      <div className="storage-legend">
        <span>
          <span className="legend-swatch storage-swatch-used" aria-hidden="true" /> in use now
        </span>
        <span>
          <span className="legend-swatch storage-swatch-projected" aria-hidden="true" /> projected
        </span>
        <span>
          <span className="legend-swatch storage-swatch-quota" aria-hidden="true" /> quota
        </span>
        {exceeded && <span className="danger">Quota reached: new samples are being refused.</span>}
      </div>
    </div>
  );
}

function Appearance() {
  const theme = useTheme();
  return (
    <section className="panel" aria-labelledby="appearance-title">
      <div className="panel-header">
        <h2 id="appearance-title" className="label">
          Appearance
        </h2>
      </div>
      <div className="panel-body settings-section">
        <div className="seg" role="radiogroup" aria-label="Theme">
          {(
            [
              ["dark", "Dark", IconMoon],
              ["light", "Light", IconSun],
            ] as const
          ).map(([value, label, Icon]) => (
            <button
              key={value}
              type="button"
              role="radio"
              aria-checked={theme === value}
              aria-pressed={theme === value}
              onClick={() => setTheme(value)}
            >
              <Icon size={13} aria-hidden="true" /> {label}
            </button>
          ))}
        </div>
        <p className="muted">Saved in this browser only.</p>
      </div>
    </section>
  );
}

function Purge({ onPurged }: { onPurged: () => void }) {
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<string | null>(null);
  return (
    <section className="panel danger-zone" aria-labelledby="purge-title">
      <div className="panel-header">
        <h2 id="purge-title" className="label">
          Delete stored data
        </h2>
      </div>
      <div className="panel-body settings-section">
        <p>
          Removes every stored sample, rollup and health check for all devices. Devices, tokens,
          alert rules and settings are kept.
        </p>
        <div>
          <button type="button" className="btn btn-danger" onClick={() => setOpen(true)}>
            Delete all metric data
          </button>
        </div>
        {result && <p role="status">{result}</p>}
        <TypedConfirm
          open={open}
          onOpenChange={setOpen}
          title="Delete all metric data"
          phrase="PURGE"
          action="Delete all metric data"
          onConfirm={async () => {
            const r = await api.purge();
            const total = Object.values(r).reduce((a, b) => a + b, 0);
            setResult(`Deleted ${total.toLocaleString("en-GB")} rows.`);
            onPurged();
          }}
        >
          <p>
            Every sample, rollup and health check is deleted from the database. Charts will be empty
            until agents report again. This cannot be undone.
          </p>
        </TypedConfirm>
      </div>
    </section>
  );
}
