import { Link } from "react-router";
import { NoSignal } from "../components/NoSignal";

export function NotFound() {
  return (
    <div className="page">
      <NoSignal
        word="404"
        title="Nothing on this channel"
        action={<Link to="/">Go to the fleet overview</Link>}
      >
        <p>This address does not match a PULSE screen.</p>
      </NoSignal>
    </div>
  );
}
