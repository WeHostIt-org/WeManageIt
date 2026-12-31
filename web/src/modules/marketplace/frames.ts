// Which page a frame section shows (plugin API 25, pluginkit/api25.go). The
// plugin's handler answers a path; the address is the connection's own, which
// an administrator entered, so a plugin cannot choose the site. Where that site
// sends the frame afterwards is not checked: the browser does not tell.
import { ownHost } from "../webviews/model";

export type FrameAnswer = {
  // The path to show, or none with a note that says why.
  page?: unknown;
  // The path the button opens in a new tab; page without it.
  open?: unknown;
  note?: unknown;
};

// Addresses are the settings that are no secret of every connection, by id;
// a plugin with one connection has it under "".
export type Addresses = Record<string, Record<string, string> | undefined>;

/** addressOf is a connection's own address, never another connection's. */
export function addressOf(
  all: Addresses,
  connection: string,
  field: string | undefined,
): string | undefined {
  return all[connection]?.[field ?? ""];
}

/** pageAt is a path on an address, or "" for anything that leaves it. */
export function pageAt(address: string | undefined, path: unknown): string {
  if (typeof path !== "string" || !path.startsWith("/")) return "";
  try {
    const base = new URL(address ?? "");
    if (!/^https?:$/.test(base.protocol)) return "";
    const url = new URL(path, base.origin);
    return url.origin === base.origin && !url.username ? url.href : "";
  } catch {
    return "";
  }
}

/** framed is what a frame section shows: a page, or a note. open is the
 * page for a new tab, in both cases when there is one. */
export function framed(
  address: string | undefined,
  answer: unknown,
  here: { hostname: string; protocol: string } = location,
): { page: string; open: string; note: string } {
  const a = (answer && typeof answer === "object" ? answer : {}) as FrameAnswer,
    page = pageAt(address, a.page),
    open = pageAt(address, a.open) || page,
    none = (note: string) => ({ page: "", open, note });
  if (!address) return none("Its connection has no address yet.");
  if (!page)
    return none(
      typeof a.note === "string" && a.note
        ? a.note
        : "There is nothing to show here at the moment.",
    );
  // On WeManageIt's own host the page could act as the person here.
  if (ownHost(page, here.hostname))
    return none(
      "This page is on the same host as WeManageIt, so it can only open in its own tab.",
    );
  if (here.protocol === "https:" && page.startsWith("http:"))
    return none(
      "Browsers do not show http:// pages inside WeManageIt when it is served over https://, so it can only open in its own tab.",
    );
  return { page, open, note: "" };
}
