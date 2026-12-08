// Whether the sidebar is collapsed to a rail of icons. The choice follows
// the account (lib/sections.ts saves it with the person's sections); this
// browser keeps a copy so the pre-paint script (boot/appearance.ts) can set
// it before the first paint, and the page does not jump. It imports
// nothing, so that script stays small.
export const sidebarKey = "wmi.sidebar";
export const sidebarEvent = "wmi-sidebar";

export function storedSidebarCollapsed(): boolean {
  try {
    return localStorage.getItem(sidebarKey) === "collapsed";
  } catch {
    return false;
  }
}

// setSidebarAttribute marks <html> so the stylesheet draws the rail.
export function setSidebarAttribute(root: HTMLElement, collapsed: boolean) {
  if (collapsed) root.dataset.sidebar = "collapsed";
  else delete root.dataset.sidebar;
}

// applySidebarCollapsed keeps the choice in this browser, applies it and
// tells the app.
export function applySidebarCollapsed(collapsed: boolean) {
  try {
    localStorage.setItem(sidebarKey, collapsed ? "collapsed" : "expanded");
  } catch {
    // Private windows may refuse storage; the account still keeps it.
  }
  setSidebarAttribute(document.documentElement, collapsed);
  window.dispatchEvent(new Event(sidebarEvent));
}
