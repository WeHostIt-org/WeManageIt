import { useEffect, useState } from "react";
import { ExternalLink, RefreshCw } from "lucide-react";
import { ErrorBox } from "../../components/ui";
import { Panel, ResourceHeader, Status } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { api, message, type Environment, type User } from "../../lib/api";
import { AddressForm, pageFor } from "./AddPage";
import {
  containerState,
  hostOf,
  loadBoards,
  sourceLabels,
  useScans,
  type Board,
  type Link,
  type Policy,
  type ServerScan,
  type WebApp,
} from "./model";

const addressWords: Record<string, string> = {
  saved: "saved address",
  endpoint: "from the server's endpoint",
  core: "WeManageIt's own host, since the server is its local engine",
};

// WebApps lists every web interface found on the servers the person can
// read, to open directly or add to a board.
export default function WebApps({
  user,
  environments,
  onOpenContainer,
}: {
  user: User;
  environments: Environment[];
  onOpenContainer: (environmentId: string, container: string) => void;
}) {
  const { scans, rescan } = useScans(environments, 0);
  const [boards, setBoards] = useState<Board[]>([]);
  const [policy, setPolicy] = useState<Policy | null>(null);
  const [editing, setEditing] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const admin = user.role === "admin";
  useEffect(() => {
    loadBoards()
      .then(setBoards)
      .catch(() => setBoards([]));
    api<Policy>("/web-views/settings")
      .then(setPolicy)
      .catch(() => setPolicy(null));
  }, []);
  async function addTo(
    board: Board | null,
    app: WebApp,
    scan: ServerScan,
    l: Link,
  ) {
    setError("");
    setNotice("");
    try {
      const item = await pageFor(l.url, app.name, policy, {
        environmentId: scan.environment.id,
        container: app.container,
        via: l.source,
      });
      if (board) {
        await api(`/web-views/boards/${board.id}`, "PUT", {
          name: board.name,
          layout: board.layout,
          items: [...board.items.map(({ blocked: _, ...i }) => i), item],
          version: board.version,
        });
      } else {
        await api("/web-views/boards", "POST", {
          name: "My board",
          items: [item],
        });
      }
      setBoards(await loadBoards());
      setNotice(`${app.name} added to ${board?.name ?? "My board"}`);
    } catch (e) {
      setError(message(e));
    }
  }
  const found = (scans ?? []).reduce(
    (n, s) => n + (s.discovery?.apps.length ?? 0),
    0,
  );
  return (
    <div className="workspace-page wv-page">
      <ResourceHeader
        title="Web apps"
        meta={
          scans
            ? `${found} web interface${found === 1 ? "" : "s"} on ${scans.length} server${scans.length === 1 ? "" : "s"}`
            : "Looking for web interfaces…"
        }
        actions={
          <button type="button" onClick={rescan}>
            <RefreshCw size={16} aria-hidden="true" />
            Search again
          </button>
        }
      />
      <p className="wv-lede">
        Found from published ports, Traefik, Caddy and Homepage labels, a{" "}
        <code>wemanageit.web.url</code> label and Pangolin routes. Add a{" "}
        <code>wemanageit.web.url</code> label to a container to name its address
        yourself.
      </p>
      <ErrorBox error={error} />
      {notice && (
        <p className="wv-notice" role="status">
          {notice}
        </p>
      )}
      {scans?.length === 0 && (
        <p className="wv-quiet">There are no Docker servers to search.</p>
      )}
      {scans?.map((scan) => {
        const d = scan.discovery;
        return (
          <Panel
            key={scan.environment.id}
            title={scan.environment.name}
            flush
            meta={
              d?.address
                ? `Ports at ${d.address} (${addressWords[d.addressSource] ?? ""})`
                : d
                  ? "Address unknown"
                  : undefined
            }
            action={
              admin && d ? (
                <button
                  type="button"
                  className="text-button"
                  onClick={() =>
                    setEditing(
                      editing === scan.environment.id
                        ? ""
                        : scan.environment.id,
                    )
                  }
                >
                  {d.addressSource === "saved"
                    ? "Change address"
                    : "Set address"}
                </button>
              ) : undefined
            }
          >
            {editing === scan.environment.id && (
              <div className="wv-panel-note">
                <AddressForm
                  scan={scan}
                  initial={d?.addressSource === "saved" ? d.address : ""}
                  onSaved={() => {
                    setEditing("");
                    rescan();
                  }}
                />
                <p className="wv-quiet">
                  Leave it empty to go back to the endpoint's host.
                </p>
              </div>
            )}
            {scan.error && (
              <div className="wv-panel-note">
                <Status tone="unknown">Not checked: {scan.error}</Status>
              </div>
            )}
            {d?.notes.map((n) => (
              <p key={n} className="wv-panel-note wv-quiet">
                {n}
              </p>
            ))}
            {d && d.apps.length === 0 && (
              <p className="wv-panel-note wv-quiet">
                No containers here publish a web interface.
              </p>
            )}
            {d && d.apps.length > 0 && (
              <div
                className="table-scroll"
                tabIndex={0}
                role="region"
                aria-label={`Web apps on ${scan.environment.name}`}
              >
                <table>
                  <thead>
                    <tr>
                      <th scope="col">App</th>
                      <th scope="col">State</th>
                      <th scope="col">Addresses</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.apps.map((app) => {
                      const [tone, words] = containerState(app);
                      const best =
                        app.urls.find(
                          (l) => l.allowed && l.source !== "port",
                        ) ?? app.urls.find((l) => l.allowed);
                      return (
                        <tr key={app.containerId || app.container}>
                          <th scope="row">
                            <button
                              type="button"
                              className="row-link"
                              onClick={() =>
                                onOpenContainer(
                                  scan.environment.id,
                                  app.container,
                                )
                              }
                            >
                              <span>
                                <strong>{app.name}</strong>
                                <small>
                                  {app.container} · {app.image}
                                </small>
                              </span>
                            </button>
                          </th>
                          <td>
                            <Status tone={tone}>{words}</Status>
                          </td>
                          <td>
                            <ul className="wv-addresses">
                              {app.urls.map((l) => (
                                <li key={l.url}>
                                  <span className="kind-tag">
                                    {l.source === "port"
                                      ? l.detail
                                      : sourceLabels[l.source]}
                                  </span>
                                  <a
                                    href={l.url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                  >
                                    {hostOf(l.url)}
                                    <ExternalLink
                                      size={13}
                                      aria-hidden="true"
                                    />
                                  </a>
                                  {!l.allowed && (
                                    <small className="wv-blocked">
                                      {l.blocked}
                                    </small>
                                  )}
                                </li>
                              ))}
                              {app.unaddressed.length > 0 && (
                                <li className="wv-quiet">
                                  Port{app.unaddressed.length === 1 ? "" : "s"}{" "}
                                  {app.unaddressed.join(", ")}: set the server's
                                  address to link{" "}
                                  {app.unaddressed.length === 1 ? "it" : "them"}
                                </li>
                              )}
                            </ul>
                          </td>
                          <td className="cell-actions">
                            {best && (
                              <RowMenu
                                label={app.name}
                                actions={[
                                  ...boards.map((b) => ({
                                    label: `Add to ${b.name}`,
                                    onSelect: () =>
                                      void addTo(b, app, scan, best),
                                    disabled: b.items.length >= 48,
                                    reason:
                                      b.items.length >= 48
                                        ? "A board holds up to 48 pages"
                                        : undefined,
                                  })),
                                  ...(boards.length === 0
                                    ? [
                                        {
                                          label: "Add to a new board",
                                          onSelect: () =>
                                            void addTo(null, app, scan, best),
                                        },
                                      ]
                                    : []),
                                ]}
                              />
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        );
      })}
    </div>
  );
}
