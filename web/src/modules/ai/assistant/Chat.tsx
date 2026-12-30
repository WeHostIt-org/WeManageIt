// The assistant's conversation: the messages, the reply being written, the
// requests waiting for approval, and the box to write in. The floating
// panel and the AI Assistant page both show this, on one shared
// conversation (store.ts).
import { SuggestInput } from "../../../components/Combobox";
import {
  useEffect,
  useId,
  useRef,
  useState,
  useSyncExternalStore,
  type FormEvent,
  type KeyboardEvent,
} from "react";
import { MessageSquareDashed } from "lucide-react";
import { ErrorBox } from "../../../components/ui";
import { Status } from "../../../components/workspace";
import { costText } from "../../../lib/cost";
import { pageHash } from "../../../lib/workspaces";
import { Markdown } from "./markdown";
import { ReplyMemory } from "../memory/ReplyMemory";
import type { Memory } from "../memory/memory-model";
import { useYolo, YoloControl, YoloEnded, yoloChanged } from "./Yolo";
import {
  closeConversation,
  newConversation,
  openConversation,
  send,
  snapshot,
  stateLabel,
  stateTone,
  stop,
  subscribe,
  type AIRequest,
  type AssistantState,
  type ChatMessage,
  pageExtra,
  type PageContext,
} from "./store";

export const useLive = () => useSyncExternalStore(subscribe, snapshot);

function RequestCard({ r }: { r: AIRequest }) {
  return (
    <li className="ai-chat-request">
      <div className="ai-chat-request-head">
        <strong>{r.title}</strong>
        <Status tone={stateTone(r.state)}>
          {stateLabel(r.state)}
          {r.unasked && ", Without Asking"}
        </Status>
      </div>
      {r.summary && <p className="help-text">{r.summary}</p>}
      {!r.unasked && (
        <p className="help-text">
          {r.kind === "act" ? "Runs" : "Records"} only when you approve it, as
          you. The assistant cannot approve it.
        </p>
      )}
      {r.why && <p className="muted small">{r.why}.</p>}
      {r.state === "waiting" && (
        <a href={pageHash("Approvals")} className="ai-chat-approve">
          Open Approvals
        </a>
      )}
      {r.error && <p className="error-text">{r.error}</p>}
    </li>
  );
}

function Message({
  m,
  requests,
  memories,
  onMemory,
}: {
  m: ChatMessage;
  requests: AIRequest[];
  memories: Memory[];
  onMemory: () => void;
}) {
  const mine = requests.filter((r) => m.requests?.includes(r.id));
  return (
    <li className={`ai-chat-msg ai-chat-${m.role}`}>
      <span className="sr-only">
        {m.role === "user" ? "You" : "Assistant"}:
      </span>
      {m.role === "user" ? (
        <p className="ai-chat-text">{m.text}</p>
      ) : (
        <Markdown text={m.text || (m.state === "done" ? "" : "No reply.")} />
      )}
      {m.tools && m.tools.length > 0 && (
        <ul className="ai-chat-tools" aria-label="Tools used">
          {m.tools.map((t, i) => (
            <li key={i}>
              {t.title || t.name}: {t.outcome}
              {t.note && t.outcome !== "done" && <> ({t.note})</>}
            </li>
          ))}
        </ul>
      )}
      {mine.length > 0 && (
        <ul className="ai-chat-requests">
          {mine.map((r) => (
            <RequestCard key={r.id} r={r} />
          ))}
        </ul>
      )}
      {!!m.memories?.length && (
        <ReplyMemory
          uses={m.memories}
          memories={memories}
          onChanged={onMemory}
        />
      )}
      {m.role === "assistant" && (
        <p className="ai-chat-meta">
          {[
            m.model,
            m.locality === "cloud"
              ? "Cloud"
              : m.locality === "local"
                ? "Local"
                : "",
            m.masked ? `${m.masked} values masked` : "",
            m.tokens ? `${m.tokens.toLocaleString()} tokens` : "",
            costText(m.costUsd),
            m.state && m.state !== "done" ? stateLabel(m.state) : "",
          ]
            .filter(Boolean)
            .join(" · ")}
          {m.error && <span className="ai-chat-error"> {m.error}</span>}
        </p>
      )}
      {m.role === "assistant" && m.helper && (
        <div className="ai-chat-sources">
          <span className="ai-generated">AI Generated</span>
          {!!m.sources?.length && (
            <details>
              <summary>Sources ({m.sources.length})</summary>
              <ul>
                {m.sources.map((s) => (
                  <li key={s.ref}>
                    {s.title} <code>{s.ref}</code>
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      )}
      {m.role === "user" && m.page && (
        <p className="ai-chat-meta">Shared: {m.page}</p>
      )}
      {m.role === "user" && m.shared && (
        <p className="ai-chat-meta">
          Sent with what you chose to share for help (not kept here)
        </p>
      )}
    </li>
  );
}

export function Chat({
  state,
  context,
  compact = false,
  onShareChange,
  composerRef,
}: {
  state: AssistantState;
  context?: PageContext;
  compact?: boolean;
  onShareChange?: (share: boolean) => void;
  composerRef?: React.RefObject<HTMLTextAreaElement | null>;
}) {
  const live = useLive();
  const [text, setText] = useState("");
  const usable = state.providers.filter((p) => p.usable);
  const [provider, setProvider] = useState(
    state.provider || usable[0]?.name || "",
  );
  const chosen = state.providers.find((p) => p.name === provider);
  const [model, setModel] = useState(state.model || chosen?.defaultModel || "");
  const list = useRef<HTMLOListElement>(null);
  const box = useRef<HTMLTextAreaElement>(null);
  const id = useId();
  const conv = live.conversation;
  const yolo = useYolo(conv?.id);
  // What it did and spent follows each reply.
  useEffect(() => {
    if (!live.running) yoloChanged();
  }, [live.running]);
  const blocked = state.providers.filter((p) => !p.usable && p.why);

  // A conversation opened on another page keeps the model it was using.
  const lastModel = conv?.messages
    .filter((m) => m.role === "assistant" && m.model)
    .at(-1)?.model;
  const inherited = useRef("");
  useEffect(() => {
    if (!conv || !lastModel || inherited.current === conv.id) return;
    inherited.current = conv.id;
    setModel((m) => m || lastModel);
  }, [conv, lastModel]);

  useEffect(() => {
    list.current?.lastElementChild?.scrollIntoView({ block: "nearest" });
  }, [conv?.messages.length, live.draft?.text]);

  function submit(e?: FormEvent) {
    e?.preventDefault();
    const t = text.trim();
    if (!t || live.running || !provider) return;
    setText("");
    // The page's item and filters go with its key and title (WMI-1913).
    const extra = context ? pageExtra(context.node) : undefined;
    void send(t, provider, model, context && { ...context, ...extra });
  }
  function keys(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      submit();
    }
  }

  if (!state.canUse)
    return (
      <p className="notice" role="note">
        {state.why}
      </p>
    );
  if (state.killSwitch)
    return (
      <p className="notice" role="note">
        The AI kill switch is on: the assistant is stopped until an
        administrator turns it off.
      </p>
    );

  return (
    <div className={compact ? "ai-chat compact" : "ai-chat"}>
      <div className="ai-chat-bar">
        <button
          type="button"
          onClick={() => void newConversation()}
          disabled={live.running}
        >
          New Conversation
        </button>
        {conv && !conv.temporary && !compact && (
          <button
            type="button"
            onClick={closeConversation}
            disabled={live.running}
          >
            Close
          </button>
        )}
        {state.temporary &&
          !compact &&
          (conv?.temporary ? (
            <button
              type="button"
              onClick={closeConversation}
              disabled={live.running}
            >
              Leave Temporary Conversation
            </button>
          ) : (
            <button
              type="button"
              className="ai-chat-temp"
              onClick={() => void newConversation(true)}
              disabled={live.running}
            >
              <MessageSquareDashed size={16} aria-hidden="true" />
              Temporary Conversation
            </button>
          ))}
        <label className="ai-chat-pick">
          <span>Provider</span>
          <select
            value={provider}
            disabled={live.running}
            onChange={(e) => {
              setProvider(e.target.value);
              const p = state.providers.find((x) => x.name === e.target.value);
              setModel(p?.defaultModel ?? "");
            }}
          >
            {usable.length === 0 && <option value="">None Available</option>}
            {usable.map((p) => (
              <option key={p.name} value={p.name}>
                {p.title} ({p.locality === "local" ? "Local" : "Cloud"})
              </option>
            ))}
          </select>
        </label>
        <label className="ai-chat-pick">
          <span>Model</span>
          <SuggestInput
            suggestions={chosen?.models ?? []}
            value={model}
            disabled={live.running}
            onChange={(e) => setModel(e.target.value)}
          />
        </label>
        <YoloControl state={yolo} disabled={live.running} />
      </div>
      {usable.length === 0 && (
        <p className="notice" role="note">
          No provider is available to you. An administrator can add a local
          provider, or enable a cloud one for you, in AI Policy.
        </p>
      )}
      {blocked.length > 0 && !compact && (
        <details className="ai-chat-blocked">
          <summary>Why Some Providers Are Not Offered</summary>
          <ul>
            {blocked.map((p) => (
              <li key={p.name}>
                {p.title}: {p.why}
              </li>
            ))}
          </ul>
        </details>
      )}
      <ErrorBox error={live.error} />
      <ol className="ai-chat-log" ref={list} aria-label="Conversation">
        {conv?.temporary && conv.messages.length === 0 ? (
          <li className="ai-chat-temporary">
            <MessageSquareDashed size={32} aria-hidden="true" />
            <h3>Nothing Here Is Kept</h3>
            <p>
              This conversation doesn't use your memory or add to it, and it is
              deleted when you leave. Anything the assistant changes is still in
              the audit log.
            </p>
          </li>
        ) : !conv || conv.messages.length === 0 ? (
          <li className="ai-chat-empty help-text">
            Ask about what you see in WeManageIt. The assistant reads with your
            rights, and anything it proposes waits for your approval.
          </li>
        ) : (
          conv.messages.map((m) => (
            <Message
              key={m.id}
              m={m}
              requests={conv.requests}
              memories={conv.memories ?? []}
              onMemory={() => void openConversation(conv.id)}
            />
          ))
        )}
        {live.draft && (
          <li className="ai-chat-msg ai-chat-assistant" aria-busy="true">
            <span className="sr-only">Assistant, writing:</span>
            <Markdown text={live.draft.text || "Thinking…"} />
            {live.draft.tools.length > 0 && (
              <ul className="ai-chat-tools" aria-label="Tools used">
                {live.draft.tools.map((t, i) => (
                  <li key={i}>
                    {t.title || t.name}: {t.state}
                  </li>
                ))}
              </ul>
            )}
            {conv &&
              conv.requests
                .filter(
                  (r) => !conv.messages.some((m) => m.requests?.includes(r.id)),
                )
                .map((r) => (
                  <ul key={r.id} className="ai-chat-requests">
                    <RequestCard r={r} />
                  </ul>
                ))}
            <p className="ai-chat-meta">
              {[
                live.draft.model,
                live.draft.locality === "cloud"
                  ? "Cloud"
                  : live.draft.locality === "local"
                    ? "Local"
                    : "",
                live.draft.redacted ? "Redacted before sending" : "",
              ]
                .filter(Boolean)
                .join(" · ")}
              {live.draft.notice && <> {live.draft.notice}</>}
            </p>
          </li>
        )}
      </ol>
      {yolo?.last && !yolo.last.on && !live.running && (
        <YoloEnded y={yolo.last} />
      )}
      {/* Short announcements only: the reply itself is read from the log. */}
      <p className="sr-only" role="status" aria-live="polite">
        {live.announce}
      </p>
      <form className="ai-chat-form" onSubmit={submit}>
        <label htmlFor={`${id}-text`} className="sr-only">
          Message
        </label>
        <textarea
          id={`${id}-text`}
          ref={composerRef ?? box}
          rows={compact ? 2 : 3}
          maxLength={8000}
          value={text}
          placeholder={
            conv?.temporary
              ? "Ask something that is not kept"
              : "Ask the assistant"
          }
          onChange={(e) => setText(e.target.value)}
          onKeyDown={keys}
        />
        <div className="ai-chat-actions">
          {context && onShareChange && (
            <label className="ai-chat-share">
              <input
                type="checkbox"
                checked={context.share}
                onChange={(e) => onShareChange(e.target.checked)}
              />
              Share This Page
            </label>
          )}
          {live.running ? (
            <button
              type="button"
              className="danger"
              onClick={() => {
                // Stop goes away when the reply ends: keep focus in the
                // conversation, on the message box.
                (composerRef?.current ?? box.current)?.focus();
                void stop();
              }}
            >
              Stop
            </button>
          ) : (
            <button
              type="submit"
              className="primary"
              disabled={!text.trim() || !provider}
            >
              Send
            </button>
          )}
        </div>
        <p className="help-text ai-chat-hint">
          Enter sends, Shift+Enter adds a line. Replies can be wrong: check
          before you approve anything.
        </p>
      </form>
    </div>
  );
}
