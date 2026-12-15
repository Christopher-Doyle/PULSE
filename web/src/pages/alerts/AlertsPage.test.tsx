import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { LiveContext, SessionContext } from "../../app/contexts";
import { LiveStore } from "../../lib/live";
import type { AlertRuleView, AlertView, SessionState } from "../../lib/types";
import { AlertsPage } from "./AlertsPage";

const firing: AlertView = {
  id: "a1",
  rule_id: "r1",
  rule_name: "Hot CPU",
  device_id: "d1",
  device_label: "build-box",
  metric: "cpu.utilisation",
  unit: "percent",
  op: ">",
  threshold: 90,
  clear_threshold: 75,
  sentence: "cpu.utilisation > 90 % for 1 m, clears < 75 % for 30 s, cooldown 5 m",
  state: "firing",
  started_at: "2026-12-22T12:00:00Z",
  fired_at: "2026-12-22T12:01:00Z",
  ended_at: null,
  last_observed_at: "2026-12-22T12:02:00Z",
  last_value: 96,
  peak_value: 98.5,
  acknowledged_at: null,
  acknowledged_by: null,
  synthetic: false,
};

const rule: AlertRuleView = {
  id: "r1",
  name: "Hot CPU",
  device_id: null,
  metric: "cpu.utilisation",
  unit: "percent",
  op: ">",
  threshold: 90,
  duration_sec: 60,
  clear_threshold: 75,
  clear_duration_sec: 30,
  cooldown_sec: 300,
  enabled: true,
  version: 3,
  sentence: firing.sentence,
  open_alerts: 1,
  created_at: "2026-12-20T00:00:00Z",
  updated_at: "2026-12-21T00:00:00Z",
};

function respond(body: unknown, status = 200) {
  return Promise.resolve(
    new Response(body === undefined ? null : JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

type Handler = (method: string, path: string, body: unknown) => Promise<Response> | undefined;

function setup(session: Partial<SessionState>, handler: Handler = () => undefined) {
  const calls: { method: string; path: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      const body: unknown = init?.body ? JSON.parse(init.body as string) : undefined;
      calls.push({ method, path: input, body });
      const custom = handler(method, input, body);
      if (custom) return custom;
      if (input.startsWith("/api/v1/alerts?")) return respond({ alerts: [firing] });
      if (input === "/api/v1/alert-rules") return respond({ rules: [rule] });
      if (input === "/api/v1/metric-definitions")
        return respond({
          definitions: [
            { name: "cpu.utilisation", unit: "percent", description: "", min: 0, max: 100 },
            { name: "memory.used", unit: "bytes", description: "", min: 0, max: null },
          ],
        });
      return respond({ error: { code: "not_found", message: "not found" } }, 404);
    }),
  );
  const value = {
    session: {
      state: "owner",
      read_only: false,
      demo: false,
      username: "ops",
      ...session,
    } as SessionState,
    error: null,
    setSession: () => undefined,
    refresh: () => Promise.resolve(),
    logout: () => Promise.resolve(),
  };
  render(
    <MemoryRouter initialEntries={["/alerts"]}>
      <SessionContext.Provider value={value}>
        <LiveContext.Provider value={new LiveStore()}>
          <AlertsPage />
        </LiveContext.Provider>
      </SessionContext.Provider>
    </MemoryRouter>,
  );
  return calls;
}

afterEach(() => vi.unstubAllGlobals());

test("lists open alerts with their rule sentence and acknowledges one", async () => {
  const user = userEvent.setup();
  const calls = setup({}, (method, path) =>
    method === "POST" && path === "/api/v1/alerts/a1/ack"
      ? respond({ ...firing, acknowledged_at: "2026-12-22T12:03:00Z", acknowledged_by: "ops" })
      : undefined,
  );
  const card = (await screen.findByRole("heading", { name: "Hot CPU" })).closest("article")!;
  expect(within(card as HTMLElement).getByText(firing.sentence)).toBeTruthy();
  expect(calls.some((c) => c.path === "/api/v1/alerts?state=active")).toBe(true);
  await user.click(within(card as HTMLElement).getByRole("button", { name: "Acknowledge" }));
  expect(calls.some((c) => c.method === "POST" && c.path === "/api/v1/alerts/a1/ack")).toBe(true);
});

test("the read-only demo cannot acknowledge or edit rules", async () => {
  setup({ state: "demo", read_only: true, demo: true });
  await screen.findByRole("heading", { name: "Hot CPU" });
  await screen.findByText(rule.sentence, { selector: "td" });
  expect(screen.queryByRole("button", { name: "Acknowledge" })).toBeNull();
  expect(screen.queryByRole("button", { name: /New rule/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Edit Hot CPU" })).toBeNull();
});

test("the rule editor previews the sentence and refuses an inverted hysteresis band", async () => {
  const user = userEvent.setup();
  const calls = setup({});
  await user.click(await screen.findByRole("button", { name: "Edit Hot CPU" }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText(rule.sentence)).toBeTruthy();

  const clear = within(dialog).getByRole("textbox", { name: "Clears past (percent)" });
  await user.clear(clear);
  await user.type(clear, "95");
  await user.click(within(dialog).getByRole("button", { name: "Save rule" }));
  expect(within(dialog).getByText("Must be at or below the threshold for >.")).toBeTruthy();
  expect(calls.some((c) => c.method === "PUT")).toBe(false);
});

test("saving sends the current version and reports a conflict", async () => {
  const user = userEvent.setup();
  const calls = setup({}, (method) =>
    method === "PUT"
      ? respond({ error: { code: "conflict", message: "the rule changed" } }, 409)
      : undefined,
  );
  await user.click(await screen.findByRole("button", { name: "Edit Hot CPU" }));
  const dialog = await screen.findByRole("dialog");
  const threshold = within(dialog).getByRole("textbox", { name: "Threshold (percent)" });
  await user.clear(threshold);
  await user.type(threshold, "85");
  expect(within(dialog).getByText(/cpu\.utilisation > 85 %/)).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "Save rule" }));
  const put = calls.find((c) => c.method === "PUT");
  expect(put?.path).toBe("/api/v1/alert-rules/r1");
  expect(put?.body).toMatchObject({
    threshold: 85,
    clear_threshold: 75,
    version: 3,
    device_id: null,
  });
  expect(await within(dialog).findByText(/changed this rule meanwhile/)).toBeTruthy();
});

test("an alert's duration is shown in whole seconds", async () => {
  const resolved: AlertView = {
    ...firing,
    state: "resolved",
    fired_at: "2026-12-22T12:01:00.088Z",
    ended_at: "2026-12-22T12:04:59.000Z",
  };
  setup({}, (_method, path) =>
    path.startsWith("/api/v1/alerts?") ? respond({ alerts: [resolved] }) : undefined,
  );
  const card = (await screen.findByRole("heading", { name: "Hot CPU" })).closest("article")!;
  expect(within(card as HTMLElement).getByText("3 m 58 s")).toBeTruthy();
});
