import * as Dialog from "@radix-ui/react-dialog";
import { IconX } from "@tabler/icons-react";
import { useState, type FormEvent } from "react";
import { useLive } from "../../app/contexts";
import { api, ApiError } from "../../lib/api";
import { targetProblems } from "../../lib/checks";
import type { ServiceTargetView } from "../../lib/types";

interface Props {
  target: ServiceTargetView | null;
  onClose: () => void;
  onSaved: () => void;
}

export function TargetEditor({ target, onClose, onSaved }: Props) {
  const order = useLive((s) => s.order);
  const devices = useLive((s) => s.devices);
  const [form, setForm] = useState({
    device_id: target?.device_id ?? "",
    name: target?.name ?? "",
    url: target?.url ?? "",
    timeout: String(target?.timeout_ms ?? 3000),
    allow_local: target?.allow_local ?? false,
    enabled: target?.enabled ?? true,
  });
  const [touched, setTouched] = useState(false);
  const [serverErrors, setServerErrors] = useState<Partial<Record<string, string>>>({});
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const local = targetProblems(form);
  const errors = { ...(touched ? local : {}), ...serverErrors };
  const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => {
    setForm({ ...form, [k]: v });
    setServerErrors({});
  };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (Object.keys(local).length > 0) {
      setStatus("Fix the highlighted fields.");
      return;
    }
    setBusy(true);
    setStatus(null);
    try {
      await api.putServiceTarget(target?.id ?? crypto.randomUUID(), {
        device_id: form.device_id,
        name: form.name.trim(),
        url: form.url.trim(),
        timeout_ms: Number(form.timeout),
        allow_local: form.allow_local,
        enabled: form.enabled,
      });
      onSaved();
    } catch (err) {
      if (err instanceof ApiError) {
        const fe: Partial<Record<string, string>> = {};
        for (const f of err.body.fields ?? []) fe[f.field] = f.message;
        if (err.status === 409) fe.url = err.message;
        setServerErrors(fe);
        setStatus(Object.keys(fe).length ? "Fix the highlighted fields." : err.message);
      } else {
        setStatus("The check could not be saved.");
      }
    } finally {
      setBusy(false);
    }
  };

  const error = (k: string) =>
    errors[k] && (
      <span id={`te-${k}`} className="field-error">
        {errors[k]}
      </span>
    );
  const described = (k: string) => (errors[k] ? `te-${k}` : undefined);

  return (
    <Dialog.Root open onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="scrim" />
        <Dialog.Content className="sheet panel target-editor">
          <div className="panel-header">
            <Dialog.Title asChild>
              <h2 className="label">{target ? "Edit check" : "New check"}</h2>
            </Dialog.Title>
            <Dialog.Close className="btn btn-ghost btn-icon" aria-label="Close">
              <IconX size={16} aria-hidden="true" />
            </Dialog.Close>
          </div>
          <form className="panel-body form-stack" onSubmit={(e) => void save(e)} noValidate>
            <Dialog.Description className="sr-only">
              Choose the device whose agent probes the URL. The agent only probes URLs that are also
              listed in its allowlist file.
            </Dialog.Description>
            <div className="field">
              <label htmlFor="te-name">Name</label>
              <input
                id="te-name"
                className="input"
                value={form.name}
                maxLength={64}
                onChange={(e) => set("name", e.target.value)}
                aria-invalid={errors.name ? true : undefined}
                aria-describedby={described("name")}
                autoFocus
              />
              {error("name")}
            </div>
            <div className="field">
              <label htmlFor="te-device">Probed from</label>
              <select
                id="te-device"
                className="input"
                value={form.device_id}
                disabled={target !== null}
                onChange={(e) => set("device_id", e.target.value)}
                aria-invalid={errors.device_id ? true : undefined}
                aria-describedby={described("device_id")}
              >
                <option value="">Choose a device</option>
                {order.map((id) => (
                  <option key={id} value={id}>
                    {devices[id]?.label ?? id}
                  </option>
                ))}
              </select>
              {error("device_id")}
            </div>
            <div className="field">
              <label htmlFor="te-url">URL</label>
              <input
                id="te-url"
                className="input num"
                value={form.url}
                maxLength={512}
                inputMode="url"
                spellCheck={false}
                placeholder="http://192.168.1.20:8080/health"
                onChange={(e) => set("url", e.target.value)}
                aria-invalid={errors.url ? true : undefined}
                aria-describedby={described("url") ?? "te-url-hint"}
              />
              {error("url") || (
                <span id="te-url-hint" className="hint">
                  A GET request every 30 seconds; any 2xx answer counts as up. No cookies or
                  credentials are sent.
                </span>
              )}
            </div>
            <div className="form-row">
              <div className="field">
                <label htmlFor="te-timeout">
                  Timeout <span className="sr-only">(milliseconds)</span>
                </label>
                <span className="input-unit">
                  <input
                    id="te-timeout"
                    className="input num"
                    inputMode="numeric"
                    value={form.timeout}
                    onChange={(e) => set("timeout", e.target.value)}
                    aria-invalid={errors.timeout_ms ? true : undefined}
                    aria-describedby={described("timeout_ms")}
                  />
                  <span className="unit" aria-hidden="true">
                    ms
                  </span>
                </span>
                {error("timeout_ms")}
              </div>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={form.allow_local}
                onChange={(e) => set("allow_local", e.target.checked)}
                aria-describedby="te-local-hint"
              />
              Local network
            </label>
            <span id="te-local-hint" className="hint">
              Allows loopback and private addresses such as 127.0.0.1 or 192.168.x.x, if the
              agent&rsquo;s allowlist also lists the URL as <code>local &lt;url&gt;</code>.
              Link-local and cloud metadata addresses are never probed.
            </span>
            <label className="check">
              <input
                type="checkbox"
                checked={form.enabled}
                onChange={(e) => set("enabled", e.target.checked)}
              />
              Enabled
            </label>
            {status && (
              <p className="field-error" role="alert">
                {status}
              </p>
            )}
            <div className="confirm-actions">
              <Dialog.Close className="btn">Cancel</Dialog.Close>
              <button type="submit" className="btn btn-primary" disabled={busy}>
                {busy ? "Saving…" : target ? "Save check" : "Add check"}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
