// Wiki links, kept apart from the Wiki itself so the shell can route to it
// without loading the documentation.
export type WikiRoute = { slug: string; anchor: string };

export const wikiHash = (slug = "", anchor = "") =>
  "#wiki" +
  (slug ? "/" + encodeURIComponent(slug) : "") +
  (slug && anchor ? "/" + encodeURIComponent(anchor) : "");

// A section of the Wiki is #wiki/section/<section>, so no document may be
// called section (wiki/catalog.test.ts).
export const wikiSection = "section";
export const wikiSectionHash = (section: string) =>
  wikiHash(wikiSection, section);

// The last page read in this browser, for the Wiki home's "Pick up where you
// left off". Without storage there is none.
const lastKey = "wmi.wiki.last";
export function lastWikiPage() {
  try {
    return localStorage.getItem(lastKey) ?? "";
  } catch {
    return "";
  }
}
export function rememberWikiPage(slug: string) {
  try {
    localStorage.setItem(lastKey, slug);
  } catch {
    // Private windows may refuse storage; the shortcut is left out.
  }
}

// wikiFromLocation reads a Wiki link: #wiki, #wiki/section/<section>,
// #wiki/<page> or #wiki/<page>/<heading>.
export function wikiFromLocation(): WikiRoute | null {
  if (location.hash !== "#wiki" && !location.hash.startsWith("#wiki/"))
    return null;
  try {
    const [, slug = "", anchor = ""] = location.hash
      .slice(1)
      .split("/")
      .map(decodeURIComponent);
    return { slug, anchor };
  } catch {
    return { slug: "", anchor: "" };
  }
}
