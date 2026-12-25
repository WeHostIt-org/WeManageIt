// Searching and narrowing a list of workspaces and their pages, for the
// tables that set something on each (Sections, AI Permissions).
export type SectionEntry = {
  key: string;
  title: string;
  pages: { key: string; title: string }[];
};

// filterSections keeps the pages whose title matches, or every page of a
// workspace whose own title matches. Every word must match. keep, when
// given, drops the rows it refuses (such as rows with nothing set). A
// workspace stays while one of its pages does, so a page is never shown
// without the workspace it is in.
export function filterSections<E extends SectionEntry>(
  entries: E[],
  query: string,
  workspace = "",
  keep?: (key: string) => boolean,
): E[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const has = (text: string) =>
    words.every((w) => text.toLowerCase().includes(w));
  return entries.flatMap((e) => {
    if (workspace && e.key !== workspace) return [];
    const pages = e.pages.filter(
      (p) => has(e.title + " " + p.title) && (!keep || keep(p.key)),
    );
    const own = has(e.title) && (!keep || keep(e.key));
    return own || pages.length ? [{ ...e, pages }] : [];
  });
}
