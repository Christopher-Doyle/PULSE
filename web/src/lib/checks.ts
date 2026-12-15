// Service-check helpers: merging stored history with live results, and
// explaining failures in plain words.

import type { CheckPayload, HealthCheckView, ServiceTargetView } from "./types";

export type CheckState = "up" | "down" | "waiting" | "off";

/** A check result as the screen uses it, whether stored or live. */
export interface CheckPoint {
  at: number;
  success: boolean;
  status: number | null;
  latency: number | null;
  error: string;
}

export function fromStored(c: HealthCheckView): CheckPoint {
  return {
    at: Date.parse(c.observed_at),
    success: c.success,
    status: c.status_code,
    latency: c.latency_ms,
    error: c.error,
  };
}

export function fromLive(c: CheckPayload): CheckPoint {
  return {
    at: Date.parse(c.observed_at),
    success: c.success,
    status: c.status_code ?? null,
    latency: c.latency_ms ?? null,
    error: c.error ?? "",
  };
}

/** Oldest-first union of both sources without duplicates, at most `keep`. */
export function mergeChecks(stored: CheckPoint[], live: CheckPoint[], keep: number): CheckPoint[] {
  const byTime = new Map<number, CheckPoint>();
  for (const c of stored) byTime.set(c.at, c);
  for (const c of live) byTime.set(c.at, c);
  return [...byTime.values()].sort((a, b) => a.at - b.at).slice(-keep);
}

/** Failures since the newest success, counting only what is in `points`. */
export function trailingFailures(points: CheckPoint[]): number {
  let n = 0;
  for (let i = points.length - 1; i >= 0 && points[i]?.success === false; i--) n++;
  return n;
}

export function checkState(
  t: Pick<ServiceTargetView, "enabled">,
  latest: CheckPoint | undefined,
): CheckState {
  if (!t.enabled) return "off";
  if (!latest) return "waiting";
  return latest.success ? "up" : "down";
}

/** Median of the successful latencies, or null. */
export function medianLatency(points: CheckPoint[]): number | null {
  const v = points
    .filter((p) => p.success && p.latency !== null)
    .map((p) => p.latency as number)
    .sort((a, b) => a - b);
  const mid = Math.floor(v.length / 2);
  const hi = v[mid];
  if (hi === undefined) return null;
  return v.length % 2 ? hi : Math.round(((v[mid - 1] ?? hi) + hi) / 2);
}

/** One sentence on why a check failed and what to do about it. */
export function explainFailure(p: CheckPoint, deviceLabel: string): string {
  switch (p.error) {
    case "http_status":
      return `Answered with HTTP ${p.status ?? "error"}; only 2xx counts as up.`;
    case "timeout":
      return "No answer within the timeout.";
    case "refused":
      return "The connection was refused: nothing is listening on that port.";
    case "dns":
      return "The host name could not be resolved.";
    case "tls":
      return "The TLS handshake failed, for example an untrusted or expired certificate.";
    case "blocked":
      return "The address is not allowed. Loopback and private addresses need “Local network” turned on here and the allowlist line written as “local <url>”; link-local and metadata addresses are never probed.";
    case "redirect_blocked":
      return "It redirected to a URL that is not on the agent's allowlist.";
    case "not_allowlisted":
      return `Not probed: add this URL to allowlist.txt on ${deviceLabel} (pulse-agent status shows where it is).`;
    case "invalid_url":
      return "The agent could not use this URL.";
    default:
      return "The check failed.";
  }
}

/** Local problems the server would also refuse, shown before saving. */
export function targetProblems(f: {
  name: string;
  url: string;
  timeout: string;
  device_id: string;
}): Partial<Record<string, string>> {
  const p: Partial<Record<string, string>> = {};
  if (!f.device_id) p.device_id = "Choose the device whose agent runs the check.";
  if (!f.name.trim()) p.name = "Give the check a name.";
  try {
    const u = new URL(f.url.trim());
    if (u.protocol !== "http:" && u.protocol !== "https:") p.url = "Use an http or https URL.";
    else if (u.username || u.password) p.url = "Leave credentials out of the URL.";
  } catch {
    p.url = "Enter a full URL, such as http://192.168.1.20:8080/health.";
  }
  const t = Number(f.timeout);
  if (!Number.isInteger(t) || t < 100 || t > 10000) p.timeout_ms = "Between 100 and 10000 ms.";
  return p;
}
