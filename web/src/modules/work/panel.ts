// The issue open beside a project's page: the address names it with
// ?issue=KEY, so it can be linked, reloaded and closed with Back.
import { isKey } from "./issueFields";

/** hashWith is an address with its query changed; an empty value takes a
 * parameter out. */
export function hashWith(hash: string, changes: Record<string, string>) {
  const [path, query = ""] = hash.replace(/^#/, "").split("?");
  const q = new URLSearchParams(query);
  for (const [k, v] of Object.entries(changes))
    if (v) q.set(k, v);
    else q.delete(k);
  const text = q.toString();
  return "#" + path + (text ? "?" + text : "");
}

/** besideOf is the key of the issue an address opens beside the page. */
export function besideOf(hash: string) {
  const key = new URLSearchParams(hash.split("?")[1] ?? "").get("issue") ?? "";
  return isKey(key) ? key.toUpperCase() : "";
}

/** besideNow keeps the open issue when a page rewrites its own address. */
export const besideNow = (): Record<string, string> => {
  const key = besideOf(location.hash);
  return key ? { issue: key } : {};
};

/** linkedIssue is the key an issue's own link opens, or empty. */
export const linkedIssue = (href: string | null) =>
  /^#work\/([A-Z][A-Z0-9]{1,9}-\d+)$/.exec(href ?? "")?.[1] ?? "";

/** usualPanel is the panel's share of a page nobody resized, in percent: a
 * third, but at least 25.5rem and at most 35rem. */
export function usualPanel(width: number, rem = 16) {
  if (width <= 0) return 34;
  const px = Math.min(Math.max(width * 0.34, 25.5 * rem), 35 * rem);
  return Math.min(Math.round((px / width) * 1000) / 10, 99);
}
