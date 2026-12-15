import {
  IconAlertOctagon,
  IconAlertTriangle,
  IconArrowBackUp,
  IconCircleDashed,
  IconCircleOff,
  IconCircleX,
  IconCircleCheck,
  IconClockPause,
  IconHourglassLow,
  IconPlayerPlay,
  IconPlugConnectedX,
  type Icon,
} from "@tabler/icons-react";
import type { CheckState } from "../lib/checks";
import type { AlertState, DisplayStatus } from "../lib/types";
import "./status-badge.css";

type Tone = "success" | "warning" | "danger" | "muted" | "accent";

const DEVICE: Record<DisplayStatus, { icon: Icon; label: string; tone: Tone }> = {
  healthy: { icon: IconCircleCheck, label: "Healthy", tone: "success" },
  degraded: { icon: IconAlertTriangle, label: "Degraded", tone: "warning" },
  offline: { icon: IconPlugConnectedX, label: "Offline", tone: "danger" },
  stale: { icon: IconClockPause, label: "Stale", tone: "muted" },
  starting: { icon: IconPlayerPlay, label: "Starting", tone: "muted" },
};

const ALERT: Record<AlertState, { icon: Icon; label: string; tone: Tone }> = {
  pending: { icon: IconHourglassLow, label: "Pending", tone: "warning" },
  firing: { icon: IconAlertOctagon, label: "Firing", tone: "danger" },
  recovering: { icon: IconArrowBackUp, label: "Recovering", tone: "accent" },
  resolved: { icon: IconCircleCheck, label: "Resolved", tone: "success" },
};

const CHECK: Record<CheckState, { icon: Icon; label: string; tone: Tone }> = {
  up: { icon: IconCircleCheck, label: "Up", tone: "success" },
  down: { icon: IconCircleX, label: "Down", tone: "danger" },
  waiting: { icon: IconCircleDashed, label: "No result yet", tone: "muted" },
  off: { icon: IconCircleOff, label: "Off", tone: "muted" },
};

interface Props {
  size?: "sm" | "md";
  className?: string;
}

function Badge({
  spec,
  size = "md",
  className,
}: Props & { spec: { icon: Icon; label: string; tone: Tone } }) {
  const Glyph = spec.icon;
  return (
    <span className={`status-badge tone-${spec.tone} size-${size} ${className ?? ""}`}>
      <Glyph size={size === "sm" ? 13 : 15} stroke={1.75} aria-hidden="true" />
      <span>{spec.label}</span>
    </span>
  );
}

export function DeviceStatusBadge({ status, ...rest }: Props & { status: DisplayStatus }) {
  return <Badge spec={DEVICE[status]} {...rest} />;
}

export function AlertStateBadge({ state, ...rest }: Props & { state: AlertState }) {
  return <Badge spec={ALERT[state]} {...rest} />;
}

export function CheckStateBadge({ state, ...rest }: Props & { state: CheckState }) {
  return <Badge spec={CHECK[state]} {...rest} />;
}
