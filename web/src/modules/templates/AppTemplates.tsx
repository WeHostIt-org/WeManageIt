import { useEffect, useMemo, useState } from "react";
import { PageStar } from "../../components/QuickAccessStar";
import { api, message, type Environment, type User } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { tabKeys, TabStrip } from "../../components/workspace";
import type { Group } from "../fleets/shared";
import Browse, { type Offer } from "./Browse";
import Deployed from "./Deployed";
import { CatalogAdmin, TemplateAdmin } from "./Manage";
import type { AppDeployment, Catalog, Template } from "./types";
import { HelpTip } from "../../components/HelpTip";

type Tab = "browse" | "deployed" | "templates" | "catalogs";

// AppTemplates is the application catalog: deploy from templates, follow
// what you deployed, and (administrators) manage templates and catalogs.
export default function AppTemplates({
  environments,
  user,
}: {
  environments: Environment[];
  user: User;
}) {
  const admin = user.role === "admin";
  const [tab, setTab] = useState<Tab>("browse"),
    [templates, setTemplates] = useState<Template[]>([]),
    [catalogs, setCatalogs] = useState<Catalog[]>([]),
    [groups, setGroups] = useState<Group[]>([]),
    [deployments, setDeployments] = useState<AppDeployment[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  async function load() {
    try {
      const [c, g, d, t] = await Promise.all([
        api<Catalog[]>("/templates/catalogs"),
        api<Group[]>("/fleets/groups"),
        api<AppDeployment[]>("/templates/deployments"),
        admin ? api<Template[]>("/templates") : Promise.resolve([]),
      ]);
      setCatalogs(c);
      setGroups(g);
      setDeployments(d);
      setTemplates(t);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  // Environments people may deploy to: every one for administrators,
  // otherwise those of groups they operate (and, per catalog, its groups).
  const operable = useMemo(
    () =>
      new Set(
        groups
          .filter((g) => g.role === "admin" || g.role === "operator")
          .flatMap((g) => g.members.map((m) => m.id)),
      ),
    [groups],
  );
  const offers: Offer[] = admin
    ? templates.map((template) => ({ template }))
    : catalogs.flatMap((catalog) =>
        (catalog.templates ?? []).map((template) => ({ template, catalog })),
      );
  const targets = (offer: Offer | null) =>
    environments.filter((e) => {
      if (admin) return true;
      if (!operable.has(e.id)) return false;
      const ids = offer?.catalog?.groupIds ?? [];
      return (
        ids.length === 0 ||
        groups.some(
          (g) => ids.includes(g.id) && g.members.some((m) => m.id === e.id),
        )
      );
    });
  const pending = deployments.filter((d) => d.state === "pending").length;
  const tabs: [Tab, string, number | null][] = [
    ["browse", "Deploy", offers.length],
    [
      "deployed",
      admin ? "Deployed" : "My Applications",
      deployments.filter((d) => d.state !== "removed").length,
    ],
    ...(admin
      ? ([
          ["templates", "Templates", templates.length],
          ["catalogs", "Catalogs", catalogs.length],
        ] as [Tab, string, number][])
      : []),
  ];
  return (
    <section
      className="workspace-page app-templates"
      aria-labelledby="app-templates-page"
    >
      <div className="resource-head-row">
        <div className="resource-identity">
          <div className="resource-title">
            <h1 id="app-templates-page">App Templates</h1>
            <PageStar />
          </div>
          <HelpTip doc="templates" className="resource-meta">
            {admin
              ? "Application templates for Compose and Kubernetes, and catalogs operators deploy from."
              : "Deploy applications your administrators published."}
          </HelpTip>
        </div>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="panel-note" role="status">
          {notice}
        </p>
      )}
      {admin && pending > 0 && tab !== "deployed" && (
        <p className="inline-note">
          {pending} self-service deployment{pending === 1 ? " is" : "s are"}{" "}
          waiting for approval.{" "}
          <button className="text-button" onClick={() => setTab("deployed")}>
            Review
          </button>
        </p>
      )}
      <TabStrip active={tab}>
        <div
          className="tab-list"
          role="tablist"
          aria-label="App template sections"
        >
          {tabs.map(([t, label, count]) => (
            <button
              key={t}
              type="button"
              role="tab"
              aria-selected={tab === t}
              tabIndex={tab === t ? 0 : -1}
              onKeyDown={tabKeys}
              aria-controls={"app-panel-" + t}
              id={"app-tab-" + t}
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
        id={"app-panel-" + tab}
        aria-labelledby={"app-tab-" + tab}
      >
        {tab === "browse" && (
          <Browse
            offers={offers}
            environments={environments}
            targets={targets}
            onDeployed={(d) => {
              setNotice(
                d.state === "pending"
                  ? `${d.name} is waiting for an administrator's approval.`
                  : `Deploying ${d.name} to ${d.environment}. Follow it under ${admin ? "Deployed" : "My Applications"}.`,
              );
              void load();
            }}
          />
        )}
        {tab === "deployed" && (
          <Deployed
            deployments={deployments}
            admin={admin}
            onChanged={() => void load()}
          />
        )}
        {tab === "templates" && admin && (
          <TemplateAdmin list={templates} onChanged={() => void load()} />
        )}
        {tab === "catalogs" && admin && (
          <CatalogAdmin
            catalogs={catalogs}
            templates={templates}
            groups={groups}
            onChanged={() => void load()}
          />
        )}
      </div>
    </section>
  );
}
