// Live fleet state: an overview snapshot kept current by the SSE stream.
//
// The snapshot is fetched first and carries the stream cursor taken before
// it was built; the stream is then opened from that cursor, so every change
// after the snapshot is replayed. Events are applied in batches once per
// animation frame. A "resync" event (cursor unknown, expired or the client
// fell behind) refetches the snapshot.

import { api } from "./api";
import type {
  AlertView,
  CheckPayload,
  DeviceView,
  LiveEvent,
  Overview,
  SamplesPayload,
  StatusPayload,
} from "./types";

export type StreamState = "connecting" | "live" | "reconnecting" | "stale";

/** Seconds without a connection before data is declared stale. */
export const STALE_AFTER_SEC = 15;
/** Live points kept per device and metric for sparklines (about 10 min). */
export const SPARK_POINTS = 120;

export interface SparkPoint {
  t: number;
  v: number;
}

export interface LiveState {
  loaded: boolean;
  error: string | null;
  devices: Record<string, DeviceView>;
  order: string[];
  alerts: AlertView[];
  synthetic: boolean;
  stream: StreamState;
  disconnectedAt: number | null;
  lastEventAt: number | null;
  /** Arrival times of recent events (ms), for the heartbeat trace. */
  beats: number[];
  spark: Record<string, Record<string, SparkPoint[]>>;
  /** Check results received on the stream since load, newest last, per target. */
  checks: Record<string, CheckPayload[]>;
}

/** Live check results kept per target. */
export const LIVE_CHECKS = 60;

const initial: LiveState = {
  loaded: false,
  error: null,
  devices: {},
  order: [],
  alerts: [],
  synthetic: false,
  stream: "connecting",
  disconnectedAt: null,
  lastEventAt: null,
  beats: [],
  spark: {},
  checks: {},
};

type Listener = () => void;

export interface EventSourceLike {
  onopen: ((ev: Event) => void) | null;
  onerror: ((ev: Event) => void) | null;
  readyState: number;
  addEventListener(type: string, fn: (ev: MessageEvent) => void): void;
  close(): void;
}

export interface LiveOptions {
  fetchOverview?: () => Promise<Overview>;
  openStream?: (url: string) => EventSourceLike;
  now?: () => number;
  schedule?: (fn: () => void) => void;
  /** Runs fn after ms; used to retry a stream the browser gave up on. */
  delay?: (fn: () => void, ms: number) => void;
}

/** Retry delays once the browser has closed the stream for good. */
export const RETRY_MS = [2_000, 5_000, 10_000, 30_000];

const EVENT_TYPES = ["samples", "device.status", "alert.transition", "health.check", "resync"];

function sortOrder(devices: Record<string, DeviceView>): string[] {
  return Object.values(devices)
    .sort((a, b) => a.label.localeCompare(b.label))
    .map((d) => d.id);
}

export class LiveStore {
  private state: LiveState = initial;
  private listeners = new Set<Listener>();
  private queue: LiveEvent[] = [];
  private flushScheduled = false;
  private es: EventSourceLike | null = null;
  private stopped = false;
  private generation = 0;
  private retries = 0;
  private readonly opts: Required<LiveOptions>;

  constructor(opts: LiveOptions = {}) {
    this.opts = {
      fetchOverview: opts.fetchOverview ?? api.overview,
      openStream:
        opts.openStream ??
        ((url) => new EventSource(url, { withCredentials: true }) as unknown as EventSourceLike),
      now: opts.now ?? Date.now,
      schedule: opts.schedule ?? ((fn) => requestAnimationFrame(() => fn())),
      delay: opts.delay ?? ((fn, ms) => void setTimeout(fn, ms)),
    };
  }

  getState = (): LiveState => this.state;

  subscribe = (fn: Listener): (() => void) => {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  };

  private set(patch: Partial<LiveState>): void {
    this.state = { ...this.state, ...patch };
    this.listeners.forEach((l) => l());
  }

  /** Applies a rename made by this client without waiting for a reload. */
  updateDevice(d: DeviceView): void {
    const prev = this.state.devices[d.id];
    if (!prev) return;
    this.set({ devices: { ...this.state.devices, [d.id]: { ...prev, label: d.label } } });
  }

  /** Drops a device this client deleted. */
  removeDevice(id: string): void {
    const devices = Object.fromEntries(
      Object.entries(this.state.devices).filter(([k]) => k !== id),
    );
    const spark = Object.fromEntries(Object.entries(this.state.spark).filter(([k]) => k !== id));
    this.set({ devices, spark, order: this.state.order.filter((x) => x !== id) });
  }

  async start(): Promise<void> {
    const gen = ++this.generation;
    this.stopped = false;
    const cursor = await this.loadSnapshot();
    // A stop() or a newer start() while the snapshot loaded wins.
    if (this.stopped || gen !== this.generation) return;
    if (cursor === null) {
      if (this.retries > 0) this.retryLater(gen);
      return;
    }
    this.es?.close();
    this.connect(cursor);
  }

  stop(): void {
    this.generation++;
    this.stopped = true;
    this.es?.close();
    this.es = null;
  }

  /** Fetch the overview; returns its stream cursor, or null on failure. */
  async loadSnapshot(): Promise<string | null> {
    try {
      const ov = await this.opts.fetchOverview();
      const devices: Record<string, DeviceView> = {};
      for (const d of ov.devices) devices[d.id] = d;
      const spark: LiveState["spark"] = {};
      for (const [id, perMetric] of Object.entries(ov.sparklines ?? {})) {
        spark[id] = {};
        for (const [metric, pts] of Object.entries(perMetric)) {
          spark[id][metric] = pts.map(([t, v]) => ({ t, v }));
        }
      }
      this.set({
        spark,
        loaded: true,
        error: null,
        devices,
        order: sortOrder(devices),
        alerts: ov.active_alerts,
        synthetic: ov.synthetic,
      });
      return ov.stream_cursor;
    } catch (e) {
      this.set({ error: e instanceof Error ? e.message : "The overview could not be loaded." });
      return null;
    }
  }

  private connect(cursor: string): void {
    const url = "/api/v1/live" + (cursor ? "?last_event_id=" + encodeURIComponent(cursor) : "");
    const es = this.opts.openStream(url);
    this.es = es;
    const gen = this.generation;
    es.onopen = () => {
      this.retries = 0;
      this.set({ stream: "live", disconnectedAt: null });
    };
    es.onerror = () => {
      if (this.state.stream === "live" || this.state.stream === "connecting") {
        this.set({ stream: "reconnecting", disconnectedAt: this.opts.now() });
      }
      // On network errors the browser keeps retrying by itself. On an HTTP
      // error (a 503, or a 401 once the session has expired) it closes the
      // stream for good, so start again from a fresh snapshot.
      if (es.readyState === 2 && this.es === es) {
        es.close();
        this.es = null;
        this.retryLater(gen);
      }
    };
    for (const type of EVENT_TYPES) {
      es.addEventListener(type, (ev) => this.enqueue(ev));
    }
  }

  private retryLater(gen: number): void {
    const ms = RETRY_MS[Math.min(this.retries, RETRY_MS.length - 1)] ?? 30_000;
    this.retries++;
    this.opts.delay(() => {
      if (!this.stopped && gen === this.generation) void this.start();
    }, ms);
  }

  /** Re-evaluate stream staleness; called by a once-a-second ticker. */
  tick(): void {
    const s = this.state;
    if (
      s.stream === "reconnecting" &&
      s.disconnectedAt !== null &&
      this.opts.now() - s.disconnectedAt > STALE_AFTER_SEC * 1000
    ) {
      this.set({ stream: "stale" });
    }
  }

  private enqueue(ev: MessageEvent): void {
    let parsed: LiveEvent;
    try {
      parsed = JSON.parse(ev.data as string) as LiveEvent;
    } catch {
      return;
    }
    this.queue.push(parsed);
    if (!this.flushScheduled) {
      this.flushScheduled = true;
      this.opts.schedule(() => this.flush());
    }
  }

  /** Apply queued events in one state update. */
  flush(): void {
    this.flushScheduled = false;
    const events = this.queue;
    this.queue = [];
    if (events.length === 0) return;
    const now = this.opts.now();
    let devices = this.state.devices;
    let spark = this.state.spark;
    let alerts = this.state.alerts;
    let checks = this.state.checks;
    let resync = false;
    const cloneDevice = (id: string): DeviceView | undefined => {
      const d = devices[id];
      if (!d) return undefined;
      if (devices === this.state.devices) devices = { ...devices };
      const copy = { ...d, latest: { ...d.latest } };
      devices[id] = copy;
      return copy;
    };
    for (const ev of events) {
      switch (ev.type) {
        case "samples": {
          const p = ev.payload as SamplesPayload;
          const d = cloneDevice(p.device_id);
          if (!d) {
            resync = true; // a device we have not seen: refetch
            break;
          }
          if (spark === this.state.spark) spark = { ...spark };
          const perDevice = { ...(spark[p.device_id] ?? {}) };
          for (const s of p.samples) {
            const prev = d.latest[s.metric];
            if (!prev || Date.parse(prev.observed_at) <= Date.parse(s.t)) {
              d.latest[s.metric] = { value: s.v, unit: prev?.unit ?? "", observed_at: s.t };
            }
            const series = (perDevice[s.metric] ?? []).concat({ t: Date.parse(s.t), v: s.v });
            perDevice[s.metric] = series.slice(-SPARK_POINTS);
          }
          spark[p.device_id] = perDevice;
          d.last_seen = ev.occurred_at;
          d.heartbeat_age_sec = 0;
          break;
        }
        case "device.status": {
          const p = ev.payload as StatusPayload;
          const d = cloneDevice(p.device_id);
          if (!d) {
            resync = true;
            break;
          }
          d.status = p.to;
          break;
        }
        case "alert.transition": {
          const a = ev.payload as AlertView;
          if (alerts === this.state.alerts) alerts = [...alerts];
          const open = a.state === "firing" || a.state === "recovering";
          const i = alerts.findIndex((x) => x.id === a.id);
          if (i >= 0) {
            if (open) alerts[i] = a;
            else alerts.splice(i, 1);
          } else if (open) {
            alerts.unshift(a);
          }
          // Keep the per-device counts on the fleet tiles exact.
          const d = cloneDevice(a.device_id);
          if (d) d.active_alerts = alerts.filter((x) => x.device_id === a.device_id).length;
          break;
        }
        case "health.check": {
          const c = ev.payload as CheckPayload;
          if (checks === this.state.checks) checks = { ...checks };
          checks[c.target_id] = (checks[c.target_id] ?? []).concat(c).slice(-LIVE_CHECKS);
          break;
        }
        case "resync":
          resync = true;
          break;
      }
    }
    const beats = this.state.beats.filter((b) => now - b < 60_000).concat(now);
    this.set({
      devices,
      order: devices === this.state.devices ? this.state.order : sortOrder(devices),
      spark,
      alerts,
      checks,
      lastEventAt: now,
      beats,
      stream: "live",
      disconnectedAt: null,
    });
    if (resync) void this.loadSnapshot();
  }
}

/** The status to display for a device, given the stream state and clock. */
export function displayStatus(d: DeviceView, stream: StreamState, now: number) {
  if (stream === "stale") return "stale" as const;
  if (d.last_seen && d.status !== "offline") {
    const age = (now - Date.parse(d.last_seen)) / 1000;
    if (age > d.liveness_window_sec) return "offline" as const;
  }
  return d.status;
}
