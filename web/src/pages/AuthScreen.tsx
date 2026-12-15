import { useState, type FormEvent } from "react";
import { useSession } from "../app/contexts";
import { api, ApiError } from "../lib/api";
import { matrixDots } from "../lib/matrix";
import "./auth.css";

type Mode = "setup" | "login";

const COPY: Record<Mode, { title: string; intro: string; action: string; busy: string }> = {
  setup: {
    title: "Create the owner account",
    intro:
      "This server has no owner yet. The owner can register agents, change retention and delete data. There is one owner per server.",
    action: "Create owner",
    busy: "Creating owner…",
  },
  login: {
    title: "Sign in",
    intro: "Sign in as the owner of this PULSE server.",
    action: "Sign in",
    busy: "Signing in…",
  },
};

function Wordmark() {
  const { dots, cols } = matrixDots("PULSE");
  const pitch = 5;
  return (
    <svg
      className="auth-mark"
      viewBox={`-2 -2 ${cols * pitch + 4} ${7 * pitch + 4}`}
      width={cols * pitch + 4}
      role="img"
      aria-label="PULSE"
    >
      {dots.map(([x, y]) => (
        <circle key={`${x}-${y}`} cx={x * pitch} cy={y * pitch} r={1.6} />
      ))}
    </svg>
  );
}

export function AuthScreen({ mode }: { mode: Mode }) {
  const { setSession } = useSession();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [setupCode, setSetupCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ApiError | Error | null>(null);
  const copy = COPY[mode];

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const s =
        mode === "setup"
          ? await api.setup(username, password, setupCode)
          : await api.login(username, password);
      setSession(s);
    } catch (err) {
      setError(err instanceof Error ? err : new Error("Something went wrong."));
    } finally {
      setBusy(false);
    }
  };

  const apiErr = error instanceof ApiError ? error : null;
  const userErr = apiErr?.fieldError("username");
  const passErr = apiErr?.fieldError("password");
  const codeErr = apiErr?.fieldError("setup_code");
  const formErr = error && !userErr && !passErr && !codeErr ? error.message : null;

  return (
    <main className="auth">
      <form className="auth-panel panel" onSubmit={submit} noValidate>
        <Wordmark />
        <h1>{copy.title}</h1>
        <p className="muted">{copy.intro}</p>

        {mode === "setup" && (
          <div className="field">
            <label className="label" htmlFor="setup-code">
              Setup code
            </label>
            <input
              id="setup-code"
              className="input setup-code"
              autoComplete="off"
              spellCheck={false}
              value={setupCode}
              onChange={(e) => setSetupCode(e.target.value)}
              aria-invalid={!!codeErr}
              aria-describedby={codeErr ? "setup-code-error" : "setup-code-hint"}
              required
            />
            {codeErr ? (
              <span id="setup-code-error" className="field-error">
                Setup code {codeErr}
              </span>
            ) : (
              <span id="setup-code-hint" className="muted field-hint">
                The server wrote it to setup-code.txt in its data folder and logged the file&rsquo;s
                path when it started.
              </span>
            )}
          </div>
        )}

        <div className="field">
          <label className="label" htmlFor="username">
            Username
          </label>
          <input
            id="username"
            className="input"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            aria-invalid={!!userErr}
            aria-describedby={
              userErr ? "username-error" : mode === "setup" ? "username-hint" : undefined
            }
            required
          />
          {userErr ? (
            <span id="username-error" className="field-error">
              {userErr}
            </span>
          ) : (
            mode === "setup" && (
              <span id="username-hint" className="muted field-hint">
                Lower-case letters, digits, dot, dash or underscore; up to 32 characters.
              </span>
            )
          )}
        </div>

        <div className="field">
          <label className="label" htmlFor="password">
            Password
          </label>
          <input
            id="password"
            className="input"
            type="password"
            autoComplete={mode === "setup" ? "new-password" : "current-password"}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            aria-invalid={!!passErr}
            aria-describedby={
              passErr ? "password-error" : mode === "setup" ? "password-hint" : undefined
            }
            required
          />
          {passErr ? (
            <span id="password-error" className="field-error">
              {passErr}
            </span>
          ) : (
            mode === "setup" && (
              <span id="password-hint" className="muted field-hint">
                At least 12 characters. A short sentence works well.
              </span>
            )
          )}
        </div>

        {formErr && (
          <p className="field-error" role="alert">
            {formErr}
          </p>
        )}

        <button type="submit" className="btn btn-primary auth-submit" disabled={busy}>
          {busy ? copy.busy : copy.action}
        </button>
      </form>
    </main>
  );
}
