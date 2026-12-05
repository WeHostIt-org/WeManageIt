import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, TableWrap } from "../../components/ui";
import {
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import { compareVersions, type Market } from "../marketplace/types";
import "./notify.css";
import { currentEdition, serves } from "../../lib/edition";

// The Add-Ons tab (plugin API 8): installed plugins that add to
// Notifications, with what each adds and how much of it is in use, and the
// Core add-ons that run a notification service. Installing, updating and
// removing stay in the Marketplace.

type AddOnPlugin = {
  id: string;
  name: string;
  publisher: string;
  version: string;
  sources: number;
  providers: number;
  eventTypes: number;
  templates: number;
  sourcesInUse: number;
  channelsInUse: number;
};
type CoreAddOn = {
  id: string;
  name: string;
  description: string;
  state: string;
};
type AddOnList = { plugins: AddOnPlugin[]; core: CoreAddOn[] };

const coreStates: Record<string, [Tone, string]> = {
  "not-installed": ["neutral", "Not Installed"],
  pending: ["warn", "Awaiting Approval"],
  installing: ["warn", "Installing"],
  installed: ["good", "Installed"],
  running: ["good", "Running"],
  unhealthy: ["bad", "Unhealthy"],
};

function count(n: number, one: string, many: string) {
  return `${n} ${n === 1 ? one : many}`;
}

// openInMarketplace opens the Marketplace on one plugin or Core add-on.
export function openInMarketplace(state: {
  marketplacePlugin?: string;
  marketplaceAddon?: string;
}) {
  location.hash = "#Marketplace";
  history.replaceState(state, "", "#Marketplace");
}

export function AddOns({ admin }: { admin: boolean }) {
  const [list, setList] = useState<AddOnList | null>(null),
    [updates, setUpdates] = useState<Record<string, string>>({}),
    [error, setError] = useState("");
  useEffect(() => {
    void (async () => {
      try {
        setList(await api<AddOnList>("/notify/add-ons"));
      } catch (e) {
        setError(message(e));
      }
      if (!admin || !serves(currentEdition(), "plugins")) return;
      try {
        // Newer versions in the Marketplace show as an update.
        const market = await api<Market>("/marketplace"),
          out: Record<string, string> = {};
        for (const o of market.offers) out[o.manifest.id] = o.manifest.version;
        setUpdates(out);
      } catch {
        // The Marketplace may be unreachable; the list stands without it.
      }
    })();
  }, [admin]);

  const plugins = list?.plugins ?? [];
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title="Add-Ons"
        meta="Plugins and Core add-ons that bring more sources and providers."
        actions={
          admin && (
            <a className="button primary" href="#Marketplace">
              Open Marketplace
            </a>
          )
        }
      />
      <ErrorBox error={error} />
      <Panel
        title="Notification Plugins"
        meta={list ? `${plugins.length} installed` : undefined}
        flush
      >
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : plugins.length === 0 ? (
          <p className="notify-pad">No notification plugins are installed.</p>
        ) : (
          <TableWrap>
            <table className="notify-table" aria-label="Notification plugins">
              <thead>
                <tr>
                  <th>Plugin</th>
                  <th>Adds</th>
                  <th>In Use</th>
                  <th>Version</th>
                  <th>
                    <span className="notify-sr">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {plugins.map((p) => {
                  const newer = updates[p.id],
                    inUse = [
                      p.sourcesInUse > 0 &&
                        count(p.sourcesInUse, "source", "sources"),
                      p.channelsInUse > 0 &&
                        count(p.channelsInUse, "Channel", "Channels"),
                    ].filter(Boolean);
                  return (
                    <tr key={p.id}>
                      <td>
                        <b>{p.name}</b>
                        {p.publisher && (
                          <div className="muted notify-small">
                            {p.publisher}
                          </div>
                        )}
                      </td>
                      <td>
                        <span className="notify-tags">
                          {p.sources > 0 && (
                            <a className="kind-tag" href="#Sources">
                              {count(p.sources, "Source Kind", "Source Kinds")}
                            </a>
                          )}
                          {p.providers > 0 && (
                            <a className="kind-tag" href="#Channels">
                              {count(
                                p.providers,
                                "Channel Kind",
                                "Channel Kinds",
                              )}
                            </a>
                          )}
                          {p.eventTypes > 0 && (
                            <span className="kind-tag">
                              {count(p.eventTypes, "Event Type", "Event Types")}
                            </span>
                          )}
                          {p.templates > 0 && (
                            <a className="kind-tag" href="#Templates">
                              {count(p.templates, "Template", "Templates")}
                            </a>
                          )}
                        </span>
                      </td>
                      <td>{inUse.length ? inUse.join(", ") : "None"}</td>
                      <td>
                        {p.version}
                        {newer && compareVersions(newer, p.version) > 0 && (
                          <>
                            {" "}
                            <Status tone="warn">Update {newer}</Status>
                          </>
                        )}
                      </td>
                      <td>
                        {admin && (
                          <button
                            className="text-button"
                            onClick={() =>
                              openInMarketplace({ marketplacePlugin: p.id })
                            }
                          >
                            Open In Marketplace
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      <Panel title="Core Add-Ons" flush>
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : (
          <TableWrap>
            <table className="notify-table" aria-label="Core add-ons">
              <thead>
                <tr>
                  <th>Add-On</th>
                  <th>What It Does</th>
                  <th>State</th>
                  <th>
                    <span className="notify-sr">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.core.map((a) => {
                  const [tone, label] = coreStates[a.state] ?? [
                    "unknown",
                    a.state,
                  ];
                  return (
                    <tr key={a.id}>
                      <td>
                        <b>{a.name}</b>
                      </td>
                      <td className="muted">{a.description}</td>
                      <td>
                        <Status tone={tone}>{label}</Status>
                      </td>
                      <td>
                        {admin && (
                          <button
                            className="text-button"
                            onClick={() =>
                              openInMarketplace({ marketplaceAddon: a.id })
                            }
                          >
                            {a.state === "not-installed"
                              ? "Install In Marketplace"
                              : "Open"}
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      <p className="muted notify-small">
        Find more under Marketplace › Notifications. Plugins written for plugin
        API 8 appear here once installed.
      </p>
    </div>
  );
}
