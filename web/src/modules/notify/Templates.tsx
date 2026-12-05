import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { leave, setLeaveGuard } from "../../lib/leave-guard";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { type NotifyEvent } from "./Notifications";
import { when } from "./routesModel";
import {
  applies,
  counter,
  fieldTokens,
  formatLabel,
  formats,
  insertAt,
  isFormat,
  pieces,
  previewTypeFilter,
  typeRows,
  usedBy,
  type Format,
  type FormatUse,
  type Preview,
  type Template,
} from "./templatesModel";
import "./notify.css";
import { currentEdition } from "../../lib/edition";

// Templates (docs/NOTIFICATIONS.md#templates): what Channels receive, per
// event type (or glob) and format, as approved in the N8 mockups.
// #Templates?type=<event type>&format=<format> opens one; ?trash=1 lists
// Trash.

type Draft = { subject: string; body: string };
type Place = { type: string; format: Format; trash: boolean };

function placeFromHash(): Place {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  const f = q.get("format") ?? "";
  return {
    type: q.get("type") ?? "",
    format: isFormat(f) ? f : "text",
    trash: q.get("trash") === "1",
  };
}
function hashOf(p: Place) {
  if (p.trash) return "#Templates?trash=1";
  if (!p.type) return "#Templates";
  return `#Templates?type=${encodeURIComponent(p.type)}&format=${p.format}`;
}

export function Templates({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [list, setList] = useState<Template[] | null>(null),
    [uses, setUses] = useState<FormatUse[]>([]),
    [types, setTypes] = useState<string[]>([]),
    [added, setAdded] = useState<string[]>([]),
    [place, setPlace] = useState<Place>(placeFromHash),
    [draft, setDraft] = useState<Draft | null>(null),
    [adding, setAdding] = useState(false),
    [trashing, setTrashing] = useState(false),
    [asking, setAsking] = useState<{
      proceed: () => void;
      stay: () => void;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const l = await api<Template[]>("/notify/templates");
      setList(l);
      setError("");
      return l;
    } catch (e) {
      setError(message(e));
      return null;
    }
  }
  // The list reloads on opening and on coming back from Trash, where a
  // template may have been restored.
  useEffect(() => {
    if (!place.trash) void load();
  }, [place.trash]);
  useEffect(() => {
    api<FormatUse[]>("/notify/templates/formats")
      .then(setUses)
      .catch(() => setUses([]));
    api<{ key: string }[]>("/notify/event-types")
      .then((l) => setTypes(l.map((t) => t.key)))
      .catch(() => setTypes([]));
  }, []);
  const rows = useMemo(() => typeRows(list ?? [], added), [list, added]);
  // With nothing chosen, the first event type opens.
  const type = place.type || rows[0]?.eventType || "";
  const saved =
    list?.find((t) => t.eventType === type && t.format === place.format) ??
    null;
  // The draft follows what is open: the saved template, or nothing until
  // someone writes one.
  const key = `${type}\n${place.format}\n${saved?.id ?? ""}\n${saved?.version ?? 0}`;
  const shownKey = useRef("");
  // Add Template opens a new one empty, once its place is shown.
  const writeOnOpen = useRef("");
  useEffect(() => {
    if (!list || shownKey.current === key) return;
    shownKey.current = key;
    const write = writeOnOpen.current === type + "|" + place.format;
    writeOnOpen.current = "";
    setDraft(
      saved
        ? { subject: saved.subject, body: saved.body }
        : write
          ? { subject: "", body: "" }
          : null,
    );
  }, [key, list]);
  const dirty =
    draft !== null &&
    (saved
      ? draft.subject !== saved.subject || draft.body !== saved.body
      : draft.subject.trim() !== "" || draft.body.trim() !== "");
  const dirtyRef = useRef(false);
  dirtyRef.current = dirty;
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () => (dirtyRef.current ? ["this template"] : []),
        ask: (_n, proceed, stay) => setAsking({ proceed, stay }),
      }),
    [],
  );
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [dirty]);
  // Moving within Templates asks first when the open template has
  // unsaved changes; leaving Templates is asked about by the app.
  const shown = useRef(place);
  shown.current = place;
  useEffect(() => {
    const on = () => {
      if (!location.hash.startsWith("#Templates")) return;
      const next = placeFromHash(),
        back = shown.current;
      if (hashOf(next) === hashOf(back)) return;
      leave(
        () => setPlace(next),
        () => history.pushState(null, "", hashOf(back)),
      );
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  const go = (p: Place) => {
    setNotice("");
    location.hash = hashOf(p);
  };

  async function act(fn: () => Promise<void>) {
    setBusy(true);
    setNotice("");
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const save = () =>
    act(async () => {
      if (!draft) return;
      const body = {
        eventType: type,
        format: place.format,
        subject: draft.subject,
        body: draft.body,
        version: saved?.version ?? 0,
      };
      const t = saved
        ? await api<Template>(`/notify/templates/${saved.id}`, "PUT", body)
        : await api<Template>("/notify/templates", "POST", body);
      dirtyRef.current = false;
      shownKey.current = "";
      await load();
      setAdded((a) => a.filter((x) => x !== t.eventType));
      setNotice(
        `The ${t.eventType} ${formatLabel(t.format)} template is saved.`,
      );
    });

  if (place.trash)
    return (
      <TrashView admin={admin} onBack={() => go({ ...place, trash: false })} />
    );

  const header = (
    <ResourceHeader
      title="Templates"
      meta={`Formats without a template use ${currentEdition().product}'s standard text, as Channels receive today.`}
      actions={
        admin && (
          <>
            <button onClick={() => setAdding(true)}>
              <Plus size={17} />
              Add Template
            </button>
            {saved && (
              <button disabled={busy} onClick={() => setTrashing(true)}>
                Move to Trash
              </button>
            )}
            <Button
              busyLabel="Saving…"
              className="primary"
              disabled={busy || !dirty}
              onClick={() => save()}
            >
              Save Template
            </Button>
          </>
        )
      }
    />
  );
  return (
    <div className="workspace-page notify-page">
      {header}
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <section className="rpanel notify-tsplit" aria-label="Templates">
        <nav className="notify-tlist" aria-label="Event types">
          {!list ? (
            <LoadingPlaceholder label="Loading…" inset />
          ) : rows.length === 0 ? (
            <p className="notify-pad muted">
              No templates yet. {admin ? "Add Template writes the first." : ""}
            </p>
          ) : (
            rows.map((r) => (
              <button
                type="button"
                key={r.eventType}
                className={"notify-titem" + (r.eventType === type ? " on" : "")}
                aria-current={r.eventType === type ? "true" : undefined}
                onClick={() =>
                  go({
                    type: r.eventType,
                    format: r.formats[0] ?? place.format,
                    trash: false,
                  })
                }
              >
                <code>{r.eventType}</code>
                <span className="chips">
                  {r.formats.length === 0 ? (
                    <span className="muted notify-small">Not saved yet</span>
                  ) : (
                    r.formats.map((f) => (
                      <span className="kind-tag" key={f}>
                        {formatLabel(f)}
                      </span>
                    ))
                  )}
                </span>
              </button>
            ))
          )}
          <a
            className="notify-titem muted notify-small"
            href="#Templates?trash=1"
          >
            Show Trash
          </a>
        </nav>
        {type ? (
          <Tabs
            label="Formats"
            tabs={formats.map((f) => ({ id: f.key, label: f.label }))}
            active={place.format}
            onChange={(f) => go({ type, format: f as Format, trash: false })}
          >
            <Editor
              key={type + place.format}
              type={type}
              format={place.format}
              admin={admin}
              saved={saved}
              draft={draft}
              setDraft={setDraft}
              uses={uses}
              list={list ?? []}
            />
          </Tabs>
        ) : (
          <p className="notify-pad muted">
            Templates change what Channels receive for an event type. Until
            there are any, every Channel gets the standard text.
          </p>
        )}
      </section>
      {adding && (
        <AddTemplate
          types={types}
          onClose={() => setAdding(false)}
          onAdd={(t, f) => {
            setAdding(false);
            const exists = (list ?? []).some(
              (x) => x.eventType === t && x.format === f,
            );
            leave(() => {
              if (!exists && !rows.some((r) => r.eventType === t))
                setAdded((a) => [...a, t]);
              if (!exists) {
                writeOnOpen.current = t + "|" + f;
                if (t === type && f === place.format)
                  setDraft({ subject: "", body: "" });
              }
              go({ type: t, format: f, trash: false });
            });
          }}
        />
      )}
      {trashing && saved && (
        <Modal title="Move to Trash?" onClose={() => setTrashing(false)}>
          <p>
            The <code>{saved.eventType}</code> {formatLabel(saved.format)}{" "}
            template goes to Trash. Channels then get the next template that
            applies, or the standard text. Show Trash lists it, with Restore.
          </p>
          <div className="form-actions">
            <button onClick={() => setTrashing(false)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(`/notify/templates/${saved.id}`, "DELETE");
                  setTrashing(false);
                  dirtyRef.current = false;
                  shownKey.current = "";
                  await load();
                  setNotice("The template is in Trash.");
                })
              }
            >
              Move to Trash
            </button>
          </div>
        </Modal>
      )}
      {asking && (
        <Modal
          title="Discard Changes?"
          onClose={() => {
            asking.stay();
            setAsking(null);
          }}
        >
          <p>This template has changes that are not saved.</p>
          <div className="form-actions">
            <button
              onClick={() => {
                asking.stay();
                setAsking(null);
              }}
            >
              Keep Editing
            </button>
            <button
              className="danger"
              onClick={() => {
                dirtyRef.current = false;
                shownKey.current = "";
                const go = asking.proceed;
                setAsking(null);
                go();
              }}
            >
              Discard Changes
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

// ---- editor ----------------------------------------------------------------

function Editor({
  type,
  format,
  admin,
  saved,
  draft,
  setDraft,
  uses,
  list,
}: {
  type: string;
  format: Format;
  admin: boolean;
  saved: Template | null;
  draft: Draft | null;
  setDraft: (d: Draft | null) => void;
  uses: FormatUse[];
  list: Template[];
}) {
  const [events, setEvents] = useState<NotifyEvent[] | null>(null),
    [eventId, setEventId] = useState(0),
    [preview, setPreview] = useState<Preview | null>(null),
    [error, setError] = useState("");
  const subjectRef = useRef<HTMLInputElement>(null),
    bodyRef = useRef<HTMLTextAreaElement>(null),
    focused = useRef<"subject" | "body">("body");
  // Preview events: the latest of this type, else the latest of any.
  useEffect(() => {
    let live = true;
    const filter = previewTypeFilter(type);
    (async () => {
      try {
        let p = await api<{ events: NotifyEvent[] }>(
          "/notify/events?limit=25" +
            (filter ? "&type=" + encodeURIComponent(filter) : ""),
        );
        if (filter && p.events.length === 0)
          p = await api<{ events: NotifyEvent[] }>("/notify/events?limit=25");
        if (!live) return;
        setEvents(p.events);
        setEventId(p.events[0]?.id ?? 0);
      } catch (e) {
        if (live) setError(message(e));
      }
    })();
    return () => {
      live = false;
    };
  }, [type]);
  const text = JSON.stringify(draft);
  useEffect(() => {
    if (!events) return;
    let live = true;
    const t = setTimeout(async () => {
      const d = JSON.parse(text) as Draft | null;
      const event = eventId
        ? undefined
        : {
            type: type.replace(/\*/g, "example"),
            severity: "warning",
            action: "open",
            title: "Example event",
            body: "Something needs a look.",
            fields: {},
          };
      try {
        const p = await api<Preview>("/notify/templates/preview", "POST", {
          format,
          eventId: eventId || undefined,
          event,
          subject: d?.subject ?? "",
          body: d?.body ?? "",
        });
        if (live) {
          setPreview(p);
          setError("");
        }
      } catch (e) {
        if (live) setError(message(e));
      }
    }, 350);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [events, eventId, text, format, type]);
  const event = events?.find((e) => e.id === eventId);
  const tokens = fieldTokens(event?.fields);
  function insert(token: string) {
    if (!draft) return;
    const which = focused.current;
    const el = which === "subject" ? subjectRef.current : bodyRef.current;
    const value = draft[which];
    const r = insertAt(
      value,
      el?.selectionStart ?? value.length,
      el?.selectionEnd ?? value.length,
      token,
    );
    setDraft({ ...draft, [which]: r.text });
    requestAnimationFrame(() => {
      el?.focus();
      el?.setSelectionRange(r.caret, r.caret);
    });
  }
  const label = formatLabel(format);
  const editing =
    draft !== null &&
    (!saved || draft.subject !== saved.subject || draft.body !== saved.body);
  return (
    <div className="notify-teditor">
      <div className="notify-form notify-tform">
        <p className="muted notify-small">{usedBy(format, uses)}</p>
        {draft === null ? (
          <div className="notify-none">
            <strong>
              No {label} template for <code>{type}</code>
            </strong>
            <span className="muted">
              {label} Channels get{" "}
              {preview
                ? applies(preview, list, false).replace(/^The /, "the ")
                : "…"}
              .
            </span>
            {admin && (
              <span>
                <button onClick={() => setDraft({ subject: "", body: "" })}>
                  Write {label} Template
                </button>
              </span>
            )}
          </div>
        ) : (
          <>
            <Field label="Subject">
              <input
                ref={subjectRef}
                className="notify-mono"
                value={draft.subject}
                readOnly={!admin}
                maxLength={1000}
                onFocus={() => (focused.current = "subject")}
                onChange={(e) =>
                  setDraft({ ...draft, subject: e.target.value })
                }
              />
            </Field>
            <Field
              label="Body"
              hint="Left empty, a part keeps the standard text. Functions: markdownEscape, severityIcon, ago, list, table, truncate, upper, lower, default, json."
            >
              <textarea
                ref={bodyRef}
                className="notify-mono"
                rows={8}
                value={draft.body}
                readOnly={!admin}
                onFocus={() => (focused.current = "body")}
                onChange={(e) => setDraft({ ...draft, body: e.target.value })}
              />
            </Field>
            {admin && (
              <div className="notify-insert">
                <span className="notify-label">Insert Field</span>
                <span className="chips">
                  {tokens.map((t) => (
                    <button
                      type="button"
                      key={t}
                      className="small notify-mono"
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => insert(t)}
                    >
                      {t}
                    </button>
                  ))}
                </span>
                <small className="muted">
                  From the preview event, inserted where the cursor is.
                </small>
              </div>
            )}
            {saved && (
              <p className="muted notify-small">
                Saved <Ago at={saved.updatedAt} />.
              </p>
            )}
          </>
        )}
      </div>
      <div className="notify-form notify-tpreview">
        <Field label="Preview Event">
          <select
            value={eventId}
            disabled={!events?.length}
            onChange={(e) => setEventId(Number(e.target.value))}
          >
            {!events && <option value={0}>Loading…</option>}
            {events?.length === 0 && (
              <option value={0}>An example event (none recorded yet)</option>
            )}
            {events?.map((e) => (
              <option key={e.id} value={e.id}>
                {when(e.receivedAt)} · {e.title || e.type}
              </option>
            ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        {preview && (
          <>
            {preview.error && (
              <Status tone="bad">
                The template failed, so the standard text is sent:{" "}
                {preview.error}
              </Status>
            )}
            <Rendered format={format} p={preview} />
            <p className="muted notify-small">
              {applies(preview, list, editing)}
              {" · "}
              {counter(format, preview.characters, preview.smsSegments)}
            </p>
            {preview.warnings.map((w) => (
              <Status tone="warn" key={w}>
                {w}
              </Status>
            ))}
          </>
        )}
      </div>
    </div>
  );
}

function Lite({ text }: { text: string }) {
  return (
    <>
      {pieces(text).map((p, i) =>
        p.kind === "bold" ? (
          <strong key={i}>{p.text}</strong>
        ) : p.kind === "link" ? (
          <a key={i} href={p.href} target="_blank" rel="noreferrer">
            {p.text}
          </a>
        ) : (
          <span key={i}>{p.text}</span>
        ),
      )}
    </>
  );
}

// Rendered draws a preview the way its destinations show it.
function Rendered({ format, p }: { format: Format; p: Preview }) {
  let out: ReactNode;
  switch (format) {
    case "text":
      out = (
        <div className="notify-bubble">
          {p.title}
          {"\n"}
          {p.body}
        </div>
      );
      break;
    case "html":
      out = (
        <div className="notify-mail">
          <div className="notify-mail-subject">
            <span className="muted">Subject</span> <strong>{p.title}</strong>
          </div>
          <div className="notify-mail-body">{p.body}</div>
        </div>
      );
      break;
    case "webhook":
      out = (
        <>
          <pre className="notify-code">
            {JSON.stringify({ title: p.title, body: p.body }, null, 2).replace(
              /\n}$/,
              ",\n  …\n}",
            )}
          </pre>
          <p className="muted notify-small">
            The title and body fields of the JSON the webhook receives.
          </p>
        </>
      );
      break;
    default:
      out = (
        <div className="notify-chat">
          <span className="notify-chat-from">
            {currentEdition().product} <small className="muted">now</small>
          </span>
          <strong>
            <Lite text={p.title} />
          </strong>
          <div className="notify-chat-body">
            <Lite text={p.body} />
          </div>
        </div>
      );
  }
  return <div aria-label={`${formatLabel(format)} preview`}>{out}</div>;
}

// ---- add -------------------------------------------------------------------

function AddTemplate({
  types,
  onClose,
  onAdd,
}: {
  types: string[];
  onClose: () => void;
  onAdd: (eventType: string, format: Format) => void;
}) {
  const [type, setType] = useState(""),
    [format, setFormat] = useState<Format>("discord");
  const t = type.trim().toLowerCase();
  const ok = t !== "" && !/[\s/]/.test(t) && t.length <= 200;
  return (
    <Modal title="Add Template" onClose={onClose}>
      <form
        className="notify-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (ok) onAdd(t, format);
        }}
      >
        <Field
          label="Event Type"
          hint="An event type or a glob such as alert.* or *. Suggestions come from Event Types."
        >
          <input
            className="notify-mono"
            list="notify-event-types"
            value={type}
            autoFocus
            onChange={(e) => setType(e.target.value)}
          />
        </Field>
        <datalist id="notify-event-types">
          {types.map((k) => (
            <option key={k} value={k} />
          ))}
        </datalist>
        <Field label="Format">
          <select
            value={format}
            onChange={(e) => setFormat(e.target.value as Format)}
          >
            {formats.map((f) => (
              <option key={f.key} value={f.key}>
                {f.label}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={!ok}>
            Add Template
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ---- trash -----------------------------------------------------------------

function TrashView({ admin, onBack }: { admin: boolean; onBack: () => void }) {
  const [list, setList] = useState<Template[] | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Template[]>("/notify/templates?trash=true"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function restore(t: Template) {
    setNotice("");
    try {
      await api(`/notify/templates/${t.id}/restore`, "POST");
      setNotice(
        `The ${t.eventType} ${formatLabel(t.format)} template is restored.`,
      );
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        crumbs={[{ label: "Templates", onClick: onBack }, { label: "Trash" }]}
        title="Trash"
        meta="Templates moved to Trash. Restore brings one back while no other template has its event type and format."
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Panel
        title="Trash"
        flush
        action={
          <button className="small" onClick={onBack}>
            Back to Templates
          </button>
        }
      >
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : list.length === 0 ? (
          <p className="notify-pad">Trash is empty.</p>
        ) : (
          <TableWrap>
            <table className="notify-table" aria-label="Templates in Trash">
              <thead>
                <tr>
                  <th>Event Type</th>
                  <th>Format</th>
                  <th>Moved</th>
                  {admin && (
                    <th>
                      <span className="notify-sr">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {list.map((t) => (
                  <tr key={t.id}>
                    <td>
                      <code>{t.eventType}</code>
                    </td>
                    <td>{formatLabel(t.format)}</td>
                    <td className="muted">
                      {t.deletedAt ? <Ago at={t.deletedAt} /> : ""}
                    </td>
                    {admin && (
                      <td>
                        <Button
                          busyLabel="Restoring…"
                          className="small"
                          onClick={() => restore(t)}
                        >
                          Restore
                        </Button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
    </div>
  );
}
