import { useEffect, useState } from "react";
import { api } from "./api";
import type { AlertRuleView } from "./types";

export interface Threshold {
  value: number;
  label: string;
}

/**
 * The enabled alert rules that apply to a device (its own and fleet-wide),
 * as thresholds per metric for gauges and charts. Empty until loaded or if
 * the rules cannot be read; thresholds are context, never required.
 */
export function useThresholds(deviceId: string): Record<string, Threshold[]> {
  const [rules, setRules] = useState<AlertRuleView[]>([]);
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
  }, [deviceId]);
  const out: Record<string, Threshold[]> = {};
  for (const r of rules) {
    if (!r.enabled || (r.device_id !== null && r.device_id !== deviceId)) continue;
    (out[r.metric] ??= []).push({ value: r.threshold, label: `${r.name}: ${r.op} ${r.threshold}` });
  }
  return out;
}
