// The floating assistant button and its panel (docs/AI-ASSISTANT.md): off
// until an administrator turns it on, then on every page for people who can
// use the assistant, unless they hide it (everywhere or on one page). The
// panel is not modal: the page stays usable beside it. Alt+Shift+A opens
// and closes it; Escape closes it and returns focus to the button.
import { useCallback, useEffect, useRef, useState } from "react";
import { Bot, X } from "lucide-react";
import { api } from "../../../lib/api";
import { useLive as useLiveUpdates } from "../../../lib/live";
import { pageHash } from "../../../lib/workspaces";
import { useSectionView, visible } from "../../../lib/sections";
import { Chat, useLive } from "./Chat";
import { PageHelpers } from "./AIHelp";
import { hiddenHere, type AssistantState, type Here } from "./store";
import "./assistant.css";

/** isShortcut is Alt+Shift+A, the assistant's open and close keys. */
export const isShortcut = (e: {
  altKey: boolean;
  shiftKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  code?: string;
  key: string;
}) =>
  e.altKey &&
  e.shiftKey &&
  !e.ctrlKey &&
  !e.metaKey &&
  (e.code === "KeyA" || e.key.toLowerCase() === "a");

export function AssistantButton({
  node,
  title,
  onAssistantPage,
}: {
  /** The page's key in the permission tree, such as observe/alerts. */
  node: string;
  title: string;
  onAssistantPage: boolean;
}) {
  const [state, setState] = useState<AssistantState | null>(null);
  const [here, setHere] = useState<Here | null>(null);
  const [open, setOpen] = useState(false);
  const [share, setShare] = useState<boolean | null>(null);
  const button = useRef<HTMLButtonElement>(null);
  const composer = useRef<HTMLTextAreaElement>(null);
  const live = useLive();
  // Hiding the AI Assistant page (or its workspace) in Sections hides the
  // button too.
  const sections = useSectionView();
  const load = useCallback(
    () =>
      api<AssistantState>("/ai/assistant")
        .then(setState)
        .catch(() => setState(null)),
    [],
  );
  useEffect(() => void load(), [load]);
  useLiveUpdates(["api:/ai"], load);
  useEffect(() => {
    if (!state?.buttonEnabled || !node) return;
    api<Here>(`/ai/assistant/here?node=${encodeURIComponent(node)}`)
      .then(setHere)
      .catch(() => setHere(null));
  }, [state?.buttonEnabled, node]);

  const shown =
    !!state &&
    state.buttonEnabled &&
    state.canUse &&
    !state.killSwitch &&
    state.prefs.showButton &&
    !hiddenHere(state.prefs, node) &&
    !onAssistantPage &&
    visible(sections, "ai/ai-assistant") &&
    here?.available !== false;

  const close = useCallback(() => {
    setOpen(false);
    window.requestAnimationFrame(() => button.current?.focus());
  }, []);
  useEffect(() => {
    if (!shown) return;
    const onKey = (e: KeyboardEvent) => {
      if (isShortcut(e)) {
        e.preventDefault();
        if (open) close();
        else setOpen(true);
      } else if (
        e.key === "Escape" &&
        open &&
        !e.defaultPrevented &&
        // Focus fell back to the page (a button inside the panel went
        // away, as Stop does when the reply ends): Escape still closes.
        (document.activeElement === document.body ||
          document.activeElement === null)
      ) {
        close();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [shown, open, close]);
  useEffect(() => {
    if (open) composer.current?.focus();
  }, [open]);
  // A reply goes on in the background when the panel closes, and the page
  // changes underneath it; nothing here stops it.
  if (!shown || !state) return null;
  const left = state.prefs.position === "bottom-left";
  const sharing = share ?? state.prefs.shareContext;

  async function hideHere() {
    if (!state) return;
    const prefs = {
      ...state.prefs,
      hiddenPages: [...state.prefs.hiddenPages, node],
    };
    await api("/ai/assistant/prefs", "PUT", prefs).catch(() => undefined);
    setOpen(false);
    void load();
  }

  return (
    <div className={`ai-fab-host ${left ? "left" : "right"}`}>
      {open && (
        <section
          className="ai-fab-panel"
          role="dialog"
          aria-modal="false"
          aria-labelledby="ai-fab-title"
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.stopPropagation();
              close();
            }
          }}
        >
          <header className="ai-fab-head">
            <h2 id="ai-fab-title">Assistant</h2>
            <a href={pageHash("AI assistant")} onClick={() => setOpen(false)}>
              Open Full Page
            </a>
            <button
              type="button"
              className="icon-button"
              aria-label="Close Assistant"
              onClick={close}
            >
              <X size={18} aria-hidden="true" />
            </button>
          </header>
          {here && (
            <p className="ai-fab-here help-text">
              {here.line}
              {here.reason && !here.available && `: ${here.reason}`}
            </p>
          )}
          <PageHelpers node={node} />
          <Chat
            state={state}
            compact
            composerRef={composer}
            context={{ node, title, share: sharing }}
            onShareChange={setShare}
          />
          <p className="ai-fab-foot">
            <button
              type="button"
              className="link-button"
              onClick={() => void hideHere()}
            >
              Hide on This Page
            </button>
          </p>
        </section>
      )}
      <button
        ref={button}
        type="button"
        className={`ai-fab${live.running ? " busy" : ""}`}
        aria-expanded={open}
        aria-keyshortcuts="Alt+Shift+A"
        aria-label={live.running ? "Assistant, Writing a Reply" : "Assistant"}
        title={here?.line ?? "Assistant"}
        onClick={() => (open ? close() : setOpen(true))}
      >
        <Bot size={22} aria-hidden="true" />
      </button>
    </div>
  );
}
