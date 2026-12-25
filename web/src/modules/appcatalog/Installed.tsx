import { ExternalLink } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { ListState } from "../../components/ListState";
import { Empty, TableWrap } from "../../components/ui";
import type { Read } from "../../lib/liststate";
import { openable, status, type Installation } from "./types";

/** openApp opens an app in a tab of its own that cannot reach this one. */
export const openApp = (url: string) =>
  window.open(url, "_blank", "noopener,noreferrer");

export default function Installed({
  read,
  onOpen,
  onBrowse,
}: {
  read: Read<Installation[]>;
  onOpen: (id: string) => void;
  onBrowse: () => void;
}) {
  return (
    <section className="rpanel" aria-labelledby="catalog-installed-title">
      <header>
        <h2 id="catalog-installed-title">Installed Apps</h2>
      </header>
      <ListState
        read={read}
        loading="Loading installed apps…"
        empty={
          <Empty
            title="No Apps Installed"
            action={
              <button type="button" className="primary" onClick={onBrowse}>
                Browse Apps
              </button>
            }
          >
            Apps you install from the catalog are listed here.
          </Empty>
        }
      >
        <TableWrap label="Installed apps">
          <table>
            <thead>
              <tr>
                <th scope="col">App</th>
                <th scope="col">Server</th>
                <th scope="col">State</th>
                <th scope="col">Version</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((i) => {
                const [tone, label] = status(i),
                  url = openable(i.url);
                return (
                  <tr key={i.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => onOpen(i.id)}
                      >
                        {i.name}
                      </button>
                      <span className="row-detail">{i.appName}</span>
                    </th>
                    <td>{i.server}</td>
                    <td>
                      <span className={"status-text " + tone}>{label}</span>
                      <span className="row-detail">
                        {i.message || i.health.detail}
                      </span>
                    </td>
                    <td>
                      {i.version}
                      {i.latest && (
                        <span className="row-detail">
                          {i.latest} is available
                        </span>
                      )}
                    </td>
                    <td>
                      <ActionGroup
                        target={i.name}
                        main={[
                          { label: "Details", onSelect: () => onOpen(i.id) },
                          ...(url
                            ? [
                                {
                                  label: "Open",
                                  icon: ExternalLink,
                                  onSelect: () => openApp(url),
                                },
                              ]
                            : []),
                        ]}
                      />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </section>
  );
}
