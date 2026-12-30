import { PanelTitle } from "../tenancy/title";
import { useDeferredValue, useState } from "react";
import { ListState } from "../../components/ListState";
import { Empty, SectionTitle, TableWrap } from "../../components/ui";
import { Tabs } from "../../components/workspace";
import { useList } from "../../lib/liststate";
import DiscoveryPanel, { NetworkSettings } from "./DiscoveryPanel";
import DNSPanel from "./DNSPanel";
import ExchangePanel from "./ExchangePanel";
import { ElevationPanel, TopologyPanel, VLANMap } from "./maps";
import type { Discovery, Hit, Kind, NetObject, Page } from "./model";
import ObjectPanel from "./ObjectPanel";
import PrefixPanel from "./PrefixPanel";
import "./network.css";

type TabId =
  | "prefixes"
  | "addresses"
  | "vlans"
  | "racks"
  | "devices"
  | "cables"
  | "map"
  | "discovery"
  | "dns"
  | "exchange"
  | "settings";

// NetworkInventory is the plan of the network: prefixes and addresses,
// VLANs, sites, racks, devices and cables, and how what agents see and DNS
// differ from it. A tenant sees its own, without discovery and DNS.
export default function NetworkInventory({
  admin,
  operator = false,
  own = false,
}: {
  admin: boolean;
  /** Inside a tenant: the caller may change its plan. */
  operator?: boolean;
  /** Shown inside a tenant: its own plan only. */
  own?: boolean;
}) {
  const [tab, setTab] = useState<TabId>("prefixes"),
    [rack, setRack] = useState<NetObject | null>(null),
    [q, setQ] = useState("");
  const asked = useDeferredValue(q.trim());
  const kinds = useList<Kind[]>("/ipam/kinds");
  // Discovery and DNS are for those who manage the inventory; everyone else
  // is refused and does not see the tabs.
  const discovery = useList<Discovery>(own ? null : "/ipam/discovery", {
    isEmpty: () => false,
  });
  const manages = !own && !!discovery.data;
  // Someone with rights on some sites or prefixes only adds things there.
  const some = !own && !!discovery.error;
  const sites = useList<Page>(some ? "/ipam/objects/sites?limit=1000" : null, {
    isEmpty: () => false,
  });
  const write =
    (own && operator) || manages || !!sites.data?.items.some((o) => o.canWrite);
  const panel = (
    key: string,
    empty: string,
    extra?: (o: NetObject) => { label: string; onSelect: () => void },
  ) => (
    <ObjectPanel
      key={key}
      kind={kinds.data!.find((k) => k.key === key)!}
      kinds={kinds.data!}
      write={write}
      empty={empty}
      extra={extra}
    />
  );
  const body = () => (
    <>
      <div className="toolbar" role="search">
        <input
          type="search"
          className="search"
          aria-label="Search the network inventory"
          placeholder="Find an address, MAC address or name"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </div>
      {asked ? (
        <Found q={asked} kinds={kinds.data!} />
      ) : (
        <Tabs
          label="Network inventory"
          active={tab}
          onChange={(t) => {
            setTab(t as TabId);
            setRack(null);
          }}
          tabs={[
            { id: "prefixes", label: "Prefixes" },
            { id: "addresses", label: "Addresses" },
            { id: "vlans", label: "VLANs" },
            { id: "racks", label: "Sites and Racks" },
            { id: "devices", label: "Devices" },
            { id: "cables", label: "Cables" },
            { id: "map", label: "Map" },
            ...(manages
              ? [
                  {
                    id: "discovery",
                    label: "Discovery",
                    badge:
                      discovery.data!.findings.filter((f) => !f.ignored)
                        .length || undefined,
                  },
                  { id: "dns", label: "DNS" },
                ]
              : []),
            { id: "exchange", label: "Import and Export" },
            ...(manages && admin
              ? [{ id: "settings", label: "Settings" }]
              : []),
          ]}
        >
          {tab === "prefixes" && (
            <PrefixPanel kinds={kinds.data!} write={write} />
          )}
          {tab === "addresses" &&
            panel(
              "addresses",
              "Reserve one from a prefix, add one here, or turn on discovery.",
            )}
          {tab === "vlans" && (
            <>
              {panel("vlans", "Write down your VLANs with their numbers.")}
              {panel(
                "vlan-groups",
                "Groups let the same VLAN number be used in two places.",
              )}
              <VLANMap />
            </>
          )}
          {tab === "racks" && (
            <>
              {rack && (
                <ElevationPanel
                  key={rack.id}
                  rack={rack}
                  onClose={() => setRack(null)}
                />
              )}
              {panel(
                "racks",
                "A rack is in a site. Add the site first.",
                (o) => ({
                  label: "Elevation",
                  onSelect: () => setRack(o),
                }),
              )}
              {panel("sites", "Sites are buildings, rooms or places of yours.")}
              {panel(
                "power-feeds",
                "Write down which supply feeds a rack, and how much it gives.",
              )}
            </>
          )}
          {tab === "devices" && (
            <>
              {panel(
                "devices",
                "Add switches, routers and other devices. Servers with an agent add themselves once discovery is on.",
              )}
              {panel(
                "interfaces",
                "Interfaces belong to a device. Cables and addresses go to them.",
              )}
            </>
          )}
          {tab === "cables" &&
            panel("cables", "A cable joins the interfaces of two devices.")}
          {tab === "map" && <TopologyPanel />}
          {tab === "discovery" && manages && (
            <DiscoveryPanel read={discovery} admin={admin} />
          )}
          {tab === "dns" && manages && <DNSPanel admin={admin} />}
          {tab === "exchange" && (
            <ExchangePanel kinds={kinds.data!} write={write} />
          )}
          {tab === "settings" && manages && admin && (
            <NetworkSettings read={discovery} />
          )}
        </Tabs>
      )}
    </>
  );
  return (
    <>
      {own ? (
        <PanelTitle>Network</PanelTitle>
      ) : (
        <SectionTitle
          helpDoc="network"
          eyebrow="KNOW YOUR NETWORK"
          title="Network Inventory"
          description="Which addresses you have, what uses them, and where it is."
        />
      )}
      <ListState
        read={kinds}
        loading="Loading the network inventory"
        empty={null}
      >
        {kinds.data && body()}
      </ListState>
    </>
  );
}

function Found({ q, kinds }: { q: string; kinds: Kind[] }) {
  const read = useList<Hit[]>("/ipam/search?q=" + encodeURIComponent(q));
  return (
    <section className="panel" aria-label="Search results">
      <div className="panel-heading">
        <h2>Search Results</h2>
      </div>
      <ListState
        read={read}
        loading="Searching"
        empty={
          <Empty title="Nothing Found">
            Nothing is written down under “{q}”.
          </Empty>
        }
      >
        <TableWrap>
          <table aria-label="Search results">
            <thead>
              <tr>
                <th>Name</th>
                <th>Kind</th>
                <th>Belongs To</th>
              </tr>
            </thead>
            <tbody>
              {read.data?.map((h) => (
                <tr key={h.kind + h.id}>
                  <td>
                    <strong>{h.name}</strong>
                    {h.description && <small>{h.description}</small>}
                  </td>
                  <td>{kinds.find((k) => k.key === h.kind)?.singular}</td>
                  <td>{h.where || <span className="muted">None</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </section>
  );
}
