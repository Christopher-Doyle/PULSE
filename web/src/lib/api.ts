// Same-origin JSON client. Cookies carry the session; every unsafe request
// carries the CSRF token from the session state. There is no third-party
// network access anywhere in the dashboard.

import type {
  AlertDetail,
  AlertRuleInput,
  AlertRuleView,
  AlertView,
  DeviceView,
  ErrorBody,
  HealthCheckView,
  MetricDefinition,
  Overview,
  RegistrationTokenView,
  Resolution,
  Series,
  ServiceTargetInput,
  ServiceTargetView,
  SessionState,
  SettingsView,
} from "./types";

export class ApiError extends Error {
  readonly status: number;
  readonly body: ErrorBody;

  constructor(status: number, body: ErrorBody) {
    // A server-side failure is only useful to report with its reference,
    // which finds the matching line in the server log.
    super(
      status >= 500 && body.correlation_id
        ? `${body.message} (reference ${body.correlation_id})`
        : body.message,
    );
    this.name = "ApiError";
    this.status = status;
    this.body = body;
  }

  fieldError(field: string): string | undefined {
    return this.body.fields?.find((f) => f.field === field)?.message;
  }
}

let csrfToken = "";

/** Remember the CSRF token from the latest session state. */
export function setCsrfToken(token: string | undefined): void {
  csrfToken = token ?? "";
}

const unsafe = new Set(["POST", "PUT", "PATCH", "DELETE"]);

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (unsafe.has(method) && csrfToken) headers["X-CSRF-Token"] = csrfToken;
  const res = await fetch(path, {
    method,
    headers,
    credentials: "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = undefined;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = undefined;
    }
  }
  if (!res.ok) {
    const err = (data as { error?: ErrorBody } | undefined)?.error;
    throw new ApiError(
      res.status,
      err ?? { code: "http_" + res.status, message: `The server answered ${res.status}.` },
    );
  }
  return data as T;
}

function qs(params: Record<string, string>): string {
  return new URLSearchParams(params).toString();
}

export const api = {
  session: () => request<SessionState>("GET", "/api/v1/auth/session"),
  setup: (username: string, password: string, setupCode: string) =>
    request<SessionState>("POST", "/api/v1/auth/setup", {
      username,
      password,
      setup_code: setupCode,
    }),
  login: (username: string, password: string) =>
    request<SessionState>("POST", "/api/v1/auth/login", { username, password }),
  logout: () => request<undefined>("POST", "/api/v1/auth/logout"),

  overview: () => request<Overview>("GET", "/api/v1/overview"),
  device: (id: string) => request<DeviceView>("GET", `/api/v1/devices/${encodeURIComponent(id)}`),
  renameDevice: (id: string, label: string) =>
    request<DeviceView>("PATCH", `/api/v1/devices/${encodeURIComponent(id)}`, { label }),
  deleteDevice: (id: string, confirmLabel: string) =>
    request<undefined>("DELETE", `/api/v1/devices/${encodeURIComponent(id)}`, {
      confirm_label: confirmLabel,
    }),

  definitions: () =>
    request<{ definitions: MetricDefinition[] }>("GET", "/api/v1/metric-definitions"),
  series: (deviceId: string, metric: string, resolution: Resolution, from: Date, to: Date) =>
    request<Series>(
      "GET",
      "/api/v1/metrics/query?" +
        qs({
          device_id: deviceId,
          metric,
          resolution,
          from: from.toISOString(),
          to: to.toISOString(),
        }),
    ),
  exportUrl: (deviceId: string, metric: string, resolution: Resolution, from: Date, to: Date) =>
    "/api/v1/metrics/export?" +
    qs({
      device_id: deviceId,
      metric,
      resolution,
      from: from.toISOString(),
      to: to.toISOString(),
    }),

  settings: () => request<SettingsView>("GET", "/api/v1/settings"),
  updateSettings: (patch: Partial<Omit<SettingsView, "read_only" | "storage">>) =>
    request<SettingsView>("PUT", "/api/v1/settings", patch),
  purge: () => request<Record<string, number>>("POST", "/api/v1/data/purge", { confirm: "PURGE" }),

  alerts: (params: { state?: string; device_id?: string; limit?: number } = {}) => {
    const q: Record<string, string> = {};
    if (params.state) q.state = params.state;
    if (params.device_id) q.device_id = params.device_id;
    if (params.limit) q.limit = String(params.limit);
    const s = qs(q);
    return request<{ alerts: AlertView[] }>("GET", "/api/v1/alerts" + (s ? "?" + s : ""));
  },
  alert: (id: string) => request<AlertDetail>("GET", `/api/v1/alerts/${encodeURIComponent(id)}`),
  acknowledgeAlert: (id: string) =>
    request<AlertView>("POST", `/api/v1/alerts/${encodeURIComponent(id)}/ack`),
  alertRules: () => request<{ rules: AlertRuleView[] }>("GET", "/api/v1/alert-rules"),
  putAlertRule: (id: string, rule: AlertRuleInput) =>
    request<AlertRuleView>("PUT", `/api/v1/alert-rules/${encodeURIComponent(id)}`, rule),
  deleteAlertRule: (id: string) =>
    request<undefined>("DELETE", `/api/v1/alert-rules/${encodeURIComponent(id)}`),

  serviceTargets: () => request<{ targets: ServiceTargetView[] }>("GET", "/api/v1/service-targets"),
  putServiceTarget: (id: string, t: ServiceTargetInput) =>
    request<ServiceTargetView>("PUT", `/api/v1/service-targets/${encodeURIComponent(id)}`, t),
  deleteServiceTarget: (id: string) =>
    request<undefined>("DELETE", `/api/v1/service-targets/${encodeURIComponent(id)}`),
  checks: (id: string, limit = 60) =>
    request<{ checks: HealthCheckView[] }>(
      "GET",
      `/api/v1/service-targets/${encodeURIComponent(id)}/checks?limit=${limit}`,
    ),

  registrationTokens: () =>
    request<{ tokens: RegistrationTokenView[] }>("GET", "/api/v1/registration-tokens"),
  createRegistrationToken: (deviceId?: string) =>
    request<RegistrationTokenView>(
      "POST",
      "/api/v1/registration-tokens",
      deviceId ? { device_id: deviceId } : undefined,
    ),
};
