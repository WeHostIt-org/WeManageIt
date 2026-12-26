import {
  createContext,
  lazy,
  Suspense,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import {
  blockText,
  parseBlock,
  type Block,
} from "../modules/agents/agentOptions";
import { revealError } from "../lib/revealError";

const AgentOptionsDialog = lazy(
  () => import("../modules/agents/AgentOptionsDialog"),
);

// AgentServer is the server a view is about, so a refusal shown in it
// opens Change Agent Options for that server. Views about one server
// provide it; elsewhere the dialog asks which server.
export type AgentServer = { id?: string; name?: string };
export const AgentServerContext = createContext<AgentServer | null>(null);

export function AgentServerProvider({
  id,
  name,
  children,
}: AgentServer & { children: ReactNode }) {
  return (
    <AgentServerContext.Provider value={{ id, name }}>
      {children}
    </AgentServerContext.Provider>
  );
}

// AgentOptionBlock explains a refusal because an agent option is off on
// the server, and offers Change Agent Options with that option ticked.
// Every refusal of this kind goes through parseBlock, so a view only
// passes the message (ErrorBox does it for every error it shows).
export function AgentOptionBlock({
  block,
  server,
  compact = false,
}: {
  block: Block;
  server?: AgentServer;
  // compact suits a table cell or a list row.
  compact?: boolean;
}) {
  const context = useContext(AgentServerContext);
  const target = server?.id || server?.name ? server : context;
  const [open, setOpen] = useState(false);
  const text = blockText(block, target?.name);
  const Box = compact ? "span" : "div";
  const box = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    if (!compact) revealError(box.current);
  }, [text, compact]);
  return (
    <>
      <Box
        ref={box as RefObject<HTMLDivElement & HTMLSpanElement>}
        className={compact ? "agent-block compact" : "agent-block error"}
        role={compact ? undefined : "alert"}
      >
        <span>{text}</span>
        <button
          type="button"
          className={compact ? "link-button" : undefined}
          onClick={() => setOpen(true)}
        >
          Change Agent Options
        </button>
      </Box>
      {open && (
        <Suspense fallback={null}>
          <AgentOptionsDialog
            server={target?.id}
            serverName={target?.name}
            need={block.options}
            onClose={() => setOpen(false)}
          />
        </Suspense>
      )}
    </>
  );
}

// AgentOptionHint shows text, or the block when the text is a refusal
// because an agent option is off.
export function AgentOptionHint({
  text,
  server,
  serverName,
  className,
}: {
  text: string | null | undefined;
  server?: string;
  serverName?: string;
  className?: string;
}) {
  if (!text) return null;
  const block = parseBlock(text);
  if (!block) return <small className={className}>{text}</small>;
  return (
    <small className={className}>
      <AgentOptionBlock
        block={block}
        server={
          server || serverName ? { id: server, name: serverName } : undefined
        }
        compact
      />
    </small>
  );
}
