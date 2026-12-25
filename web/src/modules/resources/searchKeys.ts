// The keys and the event that open the search, whichever dialog shows it
// (the palette or the workspace switcher): Ctrl/Cmd+K, / when not typing,
// and another search box handing its query over (lib/searchEverything.ts).
import { useEffect, useRef } from "react";
import { searchEverythingEvent } from "../../lib/searchEverything";

/** open gets the query handed over, if any, and whether the key was
 * Ctrl/Cmd+K, which a dialog may also close with. */
export function useSearchKeys(
  open: (query?: string, toggle?: boolean) => void,
) {
  const latest = useRef(open);
  latest.current = open;
  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      const typing =
        e.target instanceof HTMLElement &&
        (e.target.isContentEditable ||
          ["INPUT", "TEXTAREA", "SELECT"].includes(e.target.tagName));
      if (
        (e.key.toLowerCase() === "k" && (e.ctrlKey || e.metaKey)) ||
        // A page with a search of its own (the Wiki) has already taken "/".
        (e.key === "/" &&
          !e.defaultPrevented &&
          !typing &&
          !e.ctrlKey &&
          !e.metaKey &&
          !e.altKey)
      ) {
        e.preventDefault();
        latest.current(undefined, e.key !== "/");
      }
    };
    const handed = (e: Event) =>
      latest.current(String((e as CustomEvent).detail ?? ""));
    window.addEventListener("keydown", keys);
    window.addEventListener(searchEverythingEvent, handed);
    return () => {
      window.removeEventListener("keydown", keys);
      window.removeEventListener(searchEverythingEvent, handed);
    };
  }, []);
}
