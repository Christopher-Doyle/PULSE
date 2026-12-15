import * as Dialog from "@radix-ui/react-dialog";
import { IconX } from "@tabler/icons-react";
import { useEffect, useState, type FormEvent } from "react";
import { useLive } from "../../app/contexts";
import { ruleProblems, ruleSentence } from "../../lib/alerts";
import { api, ApiError } from "../../lib/api";
import type { AlertOp, AlertRuleView, MetricDefinition } from "../../lib/types";

interface Props {
  rule: AlertRuleView | null;
  onClose: () => void;
  onSaved: () => void;
}

interface Form {
  name: string;
  device_id: string;
  metric: string;
  op: AlertOp;
  threshold: string;
  duration_sec: string;
  clear_threshold: string;
  clear_duration_sec: string;
  cooldown_sec: string;
  enabled: boolean;
}

const OPS: AlertOp[] = [">", ">=", "<", "<="];

function initial(r: AlertRuleView | null): Form {
  return {
    name: r?.name ?? "",
    device_id: r?.device_id ?? "",
    metric: r?.metric ?? "cpu.utilisation",
    op: r?.op ?? ">",
    threshold: String(r?.threshold ?? 90),
    duration_sec: String(r?.duration_sec ?? 60),
    clear_threshold: String(r?.clear_threshold ?? 80),
    clear_duration_sec: String(r?.clear_duration_sec ?? 30),
    cooldown_sec: String(r?.cooldown_sec ?? 300),
    enabled: r?.enabled ?? true,
  };
}

/** Creates or edits a rule, previewing the sentence the server will store. */
export function RuleEditor({ rule, onClose, onSaved }: Props) {
  const order = useLive((s) => s.order);
  const devices = useLive((s) => s.devices);
  const [defs, setDefs] = useState<MetricDefinition[]>([]);
  const [form, setForm] = useState<Form>(() => initial(rule));
  const [serverErrors, setServerErrors] = useState<Partial<Record<string, string>>>({});
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [touched, setTouched] = useState(false);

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

  const unit = defs.find((d) => d.name === form.metric)?.unit ?? "percent";
  const n = (v: string) => Number(v);
  const values = {
    name: form.name,
    metric: form.metric,
    op: form.op,
    threshold: n(form.threshold),
    duration_sec: n(form.duration_sec),
    clear_threshold: n(form.clear_threshold),
    clear_duration_sec: n(form.clear_duration_sec),
    cooldown_sec: n(form.cooldown_sec),
  };
  const local = ruleProblems(values, unit);
  const errors = { ...(touched ? local : {}), ...serverErrors };
  const set = <K extends keyof Form>(k: K, v: Form[K]) => {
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
      await api.putAlertRule(rule?.id ?? crypto.randomUUID(), {
        ...values,
        name: form.name.trim(),
        device_id: form.device_id || null,
        enabled: form.enabled,
        version: rule?.version ?? 0,
      });
      onSaved();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setStatus(
          "Someone changed this rule meanwhile. Close and reopen it to edit the latest version.",
        );
      } else if (err instanceof ApiError) {
        const fe: Partial<Record<string, string>> = {};
        for (const f of err.body.fields ?? []) fe[f.field] = f.message;
        setServerErrors(fe);
        setStatus(Object.keys(fe).length ? "Fix the highlighted fields." : err.message);
      } else {
        setStatus("The rule could not be saved.");
      }
    } finally {
      setBusy(false);
    }
  };

  const field = (
    k: "threshold" | "duration_sec" | "clear_threshold" | "clear_duration_sec" | "cooldown_sec",
    label: string,
    suffix: string,
    spoken: string,
  ) => (
    <div className="field">
      <label htmlFor={`re-in-${k}`}>
        {label} <span className="sr-only">({spoken})</span>
      </label>
      <span className="input-unit">
        <input
          id={`re-in-${k}`}
          className="input num"
          inputMode="decimal"
          value={form[k]}
          onChange={(e) => set(k, e.target.value)}
          aria-invalid={errors[k] ? true : undefined}
          aria-describedby={errors[k] ? `re-${k}` : undefined}
        />
        <span className="unit" aria-hidden="true">
          {suffix}
        </span>
      </span>
      {errors[k] && (
        <span id={`re-${k}`} className="field-error">
          {errors[k]}
        </span>
      )}
    </div>
  );
  const valueUnit = unit === "percent" ? "%" : unit;
  const valueSpoken = unit === "percent" ? "percent" : unit;

  return (
    <Dialog.Root open onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="scrim" />
        <Dialog.Content className="sheet panel rule-editor">
          <div className="panel-header">
            <Dialog.Title asChild>
              <h2 className="label">{rule ? "Edit rule" : "New rule"}</h2>
            </Dialog.Title>
            <Dialog.Close className="btn btn-ghost btn-icon" aria-label="Close">
              <IconX size={16} aria-hidden="true" />
            </Dialog.Close>
          </div>
          <form className="panel-body form-stack" onSubmit={(e) => void save(e)} noValidate>
            <Dialog.Description className="sr-only">
              Set the threshold, how long it must be breached, and the hysteresis level it must pass
              back over to resolve.
            </Dialog.Description>
            <div className="field">
              <label htmlFor="re-in-name">Name</label>
              <input
                id="re-in-name"
                className="input"
                value={form.name}
                maxLength={64}
                onChange={(e) => set("name", e.target.value)}
                aria-invalid={errors.name ? true : undefined}
                aria-describedby={errors.name ? "re-name" : undefined}
                autoFocus
              />
              {errors.name && (
                <span id="re-name" className="field-error">
                  {errors.name}
                </span>
              )}
            </div>
            <div className="form-row">
              <label className="field">
                <span>Device</span>
                <select
                  className="input"
                  value={form.device_id}
                  onChange={(e) => set("device_id", e.target.value)}
                >
                  <option value="">Every device</option>
                  {order.map((id) => (
                    <option key={id} value={id}>
                      {devices[id]?.label ?? id}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                <span>Metric</span>
                <select
                  className="input num"
                  value={form.metric}
                  onChange={(e) => set("metric", e.target.value)}
                >
                  {(defs.length ? defs.map((d) => d.name) : [form.metric]).map((m) => (
                    <option key={m} value={m}>
                      {m}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                <span>Fires when</span>
                <select
                  className="input num"
                  value={form.op}
                  onChange={(e) => set("op", e.target.value as AlertOp)}
                >
                  {OPS.map((o) => (
                    <option key={o} value={o}>
                      {o}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <div className="form-row">
              {field("threshold", "Threshold", valueUnit, valueSpoken)}
              {field("duration_sec", "Breach held for", "s", "seconds")}
            </div>
            <div className="form-row">
              {field("clear_threshold", "Clears past", valueUnit, valueSpoken)}
              {field("clear_duration_sec", "Clear held for", "s", "seconds")}
              {field("cooldown_sec", "Cooldown", "s", "seconds")}
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={form.enabled}
                onChange={(e) => set("enabled", e.target.checked)}
              />
              Enabled
            </label>
            <p className="rule-preview">
              <span className="label">Reads as</span>
              <span className="num">{ruleSentence(values, unit)}</span>
            </p>
            {status && (
              <p className="field-error" role="alert">
                {status}
              </p>
            )}
            <div className="confirm-actions">
              <Dialog.Close className="btn">Cancel</Dialog.Close>
              <button type="submit" className="btn btn-primary" disabled={busy}>
                {busy ? "Saving…" : rule ? "Save rule" : "Create rule"}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
