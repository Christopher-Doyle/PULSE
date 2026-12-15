import { describe, expect, it, vi } from "vitest";
import { displayStatus, LiveStore, STALE_AFTER_SEC, type EventSourceLike } from "./live";
import type { AlertView, DeviceView, Overview } from "./types";

function device(id: string, label: string, over: Partial<DeviceView> = {}): DeviceView {
  return {
    id,
    label,
    platform: "linux",
    status: "healthy",
    last_seen: "2026-12-22T12:00:00Z",
    heartbeat_age_sec: 1,
    liveness_window_sec: 30,
    sample_interval_sec: 5,
    synthetic: true,
    uptime_24h_pct: null,
    active_alerts: 0,
    created_at: "2026-12-20T00:00:00Z",
    agent: null,
    latest: {
      "cpu.utilisation": { value: 10, unit: "percent", observed_at: "2026-12-22T12:00:00Z" },
    },
    ...over,
  };
}

class FakeSource implements EventSourceLike {
  onopen: ((ev: Event) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  readyState = 0;
  handlers = new Map<string, (ev: MessageEvent) => void>();
  constructor(public url: string) {}
  addEventListener(type: string, fn: (ev: MessageEvent) => void) {
    this.handlers.set(type, fn);
  }
  close() {}
  emit(type: string, payload: unknown, resourceId = "") {
    const data = JSON.stringify({
      id: "ep-1",
      type,
      occurred_at: "2026-12-22T12:00:05Z",
      resource_id: resourceId,
      payload,
    });
    this.handlers.get(type)?.({ data } as MessageEvent);
  }
}

function setup(overview: Overview) {
  let now = Date.parse("2026-12-22T12:00:06Z");
  const sources: FakeSource[] = [];
  const pending: (() => void)[] = [];
  const delayed: { fn: () => void; ms: number }[] = [];
  const fetchOverview = vi.fn(async () => overview);
  const store = new LiveStore({
    fetchOverview,
    openStream: (url) => {
      const s = new FakeSource(url);
      sources.push(s);
      return s;
    },
    now: () => now,
    schedule: (fn) => pending.push(fn),
    delay: (fn, ms) => delayed.push({ fn, ms }),
  });
  const runFrame = () => pending.splice(0).forEach((fn) => fn());
  return {
    store,
    sources,
    fetchOverview,
    runFrame,
    delayed,
    advance: (ms: number) => (now += ms),
    get now() {
      return now;
    },
  };
}

const overview: Overview = {
  devices: [device("b", "beta"), device("a", "alpha")],
  active_alerts: [],
  stream_cursor: "ep-7",
  synthetic: true,
  generated_at: "2026-12-22T12:00:00Z",
};

describe("LiveStore", () => {
  it("opens the stream from the snapshot cursor and sorts devices", async () => {
    const h = setup(overview);
    await h.store.start();
    expect(h.sources[0]?.url).toBe("/api/v1/live?last_event_id=ep-7");
    expect(h.store.getState().order).toEqual(["a", "b"]);
    expect(h.store.getState().synthetic).toBe(true);
  });

  it("applies queued events once per frame", async () => {
    const h = setup(overview);
    await h.store.start();
    const src = h.sources[0]!;
    src.onopen?.(new Event("open"));
    let renders = 0;
    h.store.subscribe(() => renders++);
    src.emit("samples", {
      device_id: "a",
      synthetic: true,
      samples: [{ metric: "cpu.utilisation", t: "2026-12-22T12:00:05Z", v: 42.5 }],
    });
    src.emit("device.status", { device_id: "a", from: "healthy", to: "degraded", synthetic: true });
    expect(renders).toBe(0);
    h.runFrame();
    expect(renders).toBe(1);
    const a = h.store.getState().devices["a"]!;
    expect(a.latest["cpu.utilisation"]?.value).toBe(42.5);
    expect(a.latest["cpu.utilisation"]?.unit).toBe("percent");
    expect(a.status).toBe("degraded");
    expect(h.store.getState().spark["a"]?.["cpu.utilisation"]).toHaveLength(1);
    expect(h.store.getState().beats).toHaveLength(1);
  });

  it("ignores samples older than the latest value", async () => {
    const h = setup(overview);
    await h.store.start();
    h.sources[0]!.emit("samples", {
      device_id: "a",
      synthetic: true,
      samples: [{ metric: "cpu.utilisation", t: "2026-12-22T11:59:00Z", v: 99 }],
    });
    h.runFrame();
    expect(h.store.getState().devices["a"]!.latest["cpu.utilisation"]?.value).toBe(10);
  });

  it("refetches the snapshot on resync and on unknown devices", async () => {
    const h = setup(overview);
    await h.store.start();
    h.sources[0]!.emit("resync", { reason: "cursor_expired" });
    h.runFrame();
    h.sources[0]!.emit("samples", { device_id: "zzz", synthetic: false, samples: [] });
    h.runFrame();
    await Promise.resolve();
    expect(h.fetchOverview).toHaveBeenCalledTimes(3);
  });

  it("marks the stream stale only after a sustained disconnect", async () => {
    const h = setup(overview);
    await h.store.start();
    const src = h.sources[0]!;
    src.onopen?.(new Event("open"));
    src.onerror?.(new Event("error"));
    expect(h.store.getState().stream).toBe("reconnecting");
    h.advance((STALE_AFTER_SEC - 1) * 1000);
    h.store.tick();
    expect(h.store.getState().stream).toBe("reconnecting");
    h.advance(2000);
    h.store.tick();
    expect(h.store.getState().stream).toBe("stale");
    src.onopen?.(new Event("open"));
    expect(h.store.getState().stream).toBe("live");
  });

  it("reports load failures", async () => {
    const store = new LiveStore({
      fetchOverview: async () => {
        throw new Error("The server answered 500.");
      },
      openStream: () => new FakeSource(""),
    });
    await store.start();
    expect(store.getState().error).toBe("The server answered 500.");
  });
});

describe("LiveStore recovery", () => {
  it("starts again when the browser closes the stream for good", async () => {
    const t = setup(overview);
    await t.store.start();
    const first = t.sources[0]!;
    first.onopen?.(new Event("open"));
    // A network error: the browser retries by itself.
    first.onerror?.(new Event("error"));
    expect(t.delayed).toHaveLength(0);
    // An HTTP error closes it; the store waits, then reloads and reconnects.
    first.readyState = 2;
    first.onerror?.(new Event("error"));
    expect(t.store.getState().stream).toBe("reconnecting");
    expect(t.delayed.map((d) => d.ms)).toEqual([2_000]);
    t.delayed.shift()!.fn();
    await vi.waitFor(() => expect(t.sources).toHaveLength(2));
    expect(t.fetchOverview).toHaveBeenCalledTimes(2);
    t.sources[1]!.onopen?.(new Event("open"));
    expect(t.store.getState().stream).toBe("live");
  });

  it("keeps retrying with growing delays while the server is down", async () => {
    const t = setup(overview);
    await t.store.start();
    t.sources[0]!.readyState = 2;
    t.sources[0]!.onerror?.(new Event("error"));
    t.fetchOverview.mockRejectedValue(new Error("down"));
    for (const expected of [2_000, 5_000, 10_000, 30_000, 30_000]) {
      const next = t.delayed.shift()!;
      expect(next.ms).toBe(expected);
      next.fn();
      await vi.waitFor(() => expect(t.delayed).toHaveLength(1));
    }
    t.store.stop();
    t.delayed.shift()!.fn();
    expect(t.sources).toHaveLength(1);
  });
});

describe("displayStatus", () => {
  const now = Date.parse("2026-12-22T12:00:10Z");
  it("is stale whenever the stream is stale", () => {
    expect(displayStatus(device("a", "a"), "stale", now)).toBe("stale");
  });
  it("goes offline locally once the heartbeat is older than the window", () => {
    expect(displayStatus(device("a", "a"), "live", now)).toBe("healthy");
    expect(displayStatus(device("a", "a"), "live", now + 31_000)).toBe("offline");
  });
});

describe("LiveStore lifecycle", () => {
  it("opens one stream when started, stopped and restarted quickly", async () => {
    const h = setup(overview);
    const first = h.store.start();
    h.store.stop();
    const second = h.store.start();
    await Promise.all([first, second]);
    expect(h.sources).toHaveLength(1);
  });
});

describe("LiveStore sparklines", () => {
  it("seeds sparklines from the snapshot and appends live samples", async () => {
    const h = setup({
      ...overview,
      sparklines: { a: { "cpu.utilisation": [[Date.parse("2026-12-22T12:00:00Z"), 11]] } },
    });
    await h.store.start();
    expect(h.store.getState().spark["a"]?.["cpu.utilisation"]).toEqual([
      { t: Date.parse("2026-12-22T12:00:00Z"), v: 11 },
    ]);
    h.sources[0]!.emit("samples", {
      device_id: "a",
      synthetic: true,
      samples: [{ metric: "cpu.utilisation", t: "2026-12-22T12:00:10Z", v: 12 }],
    });
    h.runFrame();
    expect(h.store.getState().spark["a"]?.["cpu.utilisation"]).toHaveLength(2);
  });
});

describe("LiveStore alerts", () => {
  const alert = (state: AlertView["state"]): AlertView => ({
    id: "al1",
    rule_id: "r1",
    rule_name: "Hot CPU",
    device_id: "a",
    device_label: "alpha",
    metric: "cpu.utilisation",
    unit: "percent",
    op: ">",
    threshold: 90,
    clear_threshold: 75,
    sentence: "cpu.utilisation > 90 % for 1 m, clears < 75 % for 30 s, cooldown 5 m",
    state,
    started_at: "2026-12-22T12:00:00Z",
    fired_at: "2026-12-22T12:01:00Z",
    ended_at: null,
    last_observed_at: "2026-12-22T12:01:00Z",
    last_value: 95,
    peak_value: 95,
    acknowledged_at: null,
    acknowledged_by: null,
    synthetic: true,
  });

  it("adds, updates and removes open alerts from transition events", async () => {
    const h = setup(overview);
    await h.store.start();
    const src = h.sources[0]!;
    const fetches = h.fetchOverview.mock.calls.length;
    src.emit("alert.transition", alert("firing"));
    h.runFrame();
    expect(h.store.getState().alerts.map((a) => a.state)).toEqual(["firing"]);
    expect(h.store.getState().devices["a"]?.active_alerts).toBe(1);

    src.emit("alert.transition", alert("recovering"));
    h.runFrame();
    expect(h.store.getState().alerts.map((a) => a.state)).toEqual(["recovering"]);

    src.emit("alert.transition", alert("resolved"));
    h.runFrame();
    expect(h.store.getState().alerts).toEqual([]);
    expect(h.store.getState().devices["a"]?.active_alerts).toBe(0);
    // Applied from the event itself, without refetching the snapshot.
    expect(h.fetchOverview.mock.calls.length).toBe(fetches);
  });
});
