// Error Help and log explanations (docs/AI-ASSISTANT.md, Error Help and
// logs). The button shows only where the AI policy, the permission rules
// and the person's own settings allow it. Pressing it sends nothing: it
// shows what would be shared, after masking, and the person chooses the
// parts and sends them to the assistant, which answers in a new
// conversation on the AI Assistant page.
import { useEffect, useState } from "react";
import { Bot } from "lucide-react";
import { api, message } from "../../../lib/api";
import { pageHash } from "../../../lib/workspaces";
import { useSectionView, visible } from "../../../lib/sections";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import {
  newConversation,
  send,
  snapshot,
  type AssistantState,
  type HelpPreview,
  type Here,
} from "./store";
import "./assistant.css";

type Item = { kind: string; id: string; name: string };

/** helpGate is what decides the button: the person's assistant state and
 * the rules where the button would show. Both are cached briefly, as one
 * page may show several buttons. */
let stateCache: { at: number; value: Promise<AssistantState | null> } | null =
  null;
const hereCache = new Map<
  string,
  { at: number; value: Promise<Here | null> }
>();
const fresh = (at: number) => Date.now() - at < 30_000;
function assistantState() {
  if (!stateCache || !fresh(stateCache.at))
    stateCache = {
      at: Date.now(),
      value: api<AssistantState>("/ai/assistant").catch(() => null),
    };
  return stateCache.value;
}
function hereFor(node: string, item?: Item) {
  const q = new URLSearchParams({ node });
  if (item) {
    q.set("itemKind", item.kind);
    q.set("itemId", item.id);
  }
  const key = q.toString();
  const hit = hereCache.get(key);
  if (hit && fresh(hit.at)) return hit.value;
  const value = api<Here>(`/ai/assistant/here?${key}`).catch(() => null);
  hereCache.set(key, { at: Date.now(), value });
  return value;
}

/** useAIHelp says whether AI may help here: error for Error Help, logs for
 * reading logs. */
export function useAIHelp(
  capability: "error_help" | "logs",
  node: string,
  item?: Item,
) {
  const [ok, setOk] = useState(false);
  const sections = useSectionView();
  const itemKey = item ? `${item.kind}/${item.id}` : "";
  useEffect(() => {
    let live = true;
    void Promise.all([assistantState(), hereFor(node, item)]).then(
      ([state, here]) => {
        if (!live) return;
        setOk(
          !!state &&
            state.canUse &&
            !state.killSwitch &&
            !(capability === "error_help" && state.prefs.errorHelpOff) &&
            !!here?.available &&
            !!here.can[capability],
        );
      },
    );
    return () => {
      live = false;
    };
    // item is keyed by itemKey.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [capability, node, itemKey]);
  return ok && visible(sections, "ai/ai-assistant");
}

/** AICanReadLogs is the visible note that AI may read a container's logs. */
export function AICanReadLogs({ item }: { item: Item }) {
  const can = useAIHelp("logs", "infrastructure/containers", item);
  if (!can) return null;
  return <span className="ai-logs-note">AI can read logs</span>;
}

export function AIHelpButton({
  kind,
  node,
  title,
  item,
  error,
  details,
  logs,
  label,
}: {
  /** error: help with an error or failed run; logs: explain logs. */
  kind: "error" | "logs";
  /** The page's key in the permission tree. */
  node: string;
  title: string;
  item?: Item;
  error?: string;
  details?: Record<string, string>;
  logs?: {
    server: string;
    container: string;
    minutes?: number;
    until?: string;
  };
  label?: string;
}) {
  const can = useAIHelp(kind === "error" ? "error_help" : "logs", node, item);
  const [open, setOpen] = useState(false);
  if (!can) return null;
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        <Bot size={15} aria-hidden="true" />
        {label ?? (kind === "error" ? "Help With AI" : "Explain With AI")}
      </button>
      {open && (
        <HelpDialog
          input={{ kind, node, title, item, error, details, logs }}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}

function HelpDialog({
  input,
  onClose,
}: {
  input: Record<string, unknown>;
  onClose: () => void;
}) {
  const [preview, setPreview] = useState<HelpPreview | null>(null);
  const [kept, setKept] = useState<string[]>([]);
  const [question, setQuestion] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    api<HelpPreview>("/ai/help/preview", "POST", input)
      .then((p) => {
        if (!live) return;
        setPreview(p);
        setKept(p.parts.map((x) => x.id));
        setQuestion(p.question);
      })
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
    // The input is fixed for the dialog's life.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function go() {
    if (!preview || !kept.length || !question.trim()) return;
    if (snapshot().running) {
      setError("Wait for the reply being written to end, then try again.");
      return;
    }
    setBusy(true);
    await newConversation();
    void send(question.trim(), preview.provider, preview.model, undefined, {
      shareId: preview.shareId,
      parts: kept,
    });
    window.location.hash = pageHash("AI assistant");
    onClose();
  }

  return (
    <Modal title="What Will Be Shared" onClose={onClose} wide>
      <div className="ai-help">
        <ErrorBox error={error} />
        {!preview && !error && <p className="muted">Preparing the preview…</p>}
        {preview && (
          <>
            <p>
              Nothing has been sent yet. This is what the assistant would read
              {preview.redacted ? ", after masking," : ""} with{" "}
              <strong>{preview.provider}</strong> ({preview.locality}). Leave
              out anything you do not want to share. It goes with this one
              message and is not kept in the conversation.
            </p>
            <fieldset className="ai-help-parts">
              <legend className="sr-only">Parts To Share</legend>
              {preview.parts.map((part) => (
                <div key={part.id} className="ai-help-part">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={kept.includes(part.id)}
                      onChange={(e) =>
                        setKept(
                          e.target.checked
                            ? [...kept, part.id]
                            : kept.filter((k) => k !== part.id),
                        )
                      }
                    />
                    {part.title}
                  </label>
                  <pre className="log-output" tabIndex={0}>
                    {part.text}
                  </pre>
                  {(part.masked > 0 || part.cut) && (
                    <p className="help-text small">
                      {part.masked > 0 &&
                        `${part.masked} ${part.masked === 1 ? "value" : "values"} masked. `}
                      {part.cut && "Cut to the size the assistant reads."}
                    </p>
                  )}
                </div>
              ))}
            </fieldset>
            <Field label="Your Question">
              <textarea
                rows={2}
                maxLength={8000}
                value={question}
                onChange={(e) => setQuestion(e.target.value)}
              />
            </Field>
            <p className="help-text small">
              The reply is AI generated. Check it against the evidence it names;
              any change it suggests still needs your approval.
            </p>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          {preview && (
            <button
              type="button"
              className="primary"
              disabled={busy || !kept.length || !question.trim()}
              onClick={() => void go()}
            >
              Send To Assistant
            </button>
          )}
        </div>
      </div>
    </Modal>
  );
}
