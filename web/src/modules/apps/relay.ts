import { message } from "../../lib/api";

// Info is what the page around an app knows about it.
export type Info = {
  id: string;
  name: string;
  path: string;
  build: string;
  preview: boolean;
  version: number;
  backends: string[];
  tables: string[];
  user: {
    username: string;
    anonymous: boolean;
    guest?: boolean;
    displayName?: string;
    groups: string[];
    role: string;
  };
  workspace: { id: string; name: string };
};
export type Call = { op: string; id?: unknown; [key: string]: unknown };
export type Reply = { ok: boolean; result?: unknown; error?: string };

// own are the parts of an address that are WeManageIt's, not the app's.
const own = new Set(["preview", "bare"]);
export const appQuery = (search: string) =>
  Object.fromEntries(
    [...new URLSearchParams(search)].filter(([k]) => !own.has(k)),
  );

export async function postApp(url: string, body: unknown): Promise<Reply> {
  const res = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: JSON.stringify(body),
  });
  const out = await res.json();
  return res.ok
    ? { ok: true, result: out.result }
    : { ok: false, error: out.error ?? res.statusText };
}

// appRelay answers what an app asks the page around it: who uses it, where
// it is, and its backends, queries and tables, called with the viewer's
// session, which the app itself never holds.
export function appRelay(info: Info) {
  const base = `/app-api/${encodeURIComponent(info.path)}`;
  const preview = info.preview ? info.build : "";
  return async (d: Call): Promise<Reply> => {
    try {
      switch (d.op) {
        case "user":
          return { ok: true, result: info.user };
        case "context":
          return {
            ok: true,
            result: {
              user: info.user,
              workspace: info.workspace,
              url: {
                path: location.pathname,
                query: appQuery(location.search),
              },
            },
          };
        case "url": {
          const next = new URLSearchParams(
            [...new URLSearchParams(location.search)].filter(([k]) =>
              own.has(k),
            ),
          );
          for (const [k, v] of Object.entries(
            (d.query ?? {}) as Record<string, unknown>,
          ))
            if (!own.has(k)) next.set(k, String(v));
          const text = next.toString();
          history.replaceState(
            null,
            "",
            location.pathname + (text && "?" + text),
          );
          return { ok: true };
        }
        case "link": {
          const href = String(d.href);
          if (!/^(https?:|mailto:|\/)/i.test(href))
            throw new Error("This is not an address");
          open(href, "_blank", "noopener,noreferrer");
          return { ok: true };
        }
        case "backend":
        case "query":
          return await postApp(
            `${base}/${d.op === "query" ? "queries" : "backends"}/${encodeURIComponent(String(d.name))}`,
            { args: d.args ?? {}, preview },
          );
        case "table":
          return await postApp(
            `${base}/tables/${encodeURIComponent(String(d.table))}`,
            { action: d.action, query: d.query ?? {} },
          );
      }
      throw new Error("Unknown request " + d.op);
    } catch (e) {
      return { ok: false, error: message(e) };
    }
  };
}
