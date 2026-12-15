import * as Dialog from "@radix-ui/react-dialog";
import { IconSearch } from "@tabler/icons-react";
import { useId, useMemo, useState, type KeyboardEvent } from "react";
import { useNavigate } from "react-router";
import { matches } from "../lib/match";
import { useLive } from "./contexts";
import { CHORDS } from "./shortcuts";
import { setTheme, useTheme } from "./theme";

interface Item {
  id: string;
  group: "Screens" | "Devices" | "Metrics" | "Actions";
  label: string;
  hint?: string;
  run: () => void;
}

const METRICS: [string, string][] = [
  ["cpu.utilisation", "CPU"],
  ["memory.utilisation", "Memory"],
  ["disk.utilisation", "Disk"],
];

export function CommandPalette({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
}) {
  const navigate = useNavigate();
  const devices = useLive((s) => s.devices);
  const order = useLive((s) => s.order);
  const theme = useTheme();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const listId = useId();

  const items = useMemo<Item[]>(() => {
    const go = (path: string) => () => navigate(path);
    const out: Item[] = CHORDS.map((c) => ({
      id: "screen:" + c.path,
      group: "Screens",
      label: c.label,
      hint: "g " + c.key,
      run: go(c.path),
    }));
    for (const id of order) {
      const d = devices[id];
      if (!d) continue;
      out.push({
        id: "device:" + id,
        group: "Devices",
        label: d.label,
        hint: d.platform,
        run: go(`/devices/${id}`),
      });
    }
    for (const id of order) {
      const d = devices[id];
      if (!d) continue;
      for (const [metric, name] of METRICS) {
        out.push({
          id: `metric:${id}:${metric}`,
          group: "Metrics",
          label: `${d.label} ${name}`,
          hint: metric,
          run: go(`/explorer?device=${id}&metric=${metric}`),
        });
      }
    }
    out.push({
      id: "action:theme",
      group: "Actions",
      label: theme === "dark" ? "Switch to light theme" : "Switch to dark theme",
      run: () => setTheme(theme === "dark" ? "light" : "dark"),
    });
    return out;
  }, [devices, order, navigate, theme]);

  const shown = items.filter((i) => matches(query, `${i.label} ${i.hint ?? ""}`)).slice(0, 40);
  const clamped = Math.min(active, Math.max(0, shown.length - 1));

  const choose = (item: Item | undefined) => {
    if (!item) return;
    onOpenChange(false);
    setQuery("");
    item.run();
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((clamped + 1) % Math.max(1, shown.length));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((clamped - 1 + shown.length) % Math.max(1, shown.length));
    } else if (e.key === "Enter") {
      e.preventDefault();
      choose(shown[clamped]);
    }
  };

  return (
    <Dialog.Root
      open={open}
      onOpenChange={(o) => {
        onOpenChange(o);
        if (!o) setQuery("");
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="scrim" />
        <Dialog.Content className="palette" aria-describedby={undefined}>
          <Dialog.Title className="sr-only">Jump to a screen, device or metric</Dialog.Title>
          <div className="palette-search">
            <IconSearch size={16} stroke={1.5} aria-hidden="true" />
            <input
              autoFocus
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActive(0);
              }}
              onKeyDown={onKey}
              placeholder="Screen, device or metric"
              role="combobox"
              aria-expanded="true"
              aria-controls={listId}
              aria-activedescendant={shown[clamped] ? `${listId}-${clamped}` : undefined}
              aria-label="Search"
            />
          </div>
          <ul id={listId} role="listbox" className="palette-list" aria-label="Results">
            {shown.length === 0 && <li className="palette-empty">Nothing matches “{query}”.</li>}
            {shown.map((item, i) => {
              const header = i === 0 || shown[i - 1]?.group !== item.group ? item.group : null;
              return (
                <li key={item.id} role="presentation">
                  {header && <div className="label palette-group">{header}</div>}
                  <div
                    id={`${listId}-${i}`}
                    role="option"
                    aria-selected={i === clamped}
                    className="palette-item"
                    onMouseMove={() => setActive(i)}
                    onClick={() => choose(item)}
                  >
                    <span>{item.label}</span>
                    {item.hint && <span className="num muted">{item.hint}</span>}
                  </div>
                </li>
              );
            })}
          </ul>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
