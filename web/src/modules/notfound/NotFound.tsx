import { Empty } from "../../components/ui";
import { searchEverything } from "../../lib/searchEverything";
import "./notfound.css";

/** shownPath is the address as the sentence shows it: whole when short,
 * otherwise its start and end around an ellipsis, so a very long address
 * cannot fill the page. The title keeps the whole address. */
export function shownPath(path: string, max = 80) {
  const chars = Array.from(path);
  if (chars.length <= max) return path;
  const end = Math.floor((max - 1) / 3);
  return (
    chars.slice(0, max - 1 - end).join("") + "…" + chars.slice(-end).join("")
  );
}

// NotFound stands in the page area, inside the usual sidebar and top bar,
// when the address names no page. The address shows as text in code style
// inside the sentence, wrapping anywhere; a very long one is shortened.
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
          {shownPath(path)}
        </code>
        . It may have moved, or the link may be mistyped.
      </Empty>
    </div>
  );
}
