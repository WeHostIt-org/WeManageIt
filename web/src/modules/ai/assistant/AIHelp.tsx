// Error Help and log explanations (docs/AI-ASSISTANT.md, Error Help and
// logs). The button shows only where the AI policy, the permission rules
// and the person's own settings allow it. Pressing it sends nothing: it
// shows what would be shared, after masking, and the person chooses the
// parts and sends them to the assistant, which answers in a new
// conversation on the AI Assistant page.
import { useEffect, useState, useSyncExternalStore } from "react";
import { Bot } from "lucide-react";
import { api, message } from "../../../lib/api";
import { pageHash } from "../../../lib/workspaces";
import { useSectionView, visible } from "../../../lib/sections";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import {
  newConversation,
  pageExtra,
  send,
  subscribePageExtra,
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
    /** container (default), observe (a LogQL query) or service (Core's). */
    kind?: "container" | "observe" | "service";
    server: string;
    container?: string;
    datasource?: string;
    query?: string;
    source?: string;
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
          path="/ai/help/preview"
          input={{ kind, node, title, item, error, details, logs }}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}

function HelpDialog({
  path,
  input,
  onClose,
}: {
  path: string;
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
    api<HelpPreview>(path, "POST", input)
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
              <strong>{preview.providerTitle || preview.provider}</strong> (
              {preview.locality}). Leave out anything you do not want to share.
              It goes with this one message and is not kept in the conversation.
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
            {!!preview.skipped?.length && (
              <p className="help-text small">
                Left out, as you cannot open them: {preview.skipped.join(", ")}.
              </p>
            )}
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

/** The helpers' list, cached briefly. */
export type Helper = {
  key: string;
  title: string;
  category: string;
  description: string;
  node?: string;
  itemKind?: string;
  needsQuery: boolean;
  needsText: boolean;
  on: boolean;
};
let helpersCache: { at: number; value: Promise<Helper[]> } | null = null;
export function helpersList() {
  if (!helpersCache || !fresh(helpersCache.at))
    helpersCache = {
      at: Date.now(),
      value: api<Helper[]>("/ai/helpers").catch(() => []),
    };
  return helpersCache.value;
}

/** useAIHelper is the helper when it may be offered here: on in the
 * policy, and the rules allow explain at the page and item. */
export function useAIHelper(key: string, node: string, item?: Item) {
  const [helper, setHelper] = useState<Helper | null>(null);
  const sections = useSectionView();
  const itemKey = item ? `${item.kind}/${item.id}` : "";
  useEffect(() => {
    let live = true;
    void Promise.all([
      assistantState(),
      hereFor(node, item),
      helpersList(),
    ]).then(([state, here, list]) => {
      if (!live) return;
      const h = list.find((x) => x.key === key && x.on);
      setHelper(
        state &&
          state.canUse &&
          !state.killSwitch &&
          here?.available &&
          here.can.explain &&
          h
          ? h
          : null,
      );
    });
    return () => {
      live = false;
    };
    // item is keyed by itemKey.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, node, itemKey]);
  return visible(sections, "ai/ai-assistant") ? helper : null;
}

/** AIHelperButton offers one helper. Pressing it sends nothing: a helper
 * that needs the person's words asks first, then the preview shows what
 * would be shared. */
export function AIHelperButton({
  helper: key,
  node,
  item,
  text,
  query,
  label,
}: {
  helper: string;
  /** The page's key in the permission tree. */
  node: string;
  item?: Item;
  /** What the page shows, for helpers that read it (shared as data). */
  text?: string;
  /** The person's words, when the page already has them. */
  query?: string;
  label?: string;
}) {
  const helper = useAIHelper(key, node, item);
  const [open, setOpen] = useState(false);
  const [asked, setAsked] = useState(query ?? "");
  const [ready, setReady] = useState(false);
  if (!helper) return null;
  const close = () => {
    setOpen(false);
    setReady(false);
  };
  return (
    <>
      <button
        type="button"
        onClick={() => {
          if (query) setAsked(query);
          setOpen(true);
        }}
      >
        <Bot size={15} aria-hidden="true" />
        {label ?? helper.title}
      </button>
      {open && helper.needsQuery && !ready && (
        <Modal title={helper.title} onClose={close}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (asked.trim()) setReady(true);
            }}
          >
            <p className="help-text">{helper.description}</p>
            <Field label="What Do You Want To Know">
              <textarea
                rows={3}
                maxLength={500}
                value={asked}
                onChange={(e) => setAsked(e.target.value)}
                autoFocus
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={close}>
                Cancel
              </button>
              <button
                type="submit"
                className="primary"
                disabled={!asked.trim()}
              >
                Preview What Will Be Shared
              </button>
            </div>
          </form>
        </Modal>
      )}
      {open && (!helper.needsQuery || ready) && (
        <HelpDialog
          path="/ai/helpers/preview"
          input={{
            helper: key,
            node,
            item,
            text: helper.needsText ? (text ?? "") : undefined,
            query: helper.needsQuery ? asked.trim() : undefined,
          }}
          onClose={close}
        />
      )}
    </>
  );
}

/** helpersHere picks the helpers to offer on a page: those turned on for
 * its node whose item, if they need one, is the one the page has open,
 * and Explain This Page everywhere. The server decides each again. */
export function helpersHere(
  list: Helper[],
  node: string,
  item?: { kind: string },
): Helper[] {
  return list.filter((h) => {
    if (!h.on) return false;
    if (h.key === "explain_page") return true;
    if (h.node !== node) return false;
    if (h.itemKind && h.itemKind !== item?.kind && !h.needsQuery) return false;
    return true;
  });
}

/** PageHelpers offers the helpers that belong to the page the person is
 * on, in the assistant's panel: each shown only where it is on and the
 * rules allow it. A helper that reads what the page shows gets the page's
 * visible text, shared only after the preview. */
export function PageHelpers({ node }: { node: string }) {
  const [list, setList] = useState<Helper[]>([]);
  const extra = useSyncExternalStore(subscribePageExtra, () => pageExtra(node));
  useEffect(() => {
    let live = true;
    void helpersList().then((l) => live && setList(l));
    return () => {
      live = false;
    };
  }, []);
  const item = extra?.item;
  const here = helpersHere(list, node, item);
  if (!here.length) return null;
  const pageText = () =>
    (document.querySelector("main")?.textContent ?? "")
      .replace(/\s+/g, " ")
      .trim()
      .slice(0, 8000);
  return (
    <div className="ai-helpers" aria-label="AI Helpers For This Page">
      {here.map((h) => (
        <AIHelperButton
          key={h.key}
          helper={h.key}
          node={node}
          item={h.itemKind && item?.kind === h.itemKind ? item : undefined}
          text={h.needsText ? pageText() : undefined}
        />
      ))}
    </div>
  );
}
