import { MessagesSquare, RotateCcw, X } from "lucide-react";
import { ChatView } from "../../routes/ChatView";
import type { GraphNode } from "./graph";
import { HelpTip } from "../../../components/HelpTip";

export const CHAT_TYPE = "trigger.chat";

// TestChatPanel is the Builder's Test Chat: messages go to the saved
// Flow's Chat node as the signed-in person (POST .../test-chat), each one
// a run that the Executions drawer and the canvas follow. A Flow with
// unsaved changes is saved before a message is sent.
export function TestChatPanel({
  flowId,
  flowName,
  node,
  dirty,
  onSaveFirst,
  onRun,
  onClose,
}: {
  flowId?: string;
  flowName?: string;
  node: GraphNode;
  dirty: boolean;
  onSaveFirst?: () => Promise<string | undefined>;
  onRun?: (jobId: string) => void;
  onClose: () => void;
}) {
  const p = node.parameters ?? {};
  const welcome = typeof p.welcome === "string" ? p.welcome : undefined;
  const placeholder =
    typeof p.placeholder === "string" ? p.placeholder : "Type a message";
  const needsSave = dirty || !flowId;
  let saved = flowId;
  const endpoint = () =>
    `/api/flows/${encodeURIComponent(saved ?? "")}/nodes/${encodeURIComponent(node.id)}/test-chat`;
  return (
    <aside className="bn-panel tc-panel" aria-label="Test Chat">
      <ChatView
        key={(flowId ?? "new") + node.id}
        endpoint={endpoint()}
        headers={{ "Content-Type": "application/json", "X-WMI-Request": "1" }}
        storeKey={`wmi-test-chat:${flowId ?? "new"}/${node.id}`}
        welcome={welcome}
        placeholder={placeholder}
        sendLabel={needsSave ? "Save and Send" : "Send"}
        beforeSend={async () => {
          if (!needsSave) return true;
          saved = await onSaveFirst?.();
          return !!saved && saved === flowId;
        }}
        onRun={onRun}
        head={({ clear, busy, empty }) => (
          <>
            <header className="bn-panel-head">
              <MessagesSquare size={18} aria-hidden />
              <span>
                <strong>Test Chat</strong>
                <small>
                  {flowName ? flowName + " · " : ""}runs the saved version
                </small>
              </span>
              <button
                type="button"
                className="ghost"
                disabled={busy || empty}
                title="Start a new session: the agent's memory starts empty"
                onClick={clear}
              >
                <RotateCcw size={15} /> New Session
              </button>
              <button
                type="button"
                className="icon-button"
                aria-label="Close Test Chat"
                onClick={onClose}
              >
                <X size={18} />
              </button>
            </header>
            {needsSave ? (
              <p className="tc-note warn small">
                {flowId
                  ? "The editor has unsaved changes; sending saves them first."
                  : "Save the Flow to chat with it."}
              </p>
            ) : (
              <HelpTip doc="flows.builder" className="tc-note muted small">
                Chat with the Flow to test its Chat trigger. Each message is a
                run, shown in Executions.
              </HelpTip>
            )}
          </>
        )}
      />
    </aside>
  );
}
