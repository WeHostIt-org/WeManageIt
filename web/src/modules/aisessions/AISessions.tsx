// AI Sessions (docs/AI-SESSIONS.md): scripts, Flows and apps made by
// describing them. Each session keeps its own draft, conversation and
// preview until it is saved.
import { useEffect, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  LoaderCircle,
  Pencil,
  Plus,
  Trash2,
  XCircle,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import type { Workspace } from "../workspaces/shared";
import { Chat, Composer } from "./Chat";
import {
  ModelFields,
  NewSession,
  SkillChoice,
  fittingSkills,
} from "./NewSession";
import { Result } from "./Result";
import {
  kindNames,
  useAISettings,
  useSession,
  useSessions,
  type AISettings,
  type Detail,
  type Kind,
  type State,
} from "./api";
import "./aisessions.css";

const states: Record<State, [string, typeof Plus, string]> = {
  working: ["Working", LoaderCircle, "run"],
  ready: ["Ready", CheckCircle2, "good"],
  asks: ["Asks You", AlertTriangle, "warn"],
  saved: ["Saved", CheckCircle2, "good"],
  failed: ["Failed", XCircle, "bad"],
};

export function SessionState({ state }: { state: State }) {
  const [label, Icon, tone] = states[state] ?? states.ready;
  return (
    <span className={"ais-state " + tone}>
      <Icon
        size={15}
        aria-hidden="true"
        className={state === "working" ? "spin" : undefined}
      />
      {label}
    </span>
  );
}

// EditSession changes a session's title and the model it uses.
function EditSession({
  session: s,
  settings,
  onClose,
  onChanged,
}: {
  session: Detail;
  settings: AISettings;
  onClose: () => void;
  onChanged: (d: Detail) => void;
}) {
  const [title, setTitle] = useState(s.title),
    [credential, setCredential] = useState(s.credential),
    [model, setModel] = useState(s.model),
    [skills, setSkills] = useState(s.skills),
    [error, setError] = useState("");
  return (
    <Modal title="Session Settings" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          api<Detail>("/ai-sessions/" + s.id, "PUT", {
            title: title.trim(),
            credential,
            model,
            skills,
          })
            .then((d) => {
              onChanged(d);
              onClose();
            })
            .catch((x) => setError(message(x)));
        }}
      >
        <Field label="Title">
          <input
            value={title}
            maxLength={100}
            required
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <ModelFields
          models={settings.models}
          credential={credential}
          model={model}
          onChange={(c, m) => {
            setCredential(c);
            setModel(m);
          }}
        />
        <SkillChoice
          skills={fittingSkills(settings, s.kind)}
          value={skills}
          onChange={setSkills}
        />
        <p className="muted">
          {s.tokens.toLocaleString()} of {s.tokenLimit.toLocaleString()} tokens
          used.
        </p>
        <ErrorBox error={error} stay />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Save</button>
        </div>
      </form>
    </Modal>
  );
}

export default function AISessions({
  workspace,
  initial = "",
  onOpenItem,
}: {
  workspace: Workspace;
  // initial is the session to open, such as one an editor's panel shows.
  initial?: string;
  // onOpenItem opens a saved item in its editor, where the person has one.
  onOpenItem?: (kind: Kind, id: string) => void;
}) {
  const { settings, error: settingsError } = useAISettings(workspace.id);
  const { list, error: listError, reload } = useSessions(workspace.id);
  const [picked, setPicked] = useState(initial),
    [creating, setCreating] = useState(false),
    [editing, setEditing] = useState(false),
    [error, setError] = useState("");
  useEffect(() => setPicked(initial), [workspace.id, initial]);
  const id = picked || list?.[0]?.id || "";
  const { session, error: sessionError, put } = useSession(id);
  const change = (d: Detail) => {
    put(d);
    void reload();
  };
  const role = ["developer", "admin", "owner"].includes(workspace.role);
  const off = settings && (!settings.shown || !role);
  async function remove(s: Detail) {
    if (
      !(await confirmAction({
        title: `Delete the Session “${s.title}”?`,
        body: "Its conversation and unsaved draft are removed. What was saved stays.",
        confirmLabel: "Delete Session",
        danger: true,
      }))
    )
      return;
    try {
      await api("/ai-sessions/" + s.id, "DELETE");
      setPicked("");
      await reload();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="AI Sessions"
        helpDoc="ai-sessions"
        description="Build and change scripts, flows and apps by describing them. Each session keeps its own draft and preview."
      />
      <ErrorBox error={error || (off ? "" : settingsError || listError)} />
      {off ? (
        <p className="notice">
          {role
            ? "An administrator turned AI Sessions off for this workspace. Your sessions are kept."
            : "Developers and Admins of this workspace use AI Sessions."}
        </p>
      ) : (
        <div className="ais-frame">
          <div className="ais-list" role="navigation" aria-label="Sessions">
            <button
              type="button"
              disabled={!settings}
              onClick={() => setCreating(true)}
            >
              <Plus size={16} aria-hidden="true" /> New Session
            </button>
            {list?.map((s) => (
              <button
                key={s.id}
                type="button"
                className="ais-card"
                aria-current={s.id === id ? "true" : undefined}
                onClick={() => setPicked(s.id)}
              >
                <b>{s.title}</b>
                <small>
                  {kindNames[s.kind]}
                  {s.forkOf ? `, ${s.workspaceName}` : ""}
                </small>
                <SessionState state={s.state} />
              </button>
            ))}
          </div>
          {!id ? (
            <section className="ais-empty">
              {list ? (
                <>
                  <h2>Describe It, Then Watch It Work</h2>
                  <p className="muted">
                    Start a session to make a script, a Flow or an app. You see
                    the draft and its preview, and save it when it is right.
                  </p>
                  <button
                    type="button"
                    className="primary"
                    disabled={!settings}
                    onClick={() => setCreating(true)}
                  >
                    <Plus size={16} aria-hidden="true" /> New Session
                  </button>
                </>
              ) : (
                <LoadingPlaceholder label="Loading sessions…" />
              )}
            </section>
          ) : !session ? (
            <section className="ais-empty">
              <ErrorBox error={sessionError} />
              {!sessionError && (
                <LoadingPlaceholder label="Loading the session…" />
              )}
            </section>
          ) : (
            <>
              <section className="ais-talk" aria-label="Session">
                <header className="ais-head">
                  <h2>{session.title}</h2>
                  {session.forkOf && (
                    <span className="tag">Fork: {session.workspaceName}</span>
                  )}
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Session Settings"
                    title="Session settings"
                    onClick={() => setEditing(true)}
                  >
                    <Pencil size={16} />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Delete Session"
                    title="Delete session"
                    onClick={() => void remove(session)}
                  >
                    <Trash2 size={16} />
                  </button>
                </header>
                <Chat
                  session={session}
                  onAnswer={(text) => {
                    api<Detail>(`/ai-sessions/${session.id}/messages`, "POST", {
                      text,
                    })
                      .then(change)
                      .catch((e) => setError(message(e)));
                  }}
                />
                <Composer key={session.id} session={session} onSent={change} />
              </section>
              <Result
                key={session.id}
                session={session}
                onChanged={change}
                open={
                  session.itemId &&
                  onOpenItem &&
                  session.workspaceId === workspace.id && (
                    <button
                      type="button"
                      onClick={() => onOpenItem(session.kind, session.itemId!)}
                    >
                      Open {kindNames[session.kind]}
                    </button>
                  )
                }
              />
            </>
          )}
        </div>
      )}
      {creating && settings && (
        <NewSession
          workspace={workspace}
          settings={settings}
          onClose={() => setCreating(false)}
          onStarted={(d) => {
            setCreating(false);
            setPicked(d.id);
            void reload();
          }}
        />
      )}
      {editing && session && settings && (
        <EditSession
          session={session}
          settings={settings}
          onClose={() => setEditing(false)}
          onChanged={change}
        />
      )}
    </>
  );
}
