// Web Analytics (#Web%20analytics, and a tab of the tenant view): visits of
// websites, without cookies or identities (docs/WEB-ANALYTICS.md).
import { PanelTitle } from "../tenancy/title";
import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { api, message, type Environment, type User } from "../../lib/api";
import { browserZone } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { confirmAction } from "../../components/ConfirmDialog";
import BarChart from "../../components/BarChart";
import { ListState } from "../../components/ListState";
import PlatformLimits, {
  type LimitField,
} from "../../components/PlatformLimits";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { MetricStrip, Panel, Tabs } from "../../components/workspace";
import { Install, Secret, Settings, Sharing } from "./Manage";
import { ChoiceBar, ReportView, Rows } from "./ReportView";
import {
  choiceFrom,
  choiceQuery,
  count,
  isRoute,
  newSite,
  routeFrom,
  routeHash,
  type Live,
  type Report,
  type Route,
  type Site,
  type SiteList,
  type SiteSecret,
  type View,
} from "./model";
import "./webanalytics.css";

const limitFields: LimitField[] = [
  {
    key: "secretParameters",
    label: "Parameters Never Sent",
    hint: "The script leaves a query parameter in the visitor's browser when its name ends with one of these words.",
    words: true,
  },
  {
    key: "concurrent",
    label: "Events at Once",
    hint: "How many events each WeManageIt server counts at a time. More are asked to come back in a few seconds.",
    min: 2,
    max: 1024,
  },
  {
    key: "concurrentSite",
    label: "Of Them From One Site",
    hint: "One site, or one address, gets at most this many of them.",
    min: 1,
    max: 1024,
  },
  {
    key: "importRows",
    label: "Imported Rows",
    hint: "What the platform and each tenant may keep. A tenant's plan or quota for Imported Web Analytics Rows goes before it.",
    min: 1000,
    max: 1000000000,
  },
];

const changed = () => invalidateCached("/web-analytics");

export default function WebAnalytics({
  user,
  tenant = false,
  readOnly = false,
}: {
  user: User;
  /** In the tenant view the choice stays in the tab, not in the address. */
  tenant?: boolean;
  readOnly?: boolean;
}) {
  const [route, setRoute] = useState(() =>
    routeFrom(tenant ? "" : location.hash),
  );
  useEffect(() => {
    if (tenant) return;
    const on = () => {
      if (isRoute(location.hash)) setRoute(routeFrom(location.hash));
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, [tenant]);
  const go = (next: Partial<Route>) => {
    const r = { ...route, ...next };
    if (!tenant) history.replaceState(null, "", routeHash(r));
    setRoute(r);
  };
  const [adding, setAdding] = useState(false),
    [secret, setSecret] = useState<SiteSecret | null>(null);
  const read = useList<SiteList>("/web-analytics/sites", {
    isEmpty: (l) => l.sites.length === 0,
  });
  const list = read.data;
  const manage = !!list?.manage && !readOnly;
  const site = list?.sites.find((s) => s.id === route.site) ?? list?.sites[0];
  const reload = () => {
    changed();
    void read.reload();
  };
  const add = manage && (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      <Plus size={17} aria-hidden="true" />
      Add Site
    </button>
  );
  return (
    <>
      {tenant ? (
        <PanelTitle>Web Analytics</PanelTitle>
      ) : (
        <SectionTitle
          helpDoc="web-analytics"
          eyebrow="OBSERVE"
          title="Web Analytics"
          description="How many people visit your websites, what they read and where they come from, without cookies or anything that says who they are."
          action={
            user.role === "admin" && (
              <PlatformLimits
                path="/web-analytics/settings"
                title="Web Analytics Limits"
                fields={limitFields}
              />
            )
          }
        />
      )}
      <ListState
        read={read}
        loading="Loading sites…"
        empty={
          <Empty title="No Sites Yet" action={add}>
            {manage
              ? "Add a website and put one line in its pages to count its visits."
              : "Someone who may manage web analytics can add the first website."}
          </Empty>
        }
      >
        {site && list && (
          <SitePage
            key={site.id}
            site={site}
            list={list}
            manage={manage}
            admin={user.role === "admin" && !list.tenant}
            route={route}
            go={go}
            add={add}
            reload={reload}
            onSecret={setSecret}
          />
        )}
      </ListState>
      {adding && list && (
        <Settings
          title="Add Site"
          settings={{
            ...newSite,
            timezone: browserZone(),
          }}
          tenant={list.tenant}
          admin={user.role === "admin" && !list.tenant}
          onClose={() => setAdding(false)}
          onSave={async (body) => {
            const s = await api<SiteSecret>("/web-analytics/sites", "POST", {
              ...body,
              revision: 0,
            });
            setAdding(false);
            setSecret(s);
            go({ site: s.id, tab: "install" });
            reload();
          }}
        />
      )}
      {secret && <Secret site={secret} onClose={() => setSecret(null)} />}
    </>
  );
}

function SitePage({
  site,
  list,
  manage,
  admin,
  route,
  go,
  add,
  reload,
  onSecret,
}: {
  site: Site;
  list: SiteList;
  manage: boolean;
  admin: boolean;
  route: Route;
  go: (next: Partial<Route>) => void;
  add: React.ReactNode;
  reload: () => void;
  onSecret: (s: SiteSecret) => void;
}) {
  const base = `/web-analytics/sites/${site.id}`;
  const [editing, setEditing] = useState(false),
    [error, setError] = useState("");
  const query = choiceQuery(route);
  const views = useList<View[]>(base + "/views");
  const server = useList<Environment[]>(admin ? "/environments" : null);
  const run = async (work: () => Promise<unknown>) => {
    try {
      await work();
      setError("");
    } catch (e) {
      setError(message(e));
    }
  };
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "live", label: "Live" },
    ...(manage
      ? [
          { id: "install", label: "Install" },
          { id: "sharing", label: "Sharing and Import" },
        ]
      : []),
  ];
  const tab = tabs.some((t) => t.id === route.tab) ? route.tab : "overview";
  const current = views.data?.find((v) => v.query === query);
  return (
    <>
      <ErrorBox error={error} />
      <div className="wa-bar">
        <label>
          <span>Site</span>
          <select
            value={site.id}
            onChange={(e) => go({ site: e.target.value, filters: {} })}
          >
            {list.sites.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
        {manage && (
          <button type="button" onClick={() => setEditing(true)}>
            Site Settings
          </button>
        )}
        {add}
      </div>
      {!site.enabled && (
        <p className="notice" role="status">
          This site is off: new visits are not counted.
        </p>
      )}
      {site.logServer && site.logMessage && (
        <p className="notice" role="status">
          Reading the access log: {site.logMessage}
        </p>
      )}
      {site.refused > 0 && (
        <p className="notice" role="status">
          {count(site.refused)} events were not counted this month, because the
          month&apos;s events are used up.
        </p>
      )}
      <Tabs
        label="Web Analytics"
        active={tab}
        onChange={(t) => go({ tab: t })}
        tabs={tabs}
      >
        {tab === "overview" && (
          <>
            <ChoiceBar choice={route} onChange={go}>
              {!!views.data?.length && (
                <label>
                  <span>Saved View</span>
                  <select
                    value={current?.id ?? ""}
                    onChange={(e) => {
                      const v = views.data?.find(
                        (x) => x.id === e.target.value,
                      );
                      if (v) go(choiceFrom(new URLSearchParams(v.query)));
                    }}
                  >
                    <option value="">None</option>
                    {views.data.map((v) => (
                      <option key={v.id} value={v.id}>
                        {v.name}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {manage && !current && (
                <SaveView
                  onSave={(name) =>
                    run(async () => {
                      await api(base + "/views", "POST", { name, query });
                      void views.reload();
                    })
                  }
                />
              )}
              {manage && current && (
                <button
                  type="button"
                  onClick={async () => {
                    if (
                      await confirmAction({
                        title: `Remove the view “${current.name}”?`,
                        body: "Only the saved period and filters are removed.",
                        confirmLabel: "Remove View",
                        danger: true,
                      })
                    )
                      await run(async () => {
                        await api(`${base}/views/${current.id}`, "DELETE");
                        void views.reload();
                      });
                  }}
                >
                  Remove View
                </button>
              )}
              <a
                className="button"
                href={`/api${base}/export?${query}`}
                download
              >
                Export CSV
              </a>
              <a
                className="button"
                href={`/api${base}/export?${query}&format=json`}
                download
              >
                Export JSON
              </a>
            </ChoiceBar>
            <Overview
              path={`${base}/report?${query}`}
              site={site}
              manage={manage}
              go={go}
              route={route}
            />
          </>
        )}
        {tab === "live" && <LiveView path={base + "/live"} />}
        {tab === "install" && (
          <Install
            site={site}
            onRotate={() =>
              run(async () => {
                onSecret(await api<SiteSecret>(base + "/rotate", "POST"));
                reload();
              })
            }
          />
        )}
        {tab === "sharing" && (
          <Sharing base={base} list={list} reload={reload} />
        )}
      </Tabs>
      {editing && (
        <Settings
          title={`Settings of ${site.name}`}
          settings={site}
          tenant={list.tenant}
          admin={admin}
          servers={server.data ?? undefined}
          onClose={() => setEditing(false)}
          onSave={async (body) => {
            await api(base, "PUT", { ...body, revision: site.revision });
            setEditing(false);
            reload();
          }}
          onRemove={async () => {
            if (
              !(await confirmAction({
                title: `Remove “${site.name}”?`,
                body: "Its visits, imported numbers, saved views and share links are deleted with it. This cannot be undone. Turn it off instead to keep them.",
                confirmLabel: "Remove Site",
                danger: true,
              }))
            )
              return;
            await api(base, "DELETE");
            setEditing(false);
            go({ site: "", tab: "overview", filters: {} });
            reload();
          }}
        />
      )}
    </>
  );
}

function SaveView({ onSave }: { onSave: (name: string) => Promise<void> }) {
  const [name, setName] = useState<string | null>(null);
  if (name === null)
    return (
      <button type="button" onClick={() => setName("")}>
        Save View
      </button>
    );
  return (
    <form
      className="wa-goal"
      onSubmit={(e) => {
        e.preventDefault();
        void onSave(name).then(() => setName(null));
      }}
    >
      <label>
        <span>View Name</span>
        <input
          required
          maxLength={80}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </label>
      <button type="submit" className="primary">
        Save
      </button>
      <button type="button" onClick={() => setName(null)}>
        Cancel
      </button>
    </form>
  );
}

function Overview({
  path,
  site,
  manage,
  route,
  go,
}: {
  path: string;
  site: Site;
  manage: boolean;
  route: Route;
  go: (next: Partial<Route>) => void;
}) {
  const read = useList<Report>(path, { maxAge: 30_000, isEmpty: () => false });
  return (
    <ListState read={read} loading="Loading visits…" empty={null}>
      {read.data && (
        <ReportView
          report={read.data}
          onFilter={(k, v) => go({ filters: { ...route.filters, [k]: v } })}
          empty={
            site.lastAt ? undefined : (
              <Empty
                title="No Visits Yet"
                action={
                  manage && (
                    <button
                      type="button"
                      className="primary"
                      onClick={() => go({ tab: "install" })}
                    >
                      Show Install Steps
                    </button>
                  )
                }
              >
                Visits show here as soon as the site&apos;s pages carry its
                script.
              </Empty>
            )
          }
        />
      )}
    </ListState>
  );
}

function LiveView({ path }: { path: string }) {
  const read = useList<Live>(path, { isEmpty: () => false });
  const { reload } = read;
  useEffect(() => {
    const t = setInterval(() => {
      if (document.visibilityState === "visible") void reload();
    }, 15_000);
    return () => clearInterval(t);
  }, [reload]);
  const l = read.data;
  return (
    <ListState read={read} loading="Loading live visitors…" empty={null}>
      {l && (
        <div className="wa-stack">
          <MetricStrip
            label="Live"
            items={[
              {
                label: "Visitors Now",
                value: count(l.visitors),
                detail: "In the last 5 minutes",
              },
              {
                label: "Page Views",
                value: count(l.minutes.reduce((a, b) => a + b, 0)),
                detail: "In the last 30 minutes",
              },
            ]}
          />
          <Panel title="Page Views by Minute">
            <BarChart
              label="Page views by minute"
              categories={l.minutes.map((_, i) =>
                i % 5 === 4 || i === 0 ? `${29 - i} min` : "",
              )}
              series={[{ label: "Page Views", values: l.minutes }]}
            />
          </Panel>
          <Panel title="Pages Open Now" flush>
            {l.pages.length ? (
              <Rows
                rows={l.pages}
                dimension="page"
                label="Pages"
                heading="Views"
              />
            ) : (
              <p className="chart-empty">Nobody is on the site right now.</p>
            )}
          </Panel>
        </div>
      )}
    </ListState>
  );
}
