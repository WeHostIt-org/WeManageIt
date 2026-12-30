// The Component Catalog (docs/COMPONENT-CATALOG.md): scripts, Flows, apps
// and connection types to copy into a workspace, shared by the workspaces
// here and approved, or from community sources.
import { useCallback, useEffect, useState } from "react";
import {
  AppWindow,
  FileCode2,
  Plug,
  Plus,
  RefreshCw,
  Upload,
  Workflow,
  type LucideIcon,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Status, Tabs } from "../../components/workspace";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import type { Workspace } from "../workspaces/shared";
import { ComponentDialog } from "./ComponentDialog";
import { ReviewList } from "./ReviewList";
import { ShareComponent } from "./ShareComponent";
import { Sources } from "./Sources";
import {
  kindNames,
  kinds,
  matching,
  type Card,
  type Catalog,
  type Kind,
} from "./shared";
import "../connections/connections.css";
import "./components.css";

const icons: Record<Kind, LucideIcon> = {
  script: FileCode2,
  flow: Workflow,
  app: AppWindow,
  resource_type: Plug,
};
type TabId = "approved" | "community" | "waiting";

export default function ComponentCatalog({
  workspace,
  onOpenItem,
}: {
  workspace: Workspace;
  onOpenItem?: (kind: Kind, id: string) => void;
}) {
  const [catalog, setCatalog] = useState<Catalog | null>(null),
    [chosen, setTab] = useState<TabId | "">(""),
    [text, setText] = useState(""),
    [kind, setKind] = useState(""),
    [source, setSource] = useState(""),
    [open, setOpen] = useState<Card | null>(null),
    [dialog, setDialog] = useState<"share" | "sources" | "">(""),
    [done, setDone] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setCatalog(await api<Catalog>(`/workspaces/${workspace.id}/components`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [workspace.id]);
  useEffect(() => {
    setCatalog(null);
    setOpen(null);
    setDone("");
    void load();
  }, [load]);
  useLive(["api:/components", "api:/component-sources"], load);
  // Before anything was approved here, the community has something to show.
  const tab: TabId =
    chosen || (catalog && !catalog.approved.length ? "community" : "approved");
  const tell = (said: string) => {
    setDone(said);
    void load();
  };
  const cards = !catalog
    ? []
    : matching(tab === "approved" ? catalog.approved : catalog.community, {
        text,
        kind,
        source: tab === "community" ? source : "",
      });
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Component Catalog"
        helpDoc="component-catalog"
        description="Scripts, flows, apps and connection types ready to use in this workspace."
        action={
          catalog?.canAdd ? (
            <button className="primary" onClick={() => setDialog("share")}>
              <Upload size={18} aria-hidden="true" />
              Share a Component
            </button>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      <div role="status">{done && <p className="cc-done">{done}</p>}</div>
      <Tabs
        label="Component Catalog"
        tabs={[
          {
            id: "approved",
            label: "Approved Here",
            badge: catalog?.approved.length,
          },
          {
            id: "community",
            label: "Community",
            badge: catalog?.community.length,
          },
          {
            id: "waiting",
            label: "Waiting for Review",
            badge: catalog?.waiting.length,
          },
        ]}
        active={tab}
        onChange={(id) => {
          setDone("");
          setTab(id as TabId);
        }}
      >
        {!catalog ? (
          !error && <LoadingPlaceholder label="Opening the catalog…" />
        ) : tab === "waiting" ? (
          <ReviewList
            workspace={workspace}
            catalog={catalog}
            onChanged={tell}
          />
        ) : tab === "approved" && !catalog.approved.length ? (
          <Empty title="No Components Yet">
            Share a script, flow, app or connection type, and it appears here
            for every workspace once an administrator approves it.
          </Empty>
        ) : (
          <>
            <div className="cc-filters">
              <input
                type="search"
                aria-label="Search components"
                placeholder="Search components"
                value={text}
                onChange={(e) => setText(e.target.value)}
              />
              <select
                aria-label="Kind"
                value={kind}
                onChange={(e) => setKind(e.target.value)}
              >
                <option value="">All kinds</option>
                {kinds.map((k) => (
                  <option key={k} value={k}>
                    {kindNames[k]}
                  </option>
                ))}
              </select>
              {tab === "community" && catalog.sources.length > 1 && (
                <select
                  aria-label="Source"
                  value={source}
                  onChange={(e) => setSource(e.target.value)}
                >
                  <option value="">All sources</option>
                  {catalog.sources.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              )}
              {tab === "community" && catalog.reviewer && (
                <button
                  className="secondary"
                  onClick={() => setDialog("sources")}
                >
                  Manage Sources
                </button>
              )}
            </div>
            {cards.length === 0 ? (
              <Empty title="No Component Matches">
                Try other words, or all kinds and sources.
              </Empty>
            ) : (
              <ul className="cc-cards">
                {cards.map((c) => (
                  <ComponentCard
                    key={c.id}
                    card={c}
                    canAdd={catalog.canAdd}
                    onOpen={() => setOpen(c)}
                  />
                ))}
              </ul>
            )}
            <p className="muted">
              Adding copies the component into this workspace. You see its code
              and what it asks for first.
            </p>
          </>
        )}
      </Tabs>
      {open && catalog && (
        <ComponentDialog
          key={open.id}
          workspace={workspace}
          card={open}
          canAdd={catalog.canAdd}
          reviewer={catalog.reviewer}
          onClose={() => setOpen(null)}
          onAdded={(name, updated) => {
            setOpen(null);
            tell(
              updated
                ? `${name} was updated.`
                : `${open.kind === "resource_type" ? open.title : name} is in this workspace now.`,
            );
          }}
          onRemoved={() => {
            setOpen(null);
            tell(`${open.title} left the catalog.`);
          }}
          onOpenItem={onOpenItem && ((c, id) => onOpenItem(c.kind, id))}
        />
      )}
      {dialog === "share" && (
        <ShareComponent
          workspace={workspace}
          onClose={() => setDialog("")}
          onShared={(c) => {
            setDialog("");
            setTab("waiting");
            tell(`Version ${c.version} of ${c.title} waits for a review.`);
          }}
        />
      )}
      {dialog === "sources" && catalog && (
        <Sources
          sources={catalog.sources}
          onChanged={() => void load()}
          onClose={() => setDialog("")}
        />
      )}
    </>
  );
}

function ComponentCard({
  card,
  canAdd,
  onOpen,
}: {
  card: Card;
  canAdd: boolean;
  onOpen: () => void;
}) {
  const Icon = icons[card.kind];
  return (
    <li className="panel cc-card">
      <h3>
        <Icon size={18} aria-hidden="true" />
        <button className="cc-name" onClick={onOpen}>
          {card.title}
        </button>
      </h3>
      <p>{card.description}</p>
      <div className="cc-foot">
        <small>
          {kindNames[card.kind]}
          {card.kind !== "resource_type" && card.detail && ", " + card.detail}
          <br />
          Version {card.version}
        </small>
        {card.added && !card.added.update ? (
          <Status tone="good">Added</Status>
        ) : (
          canAdd && (
            <button
              className="secondary"
              aria-label={(card.added ? "Update " : "Add ") + card.title}
              onClick={onOpen}
            >
              {card.added ? (
                <RefreshCw size={16} aria-hidden="true" />
              ) : (
                <Plus size={16} aria-hidden="true" />
              )}
              {card.added ? "Update" : "Add"}
            </button>
          )
        )}
      </div>
    </li>
  );
}
