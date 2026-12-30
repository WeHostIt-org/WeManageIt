import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  Check,
  FileText,
  LoaderCircle,
  Paperclip,
  Send,
  Square,
  X,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Enlargeable } from "../../components/DiagramViewer";
import { Markdown } from "../ai/assistant/markdown";
import {
  MAX_FILES,
  took,
  uploadOf,
  type ChatMessage,
  type Detail,
  type Draft,
  type Upload,
} from "./api";

// Attached shows the files of a message: pictures as pictures.
function Attached({ session, m }: { session: string; m: ChatMessage }) {
  if (!m.attachments?.length) return null;
  return (
    <ul className="ais-files" aria-label="Attached files">
      {m.attachments.map((a) => {
        const url = `/api/ai-sessions/${session}/attachments/${a.id}`;
        return (
          <li key={a.id}>
            {a.mediaType.startsWith("image/") ? (
              <Enlargeable src={url} alt={a.name} className="ais-picture" />
            ) : (
              <FileText size={15} aria-hidden="true" />
            )}
            <span>{a.name}</span>
          </li>
        );
      })}
    </ul>
  );
}

// Chat is a session's conversation: what the person asked, what the model
// said and the steps it took.
export function Chat({
  session: s,
  onAnswer,
  children,
}: {
  session: Detail;
  // onAnswer sends one of the choices the model offers.
  onAnswer: (text: string) => void;
  children?: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null),
    end = useRef(true);
  // New lines come into view unless the person scrolled up to read.
  useLayoutEffect(() => {
    if (end.current && box.current)
      box.current.scrollTop = box.current.scrollHeight;
  }, [s.messages.length, s.typing, s.doing, s.state]);
  useEffect(() => {
    end.current = true;
  }, [s.id]);
  // Consecutive steps read as one list.
  const groups: ChatMessage[][] = [];
  for (const m of s.messages) {
    const last = groups[groups.length - 1];
    if (m.role === "step" && last?.[0].role === "step") last.push(m);
    else groups.push([m]);
  }
  const last = s.messages[s.messages.length - 1];
  return (
    <div
      className="ais-chat"
      ref={box}
      role="log"
      aria-label="Conversation"
      tabIndex={0}
      onScroll={(e) => {
        const b = e.currentTarget;
        end.current = b.scrollHeight - b.scrollTop - b.clientHeight < 60;
      }}
    >
      {s.messages.length === 0 && !s.typing && (
        <p className="muted">
          Say what to make or change. The draft and its preview follow as the
          model works.
        </p>
      )}
      {groups.map((g) =>
        g[0].role === "step" ? (
          <ul key={g[0].id} className="ais-steps" aria-label="Steps">
            {g.map((m) => (
              <li key={m.id} className={m.failed ? "failed" : undefined}>
                {m.failed ? (
                  <X size={15} aria-label="Failed" />
                ) : (
                  <Check size={15} aria-label="Done" />
                )}
                <span>{m.text}</span>
                <span className="ais-ms">{took(m.ms)}</span>
              </li>
            ))}
          </ul>
        ) : g[0].role === "user" ? (
          <div key={g[0].id} className="ais-me">
            <p>{g[0].text}</p>
            <Attached session={s.id} m={g[0]} />
          </div>
        ) : (
          <div key={g[0].id} className="ais-ai">
            <Markdown text={g[0].text} />
            {!!g[0].sources?.length && (
              <ul className="ais-sources" aria-label="Sources">
                {g[0].sources.map((c) => (
                  <li key={c.url}>
                    <a
                      href={/^https?:/i.test(c.url) ? c.url : undefined}
                      target="_blank"
                      rel="noopener noreferrer nofollow"
                    >
                      {c.title || c.url}
                    </a>
                  </li>
                ))}
              </ul>
            )}
            {s.state === "asks" && g[0] === last && !!g[0].options?.length && (
              <div className="ais-options">
                {g[0].options.map((o) => (
                  <button key={o} type="button" onClick={() => onAnswer(o)}>
                    {o}
                  </button>
                ))}
              </div>
            )}
          </div>
        ),
      )}
      {s.typing && (
        <div className="ais-ai">
          <Markdown text={s.typing} />
        </div>
      )}
      {s.state === "working" && (
        <p className="ais-doing" role="status">
          <LoaderCircle size={15} className="spin" aria-hidden="true" />
          {s.doing || "Thinking…"}
        </p>
      )}
      {s.state === "failed" && s.error && (
        <p className="ais-failed" role="alert">
          {s.error}
        </p>
      )}
      {children}
    </div>
  );
}

/** useAttach keeps the files of a message being written. */
export function useAttach() {
  const [files, setFiles] = useState<Upload[]>([]),
    [error, setError] = useState("");
  const add = async (list: Iterable<File>) => {
    setError("");
    try {
      const more = await Promise.all([...list].map(uploadOf));
      setFiles((f) => {
        if (f.length + more.length > MAX_FILES)
          setError(`Attach at most ${MAX_FILES} files`);
        return [...f, ...more].slice(0, MAX_FILES);
      });
    } catch (e) {
      setError(message(e));
    }
  };
  return { files, setFiles, add, error, setError };
}

// AttachButton picks files, and lists the ones picked.
export function AttachButton({
  attach,
  children,
}: {
  attach: ReturnType<typeof useAttach>;
  children?: ReactNode;
}) {
  const pick = useRef<HTMLInputElement>(null);
  return (
    <>
      {attach.files.length > 0 && (
        <ul className="ais-files" aria-label="Files to send">
          {attach.files.map((f, i) => (
            <li key={i}>
              <FileText size={15} aria-hidden="true" />
              <span>{f.name}</span>
              <button
                type="button"
                className="icon-button"
                aria-label={"Remove " + f.name}
                onClick={() =>
                  attach.setFiles(attach.files.filter((_, j) => j !== i))
                }
              >
                <X size={15} />
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="ais-bar">
        <button
          type="button"
          className="icon-button"
          aria-label="Attach Files"
          title="Attach pictures or text files"
          onClick={() => pick.current?.click()}
        >
          <Paperclip size={18} />
        </button>
        <input
          ref={pick}
          type="file"
          multiple
          hidden
          aria-label="Files to attach"
          onChange={(e) => {
            void attach.add(e.target.files ?? []);
            e.target.value = "";
          }}
        />
        {children}
      </div>
    </>
  );
}

// Composer writes the next message. draft is the editor's content, sent
// along so the model works on what the person sees.
export function Composer({
  session: s,
  onSent,
  draft,
  start,
  model = "",
}: {
  session: Detail | null;
  onSent: (d: Detail) => void;
  draft?: () => Draft;
  // start begins a session with the first message, where none is open.
  start?: (text: string, attachments: Upload[]) => Promise<void>;
  // model is what a session started here uses.
  model?: string;
}) {
  const [text, setText] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const attach = useAttach();
  const working = s?.state === "working";
  async function send() {
    const ask = text.trim();
    if (!ask || busy || working) return;
    setBusy(true);
    setError("");
    try {
      if (s)
        onSent(
          await api<Detail>(`/ai-sessions/${s.id}/messages`, "POST", {
            text: ask,
            attachments: attach.files,
            ...(draft ? { draft: draft() } : {}),
          }),
        );
      else await start?.(ask, attach.files);
      setText("");
      attach.setFiles([]);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function stop() {
    if (!s) return;
    try {
      onSent(await api<Detail>(`/ai-sessions/${s.id}/stop`, "POST"));
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="ais-send">
      <ErrorBox error={error || attach.error} stay />
      <form
        className="ais-compose"
        onSubmit={(e) => {
          e.preventDefault();
          void send();
        }}
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          void attach.add(e.dataTransfer.files);
        }}
      >
        <textarea
          aria-label="Ask for a change"
          placeholder="Ask for a change"
          rows={2}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (
              e.key === "Enter" &&
              !e.shiftKey &&
              !e.nativeEvent.isComposing
            ) {
              e.preventDefault();
              void send();
            }
          }}
          onPaste={(e) => {
            if (e.clipboardData.files.length) {
              e.preventDefault();
              void attach.add(e.clipboardData.files);
            }
          }}
        />
        <AttachButton attach={attach}>
          <span className="ais-model">{s?.model ?? model}</span>
          {working ? (
            <button type="button" onClick={() => void stop()}>
              <Square size={15} aria-hidden="true" /> Stop
            </button>
          ) : (
            <button className="primary" disabled={busy || !text.trim()}>
              <Send size={16} aria-hidden="true" /> Send
            </button>
          )}
        </AttachButton>
      </form>
    </div>
  );
}
