import { Empty } from "../../components/ui";
import { searchEverything } from "../../lib/searchEverything";
import "./notfound.css";

// NotFound stands in the page area, inside the usual sidebar and top bar,
// when the address names no page. The address shows as text in code style
// and wraps anywhere, however long.
export default function NotFound({
  path,
  homeLabel,
  onHome,
}: {
  path: string;
  /** homeLabel names the start page the button opens: "Go To Dashboard". */
  homeLabel: string;
  onHome: () => void;
}) {
  return (
    <div className="not-found">
      <Empty
        title="Page Not Found"
        action={
          <button type="button" className="primary" onClick={onHome}>
            {homeLabel}
          </button>
        }
        secondary={
          <button type="button" onClick={() => searchEverything("")}>
            Search
          </button>
        }
      >
        Nothing lives at{" "}
        <code className="not-found-path" title={path}>
          {path}
        </code>
        . It may have moved, or the link may be mistyped.
      </Empty>
    </div>
  );
}
