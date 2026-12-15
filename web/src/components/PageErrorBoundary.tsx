import { Component, type ErrorInfo, type ReactNode } from "react";
import { NoSignal } from "./NoSignal";

interface Props {
  /** Changing the key (the route) clears a previous error. */
  resetKey: string;
  children: ReactNode;
}

interface State {
  error: Error | null;
  key: string;
}

/** Keeps a crash in one screen from blanking the whole dashboard. */
export class PageErrorBoundary extends Component<Props, State> {
  override state: State = { error: null, key: this.props.resetKey };

  static getDerivedStateFromError(error: Error): Partial<State> {
    return { error };
  }

  static getDerivedStateFromProps(props: Props, state: State): Partial<State> | null {
    return props.resetKey === state.key ? null : { error: null, key: props.resetKey };
  }

  override componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error("screen failed to render", error, info.componentStack);
  }

  override render(): ReactNode {
    if (!this.state.error) return this.props.children;
    return (
      <div className="page">
        <NoSignal word="FAULT" title="This screen failed to render">
          <p>
            The rest of the dashboard still works. Reload the page to try again; if it keeps
            happening, the server and dashboard versions may not match.
          </p>
          <button type="button" className="btn" onClick={() => window.location.reload()}>
            Reload
          </button>
        </NoSignal>
      </div>
    );
  }
}
