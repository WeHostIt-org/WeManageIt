import { api } from "../../lib/api";

export type Server = {
  id: string;
  name: string;
  url: string;
  connectAddress: string;
  environmentId: string;
  dovecotService: string;
  reconcileHours: number;
  version: number;
  checkedAt: string | null;
  mailcowVersion: string;
  error: string;
  reconciledAt: string | null;
  links: number;
};

export type Kind = {
  id: string;
  title: string;
  group: string;
  get: string;
  for?: "domain" | "mailbox";
  add?: string;
  edit?: string;
  delete?: string;
  key?: string;
  object?: boolean;
  confirm?: boolean;
};

export type Catalog = { kinds: Kind[]; logs: string[] };

export type Message = { type: string; msg: unknown };

export type Row = Record<string, unknown>;

// Context every section receives: the server, the catalog and the domains
// and mailboxes forms offer.
export type Ctx = {
  server: Server;
  catalog: Catalog;
  domains: string[];
  mailboxes: string[];
  query: string;
  setQuery: (q: string) => void;
  refreshNames: () => void;
};

export const base = (s: Server) => `/mailcow/${s.id}`;

export function resources<T = Row[]>(s: Server, kind: string, forValue = "") {
  return api<T>(
    `${base(s)}/resources/${kind}` +
      (forValue ? "?for=" + encodeURIComponent(forValue) : ""),
  );
}

// messageText renders a mailcow message: text, or a key with arguments.
export function messageText(m: Message) {
  if (typeof m.msg === "string") return m.msg;
  if (Array.isArray(m.msg)) {
    const [key, ...args] = m.msg.map((x) =>
      typeof x === "string" ? x : JSON.stringify(x),
    );
    return args.length ? `${key}: ${args.join(", ")}` : (key ?? "");
  }
  return m.msg == null ? "" : JSON.stringify(m.msg);
}

export function summary(messages: Message[]) {
  return messages.map(messageText).filter(Boolean).join("; ");
}

export const str = (v: unknown) =>
  v == null ? "" : typeof v === "string" ? v : String(v);

// truthy reads mailcow's flags, which are 1/0, "1"/"0" or booleans.
export const truthy = (v: unknown) =>
  v === true || v === 1 || v === "1" || v === "yes" || v === "y";

// password makes a random 24-character password.
export function password() {
  const bytes = crypto.getRandomValues(new Uint8Array(18));
  return btoa(String.fromCharCode(...bytes))
    .replace(/\+/g, "-")
    .replace(/\//g, "_");
}

// Deep links: #Mailcow/<section>[/<sub-section>]?q=<query>&server=<id>.
export function readLocation() {
  const hash = location.hash.slice(1);
  const [path, search = ""] = hash.split("?");
  const parts = path.split("/").map((p) => {
    try {
      return decodeURIComponent(p);
    } catch {
      return "";
    }
  });
  const params = new URLSearchParams(search);
  return {
    section: parts[0] === "Mailcow" ? parts[1] || "" : "",
    sub: parts[0] === "Mailcow" ? parts[2] || "" : "",
    query: params.get("q") ?? "",
    server: params.get("server") ?? "",
  };
}

export function writeLocation(
  section: string,
  sub: string,
  query: string,
  server: string,
) {
  const params = new URLSearchParams();
  if (query) params.set("q", query);
  if (server) params.set("server", server);
  const q = params.toString();
  const hash =
    "#Mailcow/" +
    encodeURIComponent(section) +
    (sub ? "/" + encodeURIComponent(sub) : "") +
    (q ? "?" + q : "");
  if (location.hash !== hash) history.replaceState(null, "", hash);
}
