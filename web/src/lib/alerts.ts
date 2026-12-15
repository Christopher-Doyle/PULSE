import type { AlertOp } from "./types";

// Mirrors internal/alerts.Sentence so the rule editor can preview the
// sentence the server will store. A test pins both to the same wording.

function dur(sec: number): string {
  if (sec === 0) return "0 s";
  if (sec % 3600 === 0) return `${sec / 3600} h`;
  if (sec % 60 === 0) return `${sec / 60} m`;
  return `${sec} s`;
}

function num(v: number, unit: string): string {
  // Go's %g: shortest representation.
  const s = String(v);
  return unit === "percent" ? `${s} %` : s;
}

export function upward(op: AlertOp): boolean {
  return op === ">" || op === ">=";
}

export interface SentenceInput {
  metric: string;
  op: AlertOp;
  threshold: number;
  duration_sec: number;
  clear_threshold: number;
  clear_duration_sec: number;
  cooldown_sec: number;
}

export function ruleSentence(r: SentenceInput, unit: string): string {
  const clearOp = upward(r.op) ? "<" : ">";
  return (
    `${r.metric} ${r.op} ${num(r.threshold, unit)} for ${dur(r.duration_sec)}, ` +
    `clears ${clearOp} ${num(r.clear_threshold, unit)} for ${dur(r.clear_duration_sec)}, ` +
    `cooldown ${dur(r.cooldown_sec)}`
  );
}

/** Client-side checks that mirror the server's, for inline feedback. */
export function ruleProblems(r: SentenceInput & { name: string }, unit: string) {
  const out: Partial<Record<string, string>> = {};
  if (!r.name.trim() || r.name.trim().length > 64)
    out.name = "Give the rule a name of up to 64 characters.";
  if (upward(r.op) && r.clear_threshold > r.threshold)
    out.clear_threshold = `Must be at or below the threshold for ${r.op}.`;
  if (!upward(r.op) && r.clear_threshold < r.threshold)
    out.clear_threshold = `Must be at or above the threshold for ${r.op}.`;
  if (unit === "percent") {
    if (r.threshold < 0 || r.threshold > 100) out.threshold = "Must be between 0 and 100.";
    if (r.clear_threshold < 0 || r.clear_threshold > 100)
      out.clear_threshold = "Must be between 0 and 100.";
  }
  for (const k of ["duration_sec", "clear_duration_sec", "cooldown_sec"] as const) {
    if (!Number.isInteger(r[k]) || r[k] < 0 || r[k] > 86400) out[k] = "Must be 0 to 86400 seconds.";
  }
  return out;
}
