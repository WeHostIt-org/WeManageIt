import {
  lazy,
  Suspense,
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointer,
} from "react";
import {
  AppWindow,
  ArrowLeft,
  Badge as BadgeIcon,
  Calendar,
  ChartColumn,
  Eye,
  Hash,
  Image,
  ListFilter,
  Minus,
  Monitor,
  MousePointerClick,
  Puzzle,
  Redo2,
  Rocket,
  Save,
  Settings2,
  Smartphone,
  Sparkles,
  Square,
  SquareCheck,
  SquarePen,
  Table2,
  TextCursorInput,
  Type,
  Undo2,
  Text,
  Binary,
  PanelTop,
  ClipboardList,
} from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { OpenView } from "../../../lib/pagewidth";
import { Button } from "../../../components/Button";
import { confirmAction } from "../../../components/ConfirmDialog";
import { LoadingPlaceholder } from "../../../components/Skeleton";
import { ErrorBox, Modal } from "../../../components/ui";
import { tabKeys } from "../../../components/workspace";
import {
  AIPanel,
  ProposedChange,
  useAIPanel,
  type Proposal,
} from "../../aisessions/AIPanel";
import type { Draft } from "../../aisessions/api";
import {
  customPrefix,
  duplicate,
  remove,
  specs,
  type Definition,
} from "../../../../../internal/appbuild/visual/engine";
import { finished, queueBuild } from "../builds";
import { Files } from "../Files";
import { appRelay, postApp, type Info } from "../relay";
import type { App, Build } from "../types";
import { AppSettingsPage } from "../SettingsPage";
import { DataDock } from "./DataDock";
import { Inspector, StatePanel } from "./Inspector";
import { OwnComponents } from "./OwnComponents";
import {
  blank,
  parseDefinition,
  writeDefinition,
  type Errors,
  type Own,
  type Snapshot,
} from "./model";
import "./builder.css";

const CodeEditor = lazy(() => import("../../actions/CodeEditor"));

const icons: Record<string, typeof Type> = {
  text: Type,
  table: Table2,
  chart: ChartColumn,
  statistic: Hash,
  image: Image,
  badge: BadgeIcon,
  divider: Minus,
  button: MousePointerClick,
  textInput: TextCursorInput,
  textArea: Text,
  numberInput: Binary,
  select: ListFilter,
  date: Calendar,
  checkbox: SquareCheck,
  card: Square,
  tabs: PanelTop,
  form: ClipboardList,
  dialog: AppWindow,
};
const groups = [
  ["display", "Display"],
  ["inputs", "Inputs"],
  ["containers", "Containers"],
] as const;
const modes = [
  ["build", "Build"],
  ["styles", "Styles"],
  ["components", "Components"],
  ["code", "Code"],
] as const;
type Mode = (typeof modes)[number][0];

type Work = { def: Definition; css: string };
const APP = "page.json",
  CSS = "app.css";

// split takes an app's files apart into its screen, its CSS and the rest.
const split = (files: Record<string, string>) => {
  const { [APP]: raw, [CSS]: css = "", ...rest } = files;
  return { ...parseDefinition(raw), css, rest };
};

// Builder is the editor of a drag-and-drop app. The canvas is the app's own
// page in a sandboxed frame: this page sends it the app and relays what the
// app asks, and it sends back what people change by dragging.
export function Builder({
  initial,
  servers,
  secrets,
  onBack,
  onChanged,
  onDeleted,
  onOpenSession,
}: {
  initial: App;
  servers: Environment[];
  secrets: string[];
  onBack: () => void;
  onChanged: () => void;
  onDeleted: () => void;
  onOpenSession?: (id: string) => void;
}) {
  const start = useMemo(() => split(initial.files ?? {}), []);
  const [app, setApp] = useState(initial),
    [work, setWork] = useState<Work>({ def: start.def, css: start.css }),
    [rest, setRest] = useState(start.rest),
    [selected, setSelected] = useState(""),
    [mode, setMode] = useState<Mode>("build"),
    [settings, setSettings] = useState(false),
    [side, setSide] = useState<"component" | "state">("component"),
    [live, setLive] = useState(false),
    [phone, setPhone] = useState(false),
    [find, setFind] = useState(""),
    [query, setQuery] = useState(start.def.queries[0]?.id ?? ""),
    [info, setInfo] = useState<Info | null>(null),
    [own, setOwn] = useState<Own[]>([]),
    [snapshot, setSnapshot] = useState<Snapshot>({}),
    [errors, setErrors] = useState<Errors>({}),
    [builtFrom, setBuiltFrom] = useState<string | null>(null),
    [updating, setUpdating] = useState(false),
    [types, setTypes] = useState(""),
    [file, setFile] = useState(APP),
    [appJSON, setAppJSON] = useState<string | null>(null),
    [builds, setBuilds] = useState<Build[]>([]),
    [previewing, setPreviewing] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(start.error),
    [busy, setBusy] = useState("");
  const aiShown = useAIPanel(initial.workspaceId),
    [aiOpen, setAiOpen] = useState(false),
    [proposal, setProposal] = useState<Proposal | null>(null);
  const frame = useRef<HTMLIFrameElement>(null),
    ready = useRef(false);
  // The handlers below outlive a render, so they read the newest values.
  const now = useRef({ work, selected, live, info });
  now.current = { work, selected, live, info };
  const past = useRef<Work[]>([]),
    future = useRef<Work[]>([]),
    last = useRef({ key: "", at: 0 });
  const [, redraw] = useState(0);

  const files = useMemo(
    () => ({
      ...rest,
      [APP]: appJSON ?? writeDefinition(work.def),
      [CSS]: work.css,
    }),
    [rest, work, appJSON],
  );
  const saved = app.files ?? {};
  const dirty = useMemo(() => {
    const before = split(saved);
    return (
      JSON.stringify([before.def, before.css, sorted(before.rest)]) !==
        JSON.stringify([work.def, work.css, sorted(rest)]) ||
      app.name !== initial.name
    );
  }, [work, rest, app.files]);

  const post = (m: Record<string, unknown>) =>
    frame.current?.contentWindow?.postMessage({ wmi: 1, ...m }, "*");
  const load = () => {
    const n = now.current;
    if (ready.current)
      post({
        edit: "load",
        def: n.work.def,
        css: n.work.css,
        selected: n.selected,
        live: n.live,
      });
  };

  // commit takes a change; edits with the same key soon after each other
  // are one step of Undo.
  function commit(next: Work, key = "", fromCanvas = false) {
    const at = Date.now();
    if (!key || key !== last.current.key || at - last.current.at > 1500) {
      past.current = [...past.current.slice(-99), now.current.work];
      future.current = [];
    }
    last.current = { key, at };
    now.current.work = next;
    setWork(next);
    setAppJSON(null);
    if (!fromCanvas) load();
  }
  const change = (def: Definition, key?: string, id?: string) => {
    if (id !== undefined) choose(id, false);
    commit({ ...now.current.work, def }, key);
  };
  const choose = (id: string, tell = true) => {
    now.current.selected = id;
    setSelected(id);
    if (id) setSide("component");
    if (tell) load();
  };
  const step = (from: typeof past, to: typeof past) => {
    const next = from.current.pop();
    if (!next) return;
    to.current.push(now.current.work);
    last.current = { key: "", at: 0 };
    now.current.work = next;
    if (!next.def.components.some((c) => c.id === now.current.selected))
      choose("", false);
    setWork(next);
    setAppJSON(null);
    redraw((n) => n + 1);
    load();
  };
  const undo = () => step(past, future),
    redo = () => step(future, past);
  const run = useRef({ undo, redo });
  run.current = { undo, redo };

  // The canvas is a build of the app's own components and packages. The
  // screen itself is sent to it, so moving things builds nothing.
  const source = useMemo(() => JSON.stringify(sorted(rest)), [rest]);
  async function build() {
    setUpdating(true);
    setError("");
    const from = source;
    const open = async (files: Record<string, string>) => {
      const id = await queueBuild(`/apps/${app.id}/preview`, {
        files: { ...files, [APP]: writeDefinition(blank), [CSS]: "" },
      });
      await finished(app.id, id);
      ready.current = false;
      const res = await fetch(
        `/app-api/${encodeURIComponent(initial.path)}/info?preview=${id}`,
      );
      const out = await res.json();
      if (!res.ok) throw new Error(out.error ?? res.statusText);
      setInfo(out);
    };
    try {
      await open(rest);
    } catch (e) {
      setError(message(e));
      // One's own component that does not build does not keep the rest of
      // the page from being edited.
      if (!now.current.info) await open({}).catch(() => undefined);
    } finally {
      setBuiltFrom(from);
      setUpdating(false);
    }
  }
  useEffect(() => void build(), []);
  const stale = builtFrom !== null && builtFrom !== source;
  // Leaving the component or source editor brings the canvas up to date.
  useEffect(() => {
    if ((mode === "build" || mode === "styles") && stale && !updating)
      void build();
  }, [mode]);

  useEffect(() => {
    if (!info) return;
    const relay = appRelay(info);
    const context = {
      user: info.user,
      workspace: info.workspace,
      url: { path: "/apps/" + info.path, query: {} },
    };
    const listen = async (e: MessageEvent) => {
      const d = e.data;
      if (e.source !== frame.current?.contentWindow || !d || d.wmi !== 1)
        return;
      if (typeof d.op === "string") {
        const reply =
          d.op === "context"
            ? { ok: true, result: context }
            : d.op === "url"
              ? { ok: true }
              : d.op === "link"
                ? (setNotice("The app opens " + String(d.href) + " here."),
                  { ok: true })
                : d.op === "query"
                  ? await postApp(`/api/apps/${app.id}/query`, {
                      kind: d.kind,
                      target: d.target,
                      args: d.args ?? {},
                    }).catch((e) => ({ ok: false, error: message(e) }))
                  : await relay(d);
        frame.current?.contentWindow?.postMessage(
          { wmi: 1, id: d.id, ...reply },
          "*",
        );
        return;
      }
      switch (d.edit) {
        case "ready":
          ready.current = true;
          setOwn(Array.isArray(d.custom) ? d.custom : []);
          load();
          break;
        case "changed":
          now.current.selected = d.selected ?? "";
          setSelected(d.selected ?? "");
          if (d.selected) setSide("component");
          commit({ ...now.current.work, def: d.def }, "", true);
          break;
        case "selected":
          choose(d.id ?? "", false);
          break;
        case "state":
          setSnapshot(d.state ?? {});
          setErrors(d.errors ?? {});
          break;
        case "undo":
          run.current.undo();
          break;
        case "redo":
          run.current.redo();
      }
    };
    addEventListener("message", listen);
    return () => removeEventListener("message", listen);
  }, [info]);
  useEffect(load, [live]);

  const loadBuilds = () =>
    api<Build[]>(`/apps/${app.id}/builds`)
      .then(setBuilds)
      .catch(() => undefined);
  useEffect(() => {
    if (settings) void loadBuilds();
  }, [settings]);
  useLive([`api:/apps/${app.id}`], () => settings && void loadBuilds());

  // The types of the app's backends and tables, for its own components.
  useEffect(() => {
    if (mode !== "components" && mode !== "code") return;
    const timer = setTimeout(() => {
      api<{ types: string }>("/apps/types", "POST", {
        files,
        tables: app.tables.map((t) => t.name),
      })
        .then((t) => setTypes(t.types))
        .catch(() => undefined);
      void import("../../actions/CodeEditor").then((m) => m.syncModels(files));
    }, 500);
    return () => clearTimeout(timer);
  }, [mode, rest, app.tables]);

  async function act(label: string, action: () => Promise<void>) {
    setBusy(label);
    setError("");
    setNotice("");
    try {
      await action();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  const take = (out: App) => {
    setApp(out);
    onChanged();
  };
  const save = (next: App = app) =>
    act("save", async () => {
      if (appJSON !== null) throw new Error("page.json is not valid yet");
      take(
        await api<App>(`/apps/${app.id}`, "PUT", {
          name: next.name,
          description: next.description,
          path: next.path,
          files,
          access: next.access,
          runAs: next.runAs,
          settings: next.settings,
          tables: next.tables,
          version: app.version,
        }),
      );
      setNotice("App saved.");
    });
  const preview = () =>
    act("preview", async () => {
      const id = await queueBuild(`/apps/${app.id}/preview`, { files });
      await finished(app.id, id);
      setPreviewing(id);
    });
  const deploy = () =>
    act("deploy", async () => {
      const id = await queueBuild(`/apps/${app.id}/deploy`, {
        version: app.version,
      });
      const b = await finished(app.id, id);
      take(await api<App>(`/apps/${app.id}`));
      setNotice(`Deployed version ${b.version}.`);
    });

  // Dragging from the list on the left: the pointer stays with the button
  // that was pressed, and the canvas is told where it is.
  function drag(e: ReactPointer<HTMLButtonElement>, type: string) {
    if (e.button !== 0 || live) return;
    const button = e.currentTarget;
    const x0 = e.clientX,
      y0 = e.clientY,
      pointer = e.pointerId;
    let moved = false;
    button.setPointerCapture(pointer);
    // The canvas is another page: while something is dragged over it, the
    // pointer must keep belonging to this one.
    frame.current?.style.setProperty("pointer-events", "none");
    const at = (m: PointerEvent) => {
      const box = frame.current?.getBoundingClientRect();
      if (
        !box ||
        m.clientX < box.left ||
        m.clientX > box.right ||
        m.clientY < box.top ||
        m.clientY > box.bottom
      )
        return null;
      return { x: m.clientX - box.left, y: m.clientY - box.top };
    };
    const move = (m: PointerEvent) => {
      if (!moved && Math.hypot(m.clientX - x0, m.clientY - y0) < 5) return;
      moved = true;
      button.dataset.dragging = "true";
      const p = at(m);
      post(p ? { edit: "drag", type, ...p } : { edit: "cancel" });
    };
    const end = (m?: PointerEvent) => {
      button.removeEventListener("pointermove", move);
      button.removeEventListener("pointerup", end);
      button.removeEventListener("pointercancel", stop);
      removeEventListener("keydown", key, true);
      if (button.hasPointerCapture(pointer))
        button.releasePointerCapture(pointer);
      delete button.dataset.dragging;
      frame.current?.style.removeProperty("pointer-events");
      if (!moved) return;
      const p = m && at(m);
      post(p ? { edit: "drop", type, ...p } : { edit: "cancel" });
      // The click that ends a drag adds nothing more.
      button.addEventListener("click", (c) => c.stopPropagation(), {
        once: true,
        capture: true,
      });
      setTimeout(() => (skip.current = false), 0);
      skip.current = true;
    };
    const stop = () => end();
    const key = (k: KeyboardEvent) => {
      if (k.key === "Escape") end();
    };
    button.addEventListener("pointermove", move);
    button.addEventListener("pointerup", end);
    button.addEventListener("pointercancel", stop);
    addEventListener("keydown", key, true);
  }
  const skip = useRef(false);

  const word = find.trim().toLowerCase();
  const palette: [string, [string, string][]][] = [
    ...groups.map(([g, title]): [string, [string, string][]] => [
      title,
      [...specs.values()]
        .filter((s) => s.group === g)
        .map((s): [string, string] => [s.type, s.name]),
    ]),
    [
      "Yours",
      own.map((o): [string, string] => [customPrefix + o.name, o.name]),
    ],
  ];
  const draft: Draft = {
    name: app.name,
    description: app.description,
    files,
    framework: app.framework,
    path: app.path,
  };
  const setFiles = (
    f:
      | Record<string, string>
      | ((f: Record<string, string>) => Record<string, string>),
  ) => {
    const next = typeof f === "function" ? f(files) : f;
    const { [APP]: raw = "", [CSS]: css = "", ...others } = next;
    if (JSON.stringify(sorted(others)) !== source) setRest(others);
    const parsed = parseDefinition(raw);
    if (raw !== files[APP] && parsed.error) return setAppJSON(raw);
    if (raw !== files[APP] || css !== now.current.work.css)
      commit(
        { def: raw !== files[APP] ? parsed.def : work.def, css },
        "source",
      );
  };

  if (settings)
    return (
      <AppSettingsPage
        app={app}
        builds={builds}
        servers={servers}
        secrets={secrets}
        busy={busy === "save"}
        error={error}
        notice={notice}
        onBack={() => setSettings(false)}
        onSave={save}
        onChanged={take}
        onDeleted={onDeleted}
      />
    );
  return (
    <div className="va-page">
      <OpenView name="Apps/Builder" />
      <header className="va-title">
        <button
          type="button"
          className="va-icon"
          aria-label="Back to Apps"
          title="Back to Apps"
          onClick={async () => {
            if (
              !dirty ||
              (await confirmAction({
                title: "Leave Without Saving?",
                body: `Changes to ${app.name} since version ${app.version} are lost.`,
                confirmLabel: "Leave Without Saving",
                danger: true,
              }))
            )
              onBack();
          }}
        >
          <ArrowLeft size={18} aria-hidden="true" />
        </button>
        <div>
          <h1>{app.name}</h1>
          <p className="muted" aria-label="App status">
            Drag-and-drop app, version {app.version}
            {app.deployed
              ? `, deployed version ${app.deployed.version}`
              : ", not deployed"}
            {dirty ? ", unsaved changes" : ""}
          </p>
        </div>
        <button type="button" onClick={() => setSettings(true)}>
          <Settings2 size={16} aria-hidden="true" /> Settings
        </button>
        <Button
          type="button"
          busy={busy === "preview"}
          busyLabel="Building…"
          disabled={!!busy}
          onClick={() => void preview()}
        >
          <Eye size={16} aria-hidden="true" /> Preview
        </Button>
        <Button
          type="button"
          busy={busy === "save"}
          busyLabel="Saving…"
          disabled={!!busy || !dirty}
          onClick={() => void save()}
        >
          <Save size={16} aria-hidden="true" /> Save
        </Button>
        <Button
          type="button"
          className="primary"
          busy={busy === "deploy"}
          busyLabel="Deploying…"
          disabled={!!busy || dirty}
          title={dirty ? "Save the app first" : undefined}
          onClick={() => void deploy()}
        >
          <Rocket size={16} aria-hidden="true" /> Deploy
        </Button>
      </header>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <div
        className="va-frame"
        data-mode={mode}
        onKeyDown={(e) => {
          if (!(e.ctrlKey || e.metaKey)) return;
          const key = e.key.toLowerCase();
          if (key === "s") {
            e.preventDefault();
            if (dirty && !busy) void save();
          }
          // Text fields undo what was typed in them by themselves.
          if (
            (e.target as HTMLElement).closest("input, textarea, .monaco-editor")
          )
            return;
          if (key === "z" || key === "y") {
            e.preventDefault();
            if (key === "y" || e.shiftKey) redo();
            else undo();
          }
        }}
      >
        <div className="va-tools">
          <div className="va-modes" role="group" aria-label="What to edit">
            {modes.map(([m, l]) => (
              <button
                key={m}
                type="button"
                aria-pressed={mode === m}
                onClick={() => setMode(m)}
              >
                {l}
              </button>
            ))}
          </div>
          <span className="va-gap" />
          {updating && (
            <span className="muted small" role="status">
              Building the page…
            </span>
          )}
          {aiShown && (
            <button
              type="button"
              aria-pressed={aiOpen}
              onClick={() => setAiOpen(!aiOpen)}
            >
              <Sparkles size={16} aria-hidden="true" /> AI
            </button>
          )}
          <button
            type="button"
            aria-pressed={live}
            title="Use the app as it will be, without leaving the builder"
            onClick={() => setLive(!live)}
          >
            {live ? (
              <SquarePen size={16} aria-hidden="true" />
            ) : (
              <MousePointerClick size={16} aria-hidden="true" />
            )}{" "}
            {live ? "Edit" : "Try It"}
          </button>
          <button
            type="button"
            className="va-icon"
            aria-label="Undo"
            title="Undo"
            disabled={!past.current.length}
            onClick={undo}
          >
            <Undo2 size={18} aria-hidden="true" />
          </button>
          <button
            type="button"
            className="va-icon"
            aria-label="Redo"
            title="Redo"
            disabled={!future.current.length}
            onClick={redo}
          >
            <Redo2 size={18} aria-hidden="true" />
          </button>
          <button
            type="button"
            className="va-icon"
            aria-label="Desktop Width"
            title="Desktop Width"
            aria-pressed={!phone}
            onClick={() => setPhone(false)}
          >
            <Monitor size={18} aria-hidden="true" />
          </button>
          <button
            type="button"
            className="va-icon"
            aria-label="Phone Width"
            title="Phone Width"
            aria-pressed={phone}
            onClick={() => setPhone(true)}
          >
            <Smartphone size={18} aria-hidden="true" />
          </button>
        </div>
        <div
          className="va-panes"
          data-ai={aiOpen && aiShown ? "true" : undefined}
        >
          {mode === "build" && (
            <div
              className="va-palette"
              role="group"
              aria-label="Components to add"
            >
              <input
                type="search"
                aria-label="Find a Component"
                placeholder="Find a component"
                value={find}
                onChange={(e) => setFind(e.target.value)}
              />
              {palette.map(([title, list]) => {
                const shown = list.filter(([, n]) =>
                  n.toLowerCase().includes(word),
                );
                return (
                  shown.length > 0 && (
                    <section key={title} aria-label={title}>
                      <h3>{title}</h3>
                      <div>
                        {shown.map(([type, name]) => {
                          const Icon = icons[type] ?? Puzzle;
                          return (
                            <button
                              key={type}
                              type="button"
                              disabled={live || !info}
                              onPointerDown={(e) => drag(e, type)}
                              onClick={() => {
                                if (!skip.current) post({ edit: "add", type });
                              }}
                            >
                              <Icon size={18} aria-hidden="true" />
                              {name}
                            </button>
                          );
                        })}
                      </div>
                    </section>
                  )
                );
              })}
            </div>
          )}
          {mode === "styles" && (
            <div className="va-css">
              <h3>CSS for the Whole App</h3>
              <p className="muted small">
                Set the app's colors and corners as variables, or style one
                component as #{work.def.components[0]?.id ?? "name"}.
              </p>
              <Suspense
                fallback={
                  <LoadingPlaceholder
                    label="Loading the editor…"
                    kind="detail"
                  />
                }
              >
                <CodeEditor
                  label="CSS for the whole app"
                  value={work.css}
                  language="css"
                  declarations=""
                  onChange={(css) => {
                    if (css !== now.current.work.css)
                      commit({ ...now.current.work, css }, "css");
                  }}
                />
              </Suspense>
            </div>
          )}
          {/* The canvas stays loaded behind the source views. */}
          <div
            className="va-canvas"
            data-phone={phone ? "true" : undefined}
            hidden={!!proposal || mode === "code" || mode === "components"}
          >
            {info ? (
              <iframe
                key={info.build}
                ref={frame}
                title={"The page of " + app.name}
                src={`/app-files/${encodeURIComponent(info.path)}/${info.build}/?edit=1`}
                sandbox="allow-scripts allow-forms allow-modals"
              />
            ) : (
              <LoadingPlaceholder label="Building the page…" kind="detail" />
            )}
          </div>
          {mode === "components" && !proposal && (
            <OwnComponents
              files={rest}
              setFiles={setRest}
              types={types}
              own={own}
              busy={updating}
              stale={stale}
              onUpdate={() => void build()}
            />
          )}
          {mode === "code" && !proposal && (
            <div className="apps-code va-code">
              <Files
                files={files}
                file={file in files ? file : APP}
                types={types}
                setFiles={setFiles}
                setFile={setFile}
                locked={[APP, CSS]}
              />
            </div>
          )}
          {proposal && (
            <div className="va-proposal">
              <ProposedChange
                proposal={proposal}
                draft={draft}
                onAccept={(p) => {
                  setProposal(null);
                  if (p.files) setFiles(p.files);
                }}
              />
            </div>
          )}
          {aiOpen && aiShown ? (
            <aside className="va-side" aria-label="AI">
              <AIPanel
                workspaceId={app.workspaceId}
                kind="app"
                itemId={app.id}
                draft={draft}
                onProposal={setProposal}
                onOpenSession={onOpenSession}
                onClose={() => setAiOpen(false)}
              />
            </aside>
          ) : (
            mode === "build" && (
              <aside className="va-side" aria-label="Settings of the page">
                <div className="va-tabs" role="tablist" aria-label="Show">
                  {(
                    [
                      ["component", "Component"],
                      ["state", "State"],
                    ] as const
                  ).map(([s, l]) => (
                    <button
                      key={s}
                      type="button"
                      role="tab"
                      aria-selected={side === s}
                      tabIndex={side === s ? 0 : -1}
                      onKeyDown={tabKeys}
                      onClick={() => setSide(s)}
                    >
                      {l}
                    </button>
                  ))}
                </div>
                {side === "state" ? (
                  <StatePanel
                    def={work.def}
                    snapshot={snapshot}
                    onChange={change}
                  />
                ) : (
                  <Inspector
                    def={work.def}
                    selected={selected}
                    own={own}
                    snapshot={snapshot}
                    errors={errors}
                    onChange={change}
                    onSelect={choose}
                    onDuplicate={(id) => {
                      const next = duplicate(work.def, id);
                      change(next.def, undefined, next.id);
                    }}
                    onRemove={(id) =>
                      change(remove(work.def, id), undefined, "")
                    }
                  />
                )}
              </aside>
            )
          )}
        </div>
        {mode === "build" && !proposal && (
          <DataDock
            workspace={app.workspaceId}
            def={work.def}
            snapshot={snapshot}
            backends={app.backends ?? []}
            tables={app.tables.map((t) => t.name)}
            chosen={query}
            setChosen={setQuery}
            onChange={change}
            onRun={(id) => post({ edit: "run", query: id })}
          />
        )}
      </div>
      {previewing && (
        <Modal
          title={`Preview: ${app.name}`}
          onClose={() => setPreviewing("")}
          wide
        >
          <iframe
            className="apps-preview"
            title={"Preview of " + app.name}
            src={`/apps/${app.path}?preview=${previewing}&bare=1`}
          />
        </Modal>
      )}
    </div>
  );
}

const sorted = (files: Record<string, string>) =>
  Object.fromEntries(
    Object.entries(files).sort(([a], [b]) => (a < b ? -1 : 1)),
  );
