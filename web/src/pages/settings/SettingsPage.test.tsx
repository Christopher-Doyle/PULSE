import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { LiveContext, SessionContext } from "../../app/contexts";
import { LiveStore } from "../../lib/live";
import type { SessionState, SettingsView } from "../../lib/types";
import { SettingsPage } from "./SettingsPage";

const MiB = 1024 * 1024;

const settings: SettingsView = {
  retention_raw_hours: 24,
  retention_minute_days: 7,
  retention_hour_days: 30,
  disk_quota_mb: 1024,
  default_sample_interval_sec: 5,
  read_only: false,
  storage: {
    database_bytes: 50 * MiB,
    raw_samples: 1000,
    rollups: 2000,
    health_checks: 30,
    projected_bytes: 0,
    // 1 MiB per raw hour, 10 MiB per minute day, 1 MiB per hour day:
    // 24 + 70 + 30 = 124 MiB at the values above.
    projection: { per_raw_hour: MiB, per_minute_day: 10 * MiB, per_hour_day: MiB },
    quota_exceeded: false,
  },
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
      if (input === "/api/v1/settings") return respond(settings);
      if (input === "/api/v1/registration-tokens") return respond({ tokens: [] });
      return respond({ code: "not_found", message: "not found" }, 404);
    }),
  );
  const value = {
    session: { state: "owner", read_only: false, demo: false, ...session } as SessionState,
    error: null,
    setSession: () => undefined,
    refresh: () => Promise.resolve(),
    logout: () => Promise.resolve(),
  };
  render(
    <SessionContext.Provider value={value}>
      <LiveContext.Provider value={new LiveStore()}>
        <SettingsPage />
      </LiveContext.Provider>
    </SessionContext.Provider>,
  );
  return calls;
}

afterEach(() => vi.unstubAllGlobals());

test("shows a new registration token once, as a ready-to-run command", async () => {
  const user = userEvent.setup();
  setup({}, (method, path) =>
    method === "POST" && path === "/api/v1/registration-tokens"
      ? respond(
          {
            id: "t1",
            token: "pulse_reg_secret",
            created_at: "2026-12-22T12:00:00Z",
            expires_at: "2026-12-22T12:15:00Z",
            used_at: null,
            device_id: null,
          },
          201,
        )
      : undefined,
  );
  await user.click(await screen.findByRole("button", { name: "Create registration token" }));
  const reveal = await screen.findByText(/pulse-agent register --server/);
  expect(reveal).toHaveTextContent("--token pulse_reg_secret");
  expect(screen.getByText(/shown only once/)).toBeInTheDocument();

  // The token list never repeats the value.
  const table = screen.getByRole("table", { name: "Registration tokens" });
  expect(within(table).queryByText(/pulse_reg_secret/)).toBeNull();

  await user.click(screen.getByRole("button", { name: "Done" }));
  expect(screen.queryByText(/pulse_reg_secret/)).toBeNull();
});

test("updates the projected size while retention is edited", async () => {
  const user = userEvent.setup();
  setup({});
  expect(await screen.findByText("124")).toBeInTheDocument();
  const minute = screen.getByRole("textbox", { name: /Minute rollups/ });
  await user.clear(minute);
  await user.type(minute, "90");
  // 24 + 900 + 30 = 954 MiB, still under the 1 GiB quota.
  expect(screen.getByText("954")).toBeInTheDocument();
  const hour = screen.getByRole("textbox", { name: /Hour rollups/ });
  await user.clear(hour);
  await user.type(hour, "200");
  expect(screen.getByText(/Above the quota/)).toBeInTheDocument();
});

test("shows the server's field errors next to the fields", async () => {
  const user = userEvent.setup();
  const calls = setup({}, (method, path) =>
    method === "PUT" && path === "/api/v1/settings"
      ? respond(
          {
            error: {
              code: "validation_failed",
              message: "invalid settings",
              fields: [
                { field: "retention_hour_days", message: "must be at least the minute retention" },
              ],
            },
          },
          400,
        )
      : undefined,
  );
  const hour = await screen.findByRole("textbox", { name: /Hour rollups/ });
  await user.clear(hour);
  await user.type(hour, "3");
  await user.click(screen.getByRole("button", { name: "Save retention" }));
  expect(await screen.findByText("must be at least the minute retention")).toBeInTheDocument();
  expect(hour).toHaveAttribute("aria-invalid", "true");
  expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({ retention_hour_days: 3 });
});

test("purge stays disabled until PURGE is typed", async () => {
  const user = userEvent.setup();
  const calls = setup({}, (method, path) =>
    method === "POST" && path === "/api/v1/data/purge"
      ? respond({ samples: 10, rollups: 5, health_checks: 1 })
      : undefined,
  );
  await user.click(await screen.findByRole("button", { name: "Delete all metric data" }));
  const dialog = await screen.findByRole("dialog");
  const confirm = within(dialog).getByRole("button", { name: "Delete all metric data" });
  expect(confirm).toBeDisabled();
  await user.type(within(dialog).getByRole("textbox"), "purge");
  expect(confirm).toBeDisabled();
  await user.clear(within(dialog).getByRole("textbox"));
  await user.type(within(dialog).getByRole("textbox"), "PURGE");
  await user.click(confirm);
  expect(await screen.findByText("Deleted 16 rows.")).toBeInTheDocument();
  expect(calls.find((c) => c.path === "/api/v1/data/purge")?.body).toEqual({ confirm: "PURGE" });
});

test("the demo session sees settings but cannot change them", async () => {
  setup({ state: "demo", read_only: true, demo: true });
  expect(await screen.findByText(/read-only demo session/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Create registration token" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Delete all metric data" })).toBeNull();
  expect(await screen.findByRole("textbox", { name: /Raw samples/ })).toBeDisabled();
});
