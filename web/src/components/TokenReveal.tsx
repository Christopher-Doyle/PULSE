import { CopyButton } from "./CopyButton";
import { formatDateTime } from "../lib/format";
import "./token-reveal.css";

interface Props {
  token: string;
  command: string;
  expiresAt: string;
  onDone?: () => void;
}

/** A freshly created registration token, shown once with its command. */
export function TokenReveal({ token, command, expiresAt, onDone }: Props) {
  return (
    <div className="token-reveal" role="status">
      <p>
        <strong>Copy this command now.</strong> The token is shown only once and cannot be retrieved
        later.
      </p>
      <pre className="num token-command">{command}</pre>
      <div className="token-actions">
        <CopyButton text={command} label="Copy command" />
        <CopyButton text={token} label="Copy token only" />
        {onDone && (
          <button type="button" className="btn btn-ghost" onClick={onDone}>
            Done
          </button>
        )}
      </div>
      <p className="muted">
        Expires <span className="num">{formatDateTime(expiresAt)}</span>.
      </p>
    </div>
  );
}
