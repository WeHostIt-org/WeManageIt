// Wiki links, kept apart from the Wiki itself so the shell can route to it
// without loading the documentation.
export type WikiRoute = { slug: string; anchor: string };

export const wikiHash = (slug = "", anchor = "") =>
  "#wiki" +
  (slug ? "/" + encodeURIComponent(slug) : "") +
  (slug && anchor ? "/" + encodeURIComponent(anchor) : "");

// wikiFromLocation reads a Wiki link: #wiki, #wiki/<page> or
// #wiki/<page>/<heading>.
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
