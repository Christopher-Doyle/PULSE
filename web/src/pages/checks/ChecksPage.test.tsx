import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { LiveContext, SessionContext } from "../../app/contexts";
import { LiveStore, type EventSourceLike } from "../../lib/live";
import type { HealthCheckView, ServiceTargetView, SessionState } from "../../lib/types";
import { ChecksPage } from "./ChecksPage";

const photos: ServiceTargetView = {
  id: "t1",
  device_id: "d1",
  device_label: "nas",
  name: "Photo library",
  url: "http://192.168.1.20/health",
  enabled: true,
  timeout_ms: 3000,
  allow_local: true,
  synthetic: false,
  consecutive_failures: 0,
  success_rate_1h: 1,
  checks_1h: 2,
  latest: null,
  updated_at: "2026-12-22T12:00:00Z",
};
const git: ServiceTargetView = { ...photos, id: "t2", name: "Git server", url: "http://git.lan/" };

const ok = (id: string, at: string): HealthCheckView => ({
  id: id + at,
  target_id: id,
  observed_at: at,
  success: true,
  status_code: 200,
  latency_ms: 25,
  error: "",
});

function respond(body: unknown, status = 200) {
  return Promise.resolve(
    new Response(body === undefined ? null : JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

class FakeStream implements EventSourceLike {
  onopen: ((ev: Event) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  readyState = 1;
  listeners: Record<string, (ev: MessageEvent) => void> = {};
  addEventListener(type: string, fn: (ev: MessageEvent) => void) {
    this.listeners[type] = fn;
  }
  close() {}
}

function setup(session: Partial<SessionState>) {
  const calls: { method: string; path: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      const body: unknown = init?.body ? JSON.parse(init.body as string) : undefined;
      calls.push({ method, path: input, body });
      if (input === "/api/v1/service-targets") return respond({ targets: [photos, git] });
      if (input.startsWith("/api/v1/service-targets/t1/checks"))
        return respond({
          checks: [ok("t1", "2026-12-22T12:00:30Z"), ok("t1", "2026-12-22T12:00:00Z")],
        });
      if (input.startsWith("/api/v1/service-targets/t2/checks"))
        return respond({ checks: [ok("t2", "2026-12-22T12:00:30Z")] });
      if (method === "PUT") return respond({ ...photos, ...(body as object) }, 201);
      return respond({ error: { code: "not_found", message: "not found" } }, 404);
    }),
  );
  const stream = new FakeStream();
  const store = new LiveStore({
    fetchOverview: () =>
      Promise.resolve({
        devices: [],
        active_alerts: [],
        sparklines: {},
        synthetic: false,
        stream_cursor: "",
        generated_at: "",
      } as never),
    openStream: () => stream,
    schedule: (fn) => fn(),
  });
  void store.start();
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
    <MemoryRouter initialEntries={["/checks"]}>
      <SessionContext.Provider value={value}>
        <LiveContext.Provider value={store}>
          <ChecksPage />
        </LiveContext.Provider>
      </SessionContext.Provider>
    </MemoryRouter>,
  );
  return { calls, stream };
}

afterEach(() => vi.unstubAllGlobals());

test("a failure on the live stream moves the target to the top with the reason", async () => {
  const { stream } = setup({});
  const card = (name: string) =>
    screen.getByRole("heading", { name }).closest("article") as HTMLElement;
  await screen.findByRole("heading", { name: "Photo library" });
  expect(within(card("Photo library")).getByText("Up")).toBeTruthy();
  expect(
    within(card("Photo library")).getByRole("img", { name: /Last 2 results: 2 passed, 0 failed/ }),
  ).toBeTruthy();

  act(() => {
    stream.listeners["health.check"]?.(
      new MessageEvent("health.check", {
        data: JSON.stringify({
          type: "health.check",
          occurred_at: "2026-12-22T12:01:00Z",
          resource_id: "t1",
          payload: {
            device_id: "d1",
            target_id: "t1",
            observed_at: "2026-12-22T12:01:00Z",
            success: false,
            error: "not_allowlisted",
            synthetic: false,
          },
        }),
      }),
    );
  });
  const down = card("Photo library");
  expect(within(down).getByText("Down")).toBeTruthy();
  expect(within(down).getByText(/add this URL to allowlist\.txt on nas/)).toBeTruthy();
  // Down sorts first.
  const titles = screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
  expect(titles[0]).toBe("Photo library");
});

test("the demo cannot add, edit or delete checks", async () => {
  setup({ state: "demo", read_only: true, demo: true });
  await screen.findByRole("heading", { name: "Git server" });
  expect(screen.queryByRole("button", { name: /Add check/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Edit Git server" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Delete Git server" })).toBeNull();
});

test("the editor refuses a URL with credentials before sending anything", async () => {
  const user = userEvent.setup();
  const { calls } = setup({});
  await user.click(await screen.findByRole("button", { name: "Edit Photo library" }));
  const url = screen.getByRole("textbox", { name: "URL" });
  await user.clear(url);
  await user.type(url, "http://me:secret@192.168.1.20/");
  await user.click(screen.getByRole("button", { name: "Save check" }));
  expect(await screen.findByText("Leave credentials out of the URL.")).toBeTruthy();
  expect(calls.some((c) => c.method === "PUT")).toBe(false);

  await user.clear(url);
  await user.type(url, "http://192.168.1.21/health");
  await user.click(screen.getByRole("button", { name: "Save check" }));
  const put = calls.find((c) => c.method === "PUT");
  expect(put?.path).toBe("/api/v1/service-targets/t1");
  expect(put?.body).toMatchObject({
    device_id: "d1",
    url: "http://192.168.1.21/health",
    allow_local: true,
  });
});
