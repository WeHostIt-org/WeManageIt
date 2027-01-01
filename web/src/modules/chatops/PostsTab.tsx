// The Posts tab: what the bot posts by itself. Status boards are one message
// kept up to date, reports go out on a schedule, incident rooms follow one
// incident each, and the public status command answers anyone in the chat.
import { useEffect, useRef, useState } from "react";
import { ArrowLeft, Clock, MessagesSquare, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { setLeaveGuard } from "../../lib/leave-guard";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import ActionGroup from "../../components/ActionGroup";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { ChatPreview, useApp } from "./ChatPreview";
import type { SaveDraft } from "./CommandsTab";
import type { ChatOverview } from "./model";
import { channelsOf, type PanelView } from "./panel";
import { RoomPanels, RoomPreview } from "./RoomPanels";
import { useInTenant } from "./tenant";
import {
  dayNames,
  kindTitles,
  newPost,
  partsIn,
  postProblem,
  specOf,
  whenNames,
  whenWords,
  type Post,
  type PostKind,
  type PostPreview,
  type PostSpec,
} from "./posts";

type Named = { id: string; name: string };
type Act = (fn: () => Promise<string>) => Promise<void>;

export default function PostsTab({
  view,
  data,
  busy,
  save,
  act,
  onEditing,
}: {
  view: PanelView;
  data: ChatOverview;
  busy: boolean;
  save: SaveDraft;
  act: Act;
  /** onEditing says that one post fills the tab. */
  onEditing: (on: boolean) => void;
}) {
  const read = useList<Post[]>("/chatops/posts", {
    maxAge: 15_000,
    isEmpty: () => false,
  });
  const [open, setOpen] = useState<Post | PostKind | null>(null);
  useEffect(() => {
    onEditing(open !== null);
    return () => onEditing(false);
  }, [open, onEditing]);
  const channels = channelsOf(data.connections),
    tenant = useInTenant();
  if (open)
    return (
      <PostEditor
        key={typeof open === "string" ? open : open.id}
        post={typeof open === "string" ? null : open}
        kind={typeof open === "string" ? open : open.kind}
        data={data}
        zone={view.published.defaults.timeZone || "UTC"}
        onClose={() => {
          setOpen(null);
          void read.reload();
        }}
      />
    );
  const turn = (p: Post, enabled: boolean) =>
    act(async () => {
      await api("/chatops/posts/" + p.id, "PUT", {
        ...specOf(p),
        enabled,
        version: p.version,
      });
      await read.reload();
      return `${p.name} is ${enabled ? (p.kind === "room" ? "on. The next incidents get a room" : "on. It shows what you may see") : "off"}.`;
    });
  const send = (p: Post) =>
    act(async () => {
      await api(`/chatops/posts/${p.id}/send`, "POST");
      await read.reload();
      return p.kind === "board"
        ? `${p.name} is up to date.`
        : `${p.name} is sent to ${p.channelName}.`;
    });
  const remove = async (p: Post) => {
    const ok = await confirmAction({
      title: targetTitle("Delete", {
        kind: kindTitles[p.kind],
        names: [p.name],
      }),
      body:
        p.kind === "board"
          ? "Its message stays in the channel and says that it is no longer updated."
          : p.kind === "room"
            ? "Rooms that are open stay in chat, and get no more updates."
            : "Reports already sent stay in the channel.",
      confirmLabel: "Delete " + kindTitles[p.kind],
      danger: true,
    });
    if (ok)
      await act(async () => {
        await api("/chatops/posts/" + p.id, "DELETE");
        await read.reload();
        return p.name + " is deleted.";
      });
  };
  const table = (kind: PostKind, title: string, none: string) => {
    const list = (read.data ?? []).filter((p) => p.kind === kind);
    return (
      <Panel title={title} flush={list.length > 0}>
        {list.length === 0 ? (
          <Empty title={`No ${title} Yet`}>{none}</Empty>
        ) : (
          <TableWrap label={title}>
            <table>
              <thead>
                <tr>
                  <th scope="col">Post</th>
                  <th scope="col">Channel</th>
                  <th scope="col">{kind === "room" ? "Opens For" : "When"}</th>
                  <th scope="col">Last Posted</th>
                  <th scope="col">State</th>
                  <th scope="col">Actions</th>
                </tr>
              </thead>
              <tbody>
                {list.map((p) => (
                  <tr key={p.id}>
                    <th scope="row">
                      {p.name}
                      <small>
                        {p.runsAs
                          ? `Shows what ${p.runsAs} may see`
                          : "Whoever saved it is gone. Save it again to restart it."}
                      </small>
                    </th>
                    <td>
                      {p.channelName}
                      <small>{p.connection}</small>
                    </td>
                    <td>{whenWords(p)}</td>
                    <td>
                      {p.lastAt ? <Ago at={p.lastAt} /> : "Never"}
                      {p.problem && <Status tone="warn">{p.problem}</Status>}
                    </td>
                    <td>
                      <label className="check chatops-switch">
                        <input
                          type="checkbox"
                          role="switch"
                          aria-label={p.name + " is on"}
                          checked={p.enabled}
                          disabled={busy}
                          onChange={(e) => void turn(p, e.target.checked)}
                        />
                        {p.enabled ? "On" : "Off"}
                      </label>
                    </td>
                    <td>
                      <ActionGroup
                        target={p.name}
                        main={[{ label: "Edit", onSelect: () => setOpen(p) }]}
                        more={[
                          ...(kind === "room"
                            ? []
                            : [
                                {
                                  label:
                                    kind === "board"
                                      ? "Update Now"
                                      : "Send Now",
                                  onSelect: () => void send(p),
                                },
                              ]),
                          {
                            label: "Delete " + kindTitles[kind],
                            danger: true,
                            onSelect: () => void remove(p),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
    );
  };
  return (
    <>
      <div className="toolbar" role="group" aria-label="Posts">
        {!tenant && (
          <button
            type="button"
            disabled={channels.length === 0}
            onClick={() => setOpen("room")}
          >
            <MessagesSquare size={16} aria-hidden="true" /> New Incident Room
          </button>
        )}
        <button
          type="button"
          disabled={channels.length === 0}
          onClick={() => setOpen("report")}
        >
          <Clock size={16} aria-hidden="true" /> New Report
        </button>
        <button
          type="button"
          className="primary"
          disabled={channels.length === 0}
          onClick={() => setOpen("board")}
        >
          <Plus size={16} aria-hidden="true" /> New Status Board
        </button>
      </div>
      {channels.length === 0 && (
        <p className="muted">
          A post needs a channel. Add one to a bot under Connections first.
        </p>
      )}
      <ListState read={read} loading="Loading posts…" empty={null}>
        <div className="chatops-stack">
          {table(
            "board",
            "Status Boards",
            "A board is one message that the bot keeps up to date, so the channel stays quiet.",
          )}
          {table(
            "report",
            "Reports",
            tenant
              ? "A report goes out on a schedule."
              : "A report goes out on a schedule, or when the on-call shift changes.",
          )}
          {!tenant &&
            table(
              "room",
              "Incident Rooms",
              "Each new incident gets a thread or a channel, with its updates, notes and a summary at the end.",
            )}
        </div>
      </ListState>
      {!tenant && (
        <PublicStatus
          key={JSON.stringify(view.draft.public)}
          view={view}
          data={data}
          busy={busy}
          act={act}
          save={save}
        />
      )}
    </>
  );
}

/** PublicStatus is /status for anyone in the chat, part of the draft. */
function PublicStatus({
  view,
  data,
  busy,
  act,
  save,
}: {
  view: PanelView;
  data: ChatOverview;
  busy: boolean;
  act: Act;
  save: SaveDraft;
}) {
  const now = view.draft.public;
  const [p, setP] = useState(now),
    [pages, setPages] = useState<
      (Named & { title: string; published: boolean })[] | null
    >(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<(Named & { title: string; published: boolean })[]>("/uptime/pages")
      .then((l) => setPages(l.filter((x) => x.published)))
      .catch((e) => setError(message(e)));
  }, []);
  const some = p.channels.length > 0;
  const [only, setOnly] = useState(some);
  const next = { ...p, channels: only ? p.channels : [] };
  const problem =
    p.on && !p.page
      ? "Choose a status page."
      : p.on && only && !some
        ? "Choose at least one channel."
        : "";
  return (
    <Panel
      title="Public Status Command"
      action={
        <label className="check chatops-switch">
          <input
            type="checkbox"
            role="switch"
            aria-label="Public status command is on"
            checked={p.on}
            onChange={(e) => setP({ ...p, on: e.target.checked })}
          />
          {p.on ? "On" : "Off"}
        </label>
      }
    >
      <p>
        Anyone in the chat can send <span className="mono">/status</span>,
        without linking an account. It shows only what the public status page
        already shows.
      </p>
      <ErrorBox error={error} />
      {pages?.length === 0 && (
        <p className="muted">
          There is no published status page yet. Publish one under Uptime.
        </p>
      )}
      <div className="form-grid">
        <Field label="Status Page It Reads">
          <Choice
            value={p.page}
            options={[
              { value: "", label: "None" },
              ...(pages ?? []).map((x) => ({
                value: x.id,
                label: x.title || x.name,
              })),
            ]}
            onChange={(page) => setP({ ...p, page })}
          />
        </Field>
        <Field label="Where It Answers">
          <select
            value={only ? "some" : "all"}
            onChange={(e) => setOnly(e.target.value === "some")}
          >
            <option value="all">Every Channel the Bot Is In</option>
            <option value="some">Only the Channels I Choose</option>
          </select>
        </Field>
      </div>
      {only && (
        <Picks
          legend="Channels"
          list={channelsOf(data.connections).map((c) => ({
            id: c.id,
            name: c.name,
            detail: c.bot,
          }))}
          chosen={p.channels}
          onChange={(channels) => setP({ ...p, channels })}
        />
      )}
      {problem && <p className="notice warning">{problem}</p>}
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={
            busy || !!problem || JSON.stringify(next) === JSON.stringify(now)
          }
          onClick={() =>
            void act(async () => {
              await save({ ...view.draft, public: next });
              return "Saved as a draft. It changes in chat when you publish.";
            })
          }
        >
          Save Draft
        </button>
      </div>
    </Panel>
  );
}

function Picks({
  legend,
  list,
  chosen,
  onChange,
}: {
  legend: string;
  list: (Named & { detail?: string })[];
  chosen: string[];
  onChange: (ids: string[]) => void;
}) {
  return (
    <fieldset className="chatops-checks chatops-picks">
      <legend>{legend}</legend>
      {list.length === 0 && <p className="muted">There are none to choose.</p>}
      {list.map((x) => (
        <label className="check" key={x.id}>
          <input
            type="checkbox"
            checked={chosen.includes(x.id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...chosen, x.id]
                  : chosen.filter((id) => id !== x.id),
              )
            }
          />
          <span>
            {x.name}
            {x.detail && <small>{x.detail}</small>}
          </span>
        </label>
      ))}
    </fieldset>
  );
}

function PostEditor({
  post,
  kind,
  data,
  zone,
  onClose,
}: {
  post: Post | null;
  kind: PostKind;
  data: ChatOverview;
  zone: string;
  onClose: () => void;
}) {
  const channels = channelsOf(data.connections),
    tenant = useInTenant();
  const [stored, setStored] = useState(post),
    [p, setP] = useState<PostSpec>(() =>
      post
        ? specOf(post)
        : newPost(kind, channels.length === 1 ? channels[0].id : "", tenant),
    ),
    [shown, setShown] = useState<PostPreview | null>(null),
    [previewError, setPreviewError] = useState(""),
    [servers, setServers] = useState<Named[]>([]),
    [monitors, setMonitors] = useState<Named[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const { app, light, pick } = useApp();
  const board = kind === "board",
    room = kind === "room",
    channel = channels.find((c) => c.id === p.channel),
    noun = kindTitles[kind],
    problem = postProblem(p);
  const text = JSON.stringify(p);
  const [clean, setClean] = useState(text);
  const dirty = !stored || text !== clean;
  const dirtyRef = useRef(false);
  dirtyRef.current = text !== clean;
  const ask = () =>
    confirmAction({
      title: "Leave Without Saving?",
      body: `Your changes to this ${noun.toLowerCase()} are lost.`,
      confirmLabel: "Discard Changes",
      danger: true,
    });
  const askRef = useRef(ask);
  askRef.current = ask;
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () => (dirtyRef.current ? ["the post"] : []),
        ask: (_n, proceed, stay) =>
          void askRef.current().then((yes) => (yes ? proceed() : stay())),
      }),
    [],
  );
  useEffect(() => {
    if (!p.chosen) return;
    const load = (path: string, put: (l: Named[]) => void) =>
      api<Named[]>(path)
        .then(put)
        .catch((e) => setError(message(e)));
    void load(tenant ? "/tenant/servers" : "/environments", setServers);
    if (!tenant) void load("/uptime/monitors", setMonitors);
  }, [p.chosen, tenant]);
  // The preview is what the post would say now, read as this person.
  useEffect(() => {
    if (problem || room) {
      setShown(null);
      setPreviewError("");
      return;
    }
    let gone = false;
    const wait = setTimeout(() => {
      api<PostPreview>("/chatops/posts/preview", "POST", JSON.parse(text))
        .then((x) => {
          if (gone) return;
          setShown(x);
          setPreviewError("");
        })
        .catch((e) => {
          if (!gone) setPreviewError(message(e));
        });
    }, 400);
    return () => {
      gone = true;
      clearTimeout(wait);
    };
  }, [text, problem, room]);
  const set = (x: Partial<PostSpec>) => {
    setNotice("");
    setP((was) => ({ ...was, ...x }));
  };
  async function run(fn: () => Promise<string>) {
    setBusy(true);
    setNotice("");
    try {
      const said = await fn();
      setError("");
      setNotice(said);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const store = () =>
    run(async () => {
      const x = stored
        ? await api<Post>("/chatops/posts/" + stored.id, "PUT", {
            ...p,
            version: stored.version,
          })
        : await api<Post>("/chatops/posts", "POST", p);
      setStored(x);
      setP(specOf(x));
      setClean(JSON.stringify(specOf(x)));
      return !x.enabled
        ? "Saved. It is off, so nothing is posted."
        : room
          ? "Saved. Incidents from now on get a room."
          : board
            ? `Saved. The board appears in ${x.channelName} within a minute.`
            : "Saved. " +
              (x.when === "shift"
                ? "It goes out when the shift changes."
                : "It goes out on schedule.");
    });
  return (
    <div className="chatops-builder">
      <button
        type="button"
        className="text-button chatops-back"
        onClick={async () => {
          if (!dirtyRef.current || (await ask())) onClose();
        }}
      >
        <ArrowLeft size={16} aria-hidden="true" /> Posts
      </button>
      <h2>{stored ? "Edit " + stored.name : "New " + noun}</h2>
      <div className="chatops-two">
        <div className="chatops-stack">
          <Panel title="Name and Channel">
            <div className="form-grid">
              <Field
                label="Name"
                hint={room ? undefined : "Shown as the title of the message."}
              >
                <input
                  maxLength={80}
                  value={p.name}
                  onChange={(e) => set({ name: e.target.value })}
                />
              </Field>
              <Field
                label="Channel"
                hint={
                  room
                    ? "The room allows the same commands as this channel."
                    : undefined
                }
                keepHint
              >
                <Choice
                  value={p.channel}
                  placeholder="Choose a channel"
                  options={channels.map((c) => ({
                    value: c.id,
                    label: c.name,
                    detail: c.bot,
                  }))}
                  onChange={(id) =>
                    set({
                      channel: id,
                      own:
                        p.own &&
                        ["discord", "slack"].includes(
                          channels.find((c) => c.id === id)?.provider ?? "",
                        ),
                    })
                  }
                />
              </Field>
            </div>
          </Panel>
          {room ? (
            <RoomPanels
              post={p}
              provider={channel?.provider ?? ""}
              onChange={set}
            />
          ) : (
            <>
              <Panel title="When">
                <div className="form-grid">
                  {board ? (
                    <Field label="Update Every">
                      <select
                        value={p.every}
                        onChange={(e) => set({ every: Number(e.target.value) })}
                      >
                        <option value={1}>Minute</option>
                        <option value={5}>5 Minutes</option>
                        <option value={15}>15 Minutes</option>
                      </select>
                    </Field>
                  ) : (
                    <>
                      <Field label="Send">
                        <select
                          value={p.when}
                          onChange={(e) =>
                            set({
                              when: e.target.value as PostSpec["when"],
                              time: p.time || "08:00",
                            })
                          }
                        >
                          {whenNames
                            .filter(([id]) => !tenant || id !== "shift")
                            .map(([id, label]) => (
                              <option key={id} value={id}>
                                {label}
                              </option>
                            ))}
                        </select>
                      </Field>
                      {p.when === "weekly" && (
                        <Field label="Day">
                          <select
                            value={p.day}
                            onChange={(e) =>
                              set({ day: Number(e.target.value) })
                            }
                          >
                            {dayNames.map((d, i) => (
                              <option key={d} value={i}>
                                {d}
                              </option>
                            ))}
                          </select>
                        </Field>
                      )}
                      {p.when !== "shift" && (
                        <Field label={`Time (${zone})`}>
                          <input
                            type="time"
                            value={p.time}
                            onChange={(e) => set({ time: e.target.value })}
                          />
                        </Field>
                      )}
                    </>
                  )}
                </div>
                {board && (
                  <>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={p.pin}
                        onChange={(e) => set({ pin: e.target.checked })}
                      />
                      <span>Pin the Message</span>
                    </label>
                    <p className="muted chatops-note">
                      One message is changed in place, so the channel stays
                      quiet.
                    </p>
                  </>
                )}
              </Panel>
              <Panel title="What It Shows">
                {!tenant && (
                  <fieldset className="chatops-checks chatops-picks">
                    <legend>Parts</legend>
                    {partsIn(kind, tenant).map(([id, label]) => (
                      <label className="check" key={id}>
                        <input
                          type="checkbox"
                          checked={p.parts.includes(id)}
                          onChange={(e) =>
                            set({
                              parts: partsIn(kind, tenant)
                                .map(([x]) => x)
                                .filter((x) =>
                                  x === id
                                    ? e.target.checked
                                    : p.parts.includes(x),
                                ),
                            })
                          }
                        />
                        <span>{label}</span>
                      </label>
                    ))}
                  </fieldset>
                )}
                <Field label={tenant ? "Servers" : "Servers and Monitors"}>
                  <select
                    value={p.chosen ? "some" : "all"}
                    onChange={(e) => set({ chosen: e.target.value === "some" })}
                  >
                    <option value="all">All I May See</option>
                    <option value="some">Only the Ones I Choose</option>
                  </select>
                </Field>
                {p.chosen && (
                  <div className="form-grid">
                    <Picks
                      legend="Servers"
                      list={servers}
                      chosen={p.servers}
                      onChange={(ids) => set({ servers: ids })}
                    />
                    {!tenant && (
                      <Picks
                        legend="Monitors"
                        list={monitors}
                        chosen={p.monitors}
                        onChange={(ids) => set({ monitors: ids })}
                      />
                    )}
                  </div>
                )}
                <p className="notice warning chatops-note" role="note">
                  Everyone in the channel sees these names, also people without
                  an account here. It shows what you may see, and stops if you
                  lose access.
                </p>
              </Panel>
            </>
          )}
          <div className="sticky-actions chatops-save">
            <ErrorBox error={error} />
            {notice && (
              <div className="success" role="status">
                {notice}
              </div>
            )}
            <p>
              {problem ||
                (room
                  ? "Incidents from now on get a room."
                  : "The bot starts posting when you save.")}
            </p>
            {stored && !room && (
              <button
                type="button"
                disabled={busy || dirty}
                onClick={() =>
                  void run(async () => {
                    setStored(
                      await api<Post>(
                        `/chatops/posts/${stored.id}/send`,
                        "POST",
                      ),
                    );
                    return board ? "The board is up to date." : "Sent.";
                  })
                }
              >
                {board ? "Update Now" : "Send Now"}
              </button>
            )}
            <button
              type="button"
              className="primary"
              disabled={busy || !!problem || !dirty}
              onClick={() => void store()}
            >
              Save
            </button>
          </div>
        </div>
        <div className="chatops-side">
          {room ? (
            <RoomPreview post={p} channel={channel} />
          ) : (
            <Panel title="Preview" action={pick}>
              <ErrorBox error={previewError} />
              {shown ? (
                <ChatPreview
                  app={app}
                  light={light}
                  message={{
                    title: shown.title,
                    lines: shown.lines,
                    color: shown.color,
                    fields: shown.fields.map((f) => [f.name, f.value]),
                  }}
                />
              ) : (
                !previewError && (
                  <p className="muted">{problem || "Reading what it says…"}</p>
                )
              )}
              {shown && (
                <p className="muted chatops-note">
                  This is what it would say now, with your access.
                </p>
              )}
            </Panel>
          )}
        </div>
      </div>
    </div>
  );
}
