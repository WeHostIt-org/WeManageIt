import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import {
  AlertTriangle,
  Braces,
  CodeXml,
  History,
  LoaderCircle,
  Monitor,
  Smartphone,
  Tablet,
  Wand2,
  X,
  XCircle,
} from "lucide-react";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Modal } from "../../components/ui";
import { Ago, ResourceHeader, Status, Tabs } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import DesignReference from "./DesignReference";
import {
  call,
  DesignError,
  findingSource,
  starterTheme,
  themeLabel,
  type Design,
  type DesignInput,
  type DesignState,
  type DesignVersion,
  type Example,
  type Finding,
  type Source,
  type Starter,
} from "./design";
import { publicPath, type StatusPage } from "./model";
import { HelpTip } from "../../components/HelpTip";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));

const SAVE_AFTER = 2000;
const PREVIEW_AFTER = 600;

const devices = [
  { id: "desktop", label: "Desktop", width: 1280, Icon: Monitor },
  { id: "tablet", label: "Tablet", width: 768, Icon: Tablet },
  { id: "phone", label: "Phone", width: 375, Icon: Smartphone },
] as const;
type Device = (typeof devices)[number]["id"];

type EditorTab = Source | "reference";

const empty = (theme: string): DesignInput => ({
  template: "",
  css: "",
  theme,
});

const fromDesign = (d: Design): DesignInput => ({
  template: d.template,
  css: d.css,
  theme: d.theme,
});

const same = (a: DesignInput, b: Design | null) =>
  !!b && a.template === b.template && a.css === b.css && a.theme === b.theme;

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

function useMedia(query: string) {
  const [match, setMatch] = useState(() => matchMedia(query).matches);
  useEffect(() => {
    const list = matchMedia(query);
    const update = () => setMatch(list.matches);
    update();
    list.addEventListener("change", update);
    return () => list.removeEventListener("change", update);
  }, [query]);
  return match;
}

// DesignEditor writes a status page's own template and CSS beside a live
// preview. Edits are saved as a draft; visitors see a design only once it
// is published.
export default function DesignEditor({
  id,
  role,
  onList,
  onBack,
}: {
  id: string;
  role: Role;
  onList: () => void;
  onBack: () => void;
}) {
  const admin = allows(role, "admin");
  const [page, setPage] = useState<StatusPage | null>(null);
  const [state, setState] = useState<DesignState | null>(null);
  const [loadError, setLoadError] = useState("");
  const [content, setContent] = useState<DesignInput | null>(null);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [findings, setFindings] = useState<Finding[]>([]);
  const [html, setHtml] = useState<string | null>(null);
  const [fallbackSrc, setFallbackSrc] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [tab, setTab] = useState<EditorTab>("template");
  const [device, setDevice] = useState<Device>(() =>
    matchMedia("(max-width: 700px)").matches ? "phone" : "desktop",
  );
  const [pane, setPane] = useState<"editor" | "preview">("editor");
  const [jumps, setJumps] = useState<
    Partial<Record<Source, { line: number; column?: number }>>
  >({});
  const [inserts, setInserts] = useState<
    Partial<Record<Source, { text: string }>>
  >({});
  const [dialog, setDialog] = useState<
    "starters" | "history" | "publish" | null
  >(null);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState("");
  const [notice, setNotice] = useState("");
  const phone = useMedia("(max-width: 700px)");

  // The latest content and save bookkeeping, for timers and unload.
  const latest = useRef<DesignInput | null>(null);
  const edits = useRef(0);
  const savedEdits = useRef(0);
  const savingRef = useRef(false);
  const saveTimer = useRef<number | undefined>(undefined);
  const previewTimer = useRef<number | undefined>(undefined);
  const previewSeq = useRef(0);
  const touched = useRef<Record<Source, boolean>>({
    template: false,
    css: false,
  });

  const readOnly = !admin;
  const draft = state?.draft ?? null;
  const published = state?.published ?? null;

  const preview = useCallback(async () => {
    const body = latest.current;
    if (!body) return;
    const seq = ++previewSeq.current;
    setRefreshing(true);
    try {
      const out = await call<{ html: string; findings: Finding[] }>(
        `${id}/design/preview`,
        "POST",
        body,
      );
      if (seq !== previewSeq.current) return;
      setHtml(out.html);
      setFindings(out.findings ?? []);
      setPreviewError("");
    } catch (e) {
      if (seq !== previewSeq.current) return;
      setPreviewError(message(e));
      if (e instanceof DesignError) {
        if (e.findings.length) setFindings(e.findings);
        // People who may not preview still see the live page.
        if (readOnly && (e.status === 403 || e.status === 404))
          setFallbackSrc("published");
      }
    } finally {
      if (seq === previewSeq.current) setRefreshing(false);
    }
  }, [id, readOnly]);

  const save = useCallback(
    async (keepalive = false) => {
      window.clearTimeout(saveTimer.current);
      const body = latest.current;
      if (readOnly || !body || edits.current === savedEdits.current) return;
      const at = edits.current;
      savingRef.current = true;
      setSaving(true);
      try {
        const out = await call<{ draft: Design; findings: Finding[] }>(
          `${id}/design/draft`,
          "PUT",
          body,
          keepalive,
        );
        savedEdits.current = Math.max(savedEdits.current, at);
        setState((s) => (s ? { ...s, draft: out.draft } : s));
        setSaveError("");
        if (out.findings) setFindings(out.findings);
      } catch (e) {
        setSaveError(message(e));
        if (e instanceof DesignError && e.findings.length)
          setFindings(e.findings);
      } finally {
        savingRef.current = false;
        setSaving(false);
        setDirty(edits.current !== savedEdits.current);
      }
    },
    [id, readOnly],
  );

  // Load the page and its design.
  useEffect(() => {
    let live = true;
    Promise.all([
      api<StatusPage>("/uptime/pages/" + id),
      call<DesignState>(`${id}/design`),
    ])
      .then(([p, d]) => {
        if (!live) return;
        setPage(p);
        setState(d);
        const start = readOnly ? d.published : (d.draft ?? d.published ?? null);
        const input = start ? fromDesign(start) : empty(p.theme);
        latest.current = input;
        setContent(input);
        void preview();
      })
      .catch((e) => live && setLoadError(message(e)));
    return () => {
      live = false;
    };
  }, [id, readOnly, preview]);

  // Leaving with changes not yet saved: the browser asks first, and moving
  // elsewhere in WeManageIt sends the last save on its way.
  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => {
      if (edits.current !== savedEdits.current || savingRef.current) {
        e.preventDefault();
        e.returnValue = "";
      }
    };
    addEventListener("beforeunload", warn);
    return () => {
      removeEventListener("beforeunload", warn);
      window.clearTimeout(previewTimer.current);
      if (edits.current !== savedEdits.current) void save(true);
    };
  }, [save]);

  const change = useCallback(
    (patch: Partial<DesignInput>) => {
      if (readOnly || !latest.current) return;
      const next = { ...latest.current, ...patch };
      if (
        next.template === latest.current.template &&
        next.css === latest.current.css &&
        next.theme === latest.current.theme
      )
        return;
      latest.current = next;
      setContent(next);
      edits.current++;
      setDirty(true);
      setNotice("");
      window.clearTimeout(saveTimer.current);
      saveTimer.current = window.setTimeout(() => void save(), SAVE_AFTER);
      window.clearTimeout(previewTimer.current);
      previewTimer.current = window.setTimeout(
        () => void preview(),
        PREVIEW_AFTER,
      );
    },
    [readOnly, save, preview],
  );

  // replace swaps the whole design (a starter, a restore or a discard).
  const replace = (input: DesignInput, saved: boolean) => {
    window.clearTimeout(saveTimer.current);
    latest.current = input;
    setContent(input);
    if (saved) {
      edits.current++;
      savedEdits.current = edits.current;
      setDirty(false);
    }
    touched.current = { template: false, css: false };
    window.clearTimeout(previewTimer.current);
    void preview();
  };

  const reload = async () => {
    try {
      const d = await call<DesignState>(`${id}/design`);
      setState(d);
      return d;
    } catch (e) {
      setActionError(message(e));
      return null;
    }
  };

  const crumbs = [
    { label: "Status" },
    { label: "Status pages", onClick: onList },
    { label: page?.title ?? "Status page", onClick: onBack },
    { label: "Design" },
  ];

  if (!content || !page || !state)
    return (
      <div className="workspace-page st-page st-design">
        <ResourceHeader crumbs={crumbs} title="Design" kind="Design" />
        {loadError ? (
          <ErrorBox error={loadError} />
        ) : (
          <LoadingPlaceholder label="Loading the design…" kind="detail" />
        )}
      </div>
    );

  const c = content;
  const nextVersion = (published?.version ?? 0) + 1;
  const matchesPublished = same(c, published);
  const canPublish =
    admin && !busy && !saving && (dirty || !!draft) && !matchesPublished;
  const hasContent = !!(c.template.trim() || c.css.trim());

  // insert puts text at the cursor, or at the end of an editor that has
  // not been used yet.
  function insert(source: Source, text: string) {
    if (readOnly || !latest.current) return;
    setTab(source);
    if (phone) setPane("editor");
    if (touched.current[source]) {
      setInserts((x) => ({ ...x, [source]: { text } }));
      return;
    }
    const before = latest.current[source];
    const glue = before && !before.endsWith("\n") ? "\n" : "";
    change({ [source]: before + glue + text });
    const line = (before + glue).split("\n").length;
    setJumps((x) => ({ ...x, [source]: { line } }));
  }

  function applyExample(ex: Example) {
    if (readOnly || !latest.current) return;
    if (ex.template) insert("template", ex.template);
    if (ex.css) {
      const before = latest.current.css;
      const glue = before.trim() ? (before.endsWith("\n") ? "\n" : "\n\n") : "";
      change({ css: before + glue + ex.css });
      if (!ex.template) {
        setTab("css");
        if (phone) setPane("editor");
        const line = (before + glue).split("\n").length;
        setJumps((x) => ({ ...x, css: { line } }));
      }
    }
    setNotice(
      ex.template && ex.css
        ? `Added “${ex.name}”: its HTML at the cursor in the template, its CSS at the end of the CSS.`
        : ex.css
          ? `Added “${ex.name}” at the end of the CSS.`
          : `Added “${ex.name}” to the template.`,
    );
  }

  function goTo(f: Finding) {
    const source = findingSource(f);
    setTab(source);
    if (phone) setPane("editor");
    setJumps((x) => ({
      ...x,
      [source]: { line: Math.max(1, f.line), column: f.column || 1 },
    }));
  }

  async function chooseStarter(s: Starter) {
    if (
      hasContent &&
      !(await confirmAction({
        title: `Replace the Draft’s Template and CSS with “${s.name}”?`,
        body: "What you have now is lost unless it was published, when History can bring it back.",
        confirmLabel: "Replace Draft",
        danger: true,
      }))
    )
      return;
    setDialog(null);
    change({
      template: s.template,
      css: s.css,
      theme: starterTheme(s, c.theme),
    });
    setNotice(`Started from ${s.name}. The draft saves in a moment.`);
  }

  async function discard() {
    if (
      !(await confirmAction({
        title: "Discard the Draft?",
        body: published
          ? `The editor goes back to published version ${published.version ?? ""}.`
          : "The editor goes back to an empty design, which uses the built-in layout.",
        confirmLabel: "Discard Draft",
        danger: true,
      }))
    )
      return;
    setBusy(true);
    setActionError("");
    window.clearTimeout(saveTimer.current);
    try {
      if (draft || savingRef.current)
        await call(`${id}/design/draft`, "DELETE");
      setState((s) => (s ? { ...s, draft: null } : s));
      replace(published ? fromDesign(published) : empty(page!.theme), true);
      setSaveError("");
      setNotice("Draft discarded.");
    } catch (e) {
      setActionError(message(e));
    } finally {
      setBusy(false);
    }
  }

  async function publish() {
    setBusy(true);
    setActionError("");
    try {
      await save();
      if (edits.current !== savedEdits.current)
        throw new Error(
          "The draft could not be saved, so it was not published. Fix what the editor reports and try again.",
        );
      const current = await reload();
      if (!current?.draft) throw new Error("There is no draft to publish.");
      const out = await call<{ published: Design }>(
        `${id}/design/publish`,
        "POST",
        { expectedDraftUpdatedAt: current.draft.updatedAt },
      );
      setDialog(null);
      await reload();
      setState((s) => (s ? { ...s, published: out.published } : s));
      setNotice(
        `Version ${out.published.version ?? nextVersion} is live${page!.published ? "" : ", but the page itself is not published yet"}.`,
      );
    } catch (e) {
      setActionError(
        e instanceof DesignError && e.status === 409
          ? "Someone else changed the draft since it was opened. Review it and publish again."
          : message(e),
      );
      if (e instanceof DesignError && e.status === 409) {
        const d = await reload();
        if (d?.draft) replace(fromDesign(d.draft), true);
      }
    } finally {
      setBusy(false);
    }
  }

  async function restore(v: DesignVersion) {
    if (
      !(await confirmAction({
        title: `Restore Version ${v.version} Into the Draft?`,
        body: "The current draft is replaced; visitors keep seeing the published version until you publish.",
        confirmLabel: "Restore Version",
        danger: true,
      }))
    )
      return;
    setActionError("");
    try {
      const out = await call<Design | { draft: Design }>(
        `${id}/design/versions/${v.version}/restore`,
        "POST",
      );
      const d = "draft" in out ? out.draft : out;
      setState((s) => (s ? { ...s, draft: d } : s));
      replace(fromDesign(d), true);
      setDialog(null);
      setNotice(
        `Version ${v.version} is in the draft. Publish it to make it live.`,
      );
    } catch (e) {
      setActionError(message(e));
    }
  }

  const status = readOnly ? (
    published ? (
      <>Published version {published.version ?? ""}</>
    ) : (
      "No design published: the page uses the built-in layout"
    )
  ) : (
    <>
      {saving ? (
        "Saving the draft…"
      ) : saveError ? (
        <Status tone="bad">Draft not saved</Status>
      ) : dirty ? (
        "Unsaved changes"
      ) : draft ? (
        <Ago at={draft.updatedAt} prefix="Draft saved " />
      ) : (
        "No draft"
      )}
      {" · "}
      {published
        ? `Published version ${published.version ?? ""}`
        : "Not published yet"}
    </>
  );

  const actions = admin && (
    <>
      <button
        type="button"
        disabled={busy || (!draft && !dirty)}
        onClick={discard}
      >
        Discard Draft
      </button>
      <button type="button" onClick={() => setDialog("starters")}>
        <Wand2 size={16} aria-hidden="true" /> Start From
      </button>
      <button type="button" onClick={() => setDialog("history")}>
        <History size={16} aria-hidden="true" /> History
      </button>
      <button
        type="button"
        className="primary"
        disabled={!canPublish}
        title={
          matchesPublished
            ? `The draft matches published version ${published?.version ?? ""}`
            : undefined
        }
        onClick={() => setDialog("publish")}
      >
        Publish
      </button>
    </>
  );

  const editorPane = (
    <section
      className="st-design-editor"
      aria-label="Editor"
      id="st-design-editor"
      role={phone ? "tabpanel" : undefined}
      aria-labelledby={phone ? "st-design-tab-editor" : undefined}
      hidden={phone && pane !== "editor"}
    >
      <Tabs
        label="Design source"
        active={tab}
        onChange={(t) => setTab(t as EditorTab)}
        tabs={[
          { id: "template", label: "Template" },
          { id: "css", label: "CSS" },
          { id: "reference", label: "Reference" },
        ]}
      >
        <Suspense
          fallback={
            <LoadingPlaceholder
              label="Loading the editor…"
              kind="detail"
              inset
            />
          }
        >
          {(["template", "css"] as const).map((source) => (
            <div
              key={source}
              className="st-design-code"
              hidden={tab !== source}
            >
              <CodeEditor
                path={`status-design/${id}/${source === "css" ? "style.css" : "template.html"}`}
                value={c[source]}
                onChange={(v) => change({ [source]: v })}
                declarations=""
                language={source === "css" ? "css" : "html"}
                label={`${source === "css" ? "CSS" : "Template (HTML)"} of ${page.title}${readOnly ? ", read only" : ""}`}
                readOnly={readOnly}
                jump={jumps[source]}
                insert={inserts[source]}
                onCursor={() => {
                  touched.current[source] = true;
                }}
                shortcuts={{
                  save: () => void save(),
                  run: () => {
                    window.clearTimeout(previewTimer.current);
                    void preview();
                  },
                }}
              />
            </div>
          ))}
        </Suspense>
        <div className="st-design-ref" hidden={tab !== "reference"}>
          <DesignReference
            reference={state.reference}
            readOnly={readOnly}
            onInsert={(text) => insert("template", text)}
            onExample={applyExample}
          />
        </div>
      </Tabs>
      <Findings findings={findings} onGo={goTo} />
    </section>
  );

  const previewPane = (
    <Preview
      title={page.title}
      html={html}
      src={fallbackSrc && page.published ? publicPath(page.slug) : ""}
      device={device}
      onDevice={setDevice}
      theme={c.theme}
      onTheme={(theme) => change({ theme })}
      readOnly={readOnly}
      refreshing={refreshing}
      error={previewError}
      phone={phone}
      hidden={phone && pane !== "preview"}
    />
  );

  return (
    <div className="workspace-page st-page st-design">
      <ResourceHeader
        crumbs={crumbs}
        title={page.title}
        kind="Design"
        meta={status}
        actions={actions}
      />
      {readOnly && (
        <p className="st-quiet">
          Only administrators change a page's design; this is the published
          design, read only.
        </p>
      )}
      <p className="sr-only" role="status">
        {saveError ? "The draft was not saved: " + saveError : ""}
      </p>
      {saveError && (
        <p className="st-design-alert">
          <XCircle size={16} aria-hidden="true" />
          <span>
            The draft was not saved: {saveError} It is tried again with your
            next change.
          </span>
        </p>
      )}
      <ErrorBox error={actionError} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {phone && (
        <PaneTabs pane={pane} onPane={setPane} findings={findings.length} />
      )}
      <div className="st-design-work">
        {editorPane}
        {previewPane}
      </div>
      {dialog === "starters" && (
        <Modal
          title="Start From a Starter Design"
          onClose={() => setDialog(null)}
          wide
        >
          <HelpTip doc="status.pages" className="st-quiet">
            A starter replaces the draft's template and CSS and sets its theme.
            Nothing is public until you publish.
          </HelpTip>
          {state.starters.length === 0 ? (
            <p className="st-quiet">No starter designs are available.</p>
          ) : (
            <ul className="st-starters">
              {state.starters.map((s) => (
                <li key={s.id}>
                  <div>
                    <strong>{s.name}</strong>
                    <p>{s.description}</p>
                  </div>
                  <button type="button" onClick={() => chooseStarter(s)}>
                    Use {s.name}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Modal>
      )}
      {dialog === "history" && (
        <HistoryDrawer
          id={id}
          live={published?.version}
          onRestore={restore}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog === "publish" && (
        <Modal
          title={`Publish Version ${nextVersion}`}
          onClose={() => setDialog(null)}
        >
          <div className="st-publish">
            <p>
              Visitors at{" "}
              <code>
                {location.origin}
                {publicPath(page.slug)}
              </code>{" "}
              and on the page's own domains see this design within a few
              seconds:
            </p>
            <ul>
              <li>
                {c.template.trim()
                  ? `The template (${plural(c.template.split("\n").length, "line")})`
                  : "The built-in layout, because the template is empty"}
              </li>
              <li>
                {c.css.trim()
                  ? `The CSS (${plural(c.css.split("\n").length, "line")})`
                  : "No CSS of its own"}
              </li>
              <li>Theme: {themeLabel(c.theme)}</li>
            </ul>
            {findings.length > 0 && (
              <p className="st-design-alert warn">
                <AlertTriangle size={16} aria-hidden="true" />
                <span>
                  {plural(findings.length, "part")} of the design{" "}
                  {findings.length === 1 ? "was" : "were"} removed when it was
                  cleaned and will not appear.
                </span>
              </p>
            )}
            {!page.published && (
              <p className="st-design-alert warn">
                <AlertTriangle size={16} aria-hidden="true" />
                <span>
                  The page itself is not published, so nobody sees it until you
                  turn on Published in the page editor.
                </span>
              </p>
            )}
            {published && (
              <p className="st-quiet">
                Version {published.version ?? ""} stays in History and can be
                restored.
              </p>
            )}
            <ErrorBox error={actionError} />
            <div className="button-row st-dialog-actions">
              <button type="button" onClick={() => setDialog(null)}>
                Cancel
              </button>
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={publish}
              >
                {busy ? "Publishing…" : `Publish Version ${nextVersion}`}
              </button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}

// PaneTabs switches between the editor and the preview on phones.
function PaneTabs({
  pane,
  onPane,
  findings,
}: {
  pane: "editor" | "preview";
  onPane: (p: "editor" | "preview") => void;
  findings: number;
}) {
  const list = useRef<HTMLDivElement>(null);
  const panes = ["editor", "preview"] as const;
  const key = (e: KeyboardEvent) => {
    const i = panes.indexOf(pane);
    const next =
      e.key === "ArrowRight" || e.key === "End"
        ? panes[e.key === "End" ? 1 : (i + 1) % 2]
        : e.key === "ArrowLeft" || e.key === "Home"
          ? panes[e.key === "Home" ? 0 : (i + 1) % 2]
          : null;
    if (!next) return;
    e.preventDefault();
    onPane(next);
    list.current
      ?.querySelector<HTMLButtonElement>(`#st-design-tab-${next}`)
      ?.focus();
  };
  return (
    <div
      className="tab-list st-design-panes"
      role="tablist"
      aria-label="Design view"
      ref={list}
    >
      {panes.map((p) => (
        <button
          key={p}
          type="button"
          role="tab"
          id={`st-design-tab-${p}`}
          aria-selected={pane === p}
          aria-controls={`st-design-${p}`}
          tabIndex={pane === p ? 0 : -1}
          onClick={() => onPane(p)}
          onKeyDown={key}
        >
          {p === "editor" ? "Editor" : "Preview"}
          {p === "editor" && findings > 0 && (
            <span className="tab-badge">
              {findings}
              <span className="sr-only"> findings</span>
            </span>
          )}
        </button>
      ))}
    </div>
  );
}

// Findings lists what the sanitizer removed or could not read; each one
// moves the cursor to its line.
function Findings({
  findings,
  onGo,
}: {
  findings: Finding[];
  onGo: (f: Finding) => void;
}) {
  return (
    <div className="st-findings">
      <p className="sr-only" role="status">
        {findings.length
          ? `${plural(findings.length, "finding")} in the design.`
          : "No findings."}
      </p>
      {findings.length === 0 ? (
        <p className="st-findings-clear">
          <Status tone="good">Nothing removed when cleaned</Status>
        </p>
      ) : (
        <>
          <h3 className="st-findings-title">
            Removed or Refused
            <span className="tab-badge">{findings.length}</span>
          </h3>
          <ul>
            {findings.map((f, i) => {
              const source = findingSource(f);
              const Icon = source === "css" ? Braces : CodeXml;
              return (
                <li key={i}>
                  <span className="st-finding-kind">
                    <Icon size={16} aria-hidden="true" />
                    {source === "css" ? "CSS" : "Template"}
                  </span>
                  <span className="st-finding-message">{f.message}</span>
                  {f.line > 0 && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => onGo(f)}
                    >
                      Line {f.line}
                      <span className="sr-only">
                        {" "}
                        of the {source === "css" ? "CSS" : "Template"}: Go to It
                      </span>
                    </button>
                  )}
                </li>
              );
            })}
          </ul>
        </>
      )}
    </div>
  );
}

// Preview shows the page as Core renders it, in a frame with no script and
// no access to WeManageIt, scaled to fit the chosen width.
function Preview({
  title,
  html,
  src,
  device,
  onDevice,
  theme,
  onTheme,
  readOnly,
  refreshing,
  error,
  phone,
  hidden,
}: {
  title: string;
  html: string | null;
  src: string;
  device: Device;
  onDevice: (d: Device) => void;
  theme: string;
  onTheme: (t: string) => void;
  readOnly: boolean;
  refreshing: boolean;
  error: string;
  phone: boolean;
  hidden: boolean;
}) {
  const stage = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  useEffect(() => {
    const el = stage.current;
    if (!el) return;
    const watch = new ResizeObserver(([entry]) =>
      setSize({
        w: entry.contentRect.width,
        h: entry.contentRect.height,
      }),
    );
    watch.observe(el);
    return () => watch.disconnect();
  }, []);
  const d = devices.find((x) => x.id === device)!;
  const scale = size.w ? Math.min(1, size.w / d.width) : 1;
  const themes = ["auto", "light", "dark"];
  if (!themes.includes(theme)) themes.push(theme);
  return (
    <section
      className="st-design-preview"
      aria-labelledby="st-design-preview-title"
      id="st-design-preview"
      role={phone ? "tabpanel" : undefined}
      hidden={hidden}
    >
      <header>
        <h2 id="st-design-preview-title">Preview</h2>
        <span className="st-design-refresh" aria-hidden={!refreshing}>
          {refreshing && (
            <>
              <LoaderCircle size={14} className="spin" aria-hidden="true" />
              Refreshing…
            </>
          )}
        </span>
        <div className="st-design-tools">
          <label className="st-design-theme">
            <span>Theme</span>
            <select
              value={theme}
              disabled={readOnly}
              onChange={(e) => onTheme(e.target.value)}
            >
              {themes.map((t) => (
                <option key={t} value={t}>
                  {themeLabel(t)}
                </option>
              ))}
            </select>
          </label>
          <div className="st-range" role="group" aria-label="Preview width">
            {devices.map((x) => (
              <button
                key={x.id}
                type="button"
                aria-pressed={device === x.id}
                title={`${x.label}, ${x.width} px wide`}
                onClick={() => onDevice(x.id)}
              >
                <x.Icon size={14} aria-hidden="true" />
                {x.label}
                {x.id !== "desktop" && (
                  <span className="st-design-px"> {x.width}</span>
                )}
              </button>
            ))}
          </div>
        </div>
      </header>
      {error && (
        <p className="st-design-alert" role="status">
          <XCircle size={16} aria-hidden="true" />
          <span>
            {html ? "The preview could not refresh: " : ""}
            {error}
          </span>
        </p>
      )}
      <div className="st-frame-stage" ref={stage}>
        {html !== null || src ? (
          <div
            className="st-frame-box"
            style={{ width: d.width * scale, height: size.h || undefined }}
          >
            <iframe
              // No allow-scripts and no allow-same-origin: the preview can
              // neither run code nor reach WeManageIt.
              sandbox=""
              {...(html !== null ? { srcDoc: html } : { src })}
              title={`Preview of ${title} at ${d.label.toLowerCase()} width`}
              style={{
                width: d.width,
                height: size.h ? size.h / scale : undefined,
                transform: `scale(${scale})`,
              }}
            />
          </div>
        ) : (
          <p className="st-quiet st-frame-empty">
            {error ? "No preview yet." : "Rendering the preview…"}
          </p>
        )}
      </div>
      <p className="st-design-scale">
        {d.width} px wide
        {scale < 1 && `, shown at ${Math.round(scale * 100)}%`}
      </p>
    </section>
  );
}

// HistoryDrawer lists published versions; Restore copies one into the
// draft.
function HistoryDrawer({
  id,
  live,
  onRestore,
  onClose,
}: {
  id: string;
  live?: number;
  onRestore: (v: DesignVersion) => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const [versions, setVersions] = useState<DesignVersion[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    const d = ref.current;
    d?.showModal();
    return () => {
      d?.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  useEffect(() => {
    call<DesignVersion[]>(`${id}/design/versions`)
      .then((v) => setVersions([...v].sort((a, b) => b.version - a.version)))
      .catch((e) => setError(message(e)));
  }, [id]);
  return (
    <dialog
      ref={ref}
      className="st-drawer"
      aria-labelledby="st-history-title"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => e.target === ref.current && onClose()}
    >
      <div className="st-drawer-inner">
        <div className="modal-head">
          <h2 id="st-history-title">Published Versions</h2>
          <button
            type="button"
            className="icon-button"
            aria-label="Close history"
            onClick={onClose}
          >
            <X size={20} aria-hidden="true" />
          </button>
        </div>
        <HelpTip doc="status.pages" className="st-quiet">
          Every publish is kept. Restoring copies a version into the draft;
          visitors see it only after you publish.
        </HelpTip>
        <ErrorBox error={error} />
        {!versions && !error && (
          <LoadingPlaceholder label="Loading versions…" />
        )}
        {versions?.length === 0 && (
          <p className="st-quiet">
            Nothing published yet: the page uses the built-in layout.
          </p>
        )}
        {versions && versions.length > 0 && (
          <ol className="st-versions">
            {versions.map((v) => (
              <li key={v.version}>
                <div>
                  <strong>
                    Version {v.version}
                    {v.version === live && (
                      <span className="kind-tag">Live</span>
                    )}
                  </strong>
                  <small>
                    <Ago at={v.createdAt} />
                    {v.author ? ` by ${v.author}` : ""} · {themeLabel(v.theme)}
                  </small>
                </div>
                <button type="button" onClick={() => onRestore(v)}>
                  Restore
                  <span className="sr-only"> Version {v.version}</span>
                </button>
              </li>
            ))}
          </ol>
        )}
      </div>
    </dialog>
  );
}
