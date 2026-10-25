import { useMemo, useRef, useState, type FormEvent } from "react";
import { Check, Globe, Plus, RefreshCw, Search } from "lucide-react";
import { Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import { api, message } from "../../lib/api";
import {
  asURL,
  containerState,
  hostOf,
  monogram,
  newId,
  probe,
  sourceLabels,
  type Item,
  type Link,
  type Policy,
  type ServerScan,
  type Source,
  type WebApp,
} from "./model";

// pageFor turns an address into a new board item, with the title and icon
// Core finds when it may check pages.
export async function pageFor(
  url: string,
  fallbackTitle: string,
  policy: Policy | null,
  source?: Source,
): Promise<Item> {
  const checked = policy?.probe ? await probe(url) : null;
  return {
    id: newId(),
    url,
    title: (checked?.title || fallbackTitle || hostOf(url)).slice(0, 120),
    icon: checked?.icon || "",
    source,
    w: 6,
    h: 8,
    sandbox: "standard",
    zoom: 100,
    refresh: 0,
  };
}

export function AddressForm({
  scan,
  initial = "",
  onSaved,
}: {
  scan: ServerScan;
  initial?: string;
  onSaved: () => void;
}) {
  const [address, setAddress] = useState(initial);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        `/environments/${encodeURIComponent(scan.environment.id)}/web-address`,
        "PUT",
        { address },
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="wv-address" onSubmit={save}>
      <label>
        <span>Address browsers reach {scan.environment.name} at</span>
        <input
          value={address}
          onChange={(e) => setAddress(e.target.value)}
          placeholder="nas.home.arpa or 192.168.1.20"
          required={!initial}
        />
      </label>
      <button type="submit" disabled={busy}>
        {busy ? "Saving…" : "Save Address"}
      </button>
      {error && (
        <p className="wv-inline-error" role="alert">
          {error}
        </p>
      )}
    </form>
  );
}

const matches = (app: WebApp, server: string, q: string) =>
  !q ||
  [
    app.name,
    app.container,
    app.image,
    app.project,
    app.service,
    server,
    ...app.urls.map((u) => u.url),
  ].some((v) => v.toLowerCase().includes(q));

// AddPage finds pages to embed: any address, or the web interfaces of
// containers on the servers the person can read.
export default function AddPage({
  boardName,
  scans,
  rescan,
  admin,
  policy,
  present,
  onAdd,
  onClose,
}: {
  boardName: string;
  scans: ServerScan[] | null;
  rescan: () => void;
  admin: boolean;
  policy: Policy | null;
  present: string[];
  onAdd: (item: Item) => Promise<void>;
  onClose: () => void;
}) {
  const [query, setQuery] = useState("");
  const [running, setRunning] = useState(true);
  const [server, setServer] = useState("");
  const [adding, setAdding] = useState("");
  const [added, setAdded] = useState<string[]>([]);
  const [error, setError] = useState("");
  const list = useRef<HTMLDivElement>(null);
  const typed = asURL(query);
  const q = typed ? "" : query.trim().toLowerCase();
  const visible = useMemo(
    () =>
      (scans ?? [])
        .filter((s) => !server || s.environment.id === server)
        .map((s) => ({
          scan: s,
          apps: (s.discovery?.apps ?? []).filter(
            (a) =>
              (!running || a.state === "running") &&
              matches(a, s.environment.name, q),
          ),
        })),
    [scans, server, running, q],
  );
  const total = visible.reduce((n, v) => n + v.apps.length, 0);
  const onBoard = new Set([...present, ...added]);

  async function add(url: string, title: string, source?: Source) {
    setAdding(url);
    setError("");
    try {
      await onAdd(await pageFor(url, title, policy, source));
      setAdded((a) => [...a, url]);
      if (typed) setQuery("");
    } catch (e) {
      setError(message(e));
    } finally {
      setAdding("");
    }
  }
  function linkButton(app: WebApp, scan: ServerScan, l: Link) {
    const here = onBoard.has(l.url);
    const label =
      l.source === "port"
        ? l.detail
        : `${sourceLabels[l.source]} ${hostOf(l.url)}`;
    return (
      <button
        key={l.url}
        type="button"
        className={"wv-link" + (here ? " is-added" : "")}
        disabled={!l.allowed || adding !== ""}
        title={l.blocked || l.url}
        aria-label={
          here
            ? `${app.name}: ${label}, already on ${boardName}. Add it again`
            : `Add ${app.name} at ${l.url}${l.blocked ? ". " + l.blocked : ""}`
        }
        onClick={() =>
          void add(l.url, app.name, {
            environmentId: scan.environment.id,
            container: app.container,
            via: l.source,
          })
        }
      >
        {adding === l.url ? (
          <span className="wv-spinner small" aria-hidden="true" />
        ) : here ? (
          <Check size={14} aria-hidden="true" />
        ) : (
          <Plus size={14} aria-hidden="true" />
        )}
        <span>{label}</span>
        {!l.likely && <small>maybe not web</small>}
      </button>
    );
  }
  return (
    <Modal title={`Add a Page to ${boardName}`} onClose={onClose} wide>
      <div className="wv-picker">
        <form
          className="wv-search"
          role="search"
          onSubmit={(e) => {
            e.preventDefault();
            if (typed) void add(typed, "");
          }}
        >
          <Search size={18} aria-hidden="true" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                list.current
                  ?.querySelector<HTMLButtonElement>("button")
                  ?.focus();
              }
            }}
            aria-label="Search containers, or paste an address"
            placeholder="Search containers, or paste an address such as grafana.lan:3000"
          />
        </form>
        <div className="wv-picker-filters">
          <label className="wv-check">
            <input
              type="checkbox"
              checked={running}
              onChange={(e) => setRunning(e.target.checked)}
            />
            Running only
          </label>
          {(scans?.length ?? 0) > 1 && (
            <select
              aria-label="Server"
              value={server}
              onChange={(e) => setServer(e.target.value)}
            >
              <option value="">All Servers</option>
              {scans!.map((s) => (
                <option key={s.environment.id} value={s.environment.id}>
                  {s.environment.name}
                </option>
              ))}
            </select>
          )}
          <button type="button" className="text-button" onClick={rescan}>
            <RefreshCw size={15} aria-hidden="true" />
            Search Again
          </button>
        </div>
        {error && (
          <p className="wv-inline-error" role="alert">
            {error}
          </p>
        )}
        <div className="wv-results" ref={list} aria-live="polite">
          {typed && (
            <div className="wv-typed">
              <span className="wv-icon wv-monogram" aria-hidden="true">
                <Globe size={16} />
              </span>
              <div>
                <strong>{hostOf(typed)}</strong>
                <small>{typed}</small>
              </div>
              <button
                type="button"
                className="primary"
                disabled={adding !== ""}
                onClick={() => void add(typed, "")}
              >
                {adding === typed ? "Checking the page…" : "Add This Page"}
              </button>
            </div>
          )}
          {!scans && (
            <p className="wv-quiet">
              Looking for web interfaces on your Servers…
            </p>
          )}
          {scans && scans.length === 0 && !typed && (
            <p className="wv-quiet">
              No Docker Servers to search. Paste any address above to add a
              page.
            </p>
          )}
          {visible.map(({ scan, apps }) => {
            const d = scan.discovery;
            const unaddressed = (d?.apps ?? []).filter(
              (a) => a.unaddressed.length > 0,
            ).length;
            return (
              <section key={scan.environment.id} className="wv-server">
                <header>
                  <h3>{scan.environment.name}</h3>
                  {d?.address && (
                    <span className="wv-quiet">
                      Ports open at {d.address}
                      {d.addressSource === "core" &&
                        " (this WeManageIt's host)"}
                    </span>
                  )}
                </header>
                {scan.error && (
                  <Status tone="unknown">Not checked: {scan.error}</Status>
                )}
                {d?.notes.map((n) => (
                  <p key={n} className="wv-quiet">
                    {n}
                  </p>
                ))}
                {d && !d.address && unaddressed > 0 && (
                  <div className="wv-address-needed">
                    <p>
                      {unaddressed === 1
                        ? "1 container publishes"
                        : `${unaddressed} containers publish`}{" "}
                      web ports here, but WeManageIt does not know the address
                      browsers use to reach this Server.
                    </p>
                    {admin ? (
                      <AddressForm scan={scan} onSaved={rescan} />
                    ) : (
                      <p className="wv-quiet">
                        An administrator can set it under Web apps.
                      </p>
                    )}
                  </div>
                )}
                {d && apps.length === 0 && !scan.error && (
                  <p className="wv-quiet">
                    {q || running
                      ? "Nothing matches here."
                      : "No web interfaces found."}
                  </p>
                )}
                <ul>
                  {apps.map((app) => {
                    const [tone, words] = containerState(app);
                    // Usual web ports and proxy routes first.
                    const shown = [...app.urls].sort(
                      (a, b) => Number(b.likely) - Number(a.likely),
                    );
                    return (
                      <li
                        key={app.containerId || app.container}
                        className="wv-app"
                      >
                        <span
                          className="wv-icon wv-monogram"
                          aria-hidden="true"
                        >
                          {monogram(app.name)}
                        </span>
                        <div className="wv-app-id">
                          <strong>{app.name}</strong>
                          <small>
                            {app.container}
                            {app.project &&
                              app.project !== app.container &&
                              ` · ${app.project}`}
                            {" · "}
                            {app.image}
                          </small>
                        </div>
                        <Status tone={tone}>{words}</Status>
                        <div className="wv-links">
                          {shown.map((l) => linkButton(app, scan, l))}
                          {shown.length === 0 && (
                            <span className="wv-quiet">
                              Ports {app.unaddressed.join(", ")} need the
                              Server's address
                            </span>
                          )}
                        </div>
                      </li>
                    );
                  })}
                </ul>
              </section>
            );
          })}
        </div>
        <footer className="wv-picker-foot">
          <span className="wv-quiet" role="status">
            {added.length > 0
              ? `${added.length} added to ${boardName}`
              : scans
                ? `${total} web interface${total === 1 ? "" : "s"} found`
                : ""}
          </span>
          <button type="button" onClick={onClose}>
            Done
          </button>
        </footer>
      </div>
    </Modal>
  );
}
