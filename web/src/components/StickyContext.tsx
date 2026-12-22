// StickyContext keeps a long page's target in view: once the element it
// watches (the page's header) has scrolled away, a slim bar at the top of
// the window names the resource and where it is. It repeats the header, so
// it is hidden from screen readers and holds no controls.
import { useEffect, useState, type RefObject } from "react";

export function ContextLine({
  title,
  kind,
  where = [],
}: {
  title: string;
  kind?: string;
  /** where is the path to it: its server, environment or cluster. */
  where?: string[];
}) {
  return (
    <div className="context-line">
      {where.length > 0 && (
        <span className="context-where" title={where.join(" / ")}>
          {where.join(" / ")} /
        </span>
      )}
      <strong title={title}>{title}</strong>
      {kind && <span className="kind-tag">{kind}</span>}
    </div>
  );
}

export function StickyContext({
  watch,
  ...line
}: {
  watch: RefObject<HTMLElement | null>;
  title: string;
  kind?: string;
  where?: string[];
}) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (!watch.current) return;
    const seen = new IntersectionObserver(([e]) =>
      setShown(!e.isIntersecting && e.boundingClientRect.bottom <= 0),
    );
    seen.observe(watch.current);
    return () => seen.disconnect();
  }, [watch]);
  return (
    <div className="context-bar" aria-hidden="true">
      {shown && <ContextLine {...line} />}
    </div>
  );
}
