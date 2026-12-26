// The Compose Stacks page's address: the list's filters, and the Stack open
// beside the list, as #Compose%20stacks?stack=<id>&…. Without stack= the
// page shows the list alone.
import { pageHash } from "../../lib/workspaces";
import { format, parse, type Filters } from "./filters";

const PAGE_HASH = pageHash("Compose stacks");

const queryOf = (hash: string) => {
  const [page, query = ""] = hash.split("?");
  return page === PAGE_HASH ? query : null;
};

/** onStacksPage says whether an address is the Compose Stacks page's. */
export const onStacksPage = (hash: string) => queryOf(hash) !== null;

export const filtersOf = (hash: string) => parse(queryOf(hash) ?? "");

/** stackOf is the Stack an address opens, or "" for the list alone. */
export const stackOf = (hash: string) =>
  new URLSearchParams(queryOf(hash) ?? "").get("stack") ?? "";

/** stacksHash is the link of the page with these filters and this Stack. */
export function stacksHash(stack = "", filters?: Filters) {
  const query = [
    stack && "stack=" + encodeURIComponent(stack),
    filters && format(filters),
  ]
    .filter(Boolean)
    .join("&");
  return PAGE_HASH + (query ? "?" + query : "");
}
