import * as Dialog from "@radix-ui/react-dialog";
import { IconX } from "@tabler/icons-react";
import { CHORDS } from "./shortcuts";

const ROWS: { keys: string[]; label: string }[] = [
  { keys: ["Ctrl", "K"], label: "Jump to a screen, device or metric" },
  ...CHORDS.map((c) => ({ keys: ["g", c.key], label: c.label })),
  { keys: ["?"], label: "Show this list" },
  { keys: ["Esc"], label: "Close a dialog" },
];

export function ShortcutSheet({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="scrim" />
        <Dialog.Content className="sheet panel" aria-describedby={undefined}>
          <div className="panel-header">
            <Dialog.Title asChild>
              <h2>Keyboard shortcuts</h2>
            </Dialog.Title>
            <Dialog.Close className="btn btn-ghost btn-icon" aria-label="Close">
              <IconX size={16} stroke={1.5} aria-hidden="true" />
            </Dialog.Close>
          </div>
          <dl className="shortcut-list panel-body">
            {ROWS.map((r) => (
              <div key={r.label} className="shortcut-row">
                <dt>
                  {r.keys.map((k) => (
                    <kbd key={k}>{k}</kbd>
                  ))}
                </dt>
                <dd>{r.label}</dd>
              </div>
            ))}
          </dl>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
