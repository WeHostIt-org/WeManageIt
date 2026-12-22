import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import {
  beginForeground,
  markUserAction,
  pendingCount,
  subscribePending,
} from "../lib/loading";
import { LoadingPlaceholder, type SkeletonKind } from "./Skeleton";

/** The bar waits this long before showing, so fast loads do not flash it… */
export const SHOW_DELAY = 300;
/** …and once shown stays at least this long, so it does not flicker. */
export const MIN_VISIBLE = 500;

/** nextVisibility decides the bar's state: given whether work is pending,
 * whether the bar shows, and for how long either has been so, it returns
 * whether the bar should show now, or in how many ms to ask again. */
export function nextVisibility(
  busy: boolean,
  shown: boolean,
  busyFor: number,
  shownFor: number,
): { show: boolean; recheck?: number } {
  if (busy) {
    if (shown) return { show: true };
    if (busyFor >= SHOW_DELAY) return { show: true };
    return { show: false, recheck: SHOW_DELAY - busyFor };
  }
  if (shown && shownFor < MIN_VISIBLE)
    return { show: true, recheck: MIN_VISIBLE - shownFor };
  return { show: false };
}

const clock = () => performance.now();

/** TopProgress is the 3px bar under the app header that shows while a
 * page loads or a request someone started is in flight (lib/loading.ts). */
export function TopProgress() {
  const pending = useSyncExternalStore(subscribePending, pendingCount, () => 0);
  const [shown, setShown] = useState(false);
  const busySince = useRef(0);
  const shownSince = useRef(0);
  const busy = pending > 0;
  useEffect(() => {
    if (busy && !busySince.current) busySince.current = clock();
    if (!busy) busySince.current = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const decide = () => {
      const t = clock();
      const next = nextVisibility(
        busy,
        shown,
        busySince.current ? t - busySince.current : 0,
        shownSince.current ? t - shownSince.current : 0,
      );
      if (next.show !== shown) {
        shownSince.current = next.show ? t : 0;
        setShown(next.show);
      }
      if (next.recheck !== undefined) timer = setTimeout(decide, next.recheck);
    };
    decide();
    return () => clearTimeout(timer);
  }, [busy, shown]);
  return (
    <div className="top-progress-track">
      {shown && (
        <div className="top-progress" role="progressbar" aria-label="Loading">
          <span />
        </div>
      )}
    </div>
  );
}

/** RouteLoading is the fallback while a page's code loads: it shows the
 * page's skeleton and keeps the top bar up. When it goes, the page's own
 * first requests still count as foreground. delayed keeps the skeleton
 * unseen for SHOW_DELAY, as the top bar is, so a page whose code is already
 * cached does not flash one; it takes its space from the start, so what is
 * below (the footer) does not jump up and down again. */
export function RouteLoading({
  label,
  kind = "table",
  delayed = false,
}: {
  label: string;
  kind?: SkeletonKind;
  delayed?: boolean;
}) {
  const [show, setShow] = useState(!delayed);
  useEffect(() => {
    const end = beginForeground();
    const timer = show
      ? undefined
      : setTimeout(() => setShow(true), SHOW_DELAY);
    return () => {
      clearTimeout(timer);
      end();
      markUserAction();
    };
    // Runs once: the timer only ever turns the skeleton on.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <LoadingPlaceholder
      label={label}
      kind={kind}
      className={show ? "" : "held"}
    />
  );
}
