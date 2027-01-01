// The Message Designer: how alerts, answers, confirmations and errors look in
// chat. A kind without a design is sent as standard.
import { useInTenant } from "./tenant";
import { useEffect, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  CircleCheck,
  MessageSquare,
  OctagonX,
  Plus,
  ShieldCheck,
  Trash2,
  TriangleAlert,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { setLeaveGuard } from "../../lib/leave-guard";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { ChatPreview, useApp } from "./ChatPreview";
import type { ChatOverview } from "./model";
import type { SaveDraft } from "./CommandsTab";
import {
  buttonLabel,
  buttonNames,
  colorNames,
  fields,
  fill,
  messageNames,
  sample,
  startDesign,
  type ButtonKind,
  type Design,
  type MessageKind,
  type PanelView,
} from "./panel";

const icons = {
  alert: TriangleAlert,
  resolved: CircleCheck,
  answer: MessageSquare,
  confirm: ShieldCheck,
  error: OctagonX,
};

const facts: [string, string, string][] = [
  ["server", "Server", "example-server"],
  ["level", "Level", "Critical"],
  ["opened", "Opened", "Jan 5, 2:14 PM"],
  ["chart", "Chart of CPU, Memory or Disk", ""],
];

type Runbook = { id: string; name: string };

export default function MessagesTab({
  view,
  data,
  save,
}: {
  view: PanelView;
  data: ChatOverview;
  save: SaveDraft;
}) {
  const tenant = useInTenant();
  const kinds = (Object.keys(messageNames) as MessageKind[]).filter(
    // No alerts reach a tenant's bot.
    (k) => !tenant || (k !== "alert" && k !== "resolved"),
  );
  const [kind, setKind] = useState<MessageKind>(tenant ? "answer" : "alert");
  const dirtyRef = useRef(false);
  const ask = () =>
    confirmAction({
      title: "Leave Without Saving?",
      body: "Your changes to this message are lost.",
      confirmLabel: "Discard Changes",
      danger: true,
    });
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () => (dirtyRef.current ? ["the message"] : []),
        ask: (_n, proceed, stay) =>
          void ask().then((yes) => (yes ? proceed() : stay())),
      }),
    [],
  );
  return (
    <div className="chatops-messages">
      <div className="chatops-kindlist" role="group" aria-label="Messages">
        {kinds.map((k) => {
          const Icon = icons[k];
          return (
            <button
              key={k}
              type="button"
              aria-current={k === kind || undefined}
              onClick={async () => {
                if (k === kind || (dirtyRef.current && !(await ask()))) return;
                dirtyRef.current = false;
                setKind(k);
              }}
            >
              <Icon size={18} aria-hidden="true" />
              <span>
                {messageNames[k]}
                <small>
                  {view.draft.messages[k] ? "Designed" : "Standard"}
                </small>
              </span>
            </button>
          );
        })}
      </div>
      <Designer
        key={kind}
        kind={kind}
        view={view}
        data={data}
        save={save}
        onDirty={(d) => (dirtyRef.current = d)}
      />
    </div>
  );
}

function Designer({
  kind,
  view,
  data,
  save,
  onDirty,
}: {
  kind: MessageKind;
  view: PanelView;
  data: ChatOverview;
  save: SaveDraft;
  onDirty: (dirty: boolean) => void;
}) {
  const stored = view.draft.messages[kind];
  const [d, setD] = useState<Design>(stored ?? startDesign(kind)),
    [runbooks, setRunbooks] = useState<Runbook[]>([]),
    [testing, setTesting] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const text = useRef<HTMLTextAreaElement>(null);
  const { app, light, pick } = useApp();
  const dirty =
    JSON.stringify(d) !== JSON.stringify(stored ?? startDesign(kind));
  // Saving, discarding or restoring the draft shows what is now in it.
  const storedText = JSON.stringify(stored ?? null);
  useEffect(() => {
    setD((JSON.parse(storedText) as Design | null) ?? startDesign(kind));
  }, [storedText, kind]);
  useEffect(() => {
    onDirty(dirty);
  }, [dirty, onDirty]);
  useEffect(() => {
    if (kind !== "alert") return;
    api<Runbook[]>("/runbooks")
      .then(setRunbooks)
      .catch(() => {
        /* Not served here, or not readable: none to offer. */
      });
  }, [kind]);
  const set = (x: Partial<Design>) => {
    setNotice("");
    setD((was) => ({ ...was, ...x }));
  };
  const alert = kind === "alert" || kind === "resolved";
  async function store(messages: PanelView["draft"]["messages"], said: string) {
    setBusy(true);
    try {
      await save({ ...view.draft, messages });
      setNotice(said);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const insert = (name: string) => {
    const box = text.current,
      at = box?.selectionStart ?? d.text.length,
      put = `{{${name}}}`;
    set({ text: d.text.slice(0, at) + put + d.text.slice(at) });
    requestAnimationFrame(() => {
      box?.focus();
      box?.setSelectionRange(at + put.length, at + put.length);
    });
  };
  const button = (n: number, x: Partial<Design["buttons"][number]>) =>
    set({ buttons: d.buttons.map((b, i) => (i === n ? { ...b, ...x } : b)) });
  const move = (n: number, by: number) => {
    const list = [...d.buttons];
    [list[n], list[n + by]] = [list[n + by], list[n]];
    set({ buttons: list });
  };
  const values = sample(kind);
  const commands = view.draft.commands;
  const free = (
    [
      "ack",
      "silence",
      "resolve",
      "linked",
      "command",
      "runbook",
    ] as ButtonKind[]
  ).filter(
    (k) =>
      (k === "command"
        ? commands.length > 0
        : k === "runbook"
          ? runbooks.length > 0
          : !d.buttons.some((b) => b.kind === k)) && d.buttons.length < 5,
  );
  return (
    <div className="chatops-two">
      <div className="chatops-stack">
        <Panel
          title={messageNames[kind]}
          action={
            stored && (
              <button
                type="button"
                disabled={busy}
                onClick={() => {
                  const rest = { ...view.draft.messages };
                  delete rest[kind];
                  void store(
                    rest,
                    "The standard message is back in the draft.",
                  );
                }}
              >
                Restore Standard
              </button>
            )
          }
        >
          <Field label="Title">
            <input
              value={d.title}
              maxLength={500}
              onChange={(e) => set({ title: e.target.value })}
            />
          </Field>
          <Field label="Text">
            <textarea
              ref={text}
              rows={4}
              maxLength={4000}
              value={d.text}
              onChange={(e) => set({ text: e.target.value })}
            />
          </Field>
          <div className="chatops-row" role="group" aria-label="Insert a field">
            <span>Insert Field</span>
            {fields(kind).map(([name, label]) => (
              <button key={name} type="button" onClick={() => insert(name)}>
                {label}
              </button>
            ))}
          </div>
          <div className="chatops-row" role="group" aria-label="Color">
            <span>Color</span>
            <button
              type="button"
              aria-pressed={d.color === ""}
              onClick={() => set({ color: "" })}
            >
              None
            </button>
            {colorNames.map(([id, label, hex]) => (
              <button
                key={id}
                type="button"
                aria-pressed={d.color === id}
                onClick={() => set({ color: id })}
              >
                <i style={{ background: hex }} aria-hidden="true" /> {label}
              </button>
            ))}
          </div>
          {alert && (
            <fieldset className="chatops-checks">
              <legend>Show</legend>
              {facts.map(([id, label]) => (
                <label className="check" key={id}>
                  <input
                    type="checkbox"
                    checked={d.show.includes(id)}
                    onChange={(e) =>
                      set({
                        show: facts
                          .map(([x]) => x)
                          .filter((x) =>
                            x === id ? e.target.checked : d.show.includes(x),
                          ),
                      })
                    }
                  />
                  {label}
                </label>
              ))}
              <label className="check">
                <input
                  type="checkbox"
                  checked={d.compact}
                  onChange={(e) => set({ compact: e.target.checked })}
                />
                On One Line
              </label>
            </fieldset>
          )}
          {kind === "confirm" && (
            <p className="muted chatops-note">
              What is being confirmed is always shown, even when the text leaves
              it out.
            </p>
          )}
        </Panel>
        {kind === "alert" && (
          <Panel title="Buttons">
            <p className="help-text">
              Each channel shows the buttons it allows. A command gets the
              alert's server when it asks for one. Linked Runbook shows only
              when a Runbook is linked to what the alert is about.
            </p>
            <ul className="plain-list chatops-buttonlist">
              {d.buttons.map((b, n) => (
                <li key={n}>
                  <Field label={buttonNames[b.kind]}>
                    <input
                      value={b.label}
                      maxLength={40}
                      placeholder={buttonLabel(b.kind)}
                      onChange={(e) => button(n, { label: e.target.value })}
                    />
                  </Field>
                  {(b.kind === "command" || b.kind === "runbook") && (
                    <Field label="Runs">
                      <select
                        value={b.target}
                        onChange={(e) => button(n, { target: e.target.value })}
                      >
                        {b.kind === "command"
                          ? commands.map((c) => (
                              <option key={c.id} value={c.id}>
                                /{c.name}
                              </option>
                            ))
                          : runbooks.map((r) => (
                              <option key={r.id} value={r.id}>
                                {r.name}
                              </option>
                            ))}
                        {b.kind === "runbook" &&
                          !runbooks.some((r) => r.id === b.target) && (
                            <option value={b.target}>Another Runbook</option>
                          )}
                      </select>
                    </Field>
                  )}
                  <div className="button-row">
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Move ${b.label} up`}
                      disabled={n === 0}
                      onClick={() => move(n, -1)}
                    >
                      <ArrowUp size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Move ${b.label} down`}
                      disabled={n === d.buttons.length - 1}
                      onClick={() => move(n, 1)}
                    >
                      <ArrowDown size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="destructive"
                      aria-label={"Remove the button " + b.label}
                      onClick={() =>
                        set({ buttons: d.buttons.filter((_, i) => i !== n) })
                      }
                    >
                      <Trash2 size={15} aria-hidden="true" /> Remove
                    </button>
                  </div>
                </li>
              ))}
            </ul>
            {free.length > 0 && (
              <div
                className="chatops-row"
                role="group"
                aria-label="Add a button"
              >
                {free.map((k) => (
                  <button
                    key={k}
                    type="button"
                    onClick={() => {
                      const first =
                        k === "command"
                          ? commands[0]
                          : k === "runbook"
                            ? runbooks[0]
                            : undefined;
                      set({
                        buttons: [
                          ...d.buttons,
                          {
                            kind: k,
                            label:
                              k === "command"
                                ? "Run " + (commands[0]?.name ?? "")
                                : buttonLabel(k),
                            target: first?.id ?? "",
                          },
                        ],
                      });
                    }}
                  >
                    <Plus size={15} aria-hidden="true" /> {buttonNames[k]}
                  </button>
                ))}
              </div>
            )}
          </Panel>
        )}
        <div className="sticky-actions chatops-save">
          <ErrorBox error={error} />
          {notice && (
            <div className="success" role="status">
              {notice}
            </div>
          )}
          <p>If a design fails, the standard message is sent.</p>
          <button
            type="button"
            disabled={busy || !data.connections.some((c) => c.enabled)}
            onClick={() => setTesting(true)}
          >
            Send Test
          </button>
          <button
            type="button"
            className="primary"
            disabled={busy || (!dirty && !!stored)}
            onClick={() => {
              onDirty(false);
              void store(
                { ...view.draft.messages, [kind]: d },
                "Saved as a draft.",
              );
            }}
          >
            Save Draft
          </button>
        </div>
      </div>
      <div className="chatops-side">
        <Panel title="Preview" action={pick}>
          <ChatPreview
            app={app}
            light={light}
            only={kind === "confirm" || kind === "error"}
            message={{
              title: fill(d.title, values),
              lines: fill(d.text, values).split("\n"),
              color: d.color,
              compact: d.compact,
              fields: alert
                ? facts
                    .filter(([id]) => id !== "chart" && d.show.includes(id))
                    .map(([, label, v]) => [label, v])
                : [],
              chart: alert && d.show.includes("chart"),
              buttons:
                kind === "alert"
                  ? d.buttons.map((b) => ({
                      label: b.label || buttonLabel(b.kind),
                      tone: b.kind === "resolve" ? "danger" : undefined,
                    }))
                  : kind === "confirm"
                    ? [
                        { label: "Confirm", tone: "danger" },
                        { label: "Cancel" },
                      ]
                    : [],
            }}
          />
          <p className="help-text">
            {
              {
                discord:
                  "Colors and facts need the bot's Embed Links permission. Without it, they become text.",
                slack: "The color shows as a bar at the side.",
                telegram:
                  "Telegram has no panels: facts become lines and the color is left out.",
              }[app]
            }
          </p>
          {alert && (
            <p className="help-text">
              A template chosen in Notifications keeps its own words here. The
              color, facts and buttons still apply.
            </p>
          )}
        </Panel>
      </div>
      {testing && (
        <SendTest
          data={data}
          kind={kind}
          design={d}
          onClose={() => setTesting(false)}
          onSent={(name) => {
            setTesting(false);
            setNotice("Test sent to " + name + ".");
          }}
        />
      )}
    </div>
  );
}

function SendTest({
  data,
  kind,
  design,
  onClose,
  onSent,
}: {
  data: ChatOverview;
  kind: MessageKind;
  design: Design;
  onClose: () => void;
  onSent: (channel: string) => void;
}) {
  const all = data.connections
    .filter((c) => c.enabled)
    .flatMap((c) => c.channels.map((x) => ({ c, x })));
  const [id, setId] = useState(all[0]?.x.id ?? ""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const at = all.find((a) => a.x.id === id);
  return (
    <Modal title="Send Test" onClose={onClose}>
      <p>Everyone in the channel sees it. It has sample values only.</p>
      {all.length === 0 ? (
        <p>No channel is listed yet.</p>
      ) : (
        <Field label="Channel">
          <select value={id} onChange={(e) => setId(e.target.value)}>
            {all.map(({ c, x }) => (
              <option key={x.id} value={x.id}>
                {x.name} ({c.name})
              </option>
            ))}
          </select>
        </Field>
      )}
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || !at}
          onClick={async () => {
            if (!at) return;
            setBusy(true);
            try {
              await api("/chatops/config/test", "POST", {
                connectionId: at.c.id,
                channel: at.x.id,
                kind,
                design,
              });
              onSent(at.x.name);
            } catch (e) {
              setError(message(e));
              setBusy(false);
            }
          }}
        >
          Send Test
        </button>
      </div>
    </Modal>
  );
}
