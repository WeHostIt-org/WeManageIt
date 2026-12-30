// The AI panel of the script and app editors: the same sessions as the AI
// Sessions page, about the item that is open. What the model makes is a
// proposal the person accepts into the editor.
import { useEffect, useRef, useState } from "react";
import { ArrowRight, Check, Plus, Sparkles, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Chat, Composer } from "./Chat";
import { LineDiff } from "./LineDiff";
import {
  contentOf,
  draftChanges,
  useAISettings,
  useSession,
  useSessions,
  type Detail,
  type Draft,
  type Kind,
} from "./api";
import "./aisessions.css";

export type Proposal = {
  draft: Draft;
  // discard puts the session's draft back to what the editor holds.
  discard: () => Promise<void>;
};

/** useAIPanel says whether a workspace shows the AI panel. */
export function useAIPanel(workspaceId: string | undefined) {
  const { settings } = useAISettings(workspaceId);
  return !!settings?.shown;
}

export function AIPanel({
  workspaceId,
  kind,
  itemId,
  draft,
  onProposal,
  onOpenSession,
  onClose,
}: {
  workspaceId: string;
  kind: Kind;
  itemId: string;
  // draft is what the editor holds now.
  draft: Draft;
  onProposal: (p: Proposal | null) => void;
  onOpenSession?: (id: string) => void;
  onClose: () => void;
}) {
  const { settings, error: settingsError } = useAISettings(workspaceId),
    { list, reload } = useSessions(workspaceId, itemId);
  const [picked, setPicked] = useState<string | null>(null),
    [error, setError] = useState("");
  // "" is a session that starts with the first message.
  const id = picked ?? list?.[0]?.id ?? "";
  const { session, put, error: sessionError } = useSession(id);
  const change = (d: Detail) => {
    put(d);
    void reload();
  };
  const model = settings?.models[0];

  // A draft the person has seen is not proposed again: the one they
  // accepted stays the session's while they go on editing.
  const seen = useRef<Record<string, string>>({});
  const current = contentOf(draft),
    offered = session ? contentOf(session.draft) : current;
  const editor = useRef(draft);
  editor.current = draft;
  useEffect(() => {
    if (!session) return onProposal(null);
    if (offered === current || (session.savedChange && !seen.current[id]))
      seen.current[id] = offered;
    onProposal(
      session.state === "working" ||
        seen.current[id] === offered ||
        !session.messages.length
        ? null
        : {
            draft: session.draft,
            discard: async () => {
              change(
                await api<Detail>("/ai-sessions/" + session.id, "PUT", {
                  draft: editor.current,
                }),
              );
            },
          },
    );
  }, [session, offered, current]);
  useEffect(() => () => onProposal(null), []);

  return (
    <div className="ais-panel">
      <header className="ais-head">
        <h2>
          <Sparkles size={18} aria-hidden="true" /> AI
        </h2>
        {!!list?.length && (
          <select
            aria-label="Session"
            value={id}
            onChange={(e) => setPicked(e.target.value)}
          >
            {!id && <option value="">New session</option>}
            {list.map((s) => (
              <option key={s.id} value={s.id}>
                {s.title}
              </option>
            ))}
          </select>
        )}
        <button
          type="button"
          className="icon-button"
          aria-label="New Session"
          title="New session"
          disabled={!id}
          onClick={() => setPicked("")}
        >
          <Plus size={18} />
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="Close AI"
          title="Close"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </header>
      <ErrorBox error={error || settingsError || sessionError} stay />
      {id && !session ? (
        !sessionError && <LoadingPlaceholder label="Loading the session…" />
      ) : session ? (
        <Chat
          session={session}
          onAnswer={(text) => {
            api<Detail>(`/ai-sessions/${session.id}/messages`, "POST", {
              text,
              draft,
            })
              .then(change)
              .catch((e) => setError(message(e)));
          }}
        >
          {onOpenSession && (
            <div>
              <button type="button" onClick={() => onOpenSession(session.id)}>
                <ArrowRight size={16} aria-hidden="true" /> Continue in AI
                Sessions
              </button>
            </div>
          )}
        </Chat>
      ) : (
        <div className="ais-chat">
          <p className="muted">
            {settings && !model
              ? "Add a model Credential to this workspace under Connections first."
              : `Say what to change. You see the change to this ${kind} before it goes into the editor.`}
          </p>
        </div>
      )}
      <Composer
        key={id}
        session={session}
        onSent={change}
        draft={() => editor.current}
        model={model?.model}
        start={async (text, attachments) => {
          const d = await api<Detail>("/ai-sessions", "POST", {
            workspaceId,
            kind,
            itemId,
            draft: editor.current,
            text,
            attachments,
            skills: null,
          });
          await reload();
          setPicked(d.id);
        }}
      />
    </div>
  );
}

// ProposedChange shows what the model made, over the editor it goes into.
export function ProposedChange({
  proposal,
  draft,
  onAccept,
}: {
  proposal: Proposal;
  draft: Draft;
  onAccept: (d: Draft) => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <section className="ais-proposed" aria-label="Proposed Change">
      <header className="ais-head">
        <h2>Proposed Change</h2>
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            proposal
              .discard()
              .catch((e) => setError(message(e)))
              .finally(() => setBusy(false));
          }}
        >
          Discard
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => onAccept(proposal.draft)}
        >
          <Check size={16} aria-hidden="true" /> Accept
        </button>
      </header>
      <ErrorBox error={error} stay />
      <div className="ais-preview">
        {draftChanges(draft, proposal.draft).map((c) => (
          <section key={c.path} aria-label={"Changes to " + c.path}>
            <h3 className="ais-path">
              {c.path}
              {c.kind !== "changed" && (
                <span className="tag">
                  {c.kind === "added" ? "Added" : "Removed"}
                </span>
              )}
            </h3>
            <LineDiff
              before={c.before}
              after={c.after}
              label={`${c.path}, compared with the editor`}
            />
          </section>
        ))}
      </div>
    </section>
  );
}
