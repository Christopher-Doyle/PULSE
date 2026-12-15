// Mirrors of the server's JSON views (internal/api). Timestamps are RFC 3339
// strings in UTC.

export type DeviceStatus = "starting" | "healthy" | "degraded" | "offline";
/** What the dashboard shows: the server status, or "stale" when the stream
 * has stopped and the snapshot can no longer be trusted as current. */
export type DisplayStatus = DeviceStatus | "stale";

export type SessionKind = "setup_required" | "signed_out" | "owner" | "demo";

export interface SessionState {
  state: SessionKind;
  username?: string;
  csrf_token?: string;
  read_only: boolean;
  demo: boolean;
}

export interface LatestValue {
  value: number;
  unit: string;
  observed_at: string;
}

export interface AgentView {
  version: string;
  state: string;
  buffer_depth: number;
  dropped_samples: number;
  send_errors: number;
  started_at: string | null;
  updated_at: string;
}

export interface DeviceView {
  id: string;
  label: string;
  platform: string;
  status: DeviceStatus;
  last_seen: string | null;
  heartbeat_age_sec: number | null;
  liveness_window_sec: number;
  sample_interval_sec: number;
  synthetic: boolean;
  uptime_24h_pct: number | null;
  active_alerts: number;
  created_at: string;
  agent: AgentView | null;
  latest: Record<string, LatestValue>;
}

export interface Overview {
  devices: DeviceView[];
  active_alerts: AlertView[];
  stream_cursor: string;
  /** device -> metric -> [unix ms, value] for the last 10 minutes. */
  sparklines?: Record<string, Record<string, [number, number][]>>;
  synthetic: boolean;
  generated_at: string;
}

export type Resolution = "raw" | "1m" | "1h";

export interface SeriesPoint {
  t: string;
  avg: number;
  min: number;
  max: number;
  count: number;
}

export interface Interval {
  from: string;
  to: string;
}

export interface Annotation extends Interval {
  kind: string;
}

export interface Series {
  device_id: string;
  metric: string;
  unit: string;
  resolution: Resolution;
  from: string;
  to: string;
  bucket_sec: number;
  synthetic: boolean;
  points: SeriesPoint[];
  gaps: Interval[];
  annotations: Annotation[];
}

export interface MetricDefinition {
  name: string;
  unit: string;
  type: string;
  description: string;
  min?: number | null;
  max?: number | null;
}

export interface RegistrationTokenView {
  id: string;
  token?: string;
  created_at: string;
  expires_at: string;
  used_at: string | null;
  device_id: string | null;
  /** Set on a token that can only re-register this device. */
  for_device_id: string | null;
}

export interface StorageView {
  database_bytes: number;
  raw_samples: number;
  rollups: number;
  health_checks: number;
  projected_bytes: number;
  /** Bytes per unit of each retention setting; the projection is linear. */
  projection: { per_raw_hour: number; per_minute_day: number; per_hour_day: number };
  quota_exceeded: boolean;
}

export interface SettingsView {
  retention_raw_hours: number;
  retention_minute_days: number;
  retention_hour_days: number;
  disk_quota_mb: number;
  default_sample_interval_sec: number;
  read_only: boolean;
  storage: StorageView;
}

export type AlertState = "pending" | "firing" | "recovering" | "resolved";

/** An alert. Metric, thresholds and sentence are the rule as it was when
 * the alert fired. */
export interface AlertView {
  id: string;
  rule_id: string;
  rule_name: string;
  device_id: string;
  device_label: string;
  metric: string;
  unit: string;
  op: string;
  threshold: number;
  clear_threshold: number;
  sentence: string;
  state: AlertState;
  started_at: string;
  fired_at: string | null;
  ended_at: string | null;
  last_observed_at: string;
  last_value: number | null;
  peak_value: number | null;
  acknowledged_at: string | null;
  acknowledged_by: string | null;
  synthetic: boolean;
}

export interface AlertEventView {
  from?: AlertState;
  to: AlertState;
  at: string;
  value: number | null;
}

export interface AlertDetail extends AlertView {
  events: AlertEventView[];
}

export type AlertOp = ">" | ">=" | "<" | "<=";

export interface AlertRuleInput {
  name: string;
  device_id: string | null;
  metric: string;
  op: AlertOp;
  threshold: number;
  duration_sec: number;
  clear_threshold: number;
  clear_duration_sec: number;
  cooldown_sec: number;
  enabled: boolean;
  version: number;
}

export interface AlertRuleView extends Omit<AlertRuleInput, "version"> {
  id: string;
  unit: string;
  version: number;
  sentence: string;
  open_alerts: number;
  created_at: string;
  updated_at: string;
}

export interface FieldError {
  field: string;
  message: string;
}

export interface ErrorBody {
  code: string;
  message: string;
  fields?: FieldError[];
  correlation_id?: string;
  retry_after_sec?: number;
}

/** A live event from GET /api/v1/live. */
export interface LiveEvent<P = unknown> {
  id: string;
  type: string;
  occurred_at: string;
  resource_id: string;
  payload: P;
}

export interface SamplesPayload {
  device_id: string;
  synthetic: boolean;
  samples: { metric: string; t: string; v: number }[];
}

export interface CheckPayload {
  device_id: string;
  target_id: string;
  observed_at: string;
  success: boolean;
  status_code?: number;
  latency_ms?: number;
  error?: string;
  synthetic: boolean;
}

export interface HealthCheckView {
  id: string;
  target_id: string;
  observed_at: string;
  success: boolean;
  status_code: number | null;
  latency_ms: number | null;
  error: string;
}

export interface ServiceTargetView {
  id: string;
  device_id: string;
  device_label: string;
  name: string;
  url: string;
  enabled: boolean;
  timeout_ms: number;
  allow_local: boolean;
  synthetic: boolean;
  consecutive_failures: number;
  success_rate_1h: number | null;
  checks_1h: number;
  latest: HealthCheckView | null;
  updated_at: string;
}

export interface ServiceTargetInput {
  device_id: string;
  name: string;
  url: string;
  enabled: boolean;
  timeout_ms: number;
  allow_local: boolean;
}

export interface StatusPayload {
  device_id: string;
  from?: string;
  to: DeviceStatus;
  synthetic: boolean;
}
