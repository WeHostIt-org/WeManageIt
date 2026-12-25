import { useCallback, useEffect, useState } from "react";
import { Pencil, Plus, Search } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { PageStar } from "../../components/QuickAccessStar";
import { tabKeys, TabStrip } from "../../components/workspace";
import { Empty, ErrorBox } from "../../components/ui";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { usePoll } from "../../lib/poll";
import type { RowAction } from "../../components/RowMenu";
import {
  CheckDialog,
  ImportDialog,
  PageDialog,
  SettingsDialog,
  WallDialog,
} from "./dialogs";
import Editor from "./Editor";
import type {
  Definition,
  Live,
  Overview,
  StartPage as Page,
  Summary,
} from "./types";
import PageView from "./view";
import "./start.css";

type Dialog =
  "new" | "settings" | "import" | "wall" | "check" | "instance" | null;

const lastPage = "wmi.start.page";

// StartPage opens the apps and links people use every day, with the state of
// each. Shared pages come first, then a person's own.
export default function StartPage({ admin }: { admin: boolean }) {
  const read = useList<Overview>("/start", { isEmpty: () => false });
  const [chosen, setChosen] = useState(
      () => localStorage.getItem(lastPage) ?? "",
    ),
    [dialog, setDialog] = useState<Dialog>(null),
    [notice, setNotice] = useState("");
  const pages = read.data?.pages ?? [],
    ownPages = read.data?.ownPages ?? false;
  const open = pages.find((p) => p.id === chosen) ?? pages[0];
  const mayAdd = admin || ownPages;
  function choose(id: string) {
    setChosen(id);
    localStorage.setItem(lastPage, id);
  }
  function saved(p: Page, text: string) {
    choose(p.id);
    setDialog(null);
    setNotice(text);
    void read.retry();
  }
  const instance: RowAction[] = [
    ...(mayAdd
      ? [{ label: "Import Page", onSelect: () => setDialog("import") }]
      : []),
    ...(admin
      ? [
          {
            label: "Start Page Settings",
            onSelect: () => setDialog("instance"),
          },
        ]
      : []),
  ];
  return (
    <section
      className="workspace-page start-page"
      aria-labelledby="start-title"
    >
      <div className="resource-head-row">
        <div className="resource-identity">
          <div className="resource-title">
            <h1 id="start-title">Start</h1>
            <PageStar />
          </div>
          <HelpTip doc="startpage">
            Your apps and links, with the state of each.
          </HelpTip>
        </div>
        {mayAdd && (
          <ActionGroup
            target="Start pages"
            variant="header"
            main={[
              {
                label: "New Page",
                icon: Plus,
                onSelect: () => setDialog("new"),
              },
            ]}
            more={instance}
          />
        )}
      </div>
      {notice && (
        <p className="panel-note" role="status">
          {notice}
        </p>
      )}
      <ListState read={read} loading="Loading your Start pages…" empty={null}>
        {pages.length > 1 && (
          <TabStrip active={open?.id ?? ""}>
            <div
              className="tab-list"
              role="tablist"
              aria-label="Start pages"
              onKeyDown={tabKeys}
            >
              {pages.map((p) => (
                <button
                  key={p.id}
                  type="button"
                  role="tab"
                  id={"start-tab-" + p.id}
                  aria-selected={p.id === open?.id}
                  aria-controls="start-panel"
                  tabIndex={p.id === open?.id ? 0 : -1}
                  onClick={() => choose(p.id)}
                >
                  {p.name}
                </button>
              ))}
            </div>
          </TabStrip>
        )}
        {open ? (
          <div
            id="start-panel"
            role={pages.length > 1 ? "tabpanel" : undefined}
            aria-labelledby={
              pages.length > 1 ? "start-tab-" + open.id : undefined
            }
          >
            <OnePage
              key={open.id}
              summary={open}
              admin={admin}
              ownPages={ownPages}
              onChanged={(text) => {
                setNotice(text);
                void read.retry();
              }}
            />
          </div>
        ) : (
          <Empty
            title="No Start Page Yet"
            action={
              mayAdd ? (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setDialog("new")}
                >
                  New Page
                </button>
              ) : undefined
            }
          >
            {mayAdd
              ? "Make a page with the apps and links you open every day."
              : "An administrator has not made one for you."}
          </Empty>
        )}
      </ListState>
      {dialog === "new" && (
        <PageDialog
          admin={admin}
          ownPages={ownPages}
          onClose={() => setDialog(null)}
          onSaved={(p) => saved(p, `Created ${p.name}. Edit it to add tiles.`)}
        />
      )}
      {dialog === "import" && (
        <ImportDialog
          admin={admin}
          ownPages={ownPages}
          onClose={() => setDialog(null)}
          onSaved={(p) => saved(p, `Imported ${p.name}.`)}
        />
      )}
      {dialog === "instance" && (
        <SettingsDialog
          onClose={() => setDialog(null)}
          onSaved={() => {
            setDialog(null);
            setNotice("Saved.");
            void read.retry();
          }}
        />
      )}
    </section>
  );
}

function OnePage({
  summary,
  admin,
  ownPages,
  onChanged,
}: {
  summary: Summary;
  admin: boolean;
  ownPages: boolean;
  onChanged: (notice: string) => void;
}) {
  const path = "/start/pages/" + summary.id;
  const read = useList<Page>(path, { isEmpty: () => false });
  const [live, setLive] = useState<Live | null>(null),
    [draft, setDraft] = useState<Definition | null>(null),
    [search, setSearch] = useState(""),
    [dialog, setDialog] = useState<Dialog>(null),
    [error, setError] = useState(""),
    [late, setLate] = useState(false),
    [busy, setBusy] = useState(false);
  const page = read.data;
  const refresh = useCallback(async () => {
    try {
      setLive(await api<Live>(path + "/live"));
      setLate(false);
    } catch {
      setLate(true);
    }
  }, [path]);
  useEffect(() => void refresh(), [refresh, page?.version]);
  usePoll(() => void refresh(), draft ? null : 10_000);
  // Someone else changed the page: read it again.
  const newer = !!live && !!page && live.version > page.version;
  const { retry } = read;
  useEffect(() => {
    if (newer) void retry();
  }, [newer, retry]);

  async function save(p: Page, definition: Definition) {
    setBusy(true);
    setError("");
    try {
      await api<Page>(path, "PUT", {
        name: p.name,
        shared: p.shared,
        everyone: p.everyone,
        users: p.users,
        groups: p.groups,
        position: p.position,
        version: p.version,
        definition,
      });
      await read.retry();
      setDraft(null);
      onChanged(`Saved ${p.name}.`);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function cancel(p: Page) {
    if (
      JSON.stringify(draft) !== JSON.stringify(p.definition) &&
      !(await confirmAction({
        title: "Discard Your Changes?",
        body: "The page stays as it was.",
        confirmLabel: "Discard Changes",
        danger: true,
      }))
    )
      return;
    setError("");
    setDraft(null);
  }
  async function remove(p: Page) {
    if (
      !(await confirmAction({
        title: `Delete ${p.name}?`,
        body: p.shared
          ? "Everyone it applies to loses it, and its wall links stop working. This cannot be undone; export it first to keep a copy."
          : "This cannot be undone; export it first to keep a copy.",
        confirmLabel: "Delete Page",
        danger: true,
      }))
    )
      return;
    try {
      await api(path, "DELETE");
      onChanged(`Deleted ${p.name}.`);
    } catch (e) {
      setError(message(e));
    }
  }
  async function download(p: Page) {
    setError("");
    try {
      const res = await fetch("/api" + path + "/export");
      if (!res.ok) throw new Error("Could not export the page.");
      const url = URL.createObjectURL(await res.blob());
      const a = document.createElement("a");
      a.href = url;
      a.download = `start-${p.name.replace(/[^A-Za-z0-9_-]+/g, "-")}.yaml`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading the page…" empty={null}>
        {page && (
          <>
            <div className="start-bar">
              {draft ? (
                <>
                  <h2>Editing {page.name}</h2>
                  <div className="action-group header">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => void cancel(page)}
                    >
                      Cancel
                    </button>
                    <button
                      type="button"
                      className="primary"
                      disabled={busy}
                      onClick={() => void save(page, draft)}
                    >
                      {busy ? "Saving…" : "Save"}
                    </button>
                  </div>
                </>
              ) : (
                <>
                  <label className="app-search">
                    <Search size={16} aria-hidden="true" />
                    <input
                      aria-label="Search this page"
                      placeholder="Search"
                      value={search}
                      onChange={(e) => setSearch(e.target.value)}
                    />
                  </label>
                  {late && (
                    <span className="status-text warn" role="status">
                      The states may be out of date
                    </span>
                  )}
                  <ActionGroup
                    target={page.name}
                    variant="header"
                    main={
                      page.canEdit
                        ? [
                            {
                              label: "Edit Page",
                              icon: Pencil,
                              onSelect: () => {
                                onChanged("");
                                setDraft(page.definition);
                              },
                            },
                          ]
                        : []
                    }
                    more={[
                      ...(page.canEdit
                        ? [
                            {
                              label: "Page Settings",
                              onSelect: () => setDialog("settings"),
                            },
                          ]
                        : []),
                      ...(admin && page.shared
                        ? [
                            {
                              label: "Wall Links",
                              onSelect: () => setDialog("wall"),
                            },
                          ]
                        : []),
                      ...(admin
                        ? [
                            {
                              label: "Check Links",
                              onSelect: () => setDialog("check"),
                            },
                          ]
                        : []),
                      { label: "Export", onSelect: () => void download(page) },
                      ...(page.canEdit
                        ? [
                            {
                              label: "Delete Page",
                              danger: true,
                              onSelect: () => void remove(page),
                            },
                          ]
                        : []),
                    ]}
                  />
                </>
              )}
            </div>
            {draft ? (
              <Editor definition={draft} onChange={setDraft} pageId={page.id} />
            ) : (
              <>
                <PageView
                  definition={page.definition}
                  live={live}
                  search={search}
                />
                {!search &&
                  live &&
                  live.auto.length === 0 &&
                  live.widgets.length === 0 &&
                  page.definition.groups.every((g) => g.tiles.length === 0) && (
                    <Empty title="No Tiles Yet">
                      {page.canEdit
                        ? "Edit the page to add links, or to find the apps you already run."
                        : "An administrator has not added anything here."}
                    </Empty>
                  )}
              </>
            )}
            {dialog === "settings" && (
              <PageDialog
                page={page}
                admin={admin}
                ownPages={ownPages}
                onClose={() => setDialog(null)}
                onSaved={(p) => {
                  setDialog(null);
                  void read.retry();
                  onChanged(`Saved ${p.name}.`);
                }}
              />
            )}
            {dialog === "wall" && (
              <WallDialog page={page} onClose={() => setDialog(null)} />
            )}
            {dialog === "check" && (
              <CheckDialog page={page} onClose={() => setDialog(null)} />
            )}
          </>
        )}
      </ListState>
    </>
  );
}
