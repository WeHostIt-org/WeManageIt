import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { Item, Workspace } from "../workspaces/shared";
import { AttachButton, useAttach } from "./Chat";
import {
  kindNames,
  type AISettings,
  type Detail,
  type Kind,
  type Model,
  type Skill,
} from "./api";

// What an item is called in the workspace's list of items.
const kinds: Record<string, Kind> = {
  action: "script",
  flow: "flow",
  app: "app",
};
const OTHER = "\u0000other";

/** ModelFields choose a model Credential and one of its models. */
export function ModelFields({
  models,
  credential,
  model,
  onChange,
}: {
  models: Model[];
  credential: string;
  model: string;
  onChange: (credential: string, model: string) => void;
}) {
  const chosen = models.find((m) => m.id === credential);
  const names = [
    ...new Set(
      [chosen?.model, ...(chosen?.models ?? [])].filter(Boolean) as string[],
    ),
  ];
  const [typing, setTyping] = useState(false);
  const free = typing || !names.length || (!!model && !names.includes(model));
  return (
    <>
      <Field label="Model Credential">
        <select
          value={credential}
          onChange={(e) => {
            setTyping(false);
            onChange(
              e.target.value,
              models.find((m) => m.id === e.target.value)?.model ?? "",
            );
          }}
        >
          {models.map((m) => (
            <option key={m.id} value={m.id}>
              {m.name} ({m.provider})
            </option>
          ))}
        </select>
      </Field>
      <Field label="Model">
        {free ? (
          <input
            value={model}
            required
            spellCheck={false}
            onChange={(e) => onChange(credential, e.target.value)}
          />
        ) : (
          <select
            value={model}
            onChange={(e) => {
              if (e.target.value === OTHER) {
                setTyping(true);
                onChange(credential, "");
              } else onChange(credential, e.target.value);
            }}
          >
            {names.map((n) => (
              <option key={n}>{n}</option>
            ))}
            <option value={OTHER}>Another model…</option>
          </select>
        )}
      </Field>
    </>
  );
}

/** fittingSkills are the skills a session of this kind can read. */
export const fittingSkills = (settings: AISettings, kind: Kind) =>
  settings.skills.filter(
    (s) =>
      s.applies === "asked" || s.applies === "always" || s.applies === kind,
  );

// SkillChoice ticks the skills a session reads; null is all of them.
export function SkillChoice({
  skills,
  value,
  onChange,
}: {
  skills: Skill[];
  value: string[] | null;
  onChange: (ids: string[]) => void;
}) {
  if (!skills.length) return null;
  const now = value ?? skills.map((s) => s.id);
  return (
    <fieldset className="ais-skills">
      <legend>Skills</legend>
      {skills.map((s) => (
        <label className="check" key={s.id}>
          <input
            type="checkbox"
            checked={now.includes(s.id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...now, s.id]
                  : now.filter((x) => x !== s.id),
              )
            }
          />
          <span>
            {s.name}
            {s.description && <span className="muted"> {s.description}</span>}
          </span>
        </label>
      ))}
    </fieldset>
  );
}

// NewSession starts a session: what to make, on which item, in this
// workspace or a new fork of it.
export function NewSession({
  workspace,
  settings,
  onClose,
  onStarted,
}: {
  workspace: Workspace;
  settings: AISettings;
  onClose: () => void;
  onStarted: (d: Detail) => void;
}) {
  const [text, setText] = useState(""),
    [work, setWork] = useState("new:app"),
    [framework, setFramework] = useState("react"),
    [items, setItems] = useState<Item[]>([]),
    [place, setPlace] = useState("here"),
    [fork, setFork] = useState(workspace.name + " draft"),
    [credential, setCredential] = useState(settings.models[0]?.id ?? ""),
    [model, setModel] = useState(settings.models[0]?.model ?? ""),
    [skills, setSkills] = useState<string[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const attach = useAttach();
  useEffect(() => {
    api<Item[]>(`/workspaces/${workspace.id}/items`)
      .then((l) => setItems(l.filter((i) => kinds[i.kind])))
      .catch(() => setItems([]));
  }, [workspace.id]);
  const [mode, id] = work.split(":");
  const kind: Kind =
    mode === "new"
      ? (id as Kind)
      : (kinds[items.find((i) => i.id === id)?.kind ?? ""] ?? "script");
  const fitting = fittingSkills(settings, kind);
  async function start() {
    setBusy(true);
    setError("");
    try {
      onStarted(
        await api<Detail>("/ai-sessions", "POST", {
          workspaceId: workspace.id,
          ...(place === "fork" ? { fork: fork.trim() } : {}),
          kind,
          ...(mode === "item" ? { itemId: id } : {}),
          ...(mode === "new" && kind === "app" ? { framework } : {}),
          credential,
          model,
          skills,
          text: text.trim(),
          attachments: attach.files,
        }),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="New Session" onClose={onClose} medium>
      <form
        className="ais-new"
        onSubmit={(e) => {
          e.preventDefault();
          void start();
        }}
      >
        {!settings.models.length && (
          <p className="notice">
            Add a model Credential to this workspace under Connections first.
          </p>
        )}
        <Field label="What Do You Want to Make?">
          <textarea
            rows={4}
            required
            placeholder="A page where the shop team sees today's orders"
            value={text}
            onChange={(e) => setText(e.target.value)}
            onPaste={(e) => {
              if (e.clipboardData.files.length) {
                e.preventDefault();
                void attach.add(e.clipboardData.files);
              }
            }}
          />
        </Field>
        <AttachButton attach={attach}>
          <span className="muted">
            Pictures or text files, such as a sketch
          </span>
        </AttachButton>
        <ErrorBox error={attach.error} stay />
        <div className="form-grid">
          <Field label="Work On">
            <select value={work} onChange={(e) => setWork(e.target.value)}>
              <option value="new:app">A new app</option>
              <option value="new:script">A new script</option>
              <option value="new:flow">A new Flow</option>
              {(["app", "script", "flow"] as Kind[]).map((k) => {
                const have = items.filter((i) => kinds[i.kind] === k);
                return (
                  have.length > 0 && (
                    <optgroup key={k} label={kindNames[k] + "s"}>
                      {have.map((i) => (
                        <option key={i.id} value={"item:" + i.id}>
                          {i.name}
                        </option>
                      ))}
                    </optgroup>
                  )
                );
              })}
            </select>
          </Field>
          {work === "new:app" && (
            <Field label="Framework">
              <select
                value={framework}
                onChange={(e) => setFramework(e.target.value)}
              >
                <option value="react">React</option>
                <option value="visual">Drag and Drop</option>
                <option value="svelte">Svelte</option>
                <option value="vanilla">Plain TypeScript</option>
              </select>
            </Field>
          )}
          <Field
            label="Workspace"
            hint="A fork keeps the work apart until you merge it."
            keepHint
          >
            <select value={place} onChange={(e) => setPlace(e.target.value)}>
              <option value="here">{workspace.name}</option>
              <option value="fork">A new fork of {workspace.name}</option>
            </select>
          </Field>
          {place === "fork" && (
            <Field label="Fork Name">
              <input
                value={fork}
                maxLength={80}
                required
                onChange={(e) => setFork(e.target.value)}
              />
            </Field>
          )}
          <ModelFields
            models={settings.models}
            credential={credential}
            model={model}
            onChange={(c, m) => {
              setCredential(c);
              setModel(m);
            }}
          />
        </div>
        <SkillChoice skills={fitting} value={skills} onChange={setSkills} />
        <ErrorBox error={error} stay />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || !text.trim() || !credential}
          >
            {busy ? "Starting…" : "Start Session"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
