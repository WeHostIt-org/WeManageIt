// A tenant page's heading is the page's own name, so a panel that repeats it
// keeps its heading for screen readers only. On the platform's pages, where
// the same panels are tabs of a tenant, the heading shows.
import { createContext, useContext } from "react";

export const PageName = createContext("");

export function PanelTitle({
  id,
  children,
}: {
  id?: string;
  children: string;
}) {
  const same = useContext(PageName) === children;
  return (
    <h2 id={id} className={same ? "sr-only" : undefined}>
      {children}
    </h2>
  );
}
