// The sidebar's map of every workspace (components/NavMap.tsx): which
// groups and pages a filter keeps, and which groups this browser has open.
export type MapPage = {
  key: string;
  title: string;
  // words also find the page: its other names and keywords.
  words: string[];
};
export type MapGroup<P extends MapPage = MapPage> = {
  key: string;
  title: string;
  pages: P[];
};

/** filterMap keeps the pages every word of the filter names, by the page,
 * its keywords or its workspace. A workspace named by itself keeps all its
 * pages. Nothing typed keeps everything. */
export function filterMap<P extends MapPage, G extends MapGroup<P>>(
  groups: G[],
  filter: string,
): G[] {
  const words = filter.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return groups;
  return groups
    .map((g) => ({
      ...g,
      pages: g.pages.filter((p) => {
        const text = [g.title, p.title, ...p.words].join(" ").toLowerCase();
        return words.every((w) => text.includes(w));
      }),
    }))
    .filter((g) => g.pages.length > 0);
}

const hiddenKey = "wmi.nav.map.hidden";
/** Whether this browser keeps the map folded away under its heading. */
export function mapHidden(): boolean {
  try {
    return localStorage.getItem(hiddenKey) === "1";
  } catch {
    return false;
  }
}
export function keepMapHidden(hidden: boolean) {
  try {
    if (hidden) localStorage.setItem(hiddenKey, "1");
    else localStorage.removeItem(hiddenKey);
  } catch {
    // It shows again on the next visit.
  }
}

const openKey = "wmi.nav.map";
export function openGroups(): string[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(openKey) ?? "[]");
    return Array.isArray(v)
      ? v.filter((x): x is string => typeof x === "string")
      : [];
  } catch {
    return [];
  }
}
export function keepOpenGroups(keys: string[]) {
  try {
    localStorage.setItem(openKey, JSON.stringify(keys));
  } catch {
    // They start closed again on the next visit.
  }
}
