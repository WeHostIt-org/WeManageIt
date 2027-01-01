// ChatOps: chat platform connections for administrators, everyone's own
// linked chat accounts, and commands from chat that wait for a confirmation
// (docs/CHATOPS.md). Inside a tenant the same panels show on its ChatOps tab.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  Copy,
  Download,
  Link2,
  MessageSquarePlus,
  Plus,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { leave } from "../../lib/leave-guard";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { SuggestInput } from "../../components/Combobox";
import AccessTab from "./AccessTab";
import type { Group } from "./CommandBuilder";
import CommandsTab, { type Open } from "./CommandsTab";
import MessagesTab from "./MessagesTab";
import MyMessages from "./MyMessages";
import PostsTab from "./PostsTab";
import {
  commandName,
  makeIn,
  newCommand,
  tabIn,
  type ConfigVersion,
  type PanelConfig,
  type PanelTab,
  type PanelView,
  type Told,
} from "./panel";
import "./chatops.css";
import { InTenant, useInTenant } from "./tenant";
import {
  body,
  draftOf,
  fieldsOf,
  groupName,
  outcomeNames,
  fieldNames,
  registerLabel,
  requestIn,
  setupSteps,
  type ChatActivity,
  type ChatConnection,
  type ChatOverview,
  type ChatRequest,
  type ConnectionDraft,
} from "./model";

export default function ChatOps() {
  return <ChatOpsPanels title />;
}

/** ChatOpsPanels is the page, and with tenant the tab of a tenant's view. */
export function ChatOpsPanels({
  title = false,
  tenant = false,
  readOnly = false,
}: {
  title?: boolean;
  tenant?: boolean;
  readOnly?: boolean;
}) {
  const read = useList<ChatOverview>("/chatops", {
    maxAge: 15_000,
    isEmpty: () => false,
  });
  const [editing, setEditing] = useState<ChatConnection | "new" | null>(null),
    [setup, setSetup] = useState<ChatConnection | null>(null),
    [linking, setLinking] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const data = read.data;
  async function act(fn: () => Promise<string>) {
    setBusy(true);
    setNotice("");
    try {
      const done = await fn();
      setError("");
      setNotice(done);
      await read.reload();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const actions = data && !readOnly && (
    <div className="button-row">
      {data.connections.length > 0 && (
        <button
          type="button"
          className={data.manage ? undefined : "primary"}
          onClick={() => setLinking(true)}
        >
          <Link2 size={16} aria-hidden="true" /> Link Chat Account
        </button>
      )}
      {data.manage && (
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <MessageSquarePlus size={16} aria-hidden="true" /> Add Connection
        </button>
      )}
    </div>
  );
  return (
    <InTenant.Provider value={tenant}>
      {title ? (
        <SectionTitle
          helpDoc="chatops"
          eyebrow="NOTIFICATIONS"
          title="ChatOps"
          description="Work from Discord, Slack, Microsoft Teams, Google Chat, Telegram, Matrix or Mattermost: read status, answer alerts and run what a channel allows, always with your own permissions."
          action={actions}
        />
      ) : (
        <>
          <p className="help-text">
            Your own bot. It reaches only your servers, and every command runs
            with the permissions of the person who sent it.
          </p>
          {actions}
        </>
      )}
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ListState read={read} loading="Loading ChatOps…" empty={null}>
        {data && data.manage && !readOnly ? (
          <ControlPanel
            tenant={tenant}
            data={data}
            busy={busy}
            act={act}
            say={setNotice}
            reload={read.reload}
            onEdit={setEditing}
            onSetup={setSetup}
          />
        ) : (
          data && (
            <>
              <Waiting
                requests={data.requests}
                busy={busy || readOnly}
                act={act}
              />
              <Links data={data} busy={busy} readOnly={readOnly} act={act} />
              {!tenant && !readOnly && (
                <MyMessages links={data.links} reload={read.reload} />
              )}
              {data.manage && (
                <>
                  <Connections
                    data={data}
                    busy={busy}
                    readOnly
                    act={act}
                    onEdit={setEditing}
                    onSetup={setSetup}
                  />
                  <Activity />
                </>
              )}
            </>
          )
        )}
      </ListState>
      {editing && data && (
        <ConnectionEditor
          connection={editing === "new" ? undefined : editing}
          data={data}
          tenant={tenant}
          onClose={() => setEditing(null)}
          onSaved={(c, made) => {
            setEditing(null);
            setNotice(c.name + " saved.");
            if (made) setSetup(c);
            void read.reload();
          }}
        />
      )}
      {setup && data && (
        <SetupDialog
          connection={setup}
          base={data.base}
          onClose={() => setSetup(null)}
        />
      )}
      {linking && data && (
        <LinkDialog
          connections={data.connections}
          onClose={() => {
            setLinking(false);
            void read.reload();
          }}
        />
      )}
    </InTenant.Provider>
  );
}

type Act = (fn: () => Promise<string>) => Promise<void>;

/** ControlPanel is for those who manage ChatOps, here or in a tenant: seven
 * tabs. */
function ControlPanel({
  tenant,
  data,
  busy,
  act,
  say,
  reload,
  onEdit,
  onSetup,
}: {
  tenant: boolean;
  data: ChatOverview;
  busy: boolean;
  act: Act;
  say: (notice: string) => void;
  reload: () => Promise<unknown> | void;
  onEdit: (c: ChatConnection | "new") => void;
  onSetup: (c: ChatConnection) => void;
}) {
  const [tab, setTab] = useState<PanelTab>(() =>
      // A tenant's page keeps its own address.
      tenant
        ? "overview"
        : makeIn(location.hash)
          ? "commands"
          : tabIn(location.hash),
    ),
    [open, setOpen] = useState<Open>(null),
    [groups, setGroups] = useState<Group[]>([]),
    [view, setView] = useState<PanelView | null>(null),
    [editingPost, setEditingPost] = useState(false),
    [told, setTold] = useState<Told[]>([]);
  const read = useList<PanelView>("/chatops/config", {
    maxAge: 15_000,
    isEmpty: () => false,
  });
  useEffect(() => {
    if (read.data) setView(read.data);
  }, [read.data]);
  useEffect(() => {
    if (tenant) return;
    api<Group[]>("/iam/groups")
      .then(setGroups)
      .catch(() => {
        /* Not readable: commands keep the group they have. */
      });
  }, [tenant]);
  useEffect(() => {
    if (tenant) return;
    // Make a Chat Command, from an Action, a Procedure or a Flow.
    const make = async () => {
      const m = makeIn(location.hash);
      if (!m) return;
      const list = await api<{ id: string; name: string }[]>(
        `/${m.kind}s`,
      ).catch(() => []);
      const name = list.find((x) => x.id === m.target)?.name ?? "";
      history.replaceState(null, "", "#ChatOps?tab=commands");
      setTab("commands");
      setOpen({
        own: newCommand(crypto.randomUUID(), { ...m, name }),
        isNew: true,
      });
    };
    const on = () => {
      if (makeIn(location.hash)) void make();
      else if (/^#ChatOps(\?|$)/.test(location.hash)) {
        setTab(tabIn(location.hash));
        setOpen(null);
      }
    };
    void make();
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, [tenant]);
  const choose = (id: string) =>
    leave(() => {
      if (!tenant) history.replaceState(null, "", "#ChatOps?tab=" + id);
      setOpen(null);
      setTab(id as PanelTab);
    });
  const save = async (draft: PanelConfig) => {
    const next = await api<PanelView>("/chatops/config", "PUT", {
      version: view?.version ?? 0,
      draft,
    });
    setView(next);
    setTold([]);
    return next;
  };
  const changes = view?.changes.length ?? 0;
  return (
    <Tabs
      label="ChatOps"
      active={tab}
      onChange={choose}
      tabs={[
        { id: "overview", label: "Overview" },
        { id: "connections", label: "Connections" },
        { id: "commands", label: "Commands", badge: changes || undefined },
        { id: "messages", label: "Messages" },
        { id: "posts", label: "Posts" },
        { id: "access", label: "Access" },
        { id: "activity", label: "Activity" },
      ]}
    >
      <div className="chatops-stack">
        {changes > 0 && view && !open && !editingPost && (
          <Unpublished
            view={view}
            busy={busy}
            act={act}
            onView={(v) => {
              setView(v);
              setTold(v.told ?? []);
            }}
          />
        )}
        {told.some((t) => !t.ok || t.message) && (
          <Panel title="What the Bots Said">
            <ul className="plain-list chatops-waiting">
              {told
                .filter((t) => !t.ok || t.message)
                .map((t) => (
                  <li key={t.connection}>
                    <div>
                      <Status tone={t.ok ? "good" : "warn"}>
                        {t.connection}
                      </Status>
                      <small>
                        {t.ok ? "" : "The commands could not be registered: "}
                        {t.message}
                      </small>
                    </div>
                  </li>
                ))}
            </ul>
          </Panel>
        )}
        {tab === "overview" && (
          <PanelOverview
            data={data}
            busy={busy}
            act={act}
            onSetup={onSetup}
            onTab={choose}
            reload={reload}
            onMake={(word) => {
              choose("commands");
              setOpen({
                own: {
                  ...newCommand(crypto.randomUUID()),
                  ...(tenant ? { kind: "shortcut" as const } : {}),
                  name: commandName(word),
                },
                isNew: true,
              });
            }}
          />
        )}
        {tab === "connections" && (
          <>
            <Connections
              data={data}
              busy={busy}
              readOnly={false}
              act={act}
              onEdit={onEdit}
              onSetup={onSetup}
            />
            {view && <Defaults view={view} busy={busy} act={act} save={save} />}
          </>
        )}
        {(tab === "commands" ||
          tab === "messages" ||
          tab === "posts" ||
          tab === "access") && (
          <ListState read={read} loading="Loading commands…" empty={null}>
            {view &&
              (tab === "commands" ? (
                <CommandsTab
                  view={view}
                  data={data}
                  groups={groups}
                  open={open}
                  onOpen={setOpen}
                  save={save}
                  act={act}
                />
              ) : tab === "messages" ? (
                <MessagesTab view={view} data={data} save={save} />
              ) : tab === "posts" ? (
                <PostsTab
                  view={view}
                  data={data}
                  busy={busy}
                  save={save}
                  act={act}
                  onEditing={setEditingPost}
                />
              ) : (
                <AccessTab
                  view={view}
                  data={data}
                  groups={groups}
                  save={save}
                  onSaved={(said) => {
                    say(said);
                    void reload();
                  }}
                />
              ))}
          </ListState>
        )}
        {tab === "access" && (
          <Links data={data} busy={busy} readOnly={false} act={act} />
        )}
        {tab === "activity" && <Activity />}
        {tab === "commands" && !open && view && view.number > 0 && (
          <Versions
            key={view.number}
            view={view}
            busy={busy}
            act={act}
            onView={setView}
          />
        )}
      </div>
    </Tabs>
  );
}

const changeWords = (c: { name: string; what: string }) =>
  `${c.name} ${c.what}`;

/** Unpublished says that the draft differs from what chat follows. */
function Unpublished({
  view,
  busy,
  act,
  onView,
}: {
  view: PanelView;
  busy: boolean;
  act: Act;
  onView: (v: PanelView) => void;
}) {
  const n = view.changes.length,
    words = n === 1 ? "1 Unpublished Change" : `${n} Unpublished Changes`;
  const list =
    view.changes.slice(0, 6).map(changeWords).join(", ") +
    (n > 6 ? ` and ${n - 6} more` : "");
  return (
    <section className="chatops-unpublished" aria-label="Unpublished changes">
      <div>
        <Status tone="warn">{words}</Status>
        <p>{list}. Nothing changes in chat until you publish.</p>
      </div>
      <div className="button-row">
        <button
          type="button"
          disabled={busy}
          onClick={async () => {
            const ok = await confirmAction({
              title: "Discard the Draft?",
              body: `These changes are lost: ${list}.`,
              confirmLabel: "Discard Draft",
              danger: true,
            });
            if (ok)
              await act(async () => {
                onView(
                  await api("/chatops/config/discard", "POST", {
                    version: view.version,
                  }),
                );
                return "The draft is back to what is published.";
              });
          }}
        >
          Discard
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() =>
            void act(async () => {
              onView(
                await api("/chatops/config/publish", "POST", {
                  version: view.version,
                }),
              );
              return "Published. Discord may take a few minutes to show new commands.";
            })
          }
        >
          Publish
        </button>
      </div>
    </section>
  );
}

function PanelOverview({
  data,
  busy,
  act,
  onSetup,
  onTab,
  reload,
  onMake,
}: {
  data: ChatOverview;
  busy: boolean;
  act: Act;
  onSetup: (c: ChatConnection) => void;
  onTab: (tab: PanelTab) => void;
  reload: () => Promise<unknown> | void;
  /** onMake starts a command of one's own with a name people tried. */
  onMake: (word: string) => void;
}) {
  const tenant = useInTenant();
  const on = data.connections.filter((c) => c.enabled).length;
  const attention: {
    key: string;
    what: string;
    detail: ReactNode;
    label: string;
    go: () => void;
  }[] = [];
  const called = data.connections.filter((c) => c.enabled && !c.dialOut);
  if (!data.base.startsWith("https://") && called.length > 0)
    attention.push({
      key: "base",
      what: "WeManageIt has no public https address",
      detail: `${called.map((c) => c.name).join(", ")} ${called.length === 1 ? "needs" : "need"} one, so commands cannot arrive. Discord and Slack also work without: have WeManageIt connect to them.`,
      label: tenant ? "Open Connections" : "Open Settings",
      go: () => (tenant ? onTab("connections") : (location.hash = "#Settings")),
    });
  for (const c of data.connections) {
    if (c.enabled && c.dialState === "problem")
      attention.push({
        key: "dial" + c.id,
        what: c.name + " is not connected",
        detail: c.dialProblem,
        label: "Open Connections",
        go: () => onTab("connections"),
      });
    if (c.enabled && !c.lastEventAt)
      attention.push({
        key: "new" + c.id,
        what: c.name + " has not received a command yet",
        detail: "Finish its setup on the chat platform, then send whoami.",
        label: "Set Up",
        go: () => onSetup(c),
      });
    if (c.enabled && c.channels.length === 0)
      attention.push({
        key: "ch" + c.id,
        what: c.name + " has no channels",
        detail: "Commands are taken from listed channels only.",
        label: "Open Connections",
        go: () => onTab("connections"),
      });
    if (
      c.lastRefusedAt &&
      Date.now() - new Date(c.lastRefusedAt).getTime() < 24 * 3600_000
    )
      attention.push({
        key: "ref" + c.id,
        what: c.name + " refused a request it could not verify",
        detail: (
          <>
            <Ago at={c.lastRefusedAt} />. Its secret may have changed, or
            someone else sent it.
          </>
        ),
        label: "Open Connections",
        go: () => onTab("connections"),
      });
  }
  return (
    <>
      <MetricStrip
        label="ChatOps today"
        items={[
          {
            label: "Commands Today",
            value: data.stats
              ? data.stats.commands.toLocaleString()
              : "Unknown",
          },
          {
            label: "Refused",
            value: data.stats ? data.stats.refused.toLocaleString() : "Unknown",
          },
          {
            label: "Linked Accounts",
            value: data.links.length.toLocaleString(),
          },
          { label: "Bots On", value: `${on} of ${data.connections.length}` },
        ]}
      />
      <Waiting requests={data.requests} busy={busy} act={act} />
      {data.connections.length === 0 ? (
        <Panel title="Get Started">
          <Empty title="No Bots Yet">
            Add a connection to the chat app your team uses. Discord and Slack
            also work without a public address. Then link your own chat account
            and send a command.
          </Empty>
        </Panel>
      ) : (
        <Panel title="Needs Attention">
          {attention.length === 0 ? (
            <Status tone="good">Nothing needs attention.</Status>
          ) : (
            <ul className="plain-list chatops-waiting">
              {attention.map((a) => (
                <li key={a.key}>
                  <div>
                    <Status tone="warn">{a.what}</Status>
                    <small>{a.detail}</small>
                  </div>
                  <button type="button" onClick={a.go}>
                    {a.label}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Panel>
      )}
      {data.unknown.length > 0 && (
        <Panel title="Words That Are No Command">
          <ul className="plain-list chatops-waiting">
            {data.unknown.map((x) => (
              <li key={x.word}>
                <div>
                  <span className="mono">{x.word}</span>
                  <small>
                    {x.people === 1 ? "1 person" : `${x.people} people`} sent it
                    in the last two weeks
                    {x.times > x.people && `, ${x.times} times in all`}
                  </small>
                </div>
                <button
                  type="button"
                  aria-label={"Make the command " + x.word}
                  onClick={() => onMake(x.word)}
                >
                  Make Command
                </button>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      {!tenant && <MyMessages links={data.links} reload={reload} />}
      {data.links.some((l) => l.mine) ? null : (
        <p className="muted">
          Your own chat account is not linked yet. Choose Link Chat Account to
          send commands as yourself.
        </p>
      )}
    </>
  );
}

function zones(): string[] {
  const intl = Intl as unknown as {
    supportedValuesOf?: (k: string) => string[];
  };
  return ["UTC", ...(intl.supportedValuesOf?.("timeZone") ?? [])];
}

/** Defaults hold where a command does not say otherwise. */
function Defaults({
  view,
  busy,
  act,
  save,
}: {
  view: PanelView;
  busy: boolean;
  act: Act;
  save: (draft: PanelConfig) => Promise<PanelView>;
}) {
  const now = view.draft.defaults;
  const [d, setD] = useState(now);
  const dirty = d.answer !== now.answer || d.timeZone !== now.timeZone;
  return (
    <Panel title="Message Defaults">
      <div className="form-grid">
        <Field label="Who Sees Answers" hint="Each command can change this.">
          <select
            value={d.answer}
            onChange={(e) =>
              setD({ ...d, answer: e.target.value as typeof d.answer })
            }
          >
            <option value="person">Only the Person Who Asked</option>
            <option value="channel">The Channel</option>
          </select>
        </Field>
        <Field label="Time Zone in Messages" hint="Empty is UTC.">
          <SuggestInput
            value={d.timeZone}
            suggestions={zones()}
            placeholder="UTC"
            onChange={(e) => setD({ ...d, timeZone: e.target.value.trim() })}
          />
        </Field>
      </div>
      {d.answer === "channel" && (
        <p className="notice warning" role="note">
          Everyone in a channel then reads answers such as open alerts and
          server names, also people without an account here.
        </p>
      )}
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={busy || !dirty}
          onClick={() =>
            void act(async () => {
              await save({ ...view.draft, defaults: d });
              return "Saved as a draft.";
            })
          }
        >
          Save Draft
        </button>
      </div>
    </Panel>
  );
}

/** Versions are the earlier published settings. */
function Versions({
  view,
  busy,
  act,
  onView,
}: {
  view: PanelView;
  busy: boolean;
  act: Act;
  onView: (v: PanelView) => void;
}) {
  const read = useList<ConfigVersion[]>("/chatops/config/versions", {
    maxAge: 5_000,
  });
  return (
    <Panel title="Published Versions" flush={read.phase === "loaded"}>
      <ListState read={read} loading="Loading versions…" empty={null}>
        <TableWrap label="Published versions">
          <table>
            <thead>
              <tr>
                <th scope="col">Version</th>
                <th scope="col">Published</th>
                <th scope="col">Changes</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((v) => (
                <tr key={v.number}>
                  <th scope="row">
                    {v.number}
                    {v.number === view.number && <small>In use</small>}
                  </th>
                  <td>
                    {formatDateTime(v.publishedAt)}
                    <small>{v.publishedBy}</small>
                  </td>
                  <td>{v.changes.map(changeWords).join(", ")}</td>
                  <td>
                    <button
                      type="button"
                      disabled={busy || v.number === view.number}
                      aria-label={`Restore version ${v.number} to the draft`}
                      onClick={async () => {
                        const ok =
                          view.changes.length === 0 ||
                          (await confirmAction({
                            title: "Replace the Draft?",
                            body: "The draft has changes that are not published. They are lost.",
                            confirmLabel: "Replace Draft",
                            danger: true,
                          }));
                        if (ok)
                          await act(async () => {
                            onView(
                              await api(
                                `/chatops/config/versions/${v.number}/restore`,
                                "POST",
                                { version: view.version },
                              ),
                            );
                            return `Version ${v.number} is in the draft. Publish it to use it.`;
                          });
                      }}
                    >
                      Restore to Draft
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </Panel>
  );
}

/** Waiting are the person's own commands that need a confirmation here. */
function Waiting({
  requests,
  busy,
  act,
}: {
  requests: ChatRequest[];
  busy: boolean;
  act: Act;
}) {
  const [asked, setAsked] = useState(() =>
    typeof location === "undefined" ? "" : requestIn(location.hash),
  );
  useEffect(() => {
    const on = () => setAsked(requestIn(location.hash));
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  if (requests.length === 0)
    return asked ? (
      <p role="status">
        Nothing is waiting for a confirmation. The command expired or was
        already answered.
      </p>
    ) : null;
  return (
    <Panel title="Waiting for Your Confirmation">
      <p>
        Confirm only what you asked for in chat. Each one expires after 10
        minutes.
      </p>
      <ul className="plain-list chatops-waiting">
        {requests.map((r) => (
          <li key={r.id} aria-current={r.id === asked || undefined}>
            <div>
              <strong>{r.summary}</strong>
              <small>
                From {r.channel} in {r.connection}, <Ago at={r.createdAt} />
              </small>
            </div>
            <div className="button-row">
              <button
                type="button"
                disabled={busy}
                aria-label={"Cancel: " + r.summary}
                onClick={() =>
                  void act(async () => {
                    await api(`/chatops/requests/${r.id}/cancel`, "POST");
                    return "Cancelled.";
                  })
                }
              >
                Cancel
              </button>
              {r.confirmIn === "second" ? (
                <span>Another person confirms it in the channel.</span>
              ) : (
                <button
                  type="button"
                  className="danger"
                  disabled={busy}
                  aria-label={"Confirm: " + r.summary}
                  onClick={() =>
                    void act(async () => {
                      const out = await api<{ result: string }>(
                        `/chatops/requests/${r.id}/confirm`,
                        "POST",
                      );
                      return out.result;
                    })
                  }
                >
                  Confirm
                </button>
              )}
            </div>
          </li>
        ))}
      </ul>
    </Panel>
  );
}

function Links({
  data,
  busy,
  readOnly,
  act,
}: {
  data: ChatOverview;
  busy: boolean;
  readOnly: boolean;
  act: Act;
}) {
  async function unlink(l: ChatOverview["links"][number]) {
    const name = l.chatName || l.chatUser;
    const ok = await confirmAction({
      title: targetTitle("Unlink", { kind: "Chat Account", names: [name] }),
      body: `It stops acting as ${l.username} at once.`,
      confirmLabel: "Unlink Account",
      danger: true,
    });
    if (ok)
      await act(async () => {
        await api("/chatops/links/" + l.id, "DELETE");
        return name + " is unlinked.";
      });
  }
  return (
    <Panel
      title={data.manage ? "Linked Chat Accounts" : "My Chat Accounts"}
      flush={data.links.length > 0}
    >
      {data.links.length === 0 ? (
        <Empty title="No Linked Chat Accounts">
          {data.connections.length === 0
            ? "There is no chat connection to link to yet."
            : "Link your chat account to send commands as yourself."}
        </Empty>
      ) : (
        <TableWrap label="Linked chat accounts">
          <table>
            <thead>
              <tr>
                <th scope="col">Chat Account</th>
                <th scope="col">Acts As</th>
                <th scope="col">Connection</th>
                <th scope="col">Last Used</th>
                {!readOnly && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {data.links.map((l) => (
                <tr key={l.id}>
                  <td>
                    {l.chatName || l.chatUser}
                    {l.chatName && <small className="mono">{l.chatUser}</small>}
                  </td>
                  <td>
                    {l.username}
                    {l.mine && data.manage ? " (you)" : ""}
                  </td>
                  <td>{l.connection}</td>
                  <td>{l.lastUsedAt ? <Ago at={l.lastUsedAt} /> : "Never"}</td>
                  {!readOnly && (
                    <td>
                      <button
                        type="button"
                        disabled={busy}
                        aria-label={"Unlink " + (l.chatName || l.chatUser)}
                        onClick={() => void unlink(l)}
                      >
                        Unlink
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

/** stateOf is what the list says of a connection. */
const stateOf = (c: ChatConnection): [string, "good" | "warn" | "neutral"] =>
  !c.enabled
    ? ["Off", "neutral"]
    : c.dialState === "problem"
      ? ["Not Connected", "warn"]
      : c.dialState === "connecting"
        ? ["Connecting", "neutral"]
        : c.dialState === "connected"
          ? ["Connected", "good"]
          : ["On", "good"];

function Connections({
  data,
  busy,
  readOnly,
  act,
  onEdit,
  onSetup,
}: {
  data: ChatOverview;
  busy: boolean;
  readOnly: boolean;
  act: Act;
  onEdit: (c: ChatConnection | "new") => void;
  onSetup: (c: ChatConnection) => void;
}) {
  const label = (name: string) =>
    data.providers.find((p) => p.name === name)?.label ?? name;
  async function remove(c: ChatConnection) {
    const ok = await confirmAction({
      title: targetTitle("Remove", { kind: "Connection", names: [c.name] }),
      body: "Its channels and linked chat accounts go with it, and alerts are no longer posted there.",
      confirmLabel: "Remove Connection",
      danger: true,
    });
    if (ok)
      await act(async () => {
        await api("/chatops/connections/" + c.id, "DELETE");
        return c.name + " is removed.";
      });
  }
  return (
    <Panel title="Connections" flush={data.connections.length > 0}>
      {data.connections.length === 0 ? (
        <Empty
          title="No Connections Yet"
          action={
            !readOnly && (
              <button type="button" onClick={() => onEdit("new")}>
                Add Connection
              </button>
            )
          }
        >
          Add one to take commands from a chat platform and post alerts with
          buttons.
        </Empty>
      ) : (
        <TableWrap label="Chat connections">
          <table>
            <thead>
              <tr>
                <th scope="col">Connection</th>
                <th scope="col">State</th>
                <th scope="col">Channels</th>
                <th scope="col">Last Command</th>
                {!readOnly && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {data.connections.map((c) => (
                <tr key={c.id}>
                  <td>
                    <strong>{c.name}</strong>
                    <small>{label(c.provider)}</small>
                  </td>
                  <td>
                    <Status tone={stateOf(c)[1]}>{stateOf(c)[0]}</Status>
                    {c.enabled && c.dialState === "problem" && (
                      <small>{c.dialProblem}</small>
                    )}
                    {c.lastRefusedAt && (
                      <small>
                        Refused an unverified request{" "}
                        <Ago at={c.lastRefusedAt} />
                      </small>
                    )}
                  </td>
                  <td>
                    {c.channels.length === 0
                      ? "None allowed"
                      : c.channels.map((x) => x.name).join(", ")}
                  </td>
                  <td>
                    {c.lastEventAt ? <Ago at={c.lastEventAt} /> : "Never"}
                  </td>
                  {!readOnly && (
                    <td>
                      <ActionGroup
                        target={c.name}
                        main={[
                          {
                            label: "Edit",
                            disabled: busy,
                            onSelect: () => onEdit(c),
                          },
                          { label: "Set Up", onSelect: () => onSetup(c) },
                        ]}
                        more={[
                          ...c.channels.slice(0, 10).map((x) => ({
                            label: "Send Test to " + x.name,
                            disabled: busy || !c.enabled,
                            reason: c.enabled
                              ? undefined
                              : "The connection is off",
                            onSelect: () =>
                              act(async () => {
                                await api(
                                  `/chatops/connections/${c.id}/test`,
                                  "POST",
                                  { channel: x.channel },
                                );
                                return "Test message sent to " + x.name + ".";
                              }),
                          })),
                          {
                            label: "Remove Connection",
                            danger: true,
                            disabled: busy,
                            onSelect: () => remove(c),
                          },
                        ]}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function Activity() {
  const read = useList<ChatActivity[]>("/chatops/activity", {
    maxAge: 15_000,
  });
  const [only, setOnly] = useState("all");
  const shown = (read.data ?? []).filter(
    (a) => only === "all" || a.outcome === "refused" || a.outcome === "failed",
  );
  return (
    <Panel
      title="Recent Commands"
      flush={read.phase === "loaded"}
      action={
        <div className="segmented" role="group" aria-label="Show">
          {[
            ["all", "All"],
            ["wrong", "Refused and Failed"],
          ].map(([id, label]) => (
            <button
              key={id}
              type="button"
              aria-pressed={only === id}
              onClick={() => setOnly(id)}
            >
              {label}
            </button>
          ))}
        </div>
      }
    >
      <ListState
        read={read}
        loading="Loading recent commands…"
        empty={
          <Empty title="No Commands Yet">
            Commands from chat show here, with who sent them and what came of
            them.
          </Empty>
        }
      >
        <TableWrap label="Recent commands from chat">
          <table>
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Person</th>
                <th scope="col">Command</th>
                <th scope="col">Channel</th>
                <th scope="col">Result</th>
              </tr>
            </thead>
            <tbody>
              {shown.length === 0 && (
                <tr>
                  <td colSpan={5}>No refused or failed commands.</td>
                </tr>
              )}
              {shown.map((a) => {
                const [label, tone] = outcomeNames[a.outcome] ?? [
                  a.outcome,
                  "neutral",
                ];
                return (
                  <tr key={a.id}>
                    <td>{formatDateTime(a.at)}</td>
                    <td>
                      {a.username || "Not linked"}
                      <small>{a.chatName || a.chatUser}</small>
                    </td>
                    <td className="mono">{a.command}</td>
                    <td>
                      {a.channel}
                      <small>{a.connection}</small>
                    </td>
                    <td>
                      <Status tone={tone}>{label}</Status>
                      {a.detail && <small>{a.detail}</small>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </Panel>
  );
}

function CopyRow({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="chatops-copy">
      <span className="mono">{value}</span>
      <button
        type="button"
        aria-label={"Copy " + label}
        onClick={() =>
          void navigator.clipboard?.writeText(value).then(() => setCopied(true))
        }
      >
        <Copy size={15} aria-hidden="true" /> {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

function LinkDialog({
  connections,
  onClose,
}: {
  connections: ChatConnection[];
  onClose: () => void;
}) {
  const on = connections.filter((c) => c.enabled);
  const [id, setId] = useState(on[0]?.id ?? ""),
    [code, setCode] = useState<{ command: string; expiresAt: string } | null>(
      null,
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function make(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      setCode(await api("/chatops/links/code", "POST", { connectionId: id }));
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Link Chat Account" onClose={onClose}>
      <ErrorBox error={error} />
      {on.length === 0 ? (
        <p>No chat connection is on.</p>
      ) : code ? (
        <>
          <p>
            Send this to the bot from your own chat account before{" "}
            {formatDateTime(code.expiresAt)}. It works once.
          </p>
          <CopyRow label="the link command" value={code.command} />
          <p className="notice warning" role="note">
            Whoever sends this code acts as you. Send it in a private chat with
            the bot, and do not share it.
          </p>
          <div className="form-actions">
            <button type="button" className="primary" onClick={onClose}>
              Done
            </button>
          </div>
        </>
      ) : (
        <form onSubmit={make}>
          <Field label="Connection">
            <select value={id} onChange={(e) => setId(e.target.value)}>
              {on.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <p>
            Commands from the linked chat account run with your permissions.
          </p>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy}>
              Make Code
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function SetupDialog({
  connection: c,
  base,
  onClose,
}: {
  connection: ChatConnection;
  base: string;
  onClose: () => void;
}) {
  const [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const endpoint = base + c.endpoint,
    tenant = useInTenant();
  return (
    <Modal title={"Set Up " + c.name} onClose={onClose} medium>
      {c.dialOut ? (
        <p>
          WeManageIt connects to the chat platform itself, so it needs no public
          address.
        </p>
      ) : (
        <>
          {!base.startsWith("https://") && (
            <p className="notice warning" role="note">
              {tenant
                ? "This service has no public https address yet, so the chat platform cannot reach it. Ask your provider."
                : "Set WeManageIt's public https address in Settings first. The chat platform posts to it."}
            </p>
          )}
          <Field label="Address the Platform Posts To">
            <input readOnly value={endpoint} className="mono" />
          </Field>
        </>
      )}
      <ol className="chatops-steps">
        {setupSteps(c.provider, endpoint, c.dialOut).map((s) => (
          <li key={s}>{s}</li>
        ))}
      </ol>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        {c.provider === "teams" && base.startsWith("https://") && (
          <a
            className="button"
            href={`/api/chatops/connections/${encodeURIComponent(c.id)}/teams-app`}
            download
          >
            <Download size={16} aria-hidden="true" /> Download App Package
          </a>
        )}
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            setNotice("");
            try {
              const out = await api<{ message: string }>(
                `/chatops/connections/${c.id}/register`,
                "POST",
              );
              setNotice(out.message);
              setError("");
            } catch (e) {
              setError(message(e));
            } finally {
              setBusy(false);
            }
          }}
        >
          {registerLabel(c.provider)}
        </button>
      </div>
    </Modal>
  );
}

type Runnable = { id: string; name: string };

function ConnectionEditor({
  connection,
  data,
  tenant,
  onClose,
  onSaved,
}: {
  connection?: ChatConnection;
  data: ChatOverview;
  tenant: boolean;
  onClose: () => void;
  onSaved: (c: ChatConnection, made: boolean) => void;
}) {
  const [d, setD] = useState<ConnectionDraft>(() =>
      connection
        ? draftOf(connection)
        : {
            ...draftOf(),
            provider: data.providers[0]?.name ?? "discord",
            // This way works with and without a public address.
            dialOut: true,
          },
    ),
    [items, setItems] = useState<Runnable[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const provider =
    data.providers.find((p) => p.name === d.provider) ?? data.providers[0];
  const runs = data.groups.includes("run");
  const dialOut = d.dialOut && provider.dials,
    need = fieldsOf(provider, dialOut),
    reachable = data.base.startsWith("https://");
  useEffect(() => {
    if (!runs) return;
    for (const kind of ["action", "procedure"])
      api<{ id: string; name: string }[]>(`/${kind}s`)
        .then((l) =>
          setItems((had) => [
            ...had.filter((x) => !x.id.startsWith(kind + ":")),
            ...l.map((x) => ({ id: `${kind}:${x.id}`, name: x.name })),
          ]),
        )
        .catch(() => {
          /* Not served here, or not readable: none to choose. */
        });
  }, [runs]);
  const channel = (
    i: number,
    change: Partial<ConnectionDraft["channels"][number]>,
  ) =>
    setD({
      ...d,
      channels: d.channels.map((c, n) => (n === i ? { ...c, ...change } : c)),
    });
  const secret = (k: string, stored: boolean) => ({
    required: !stored,
    placeholder: stored ? "Stored" : undefined,
    value: d.secrets[k] ?? "",
    onChange: (e: { target: { value: string } }) =>
      setD({ ...d, secrets: { ...d.secrets, [k]: e.target.value } }),
  });
  const toggle = (list: string[], v: string, on: boolean) =>
    on ? [...list, v] : list.filter((x) => x !== v);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const saved = await api<ChatConnection>(
        "/chatops/connections" + (connection ? "/" + connection.id : ""),
        connection ? "PUT" : "POST",
        body(d, provider),
      );
      onSaved(saved, !connection);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={connection ? "Edit " + connection.name : "Add Chat Connection"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <fieldset disabled={busy} className="chatops-form">
          <div className="form-grid">
            <Field label="Platform">
              <select
                value={d.provider}
                disabled={!!connection}
                onChange={(e) =>
                  setD({
                    ...d,
                    provider: e.target.value,
                    settings: {},
                    secrets: {},
                  })
                }
              >
                {data.providers.map((p) => (
                  <option key={p.name} value={p.name}>
                    {p.label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Name">
              <input
                required
                maxLength={80}
                value={d.name}
                onChange={(e) => setD({ ...d, name: e.target.value })}
              />
            </Field>
            {provider.dials && (
              <fieldset className="chatops-checks chatops-how">
                <legend>How It Connects</legend>
                <div className="segmented">
                  {(
                    [
                      [true, "WeManageIt Connects to " + provider.label],
                      [false, provider.label + " Calls WeManageIt"],
                    ] as const
                  ).map(([v, label]) => (
                    <button
                      key={label}
                      type="button"
                      aria-pressed={dialOut === v}
                      onClick={() => setD({ ...d, dialOut: v })}
                    >
                      {label}
                    </button>
                  ))}
                </div>
                <p className="muted chatops-note">
                  {dialOut
                    ? "Works behind a home router. No public address is needed."
                    : "Needs a public https address that " +
                      provider.label +
                      " can reach."}
                </p>
              </fieldset>
            )}
            {need.settings.map((k) => (
              <Field
                key={k}
                label={fieldNames[k]?.[0] ?? k}
                hint={fieldNames[k]?.[1] || undefined}
              >
                <input
                  required
                  value={d.settings[k] ?? ""}
                  onChange={(e) =>
                    setD({
                      ...d,
                      settings: { ...d.settings, [k]: e.target.value },
                    })
                  }
                />
              </Field>
            ))}
            {need.secrets.map((k) => {
              const stored = !!connection?.configured.includes(k);
              return (
                <Field
                  key={k}
                  label={fieldNames[k]?.[0] ?? k}
                  hint={
                    stored
                      ? "Stored; leave empty to keep it"
                      : fieldNames[k]?.[1] || undefined
                  }
                >
                  {k === "serviceAccount" ? (
                    <textarea
                      rows={4}
                      className="mono"
                      autoComplete="off"
                      spellCheck={false}
                      {...secret(k, stored)}
                    />
                  ) : (
                    <input
                      type="password"
                      autoComplete="off"
                      {...secret(k, stored)}
                    />
                  )}
                </Field>
              );
            })}
            {!provider.appOnly && (
              <Field
                label="Confirm Restarts and Runs"
                hint="In the app needs a recent sign-in, so a stolen chat account alone cannot change anything important."
              >
                <select
                  value={d.confirmIn}
                  onChange={(e) =>
                    setD({
                      ...d,
                      confirmIn: e.target.value as ConnectionDraft["confirmIn"],
                    })
                  }
                >
                  <option value="app">In WeManageIt</option>
                  <option value="chat">With a Button in Chat</option>
                </select>
              </Field>
            )}
            {!dialOut && (
              <Field
                label="Allowed Source Addresses (Optional)"
                hint={`Addresses or ranges ${provider.label} posts from, one on each line. Empty allows any.`}
              >
                <textarea
                  rows={2}
                  className="mono"
                  value={d.addresses}
                  onChange={(e) => setD({ ...d, addresses: e.target.value })}
                />
              </Field>
            )}
          </div>
          {!dialOut && !reachable && (
            <p className="notice warning" role="note">
              WeManageIt has no public https address yet, so {provider.label}{" "}
              cannot reach it.
            </p>
          )}
          {provider.appOnly && (
            <p className="notice warning" role="note">
              {provider.label} does not prove who sent a command: whoever has
              the command token can use any name. Every change is therefore
              confirmed in WeManageIt. Allow only your server's address, so that
              others cannot send commands.
            </p>
          )}
          {!provider.appOnly && d.confirmIn === "chat" && (
            <p className="notice warning" role="note">
              Whoever holds a linked chat account can then restart containers
              and run what the channels allow, without signing in to WeManageIt.
            </p>
          )}
          <label className="check">
            <input
              type="checkbox"
              checked={d.enabled}
              onChange={(e) => setD({ ...d, enabled: e.target.checked })}
            />
            Take Commands and Post Messages
          </label>
          {!tenant && provider.settings.includes("server") && (
            <label className="check">
              <input
                type="checkbox"
                checked={d.allowPrivate}
                onChange={(e) => setD({ ...d, allowPrivate: e.target.checked })}
              />
              The server has a private address
            </label>
          )}
          <h3>Allowed Channels</h3>
          <HelpTip as="p" doc="chatops">
            Commands are taken from these channels only. Send whoami in a
            channel to learn its ID.
          </HelpTip>
          {d.channels.map((c, i) => (
            <fieldset key={i} className="chatops-channel">
              <legend>{c.name || c.channel || "New Channel"}</legend>
              <div className="form-grid">
                <Field label="Channel ID">
                  <input
                    required
                    value={c.channel}
                    onChange={(e) => channel(i, { channel: e.target.value })}
                  />
                </Field>
                <Field label="Name">
                  <input
                    maxLength={80}
                    value={c.name}
                    onChange={(e) => channel(i, { name: e.target.value })}
                  />
                </Field>
              </div>
              <div
                className="chatops-commands"
                role="group"
                aria-label={"Commands allowed in " + (c.name || "this channel")}
              >
                {data.groups.map((g) => (
                  <label className="check" key={g}>
                    <input
                      type="checkbox"
                      checked={c.commands.includes(g)}
                      onChange={(e) =>
                        channel(i, {
                          commands: toggle(c.commands, g, e.target.checked),
                        })
                      }
                    />
                    {groupName(g)}
                  </label>
                ))}
              </div>
              {c.commands.includes("run") && (
                <Field
                  label="Actions and Procedures It May Run"
                  hint="Hold Ctrl or Command to choose several."
                  keepHint
                >
                  <select
                    multiple
                    size={Math.min(6, Math.max(2, items.length))}
                    value={c.runnable}
                    onChange={(e) =>
                      channel(i, {
                        runnable: [...e.target.selectedOptions].map(
                          (o) => o.value,
                        ),
                      })
                    }
                  >
                    {items.map((x) => (
                      <option key={x.id} value={x.id}>
                        {x.name} (
                        {x.id.startsWith("action:") ? "Action" : "Procedure"})
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              <button
                type="button"
                className="destructive"
                aria-label={
                  "Remove channel " + (c.name || c.channel || String(i + 1))
                }
                onClick={() =>
                  setD({
                    ...d,
                    channels: d.channels.filter((_, n) => n !== i),
                  })
                }
              >
                <Trash2 size={15} aria-hidden="true" /> Remove Channel
              </button>
            </fieldset>
          ))}
          <button
            type="button"
            onClick={() =>
              setD({
                ...d,
                channels: [
                  ...d.channels,
                  {
                    channel: "",
                    name: "",
                    commands: data.groups.filter((g) =>
                      ["status", "alerts", "oncall"].includes(g),
                    ),
                    runnable: [],
                  },
                ],
              })
            }
          >
            <Plus size={15} aria-hidden="true" /> Add Channel
          </button>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary">Save Connection</button>
          </div>
        </fieldset>
      </form>
    </Modal>
  );
}
