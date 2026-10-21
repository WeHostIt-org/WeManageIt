// LogView shows a run's output with line numbers. It follows new output
// while the run is live and pauses when the reader scrolls up, offering
// Resume live; it can search, wrap, copy and download.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import {
  ArrowDown,
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  Search,
  WrapText,
} from "lucide-react";
import "./executions.css";

export function LogView({
  text,
  live,
  name,
  placeholder,
}: {
  text: string;
  live: boolean;
  /** The download's file name, without extension. */
  name: string;
  placeholder: string;
}) {
  const box = useRef<HTMLPreElement>(null);
  const [wrap, setWrap] = useState(true),
    [follow, setFollow] = useState(true),
    [find, setFind] = useState(""),
    [at, setAt] = useState(0),
    [copied, setCopied] = useState("");
  const lines = useMemo(
    () => (text ? text.replace(/\n$/, "").split("\n") : []),
    [text],
  );
  const needle = find.trim().toLowerCase();
  const hits = useMemo(() => {
    if (!needle) return [] as number[];
    const out: number[] = [];
    lines.forEach((l, i) => {
      if (l.toLowerCase().includes(needle)) out.push(i);
    });
    return out;
  }, [lines, needle]);
  // Following keeps the newest output in view.
  useEffect(() => {
    const el = box.current;
    if (el && follow && live && !needle) el.scrollTop = el.scrollHeight;
  }, [text, follow, live, needle]);
  useEffect(() => setAt(0), [needle]);
  // The current match scrolls into view.
  useEffect(() => {
    if (!hits.length) return;
    box.current
      ?.querySelector<HTMLElement>(`[data-line="${hits[at % hits.length]}"]`)
      ?.scrollIntoView({ block: "center" });
  }, [hits, at]);
  function scrolled() {
    const el = box.current;
    if (!el || !live) return;
    const bottom = el.scrollHeight - el.clientHeight - el.scrollTop < 24;
    if (follow !== bottom) setFollow(bottom);
  }
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied("Output copied");
    } catch {
      setCopied("Copying is not allowed here; select the text instead");
    }
    setTimeout(() => setCopied(""), 2500);
  }
  function download() {
    const url = URL.createObjectURL(
      new Blob([text], { type: "text/plain;charset=utf-8" }),
    );
    const a = document.createElement("a");
    a.href = url;
    a.download = name + ".log";
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  const step = (d: number) =>
    hits.length && setAt((n) => (n + d + hits.length) % hits.length);
  const current = hits.length ? hits[at % hits.length] : -1;
  return (
    <div className="ex-log">
      <div className="ex-log-tools" role="toolbar" aria-label="Output tools">
        <label className="ex-log-find">
          <Search size={16} aria-hidden="true" />
          <input
            type="search"
            aria-label="Find in output"
            placeholder="Find in output"
            value={find}
            onChange={(e) => setFind(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                step(e.shiftKey ? -1 : 1);
              }
            }}
          />
        </label>
        {needle && (
          <span className="ex-log-count" aria-live="polite">
            {hits.length
              ? `${(at % hits.length) + 1} of ${hits.length}`
              : "No matches"}
          </span>
        )}
        {hits.length > 1 && (
          <>
            <button
              type="button"
              className="icon-button"
              aria-label="Previous match"
              onClick={() => step(-1)}
            >
              <ChevronUp size={16} />
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Next match"
              onClick={() => step(1)}
            >
              <ChevronDown size={16} />
            </button>
          </>
        )}
        <span className="ex-log-spacer" />
        <button
          type="button"
          className="ex-toggle"
          aria-pressed={wrap}
          onClick={() => setWrap(!wrap)}
        >
          <WrapText size={16} aria-hidden="true" />
          Wrap
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="Copy output"
          title="Copy output"
          disabled={!text}
          onClick={copy}
        >
          <Copy size={16} />
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="Download output"
          title="Download output"
          disabled={!text}
          onClick={download}
        >
          <Download size={16} />
        </button>
      </div>
      <div className="ex-log-frame">
        <pre
          ref={box}
          className={"ex-log-output" + (wrap ? " wrap" : "")}
          aria-label="Execution output"
          tabIndex={0}
          onScroll={scrolled}
        >
          {lines.length
            ? lines.map((line, i) => (
                <span
                  key={i}
                  data-line={i}
                  className={i === current ? "ex-line current" : "ex-line"}
                >
                  {needle ? mark(line, needle) : line}
                  {"\n"}
                </span>
              ))
            : placeholder}
        </pre>
        {live && !follow && (
          <button
            type="button"
            className="ex-resume"
            onClick={() => {
              setFollow(true);
              const el = box.current;
              if (el) el.scrollTop = el.scrollHeight;
            }}
          >
            <ArrowDown size={16} aria-hidden="true" />
            Resume live
          </button>
        )}
      </div>
      <p className="ex-log-status" role="status">
        {copied ||
          (live
            ? follow
              ? "Live: new output appears as it arrives."
              : "Paused while you read. New output keeps arriving."
            : "")}
      </p>
    </div>
  );
}

// mark highlights each match of needle in a line.
function mark(line: string, needle: string) {
  const out: ReactNode[] = [];
  const lower = line.toLowerCase();
  let from = 0;
  for (;;) {
    const i = lower.indexOf(needle, from);
    if (i < 0) break;
    out.push(
      line.slice(from, i),
      <mark key={i}>{line.slice(i, i + needle.length)}</mark>,
    );
    from = i + needle.length;
  }
  out.push(line.slice(from));
  return out;
}
