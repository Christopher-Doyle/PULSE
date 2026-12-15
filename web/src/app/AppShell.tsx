import { useCallback, useState, type ReactNode } from "react";
import { useNavigate } from "react-router";
import { CommandPalette } from "./CommandPalette";
import { IconRail } from "./IconRail";
import { ShortcutSheet } from "./ShortcutSheet";
import { StatusStrip } from "./StatusStrip";
import { useShortcuts } from "./shortcuts";
import "./shell.css";

export function AppShell({ children }: { children: ReactNode }) {
  const navigate = useNavigate();
  const [palette, setPalette] = useState(false);
  const [help, setHelp] = useState(false);
  const go = useCallback((path: string) => navigate(path), [navigate]);
  const openPalette = useCallback(() => setPalette(true), []);
  const openHelp = useCallback(() => setHelp(true), []);
  useShortcuts({ go, palette: openPalette, help: openHelp });

  return (
    <div className="shell">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <StatusStrip onPalette={openPalette} />
      <IconRail onHelp={openHelp} />
      <main id="main" className="shell-main" tabIndex={-1}>
        {children}
      </main>
      <CommandPalette open={palette} onOpenChange={setPalette} />
      <ShortcutSheet open={help} onOpenChange={setHelp} />
    </div>
  );
}
