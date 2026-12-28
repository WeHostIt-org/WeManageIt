import { useState } from "react";
import { BookOpen, Check, Copy } from "lucide-react";
import {
  explanationLink,
  shortError,
  type Explanation,
} from "../lib/errorSummary";
import { parseBlock } from "../modules/agents/agentOptions";
import { AgentOptionHint } from "./AgentOptionBlock";
import "./error-summary.css";

// ErrorSummary shows an error in one line, with what to do about it and a
// link to the guide when Core knows it (explained), and the original text
// folded below, to read whole and copy. A short unknown error is shown as
// it is. A refusal because an agent option is off keeps its own block.
export function ErrorSummary({
  text,
  explained,
  server,
  serverName,
}: {
  text: string | null | undefined;
  explained?: Explanation | null;
  server?: string;
  serverName?: string;
}) {
  if (!text?.trim()) return null;
  if (parseBlock(text))
    return (
      <AgentOptionHint text={text} server={server} serverName={serverName} />
    );
  const short = shortError(text);
  return (
    <div className="error-summary">
      <p className="error-summary-line">{explained?.summary ?? short.text}</p>
      {explained && <p>{explained.fix}</p>}
      {explained && (
        <a href={explanationLink(explained)}>
          <BookOpen size={14} aria-hidden="true" />
          How to Fix This
        </a>
      )}
      {(explained || !short.whole) && <FullError text={text} />}
    </div>
  );
}

function FullError({ text }: { text: string }) {
  const [state, setState] = useState<"" | "copied" | "failed">("");
  const Icon = state === "copied" ? Check : Copy;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      // No clipboard here (a page without HTTPS): the text can be selected.
      setState("failed");
    }
  };
  return (
    <details>
      <summary>Full Error</summary>
      <pre tabIndex={0} aria-label="Full error text">
        {text}
      </pre>
      <button type="button" onClick={() => void copy()}>
        <Icon size={14} aria-hidden="true" />
        {state === "copied" ? "Copied" : "Copy"}
      </button>
      <span role="status">
        {state === "failed" && "Could not copy. Select the text instead."}
      </span>
    </details>
  );
}
