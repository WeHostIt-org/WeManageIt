// What one reply read and saved of Instructions and Memory
// (docs/AI-MEMORY.md), under the reply: undo a new memory where it was
// made, or see which ones were read.
import { useState } from "react";
import { api, message } from "../../../lib/api";
import { pageHash } from "../../../lib/workspaces";
import { readText, type Memory, type MemoryUse } from "./memory-model";
import "./memory.css";

export function ReplyMemory({
  uses,
  memories,
  onChanged,
}: {
  uses: MemoryUse[];
  memories: Memory[];
  onChanged: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState("");
  const of = (how: MemoryUse["how"]) =>
    uses
      .filter((u) => u.how === how)
      .map((u) => memories.find((m) => m.id === u.id))
      .filter((m): m is Memory => !!m);
  const saved = of("saved");
  const read = of("read");
  async function act(m: Memory, what: "forget" | "keep") {
    try {
      await api(`/ai/memory/items/${m.id}/${what}`, "POST");
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!saved.length && !read.length) return null;
  return (
    <div className="ai-reply-memory">
      {saved.map((m) => (
        <div key={m.id}>
          <span>
            <strong>
              {m.state === "forgotten"
                ? "Forgotten"
                : m.shared
                  ? m.state === "asking"
                    ? "Suggested for Everyone"
                    : "Shared with Everyone"
                  : m.state === "asking"
                    ? "Remember This?"
                    : "Remembered"}
            </strong>
            <small>{m.text}</small>
          </span>
          {m.state === "asking" && !m.shared && (
            <button type="button" onClick={() => void act(m, "keep")}>
              Keep
            </button>
          )}
          {m.state === "forgotten"
            ? !m.shared && (
                <button
                  type="button"
                  className="link-button"
                  onClick={() => void act(m, "keep")}
                >
                  Undo
                </button>
              )
            : (!m.shared || m.state === "asking") && (
                <button type="button" onClick={() => void act(m, "forget")}>
                  {m.shared
                    ? "Withdraw"
                    : m.state === "asking"
                      ? "Don't Keep"
                      : "Forget"}
                </button>
              )}
        </div>
      ))}
      {read.length > 0 && (
        <div>
          <span>{readText(read)}</span>
          <button
            type="button"
            className="link-button"
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            {open ? "Hide" : "Show"}
          </button>
        </div>
      )}
      {open && (
        <ul>
          {read.map((m) => (
            <li key={m.id}>
              {m.text}
              <small>
                {m.state === "forgotten"
                  ? "Forgotten"
                  : m.shared
                    ? "Shared Memory"
                    : "My Memory"}
              </small>
            </li>
          ))}
          <li>
            <a href={pageHash("AI memory")}>Open Instructions and Memory</a>
          </li>
        </ul>
      )}
      {error && <p className="error-text">{error}</p>}
    </div>
  );
}
