// Value formatting. Units are returned separately so the UI can set them
// smaller and muted next to the number.

export interface Formatted {
  value: string;
  unit: string;
}

const BYTE_UNITS = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

export function formatBytes(bytes: number): Formatted {
  if (!Number.isFinite(bytes)) return { value: "—", unit: "" };
  let v = Math.abs(bytes);
  let i = 0;
  while (v >= 1024 && i < BYTE_UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  const digits = v >= 100 || i === 0 ? 0 : v >= 10 ? 1 : 2;
  return { value: (bytes < 0 ? "-" : "") + v.toFixed(digits), unit: BYTE_UNITS[i] ?? "B" };
}

/** Format a metric value with its catalogue unit. */
export function formatValue(value: number | null | undefined, unit: string): Formatted {
  if (value === null || value === undefined || !Number.isFinite(value)) {
    return { value: "—", unit: unitLabel(unit) };
  }
  switch (unit) {
    case "percent":
      return { value: value.toFixed(1), unit: "%" };
    case "bytes":
      return formatBytes(value);
    case "ms":
      return { value: value < 10 ? value.toFixed(1) : Math.round(value).toString(), unit: "ms" };
    default:
      return {
        value: Math.abs(value) >= 1000 ? Math.round(value).toString() : value.toFixed(2),
        unit: unitLabel(unit),
      };
  }
}

export function unitLabel(unit: string): string {
  return unit === "percent" ? "%" : unit === "bytes" ? "B" : unit === "count" ? "" : unit;
}

const NNBSP = "\u202f"; // narrow no-break space between number and unit

/** Compact age such as "4 s", "2 m", "3 h", "5 d". */
export function formatAge(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return "never";
  const s = Math.max(0, seconds);
  if (s < 60) return `${Math.floor(s)}${NNBSP}s`;
  if (s < 3600) return `${Math.floor(s / 60)}${NNBSP}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}${NNBSP}h`;
  return `${Math.floor(s / 86400)}${NNBSP}d`;
}

/** Seconds between an RFC 3339 time and now. */
export function ageOf(iso: string | null | undefined, now: number = Date.now()): number | null {
  if (!iso) return null;
  const t = Date.parse(iso);
  return Number.isNaN(t) ? null : (now - t) / 1000;
}

const timeFmt = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

const dateTimeFmt = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

export function formatClock(iso: string | number | Date): string {
  return timeFmt.format(new Date(iso));
}

export function formatDateTime(iso: string | number | Date): string {
  return dateTimeFmt.format(new Date(iso));
}

const dateTimeSecFmt = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

/** Date and time to the second, for timelines whose steps can share a minute. */
export function formatDateTimeSec(iso: string | number | Date): string {
  return dateTimeSecFmt.format(new Date(iso));
}

/** Duration such as "90 s" → "1 m 30 s", used in alert rule sentences. */
export function formatDuration(seconds: number): string {
  if (seconds < 60) return `${seconds} s`;
  const m = Math.floor(seconds / 60);
  const s = seconds % 60;
  if (m < 60) return s ? `${m} m ${s} s` : `${m} m`;
  const h = Math.floor(m / 60);
  const rm = m % 60;
  return rm ? `${h} h ${rm} m` : `${h} h`;
}
