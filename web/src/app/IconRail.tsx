import * as Tooltip from "@radix-ui/react-tooltip";
import {
  IconBell,
  IconChartLine,
  IconKeyboard,
  IconLayoutGrid,
  IconSettings,
  IconWorldCheck,
  type Icon,
} from "@tabler/icons-react";
import { NavLink } from "react-router";

const ITEMS: { to: string; label: string; chord: string; icon: Icon; end?: boolean }[] = [
  { to: "/", label: "Fleet", chord: "g f", icon: IconLayoutGrid, end: true },
  { to: "/alerts", label: "Alerts", chord: "g a", icon: IconBell },
  { to: "/checks", label: "Service checks", chord: "g c", icon: IconWorldCheck },
  { to: "/explorer", label: "Explorer", chord: "g e", icon: IconChartLine },
  { to: "/settings", label: "Settings", chord: "g s", icon: IconSettings },
];

function RailTip({
  label,
  chord,
  children,
}: {
  label: string;
  chord?: string;
  children: React.ReactNode;
}) {
  return (
    <Tooltip.Root>
      <Tooltip.Trigger asChild>{children}</Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Content side="right" sideOffset={8} className="tip">
          {label}
          {chord && <kbd>{chord}</kbd>}
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  );
}

export function IconRail({ onHelp }: { onHelp: () => void }) {
  return (
    <Tooltip.Provider delayDuration={250}>
      <nav className="rail" aria-label="Screens">
        <ul>
          {ITEMS.map(({ to, label, chord, icon: Glyph, end }) => (
            <li key={to}>
              <RailTip label={label} chord={chord}>
                <NavLink to={to} end={end} className="rail-link" aria-label={label}>
                  <Glyph size={20} stroke={1.5} aria-hidden="true" />
                </NavLink>
              </RailTip>
            </li>
          ))}
        </ul>
        <RailTip label="Keyboard shortcuts" chord="?">
          <button
            type="button"
            className="rail-link"
            onClick={onHelp}
            aria-label="Keyboard shortcuts"
          >
            <IconKeyboard size={20} stroke={1.5} aria-hidden="true" />
          </button>
        </RailTip>
      </nav>
    </Tooltip.Provider>
  );
}
