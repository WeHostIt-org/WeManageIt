import {
  useCallback,
  useContext,
  useEffect,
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
  Megaphone,
  Minus,
  Network,
  Quote,
  SquareCode,
  Strikethrough,
  Table,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { mayHoldText } from "../../lib/secret-check";
import { setLeaveGuard } from "../../lib/leave-guard";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago } from "../../components/workspace";
import type { Attachment, Draft, DocsSettings, Page, Version } from "./model";
import { slugify } from "./model";
import { hasConflictMarkers, merge3, mergeDraft } from "./diff";
import { DocsMarkdown, visualMarkup } from "./render";
import {
  drawVisual as drawBlocks,
  readVisual as readBlocks,
  type VisualModel,
} from "./visual";
import { blockRanges } from "../wiki/markdown";
import { InTenant } from "../../lib/in-tenant";
import { errorOf, Notice } from "./ui";
import { LiveDialog, liveTool } from "./Live";
import { OpenView } from "../../lib/pagewidth";
import { workPaneLeast } from "../../lib/workpane";

type Mode = "write" | "split" | "preview" | "visual";
const modeKey = "wmi.docs.editorMode";
const modes: [Mode, string][] = [
  ["write", "Write"],
  ["split", "Split"],
  ["preview", "Preview"],
  ["visual", "Visual"],
];

function storedMode(): Mode {
  try {
    const m = localStorage.getItem(modeKey);
    if (m === "write" || m === "split" || m === "preview" || m === "visual")
      return m;
  } catch {
    // Storage may be refused; Write is the default.
  }
  return "write";
}

// A token marks the caret while Visual mode inserts a block: the page is
// read back as Markdown, the token replaced, and the page drawn again.
const caretToken = "WMIDOCSCARET";

type Tool = {
  id: string;
  label: string;
  keys?: string;
  Icon: typeof Bold;
};

const tools: Tool[] = [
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
  { id: "callout", label: "Callout", Icon: Megaphone },
  { id: "table", label: "Table", Icon: Table },
  { id: "codeblock", label: "Code Block", Icon: SquareCode },
  { id: "diagram", label: "Diagram", Icon: Network },
  { id: "hr", label: "Divider", Icon: Minus },
  { id: "image", label: "Image or File", Icon: ImagePlus },
  liveTool,
];

const blocks: Record<string, string> = {
  callout: "> [!NOTE]\n> Write the note here.",
  table: "| Column | Column |\n| --- | --- |\n| Value | Value |",
  codeblock: "```bash\n\n```",
  diagram: "```mermaid\nflowchart LR\n  A[Start] --> B[Finish]\n```",
  hr: "---",
};

export function Editor({
  page,
  settings,
  onSaved,
  onCancel,
}: {
  page: Page;
  settings: DocsSettings;
  onSaved: (p: Page) => void;
  onCancel: () => void;
}) {
  const [title, setTitle] = useState(page.title);
  const [slug, setSlug] = useState(page.slug);
  const [body, setBody] = useState(page.body);
  const [note, setNote] = useState("");
  // base is the saved page this edit started from: its revision is sent
  // with the save, and its text is the common ancestor for a merge.
  const [base, setBase] = useState({
    revision: page.revision,
    body: page.body,
    title: page.title,
  });
  const [mode, setMode] = useState<Mode>(storedMode);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [draftSaved, setDraftSaved] = useState<string>("");
  const [draftError, setDraftError] = useState("");
  const [merged, setMerged] = useState<null | {
    conflicts: number;
    by: string;
  }>(null);
  const [linking, setLinking] = useState<null | { text: string }>(null);
  const inTenant = useContext(InTenant);
  const [addingLive, setAddingLive] = useState(false);
  const [uploading, setUploading] = useState(0);
  const area = useRef<HTMLTextAreaElement>(null);
  const visual = useRef<HTMLDivElement>(null);
  const file = useRef<HTMLInputElement>(null);
  const mergedRef = useRef<HTMLDivElement>(null);
  // model is what Visual mode drew: each block's source and markup, so
  // untouched blocks read back exactly as they were.
  const model = useRef<VisualModel | null>(null);
  // selectAfter is source to select once Write mode shows (Edit in Write).
  const selectAfter = useRef<string | null>(null);
  const dirty =
    title !== base.title || body !== base.body || slug !== page.slug;
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;

  // A draft from an earlier session is offered, never applied unasked.
  useEffect(() => {
    if (!page.hasDraft) return;
    api<Draft>(`/docs/pages/${page.id}/draft`)
      .then(setDraft)
      .catch(() => setDraft(null));
  }, [page.id, page.hasDraft]);

  // Autosave a draft for this person while they type.
  useEffect(() => {
    if (!dirty) return;
    const t = setTimeout(() => {
      api<Draft>(`/docs/pages/${page.id}/draft`, "PUT", {
        title,
        body,
        baseRevision: base.revision,
      })
        .then((d) => {
          setDraftSaved(d.savedAt);
          setDraftError("");
        })
        .catch((e) => setDraftError(message(e)));
    }, settings.autosaveSeconds * 1000);
    return () => clearTimeout(t);
  }, [title, body, dirty, page.id, base.revision, settings.autosaveSeconds]);

  // A merge after crossed saves is announced where the person looks.
  useEffect(() => {
    if (merged) mergedRef.current?.scrollIntoView({ block: "nearest" });
  }, [merged]);

  // Leaving with unsaved changes asks first (the app's navigation and the
  // browser's own).
  useEffect(() => {
    const remove = setLeaveGuard({
      dirty: () => (dirtyRef.current ? ["This page"] : []),
      ask: (_names, proceed, stay) =>
        void confirmAction({
          title: "Leave Without Saving?",
          body: "Your changes are not saved to the page. The last autosaved draft is kept for you.",
          confirmLabel: "Leave Page",
          danger: true,
        }).then((ok) => (ok ? proceed() : stay())),
    });
    const unload = (e: BeforeUnloadEvent) => {
      if (dirtyRef.current) e.preventDefault();
    };
    window.addEventListener("beforeunload", unload);
    return () => {
      remove();
      window.removeEventListener("beforeunload", unload);
    };
  }, []);

  const view = { space: page.spaceKey, path: page.path };

  const drawVisual = useCallback(
    (source: string) => {
      if (!visual.current) return;
      // The safe renderer builds the markup (text is escaped by React).
      model.current = drawBlocks(
        visual.current,
        source,
        blockRanges(source),
        (md) => visualMarkup(md, view),
      );
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [page.spaceKey, page.path],
  );

  useEffect(() => {
    if (mode === "visual") drawVisual(body);
    const pick = selectAfter.current;
    if (mode !== "visual" && pick !== null && area.current) {
      selectAfter.current = null;
      const at = area.current.value.indexOf(pick);
      if (at >= 0) {
        area.current.focus();
        area.current.setSelectionRange(at, at + pick.length);
      }
    }
    // Drawn when Visual opens; typing there updates body from the page.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode]);

  function chooseMode(m: Mode) {
    if (mode === "visual" && visual.current) setBody(readVisual());
    setMode(m);
    try {
      localStorage.setItem(modeKey, m);
    } catch {
      // Not remembered in private windows.
    }
  }

  const readVisual = () =>
    visual.current && model.current
      ? readBlocks(visual.current, model.current)
      : body;

  // A block Visual mode cannot carry over unchanged is edited in Write,
  // with its text selected.
  function editInWrite(k: number) {
    selectAfter.current = model.current?.blocks[k]?.source ?? null;
    chooseMode("write");
  }

  // --- Write mode edits ---------------------------------------------------

  function replaceSelection(make: (selected: string) => string, select = 0) {
    const ta = area.current;
    if (!ta) return;
    const { selectionStart: s, selectionEnd: e } = ta;
    const chosen = body.slice(s, e);
    const text = make(chosen);
    const next = body.slice(0, s) + text + body.slice(e);
    setBody(next);
    requestAnimationFrame(() => {
      ta.focus();
      const at = s + (select || text.length);
      ta.setSelectionRange(select ? s + select : at, at);
    });
  }

  function wrap(mark: string, placeholder: string, end = mark) {
    replaceSelection((sel) => mark + (sel || placeholder) + end);
  }

  function prefixLines(prefix: (n: number) => string) {
    const ta = area.current;
    if (!ta) return;
    const s = body.lastIndexOf("\n", ta.selectionStart - 1) + 1;
    let e = body.indexOf("\n", ta.selectionEnd);
    if (e < 0) e = body.length;
    const lines = body.slice(s, e).split("\n");
    const text = lines.map((l, i) => prefix(i) + l).join("\n");
    setBody(body.slice(0, s) + text + body.slice(e));
    requestAnimationFrame(() => {
      ta.focus();
      ta.setSelectionRange(s + text.length, s + text.length);
    });
  }

  function insertBlock(block: string) {
    if (mode === "visual") {
      document.execCommand("insertText", false, caretToken);
      const md = readVisual();
      const next = md.includes(caretToken)
        ? md.replace(caretToken, "\n\n" + block + "\n\n")
        : md + "\n" + block + "\n";
      const clean = next.replace(/\n{3,}/g, "\n\n");
      setBody(clean);
      drawVisual(clean);
      return;
    }
    replaceSelection(() => {
      const ta = area.current!;
      const before = body.slice(0, ta.selectionStart);
      const lead =
        before === "" || before.endsWith("\n\n")
          ? ""
          : before.endsWith("\n")
            ? "\n"
            : "\n\n";
      return lead + block + "\n";
    });
  }

  function tool(id: string) {
    if (id === "image") return file.current?.click();
    if (id === "live") return setAddingLive(true);
    if (id === "link") {
      const text =
        mode === "visual"
          ? (window.getSelection()?.toString() ?? "")
          : body.slice(
              area.current?.selectionStart ?? 0,
              area.current?.selectionEnd ?? 0,
            );
      return setLinking({ text });
    }
    if (blocks[id]) return insertBlock(blocks[id]);
    if (mode === "visual") {
      const commands: Record<string, [string, string?]> = {
        heading: ["formatBlock", "h3"],
        bold: ["bold"],
        italic: ["italic"],
        strike: ["strikeThrough"],
        ul: ["insertUnorderedList"],
        ol: ["insertOrderedList"],
        quote: ["formatBlock", "blockquote"],
      };
      if (id === "code") {
        const sel = window.getSelection()?.toString() || "code";
        const md = sel.includes("`") ? "`` " + sel + " ``" : "`" + sel + "`";
        document.execCommand("insertText", false, caretToken);
        const next = readVisual().replace(caretToken, md);
        setBody(next);
        drawVisual(next);
        return;
      }
      if (id === "task") return insertBlock("- [ ] Task");
      const c = commands[id];
      if (c) {
        visual.current?.focus();
        document.execCommand(c[0], false, c[1]);
        setBody(readVisual());
      }
      return;
    }
    switch (id) {
      case "heading":
        return prefixLines(() => "## ");
      case "bold":
        return wrap("**", "bold text");
      case "italic":
        return wrap("_", "italic text");
      case "strike":
        return wrap("~~", "struck text");
      case "code":
        return wrap("`", "code");
      case "ul":
        return prefixLines(() => "- ");
      case "ol":
        return prefixLines((n) => `${n + 1}. `);
      case "task":
        return prefixLines(() => "- [ ] ");
      case "quote":
        return prefixLines(() => "> ");
    }
  }

  function addLink(text: string, href: string) {
    const md = `[${text || href}](${href.replace(/[()\s]/g, encodeURIComponent)})`;
    setLinking(null);
    if (mode === "visual") {
      document.execCommand("insertText", false, caretToken);
      const next = readVisual().replace(caretToken, md);
      setBody(next);
      drawVisual(next);
    } else replaceSelection(() => md);
  }

  // --- Images -------------------------------------------------------------

  async function upload(files: File[]) {
    if (!files.length) return false;
    for (const f of files) {
      const image = f.type.startsWith("image/");
      const limit = image ? settings.maxImageMb : settings.maxFileMb;
      if (f.size > limit * 1024 * 1024) {
        setError(
          `${f.name || "The file"} is larger than ${limit} MB, the limit for ${image ? "images" : "files"}.`,
        );
        continue;
      }
      setUploading((n) => n + 1);
      try {
        const a = await api<Attachment>(
          `/docs/pages/${page.id}/attachments?name=${encodeURIComponent(f.name || (image ? "image" : "file"))}`,
          "POST",
          f,
        );
        const text = a.name.replace(/[[\]]/g, "");
        if (a.kind === "file") insertBlock(`[${text}](${a.url})`);
        else insertBlock(`![${text.replace(/\.[a-z0-9]+$/i, "")}](${a.url})`);
      } catch (e) {
        setError(message(e));
      } finally {
        setUploading((n) => n - 1);
      }
    }
    return true;
  }

  function onPaste(e: ClipboardEvent) {
    const files = Array.from(e.clipboardData.files);
    if (files.some((f) => f.type.startsWith("image/"))) {
      e.preventDefault();
      void upload(files);
      return;
    }
    if (mode === "visual") {
      // Pasted HTML is never taken in: only its text.
      e.preventDefault();
      document.execCommand(
        "insertText",
        false,
        e.clipboardData.getData("text/plain"),
      );
      setBody(readVisual());
    }
  }

  function onDrop(e: DragEvent) {
    const files = Array.from(e.dataTransfer.files);
    if (files.length) {
      e.preventDefault();
      void upload(files);
      return;
    }
    if (mode !== "visual") return;
    // Dropped content is taken in as its text only, never its markup.
    e.preventDefault();
    const text = e.dataTransfer.getData("text/plain");
    if (!text) return;
    const doc = document as Document & {
      caretRangeFromPoint?: (x: number, y: number) => Range | null;
      caretPositionFromPoint?: (
        x: number,
        y: number,
      ) => { offsetNode: Node; offset: number } | null;
    };
    let range = doc.caretRangeFromPoint?.(e.clientX, e.clientY) ?? null;
    if (!range) {
      const p = doc.caretPositionFromPoint?.(e.clientX, e.clientY);
      if (p) {
        range = document.createRange();
        range.setStart(p.offsetNode, p.offset);
      }
    }
    if (range) {
      const sel = window.getSelection();
      sel?.removeAllRanges();
      sel?.addRange(range);
    }
    document.execCommand("insertText", false, text);
    setBody(readVisual());
  }

  // --- Saving -------------------------------------------------------------

  async function save() {
    const text = mode === "visual" ? readVisual() : body;
    if (mode === "visual") setBody(text);
    if (!title.trim()) return setError("Give the page a title.");
    if (hasConflictMarkers(text))
      return setError(
        "The page still holds both versions of a change. Keep the one you want, remove the markers (<<<<<<<, ======= and >>>>>>>), then save.",
      );
    setSaving(true);
    setError("");
    if (!(await mayHoldText(text))) return setSaving(false);
    try {
      const saved = await api<Page>(`/docs/pages/${page.id}`, "PUT", {
        title: title.trim(),
        slug: slug.trim(),
        body: text,
        note: note.trim(),
        baseRevision: base.revision,
      });
      dirtyRef.current = false;
      onSaved(saved);
    } catch (e) {
      const { status, body: b } = errorOf(e);
      const current = (b as { code?: string; current?: Page })?.current;
      if (status === 409 && current) {
        // Someone saved since this edit began: merge their change into
        // this one so neither is lost, and let the person check it.
        const m = merge3(base.body, text, current.body);
        setBase({
          revision: current.revision,
          body: current.body,
          title: current.title,
        });
        setBody(m.text);
        if (mode === "visual") drawVisual(m.text);
        setMerged({
          conflicts: m.clean ? 0 : m.conflicts,
          by: current.updatedByName,
        });
        if (!m.clean && mode === "visual") chooseMode("write");
      } else setError(message(e));
    } finally {
      setSaving(false);
    }
  }

  async function discardDraft() {
    try {
      await api(`/docs/pages/${page.id}/draft`, "DELETE");
      setDraft(null);
    } catch (e) {
      setError(message(e));
    }
  }

  async function restoreDraft(d: Draft) {
    let text = d.body;
    let conflicts = 0;
    if (d.baseRevision !== base.revision) {
      // The page moved on since the draft began: merge the draft with the
      // saved page, the version the draft began from as their common
      // ancestor, so others' saves since are kept.
      let ancestor: string;
      try {
        const v = await api<Version>(
          `/docs/pages/${page.id}/versions/${d.baseRevision}`,
        );
        ancestor = v.body ?? "";
      } catch (e) {
        setError(
          "The draft could not be merged with the saved page: " + message(e),
        );
        return;
      }
      const m = mergeDraft(ancestor, d.body, base.body);
      text = m.text;
      conflicts = m.clean ? 0 : m.conflicts;
      setMerged({ conflicts, by: page.updatedByName });
    }
    setTitle(d.title || title);
    setBody(text);
    setDraft(null);
    // Conflict markers are edited in Write; otherwise Visual shows the
    // merged text.
    if (conflicts && mode === "visual") {
      setMode("write");
    } else if (mode === "visual") drawVisual(text);
  }

  function onKeyDown(e: KeyboardEvent) {
    if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
    const k = e.key.toLowerCase();
    const map: Record<string, string> = {
      b: "bold",
      i: "italic",
      k: "link",
      e: "code",
    };
    if (k === "s") {
      e.preventDefault();
      void save();
    } else if (map[k] && !e.shiftKey) {
      e.preventDefault();
      tool(map[k]);
    }
  }

  const preview = (
    <div className="docs-preview" aria-label="Preview">
      <DocsMarkdown source={body} view={view} />
    </div>
  );

  return (
    <div className="docs-editor" onKeyDown={onKeyDown}>
      <ErrorBox error={error} />
      {draft && (
        <Notice state="warn">
          <p>
            You have an unsaved draft of this page from{" "}
            <Ago at={draft.savedAt} />.
          </p>
          <div className="docs-actions">
            <button type="button" onClick={() => void restoreDraft(draft)}>
              Restore Draft
            </button>
            <button type="button" onClick={() => void discardDraft()}>
              Discard Draft
            </button>
          </div>
        </Notice>
      )}
      {merged && (
        <div ref={mergedRef}>
          <Notice state={merged.conflicts ? "warn" : "good"}>
            <p>
              {merged.by || "Someone"} saved this page while you were editing.{" "}
              {merged.conflicts
                ? `Your changes and theirs touch the same lines in ${merged.conflicts} ${merged.conflicts === 1 ? "place" : "places"}. Both versions are shown between markers: keep what you want, remove the markers, then save.`
                : "Their changes were merged with yours. Check the page, then save."}
            </p>
          </Notice>
        </div>
      )}
      <div className="docs-editor-head">
        <Field label="Title" required>
          <input
            value={title}
            maxLength={200}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <details className="docs-details">
          <summary>Page Address</summary>
          <Field
            label="Slug"
            hint="The last part of the page's address. Old addresses keep working after a change."
          >
            <input
              value={slug}
              maxLength={80}
              pattern="[a-z0-9]+(-[a-z0-9]+)*"
              onChange={(e) => setSlug(e.target.value.toLowerCase())}
              onBlur={() => setSlug(slugify(slug || title))}
            />
          </Field>
        </details>
      </div>
      <div className="docs-editor-bar">
        <div className="docs-modes" role="radiogroup" aria-label="Editor View">
          {modes.map(([m, label]) => (
            <button
              key={m}
              type="button"
              role="radio"
              aria-checked={mode === m}
              className={mode === m ? "selected" : undefined}
              onClick={() => chooseMode(m)}
            >
              {label}
            </button>
          ))}
        </div>
        {mode !== "preview" && (
          <div className="docs-toolbar" role="toolbar" aria-label="Formatting">
            {tools
              .filter((t) => !inTenant || t !== liveTool)
              .map(({ id, label, keys, Icon }) => (
                <button
                  key={id}
                  type="button"
                  className="icon-button"
                  aria-label={label}
                  title={keys ? `${label} (${keys})` : label}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => tool(id)}
                >
                  <Icon size={16} aria-hidden="true" />
                </button>
              ))}
          </div>
        )}
      </div>
      <input
        ref={file}
        type="file"
        accept={[
          "image/png,image/jpeg,image/gif,image/webp",
          ...(settings.svgImages ? [".svg"] : []),
          ...settings.fileTypes.map((t) => "." + t),
        ].join(",")}
        multiple
        hidden
        onChange={(e) => {
          void upload(Array.from(e.target.files ?? []));
          e.target.value = "";
        }}
      />
      <OpenView name="Spaces/Editor" />
      <div className={"docs-editor-body " + mode} ref={workPaneLeast}>
        {(mode === "write" || mode === "split") && (
          <textarea
            ref={area}
            className="docs-source"
            aria-label="Page Text (Markdown)"
            value={body}
            spellCheck
            onChange={(e) => setBody(e.target.value)}
            onPaste={onPaste}
            onDrop={onDrop}
          />
        )}
        {(mode === "split" || mode === "preview") && preview}
        {mode === "visual" && (
          <div
            ref={visual}
            className="docs-visual wiki-prose docs-prose"
            contentEditable
            suppressContentEditableWarning
            role="textbox"
            aria-multiline="true"
            aria-label="Page Text"
            onInput={() => setBody(readVisual())}
            onPaste={onPaste}
            onDrop={onDrop}
            onClick={(e) => {
              const b = (e.target as HTMLElement).closest<HTMLElement>(
                "[data-edit-block]",
              );
              if (!b) return;
              e.preventDefault();
              editInWrite(Number(b.dataset.editBlock));
            }}
          />
        )}
      </div>
      <p className="help-text">
        Markdown with tables, task lists, callouts (&gt; [!NOTE]), code blocks,
        Mermaid diagrams{inTenant ? "" : " and live blocks (Live Block)"}. Paste
        or drop images and files to add them; files are linked for download.
        Ctrl+S saves.
      </p>
      <div className="docs-editor-foot">
        <Field label="Change Note" hint="Optional, shown in the page history.">
          <input
            value={note}
            maxLength={300}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <div className="docs-actions">
          <span className="docs-draft-state" aria-live="polite">
            {uploading > 0 ? (
              "Uploading…"
            ) : draftError ? (
              "Draft not saved: " + draftError
            ) : draftSaved ? (
              <>
                Draft saved <Ago at={draftSaved} />
              </>
            ) : dirty ? (
              "Unsaved changes"
            ) : (
              "No changes"
            )}
          </span>
          <button type="button" onClick={onCancel}>
            Cancel
          </button>
          <Button
            className="primary"
            busy={saving}
            busyLabel="Saving…"
            onClick={() => void save()}
          >
            Save Page
          </Button>
        </div>
      </div>
      {addingLive && (
        <LiveDialog
          onClose={() => setAddingLive(false)}
          onAdd={(md) => {
            setAddingLive(false);
            insertBlock(md);
          }}
        />
      )}
      {linking && (
        <LinkDialog
          text={linking.text}
          onClose={() => setLinking(null)}
          onAdd={addLink}
        />
      )}
    </div>
  );
}

function LinkDialog({
  text: initial,
  onClose,
  onAdd,
}: {
  text: string;
  onClose: () => void;
  onAdd: (text: string, href: string) => void;
}) {
  const [text, setText] = useState(initial);
  const [href, setHref] = useState("");
  const [error, setError] = useState("");
  function add() {
    const h = href.trim();
    if (!h) return setError("Enter where the link goes.");
    if (/^[a-z][a-z0-9+.-]*:/i.test(h) && !/^(https?|mailto):/i.test(h))
      return setError(
        "Links can go to http, https or mailto addresses, or to pages.",
      );
    onAdd(text.trim(), h);
  }
  return (
    <Modal title="Add Link" onClose={onClose}>
      <ErrorBox error={error} />
      <Field label="Text">
        <input value={text} onChange={(e) => setText(e.target.value)} />
      </Field>
      <Field
        label="Address"
        hint="A web address, or another page of this space by its path, such as ../setup/backups."
      >
        <input value={href} onChange={(e) => setHref(e.target.value)} />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button type="button" className="primary" onClick={add}>
          Add Link
        </button>
      </div>
    </Modal>
  );
}
