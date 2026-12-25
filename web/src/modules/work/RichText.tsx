// The editor of issue descriptions and comments. The text is Markdown;
// Visual edits it formatted, with the Docs editor's converter, which keeps
// every block nobody touched exactly as it was.
import {
  useEffect,
  useId,
  useRef,
  useState,
  type ClipboardEvent,
  type DragEvent,
  type KeyboardEvent,
} from "react";
import {
  Bold,
  Code,
  Heading2,
  ImagePlus,
  Italic,
  Link as LinkIcon,
  List,
  ListChecks,
  ListOrdered,
  Quote,
  SquareCode,
  Strikethrough,
  Table,
} from "lucide-react";
import { message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { visualMarkup } from "../docs/render";
import { drawVisual, readVisual, type VisualModel } from "../docs/visual";
import { blockRanges } from "../wiki/markdown";
import {
  blockText,
  insertAt,
  issueView,
  linkText,
  prefixLines,
  wrapText,
  type Selection,
} from "./markdownEdit";
import "../docs/docs.css";
import "./work.css";

const modeKey = "wmi.work.editor";

function storedVisual() {
  try {
    return localStorage.getItem(modeKey) === "visual";
  } catch {
    return false;
  }
}

const tools = [
  { id: "heading", label: "Heading", Icon: Heading2 },
  { id: "bold", label: "Bold", keys: "Ctrl+B", Icon: Bold },
  { id: "italic", label: "Italic", keys: "Ctrl+I", Icon: Italic },
  { id: "strike", label: "Strikethrough", Icon: Strikethrough },
  { id: "code", label: "Inline Code", keys: "Ctrl+E", Icon: Code },
  { id: "link", label: "Link", keys: "Ctrl+K", Icon: LinkIcon },
  { id: "ul", label: "Bulleted List", Icon: List },
  { id: "ol", label: "Numbered List", Icon: ListOrdered },
  { id: "task", label: "Task List", Icon: ListChecks },
  { id: "quote", label: "Quote", Icon: Quote },
  { id: "table", label: "Table", Icon: Table },
  { id: "codeblock", label: "Code Block", Icon: SquareCode },
];

// token marks the caret while Visual puts Markdown in: the text is read
// back, the token replaced, and the text drawn again.
const token = "WMIWORKCARET";

export function RichText({
  label,
  value,
  onChange,
  onImage,
  hint,
  maxLength = 65536,
}: {
  label: string;
  value: string;
  onChange: (text: string) => void;
  /** Stores a pasted, dropped or chosen image and answers its Markdown. */
  onImage?: (file: File) => Promise<string>;
  hint?: string;
  maxLength?: number;
}) {
  const id = useId();
  const [visual, setVisual] = useState(storedVisual);
  const [linking, setLinking] = useState<null | {
    text: string;
    href: string;
  }>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const area = useRef<HTMLTextAreaElement>(null);
  const page = useRef<HTMLDivElement>(null);
  const file = useRef<HTMLInputElement>(null);
  const address = useRef<HTMLInputElement>(null);
  const model = useRef<VisualModel | null>(null);
  // shown is the text Visual drew or read last; any other value came from
  // outside (a template, a draft) and is drawn again.
  const shown = useRef<string | null>(null);
  const latest = useRef(value);
  latest.current = value;
  const range = useRef<Range | null>(null);

  useEffect(() => {
    if (!visual) {
      shown.current = null;
      return;
    }
    if (shown.current !== value) draw(value);
  }, [visual, value]);
  useEffect(() => {
    if (linking) address.current?.focus();
  }, [!!linking]);

  function draw(text: string) {
    if (!page.current) return;
    // The safe renderer builds the markup: every text is escaped.
    model.current = drawVisual(page.current, text, blockRanges(text), (md) =>
      visualMarkup(md, issueView),
    );
    shown.current = text;
  }
  function read() {
    if (!page.current || !model.current) return latest.current;
    return readVisual(page.current, model.current).slice(0, maxLength);
  }
  function set(text: string) {
    onChange(text.slice(0, maxLength));
  }
  function typed() {
    const text = read();
    shown.current = text;
    onChange(text);
  }
  function choose(next: boolean) {
    setVisual(next);
    try {
      localStorage.setItem(modeKey, next ? "visual" : "write");
    } catch {
      // Not remembered in private windows.
    }
  }

  /** place puts Markdown at the caret of either view. */
  function place(md: string, block: boolean) {
    if (visual) {
      if (range.current) {
        const s = window.getSelection();
        s?.removeAllRanges();
        s?.addRange(range.current);
        range.current = null;
      } else if (!page.current?.contains(document.activeElement))
        page.current?.focus();
      document.execCommand("insertText", false, token);
      const text = read();
      const put = block ? "\n\n" + md + "\n\n" : md;
      const next = (
        text.includes(token) ? text.replace(token, () => put) : text + put
      ).replace(/\n{3,}/g, "\n\n");
      set(next);
      draw(next.slice(0, maxLength));
      return;
    }
    edit((s) => (block ? insertAt(s, blockText(s, md)) : insertAt(s, md)));
  }

  /** edit changes the Markdown around the textarea's selection. */
  function edit(make: (s: Selection) => Selection) {
    const ta = area.current;
    const text = latest.current;
    const next = make({
      text,
      from: ta?.selectionStart ?? text.length,
      to: ta?.selectionEnd ?? text.length,
    });
    set(next.text);
    requestAnimationFrame(() => {
      ta?.focus();
      ta?.setSelectionRange(next.from, next.to);
    });
  }

  function tool(name: string) {
    if (name === "image") return file.current?.click();
    if (name === "link") {
      if (visual) {
        const s = window.getSelection();
        range.current =
          s?.rangeCount && page.current?.contains(s.anchorNode)
            ? s.getRangeAt(0).cloneRange()
            : null;
        return setLinking({ text: range.current?.toString() ?? "", href: "" });
      }
      const ta = area.current;
      return setLinking({
        text: value.slice(ta?.selectionStart ?? 0, ta?.selectionEnd ?? 0),
        href: "",
      });
    }
    if (name === "table")
      return place(
        "| Column | Column |\n| --- | --- |\n| Value | Value |",
        true,
      );
    if (name === "codeblock") return place("```\n\n```", true);
    if (!visual) {
      const lines: Record<string, (n: number) => string> = {
        heading: () => "## ",
        ul: () => "- ",
        ol: (n) => `${n + 1}. `,
        task: () => "- [ ] ",
        quote: () => "> ",
      };
      const marks: Record<string, [string, string]> = {
        bold: ["**", "bold text"],
        italic: ["_", "italic text"],
        strike: ["~~", "struck text"],
        code: ["`", "code"],
      };
      if (lines[name]) edit((s) => prefixLines(s, lines[name]));
      else if (marks[name]) edit((s) => wrapText(s, ...marks[name]));
      return;
    }
    if (name === "task") return place("- [ ] Task", true);
    if (name === "code") {
      const chosen = window.getSelection()?.toString() || "code";
      return place(
        chosen.includes("`") ? "`` " + chosen + " ``" : "`" + chosen + "`",
        false,
      );
    }
    const commands: Record<string, [string, string?]> = {
      heading: ["formatBlock", "h3"],
      bold: ["bold"],
      italic: ["italic"],
      strike: ["strikeThrough"],
      ul: ["insertUnorderedList"],
      ol: ["insertOrderedList"],
      quote: ["formatBlock", "blockquote"],
    };
    if (!commands[name]) return;
    page.current?.focus();
    document.execCommand(commands[name][0], false, commands[name][1]);
    typed();
  }

  async function images(files: File[]) {
    if (!onImage) return;
    setError("");
    setBusy(true);
    try {
      for (const f of files) place(await onImage(f), true);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const pictures = (list: FileList) =>
    onImage ? Array.from(list).filter((f) => f.type.startsWith("image/")) : [];
  function onPaste(e: ClipboardEvent) {
    const files = pictures(e.clipboardData.files);
    if (files.length) {
      e.preventDefault();
      void images(files);
    } else if (visual) {
      // Only the text of what is pasted is taken in, never its markup.
      e.preventDefault();
      document.execCommand(
        "insertText",
        false,
        e.clipboardData.getData("text/plain"),
      );
      typed();
    }
  }
  function onDrop(e: DragEvent) {
    const files = pictures(e.dataTransfer.files);
    if (files.length || visual) e.preventDefault();
    if (files.length) void images(files);
    else if (visual) {
      const text = e.dataTransfer.getData("text/plain");
      if (text) place(text, false);
    }
  }
  function onKeyDown(e: KeyboardEvent) {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return;
    const name = { b: "bold", i: "italic", k: "link", e: "code" }[
      e.key.toLowerCase()
    ];
    if (!name) return;
    e.preventDefault();
    tool(name);
  }
  function addLink() {
    if (!linking) return;
    const md = linkText(linking.text, linking.href);
    setLinking(null);
    if (md) place(md, false);
  }
  return (
    <div className="field work-rich" role="group" aria-labelledby={id}>
      <span id={id} className="work-rich-label">
        {label}
      </span>
      <div className="work-rich-bar">
        <div className="docs-modes" role="group" aria-label="Editor">
          <button
            type="button"
            aria-pressed={!visual}
            className={visual ? undefined : "selected"}
            onClick={() => choose(false)}
          >
            Write
          </button>
          <button
            type="button"
            aria-pressed={visual}
            className={visual ? "selected" : undefined}
            onClick={() => choose(true)}
          >
            Visual
          </button>
        </div>
        <div className="docs-toolbar" role="toolbar" aria-label="Formatting">
          {[
            ...tools,
            ...(onImage
              ? [{ id: "image", label: "Image", Icon: ImagePlus }]
              : []),
          ].map((t) => (
            <button
              key={t.id}
              type="button"
              className="icon-button"
              aria-label={t.label}
              title={"keys" in t && t.keys ? `${t.label} (${t.keys})` : t.label}
              disabled={busy}
              // The text keeps its selection.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => tool(t.id)}
            >
              <t.Icon size={16} aria-hidden="true" />
            </button>
          ))}
        </div>
      </div>
      {linking && (
        <div
          className="work-rich-link"
          role="group"
          aria-label="Link"
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              addLink();
            } else if (e.key === "Escape") {
              // Only the link closes, not the dialog around it.
              e.preventDefault();
              e.stopPropagation();
              setLinking(null);
            }
          }}
        >
          <input
            aria-label="Link Text"
            placeholder="Text"
            value={linking.text}
            onChange={(e) => setLinking({ ...linking, text: e.target.value })}
          />
          <input
            ref={address}
            aria-label="Link Address"
            placeholder="https://"
            value={linking.href}
            spellCheck={false}
            onChange={(e) => setLinking({ ...linking, href: e.target.value })}
          />
          <button
            type="button"
            disabled={!linking.href.trim()}
            onClick={addLink}
          >
            Add Link
          </button>
          <button type="button" onClick={() => setLinking(null)}>
            Cancel
          </button>
        </div>
      )}
      {visual ? (
        <div
          ref={page}
          className="docs-visual wiki-prose docs-prose work-rich-page"
          contentEditable
          suppressContentEditableWarning
          role="textbox"
          aria-multiline="true"
          aria-label={label}
          onInput={typed}
          onPaste={onPaste}
          onDrop={onDrop}
          onKeyDown={onKeyDown}
          onClick={(e) => {
            // A block Visual cannot carry over is edited in Write.
            if ((e.target as HTMLElement).closest("[data-edit-block]")) {
              e.preventDefault();
              choose(false);
            }
          }}
        />
      ) : (
        <textarea
          ref={area}
          aria-label={label}
          value={value}
          maxLength={maxLength}
          onChange={(e) => onChange(e.target.value)}
          onPaste={onPaste}
          onDrop={onDrop}
          onKeyDown={onKeyDown}
        />
      )}
      {onImage && (
        <input
          ref={file}
          type="file"
          accept="image/png,image/jpeg,image/gif,image/webp"
          multiple
          hidden
          aria-label="Images to add"
          onChange={(e) => {
            void images(Array.from(e.target.files ?? []));
            e.target.value = "";
          }}
        />
      )}
      {hint && <p className="help-text">{hint}</p>}
      <ErrorBox error={error} />
    </div>
  );
}
