// Instructions and Memory (docs/AI-MEMORY.md): how a person wants the
// assistant to work, everything it remembers of them, what is shared by
// everyone, and, for administrators, the instructions for everyone and
// what people may use. The server decides who reads and changes what.
import {
  useCallback,
  useEffect,
  useId,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { Pencil, Plus } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { confirmAction } from "../../../components/ConfirmDialog";
import { ErrorBox, Field, Modal, SectionTitle } from "../../../components/ui";
import { Panel, Status, Tabs } from "../../../components/workspace";
import { formatDate, formatDateTime } from "../../../lib/datetime";
import {
  matches,
  maxInstructions,
  maxMemory,
  order,
  sourceText,
  type Instructions,
  type Memory,
  type MemoryPerson,
  type MemoryPolicy,
  type MemoryState,
} from "./memory-model";
import "./memory.css";

type Change = (
  path: string,
  method?: string,
  body?: unknown,
) => Promise<boolean>;

export default function AIMemory() {
  const [s, setS] = useState<MemoryState | null>(null);
  const [tab, setTab] = useState("mine");
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setS(await api<MemoryState>("/ai/memory"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);
  const change: Change = useCallback(
    async (path, method = "POST", body = undefined) => {
      try {
        await api(`/ai/memory${path}`, method, body);
        await load();
        return true;
      } catch (e) {
        setError(message(e));
        return false;
      }
    },
    [load],
  );
  const asking = s?.mine.filter((m) => m.state === "asking").length ?? 0;
  const waiting = s?.admin ? s.waiting.length : 0;
  return (
    <section className="page ai-memory">
      <SectionTitle
        helpDoc="ai.memory"
        eyebrow="Artificial Intelligence"
        title="Instructions and Memory"
        description="Tell the assistant how to work with you, and see or change everything it remembers."
      />
      <ErrorBox error={error} />
      {s && (
        <Tabs
          label="Instructions and Memory"
          active={tab}
          onChange={setTab}
          tabs={[
            { id: "mine", label: "My Instructions" },
            {
              id: "memory",
              label: asking ? `My Memory (${asking} New)` : "My Memory",
            },
            {
              id: "shared",
              label: waiting
                ? `Shared Memory (${waiting} Waiting)`
                : "Shared Memory",
            },
            ...(s.admin ? [{ id: "all", label: "For Everyone" }] : []),
          ]}
        >
          <div className="ai-memory-layout">
            <div>
              {tab === "mine" && <Mine s={s} change={change} />}
              {tab === "memory" && <MyMemory s={s} change={change} />}
              {tab === "shared" && <Shared s={s} change={change} />}
              {tab === "all" && s.admin && <Everyone s={s} change={change} />}
            </div>
            <Panel title="What It Follows First">
              <ol className="ai-memory-order">
                {order.map((o) => (
                  <li key={o.title} aria-current={o.tab === tab || undefined}>
                    <strong>{o.title}</strong>
                    <span>{o.text}</span>
                  </li>
                ))}
              </ol>
              <p className="muted small">
                When two disagree, the higher one wins. Secrets are masked
                before anything goes to a cloud provider.
              </p>
            </Panel>
          </div>
        </Tabs>
      )}
    </section>
  );
}

function Mine({ s, change }: { s: MemoryState; change: Change }) {
  const [text, setText] = useState(s.instructions);
  const [use, setUse] = useState(s.useInstructions);
  const [saved, setSaved] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setSaved(await change("/mine", "PUT", { text, use }));
  }
  const on = s.policy.instructions && s.useInstructions;
  return (
    <>
      <Panel
        title="My Instructions"
        action={
          <Status tone={on && s.instructions ? "good" : "neutral"}>
            {!on ? "Turned Off" : s.instructions ? "In Use" : "None Yet"}
          </Status>
        }
      >
        {!s.policy.instructions && (
          <p className="notice" role="note">
            Your administrators turned personal instructions off. Yours are kept
            and not used.
          </p>
        )}
        <form onSubmit={(e) => void save(e)}>
          <label className="check">
            <input
              type="checkbox"
              checked={use}
              onChange={(e) => {
                setUse(e.target.checked);
                setSaved(false);
              }}
            />
            Use my instructions in every conversation
          </label>
          <Field label="How Should the Assistant Work with You?">
            <textarea
              rows={8}
              maxLength={maxInstructions}
              value={text}
              placeholder={
                "Keep answers short.\nShow me the command before you explain it."
              }
              onChange={(e) => {
                setText(e.target.value);
                setSaved(false);
              }}
            />
          </Field>
          <p className="muted small">
            {text.length.toLocaleString()} of {maxInstructions.toLocaleString()}{" "}
            characters. Don't put passwords or keys here.
          </p>
          <div className="form-actions">
            {saved && <span role="status">Saved.</span>}
            <button type="submit" className="primary">
              Save My Instructions
            </button>
          </div>
        </form>
      </Panel>
      {!s.admin && (
        <Panel title="From Your Administrators">
          {s.everyone ? (
            <p className="ai-memory-text">{s.everyone.text}</p>
          ) : (
            <p className="muted small">They have not written any.</p>
          )}
        </Panel>
      )}
    </>
  );
}

/** Rows lists memories, each with its own actions, and edits one in place. */
function Rows({
  list,
  change,
  canEdit,
  actions,
}: {
  list: Memory[];
  change: Change;
  canEdit: boolean;
  actions?: (m: Memory) => ReactNode;
}) {
  const [edit, setEdit] = useState<{ id: string; text: string } | null>(null);
  return (
    <ul className="ai-memory-list">
      {list.map((m) =>
        edit?.id === m.id ? (
          <li key={m.id}>
            <form
              className="ai-memory-edit"
              onSubmit={(e) => {
                e.preventDefault();
                void change(`/items/${m.id}`, "PUT", { text: edit.text }).then(
                  (ok) => ok && setEdit(null),
                );
              }}
            >
              <Field label="Edit Memory">
                <textarea
                  rows={2}
                  autoFocus
                  maxLength={maxMemory}
                  value={edit.text}
                  onChange={(e) => setEdit({ id: m.id, text: e.target.value })}
                />
              </Field>
              <div className="ai-memory-actions">
                <button type="submit" disabled={!edit.text.trim()}>
                  Save
                </button>
                <button type="button" onClick={() => setEdit(null)}>
                  Cancel
                </button>
              </div>
            </form>
          </li>
        ) : (
          <li key={m.id}>
            <div className="ai-memory-body">
              <p>{m.text}</p>
              <small>{sourceText(m, formatDate(m.createdAt))}</small>
            </div>
            <div className="ai-memory-actions">
              {actions?.(m)}
              {canEdit && (
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Edit: ${m.text}`}
                  onClick={() => setEdit({ id: m.id, text: m.text })}
                >
                  <Pencil size={18} aria-hidden="true" />
                </button>
              )}
            </div>
          </li>
        ),
      )}
    </ul>
  );
}

/** useForget forgets one and offers to bring it back. */
function useForget(change: Change) {
  const [last, setLast] = useState("");
  const forget = (m: Memory) =>
    void change(`/items/${m.id}/forget`).then((ok) => ok && setLast(m.id));
  const undo = last && (
    <p className="ai-memory-undo" role="status">
      Forgotten.{" "}
      <button
        type="button"
        className="link-button"
        onClick={() =>
          void change(`/items/${last}/keep`).then((ok) => ok && setLast(""))
        }
      >
        Undo
      </button>
    </p>
  );
  return { forget, undo };
}

function MyMemory({ s, change }: { s: MemoryState; change: Change }) {
  const [q, setQ] = useState("");
  const [adding, setAdding] = useState(false);
  const { forget, undo } = useForget(change);
  const on = s.policy.memory && s.remember;
  const settings = (x: Partial<MemoryState>) =>
    void change("/settings", "PUT", {
      remember: s.remember,
      askFirst: s.askFirst,
      ...x,
    });
  const kept = s.mine.filter((m) => m.state === "on" && matches(m, q));
  const asking = s.mine.filter((m) => m.state === "asking");
  async function clear() {
    if (
      await confirmAction({
        title: "Forget Everything?",
        body: `All ${s.mine.length} memories are deleted for good. Your conversations stay.`,
        confirmLabel: "Forget Everything",
        danger: true,
      })
    )
      await change("/clear");
  }
  return (
    <>
      <Panel
        title="What It May Remember"
        action={
          <Status tone={on ? "good" : "neutral"}>{on ? "On" : "Off"}</Status>
        }
      >
        {!s.policy.memory && (
          <p className="notice" role="note">
            Your administrators turned personal memory off. What is below is
            kept and not used; you can still forget it.
          </p>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={s.remember}
            onChange={(e) => settings({ remember: e.target.checked })}
          />
          <span>
            Remember things from my conversations
            <small>
              Off: nothing new is saved, and what is below is not used.
            </small>
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.askFirst}
            onChange={(e) => settings({ askFirst: e.target.checked })}
          />
          <span>
            Ask me before saving each one
            <small>
              It always asks when it read something else for that reply, such as
              a log.
            </small>
          </span>
        </label>
      </Panel>
      {asking.length > 0 && (
        <Panel title="Keep These?">
          <Rows
            list={asking}
            change={change}
            canEdit
            actions={(m) => (
              <>
                <button type="button" onClick={() => forget(m)}>
                  Don't Keep
                </button>
                <button
                  type="button"
                  onClick={() => void change(`/items/${m.id}/keep`)}
                >
                  Keep
                </button>
              </>
            )}
          />
        </Panel>
      )}
      <Panel
        title="My Memory"
        action={
          <div className="ai-memory-actions">
            <input
              type="search"
              aria-label="Search My Memory"
              placeholder="Search"
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
            {s.policy.memory && (
              <button type="button" onClick={() => setAdding(true)}>
                <Plus size={16} aria-hidden="true" /> Add
              </button>
            )}
            {s.mine.length > 0 && (
              <button type="button" onClick={() => void clear()}>
                Forget Everything…
              </button>
            )}
          </div>
        }
      >
        {undo}
        {kept.length === 0 ? (
          <p className="muted small">
            {q
              ? "No memory has these words."
              : "Nothing remembered yet. What the assistant learns from your conversations appears here."}
          </p>
        ) : (
          <Rows
            list={kept}
            change={change}
            canEdit
            actions={(m) => (
              <button type="button" onClick={() => forget(m)}>
                Forget
              </button>
            )}
          />
        )}
      </Panel>
      {adding && (
        <AddMemory
          title="Add to My Memory"
          button="Remember It"
          onSave={(text) => change("", "POST", { text })}
          onClose={() => setAdding(false)}
        />
      )}
    </>
  );
}

function Shared({ s, change }: { s: MemoryState; change: Change }) {
  const [adding, setAdding] = useState(false);
  const { forget, undo } = useForget(change);
  const may = s.admin || s.policy.suggest;
  return (
    <>
      {s.waiting.length > 0 && (
        <Panel title={s.admin ? "Waiting for You" : "Your Suggestions"}>
          <p className="muted small">
            {s.admin
              ? "Suggested by people, used once approved."
              : "Used once an administrator approves them."}
          </p>
          <Rows
            list={s.waiting}
            change={change}
            canEdit
            actions={(m) =>
              s.admin ? (
                <>
                  <button type="button" onClick={() => forget(m)}>
                    Reject
                  </button>
                  <button
                    type="button"
                    onClick={() => void change(`/items/${m.id}/keep`)}
                  >
                    Approve
                  </button>
                </>
              ) : (
                <button
                  type="button"
                  onClick={() => void change(`/items/${m.id}/forget`)}
                >
                  Withdraw
                </button>
              )
            }
          />
        </Panel>
      )}
      <Panel
        title="Shared Memory"
        action={
          may && (
            <button type="button" onClick={() => setAdding(true)}>
              <Plus size={16} aria-hidden="true" />{" "}
              {s.admin ? "Add" : "Suggest One"}
            </button>
          )
        }
      >
        {undo}
        {s.shared.length === 0 ? (
          <p className="muted small">
            Nothing shared yet. Facts about this organization go here, such as
            which Servers are production.
          </p>
        ) : (
          <Rows
            list={s.shared}
            change={change}
            canEdit={s.admin}
            actions={(m) =>
              s.admin && (
                <button type="button" onClick={() => forget(m)}>
                  Forget
                </button>
              )
            }
          />
        )}
      </Panel>
      {adding && (
        <AddMemory
          title={s.admin ? "Add a Shared Memory" : "Suggest a Shared Memory"}
          button={s.admin ? "Add for Everyone" : "Send Suggestion"}
          onSave={(text) => change("", "POST", { text, shared: true })}
          onClose={() => setAdding(false)}
        />
      )}
    </>
  );
}

function AddMemory({
  title,
  button,
  onSave,
  onClose,
}: {
  title: string;
  button: string;
  onSave: (text: string) => Promise<boolean>;
  onClose: () => void;
}) {
  const [text, setText] = useState("");
  return (
    <Modal title={title} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          // The page shows why it could not be saved.
          void onSave(text).then(onClose);
        }}
      >
        <Field
          label="What Should It Remember?"
          hint={`One fact or preference, up to ${maxMemory} characters. No passwords or keys.`}
        >
          <textarea
            rows={3}
            maxLength={maxMemory}
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={!text.trim()}>
            {button}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const uses: [keyof Omit<MemoryPolicy, "forgetDays">, string, string][] = [
  ["instructions", "Their own instructions", ""],
  [
    "memory",
    "Their own memory",
    "People can always see, turn off and clear their own. Administrators see only how many each person has.",
  ],
  [
    "temporary",
    "Temporary conversations",
    "Not saved and not remembered. What the assistant does is still in the audit log.",
  ],
  ["suggest", "Suggest shared memories", "An administrator approves each one."],
];

function Everyone({ s, change }: { s: MemoryState; change: Change }) {
  const [text, setText] = useState(s.everyone?.text ?? "");
  const [base, setBase] = useState(s.everyone?.id ?? 0);
  const [note, setNote] = useState("");
  const [policy, setPolicy] = useState(s.policy);
  const [versions, setVersions] = useState<Instructions[] | null>(null);
  const [people, setPeople] = useState<MemoryPerson[]>([]);
  const [error, setError] = useState("");
  const list = useId();
  useEffect(() => {
    api<MemoryPerson[]>("/ai/memory/people")
      .then(setPeople)
      .catch((e: unknown) => setError(message(e)));
    // The latest version may be an empty one, which the page leaves out.
    api<Instructions[]>("/ai/memory/everyone")
      .then((v) => setBase(v[0]?.id ?? 0))
      .catch((e: unknown) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (await change("/everyone", "PUT", { text, base })) {
      const v = await api<Instructions[]>("/ai/memory/everyone");
      setBase(v[0]?.id ?? 0);
      if (versions) setVersions(v);
      setNote("instructions");
    }
  }
  async function toggleVersions() {
    if (versions) return setVersions(null);
    try {
      setVersions(await api<Instructions[]>("/ai/memory/everyone"));
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Instructions for Everyone">
        <form onSubmit={(e) => void save(e)}>
          <Field label="What Should the Assistant Always Follow Here?">
            <textarea
              rows={8}
              maxLength={maxInstructions}
              value={text}
              placeholder="Name the Server and stack in every answer."
              onChange={(e) => {
                setText(e.target.value);
                setNote("");
              }}
            />
          </Field>
          <p className="muted small">
            Everyone can read this.
            {s.everyone &&
              ` Last changed by ${s.everyone.author} on ${formatDateTime(s.everyone.createdAt)}.`}
          </p>
          <div className="form-actions">
            {note === "instructions" && <span role="status">Saved.</span>}
            <button
              type="button"
              aria-expanded={!!versions}
              aria-controls={list}
              onClick={() => void toggleVersions()}
            >
              Earlier Versions
            </button>
            <button type="submit" className="primary">
              Save for Everyone
            </button>
          </div>
        </form>
        <div id={list}>
          {versions &&
            (versions.length < 2 ? (
              <p className="muted small">There are no earlier versions.</p>
            ) : (
              <ul className="ai-memory-list">
                {versions.slice(1).map((v) => (
                  <li key={v.id}>
                    <div className="ai-memory-body">
                      <p className="ai-memory-text">{v.text || "(Empty)"}</p>
                      <small>
                        {v.author}, {formatDateTime(v.createdAt)}
                      </small>
                    </div>
                    <button type="button" onClick={() => setText(v.text)}>
                      Use This Text
                    </button>
                  </li>
                ))}
              </ul>
            ))}
        </div>
      </Panel>
      <Panel title="What People May Use">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void change("/policy", "PUT", policy).then((ok) =>
              setNote(ok ? "policy" : ""),
            );
          }}
        >
          {uses.map(([k, label, text]) => (
            <label key={k} className="check">
              <input
                type="checkbox"
                checked={policy[k]}
                onChange={(e) => {
                  setPolicy({ ...policy, [k]: e.target.checked });
                  setNote("");
                }}
              />
              <span>
                {label}
                {text && <small>{text}</small>}
              </span>
            </label>
          ))}
          <Field label="Forget Unused Memories After">
            <select
              value={policy.forgetDays}
              onChange={(e) => {
                setPolicy({ ...policy, forgetDays: Number(e.target.value) });
                setNote("");
              }}
            >
              <option value={365}>1 Year</option>
              <option value={90}>90 Days</option>
              <option value={0}>Never</option>
            </select>
          </Field>
          <div className="form-actions">
            {note === "policy" && <span role="status">Saved.</span>}
            <button type="submit" className="primary">
              Save What People May Use
            </button>
          </div>
        </form>
      </Panel>
      <Panel title="How Much Each Person Has">
        {people.length === 0 ? (
          <p className="muted small">Nobody has any yet.</p>
        ) : (
          <ul className="ai-memory-people">
            {people.map((p) => (
              <li key={p.username}>
                <span>{p.username}</span>
                <span>
                  {p.memories} {p.memories === 1 ? "memory" : "memories"}
                  {p.instructions && ", own instructions"}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Panel>
    </>
  );
}
