import * as Dialog from "@radix-ui/react-dialog";
import { IconX } from "@tabler/icons-react";
import { useState, type FormEvent, type ReactNode } from "react";
import { ApiError } from "../lib/api";

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  children: ReactNode;
  /** The exact text the user must type to enable the action. */
  phrase: string;
  action: string;
  onConfirm: () => Promise<void>;
}

/** A destructive action that is only enabled once the user types a phrase. */
export function TypedConfirm({
  open,
  onOpenChange,
  title,
  children,
  phrase,
  action,
  onConfirm,
}: Props) {
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const change = (next: boolean) => {
    if (!next) {
      setTyped("");
      setError(null);
    }
    onOpenChange(next);
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (typed !== phrase || busy) return;
    setBusy(true);
    setError(null);
    try {
      await onConfirm();
      change(false);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "The request failed. Try again.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog.Root open={open} onOpenChange={change}>
      <Dialog.Portal>
        <Dialog.Overlay className="scrim" />
        <Dialog.Content className="sheet panel">
          <div className="panel-header">
            <Dialog.Title asChild>
              <h2 className="label">{title}</h2>
            </Dialog.Title>
            <Dialog.Close className="btn btn-ghost btn-icon" aria-label="Close">
              <IconX size={16} aria-hidden="true" />
            </Dialog.Close>
          </div>
          <form className="panel-body confirm-body" onSubmit={(e) => void submit(e)}>
            <Dialog.Description asChild>
              <div className="confirm-text">{children}</div>
            </Dialog.Description>
            <label className="field">
              <span>
                Type <strong className="num">{phrase}</strong> to confirm
              </span>
              <input
                className="input"
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
                autoComplete="off"
                spellCheck={false}
                autoFocus
              />
            </label>
            {error && (
              <p className="field-error" role="alert">
                {error}
              </p>
            )}
            <div className="confirm-actions">
              <Dialog.Close className="btn">Cancel</Dialog.Close>
              <button type="submit" className="btn btn-danger" disabled={typed !== phrase || busy}>
                {busy ? "Working…" : action}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
