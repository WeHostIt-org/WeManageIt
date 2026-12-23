import { useState } from "react";
import { HelpTip } from "../../components/HelpTip";
import { knownCount } from "../../components/ListState";
import { PageStar } from "../../components/QuickAccessStar";
import { tabKeys, TabStrip } from "../../components/workspace";
import type { Environment } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { usePoll } from "../../lib/poll";
import { JobDialog } from "../jobs/JobDialog";
import Browse from "./Browse";
import Catalogs from "./Catalogs";
import Installed from "./Installed";
import InstalledApp from "./InstalledApp";
import Tenants from "./Tenants";
import { busy, type Installation, type Listing, type Source } from "./types";

type Tab = "apps" | "installed" | "catalogs" | "tenants";

// AppCatalog installs self-hosted apps and keeps them: browse catalogs, see
// what is installed and how it is wired, and manage where apps come from.
export default function AppCatalog({
  environments,
}: {
  environments: Environment[];
}) {
  const [tab, setTab] = useState<Tab>("apps"),
    [open, setOpen] = useState(""),
    [job, setJob] = useState(""),
    [notice, setNotice] = useState("");
  const apps = useList<Listing>("/app-catalog", {
      isEmpty: (l) => l.apps.length === 0,
    }),
    installed = useList<Installation[]>("/app-catalog/installations"),
    sources = useList<Source[]>("/app-catalog/sources");
  usePoll(
    () => void installed.retry(),
    installed.data?.some(busy) ? 3000 : null,
  );
  function started(jobId: string, text: string) {
    setNotice(text);
    setJob(jobId);
    void installed.retry();
  }
  const tabs: [Tab, string, string | null][] = [
    ["apps", "Apps", knownCount(apps, apps.data?.apps.length)],
    ["installed", "Installed", knownCount(installed, installed.data?.length)],
    ["catalogs", "Catalogs", knownCount(sources, sources.data?.length)],
    ["tenants", "Tenants", null],
  ];
  const dialog = job && <JobDialog id={job} onClose={() => setJob("")} />;
  if (open)
    return (
      <>
        <InstalledApp
          key={open}
          id={open}
          notice={notice}
          onStarted={started}
          onBack={() => {
            setOpen("");
            setNotice("");
            setTab("installed");
            void installed.retry();
          }}
        />
        {dialog}
      </>
    );
  return (
    <section className="workspace-page" aria-labelledby="app-catalog-page">
      <div className="resource-head-row">
        <div className="resource-identity">
          <div className="resource-title">
            <h1 id="app-catalog-page">App Catalog</h1>
            <PageStar />
          </div>
          <HelpTip doc="appcatalog" className="resource-meta">
            Install self-hosted apps on your servers, with their domain, monitor
            and backups set up for you.
          </HelpTip>
        </div>
      </div>
      {notice && (
        <p className="panel-note" role="status">
          {notice}
        </p>
      )}
      <TabStrip active={tab}>
        <div
          className="tab-list"
          role="tablist"
          aria-label="App catalog sections"
        >
          {tabs.map(([t, label, count]) => (
            <button
              key={t}
              type="button"
              role="tab"
              aria-selected={tab === t}
              tabIndex={tab === t ? 0 : -1}
              onKeyDown={tabKeys}
              aria-controls={"catalog-panel-" + t}
              id={"catalog-tab-" + t}
              onClick={() => setTab(t)}
            >
              {label}
              {count !== null && <span className="tab-badge">{count}</span>}
            </button>
          ))}
        </div>
      </TabStrip>
      <div
        role="tabpanel"
        id={"catalog-panel-" + tab}
        aria-labelledby={"catalog-tab-" + tab}
        className="tab-panel"
      >
        {tab === "apps" && (
          <Browse
            read={apps}
            environments={environments}
            installed={installed.data ?? []}
            onStarted={(id, jobId, text) => {
              started(jobId, text);
              setOpen(id);
            }}
          />
        )}
        {tab === "installed" && (
          <Installed
            read={installed}
            onOpen={(id) => {
              setNotice("");
              setOpen(id);
            }}
            onBrowse={() => setTab("apps")}
          />
        )}
        {tab === "catalogs" && (
          <Catalogs
            read={sources}
            formats={apps.data?.formats ?? []}
            own={(apps.data?.apps ?? []).filter((a) => a.source === "imported")}
            onChanged={() => {
              void sources.retry();
              void apps.retry();
            }}
          />
        )}
        {tab === "tenants" && <Tenants apps={apps.data?.apps ?? []} />}
      </div>
      {dialog}
    </section>
  );
}
