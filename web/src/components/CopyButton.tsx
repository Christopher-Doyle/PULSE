import { IconCheck, IconCopy } from "@tabler/icons-react";
import { useEffect, useState } from "react";

/** Copies text to the clipboard and confirms with an icon swap. */
export function CopyButton({ text, label }: { text: string; label: string }) {
  const [copied, setCopied] = useState(false);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(false), 1600);
    return () => clearTimeout(t);
  }, [copied]);

  return (
    <button
      type="button"
      className="btn"
      onClick={() => {
        navigator.clipboard.writeText(text).then(
          () => {
            setFailed(false);
            setCopied(true);
          },
          () => setFailed(true),
        );
      }}
    >
      <span className="swap" aria-hidden="true">
        <IconCopy size={14} className="icon-swap" data-leaving={copied} />
        <IconCheck size={14} className="icon-swap" data-leaving={!copied} />
      </span>
      {failed ? "Copy failed, select the text" : copied ? "Copied" : label}
      <span className="sr-only" aria-live="polite">
        {copied ? "Copied to the clipboard" : ""}
      </span>
    </button>
  );
}
