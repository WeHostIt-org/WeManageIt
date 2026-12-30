// Draws a drag-and-drop app from its definition: as people use it, or as
// the editor's canvas (?edit=1), where the page around it sends the
// definition and hears what changed.
import {
  Component as ReactComponent,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentType,
  type CSSProperties,
  type PointerEvent as ReactPointer,
  type ReactNode,
} from "react";
import { createRoot } from "react-dom/client";
import { callHost } from "wmi";
import {
  COLUMNS,
  Engine,
  add,
  brief,
  customPrefix,
  duplicate,
  isContainer,
  place,
  remove,
  rename,
  specs,
  within,
  type Component,
  type Context,
  type Definition,
} from "./engine";
import { views } from "./components";
import base from "./runtime.css";

type Custom = Record<
  string,
  {
    default?: ComponentType<Record<string, unknown>>;
    inputs?: Record<string, string>;
    outputs?: string[];
    events?: string[];
  }
>;
type Toast = { id: number; text: string; tone: string };
// Drop is where a dragged component would land.
type Drop = {
  parent?: string;
  slot: number;
  x: number;
  y: number;
  w: number;
  h: number;
};

const ROW = 28,
  GAP = 12;
const styled: Record<string, string> = {
  color: "color",
  background: "background",
  borderColor: "borderColor",
  borderWidth: "borderWidth",
  radius: "borderRadius",
  padding: "padding",
  fontSize: "fontSize",
  fontWeight: "fontWeight",
  align: "textAlign",
  shadow: "boxShadow",
};
const lengths = new Set(["borderWidth", "radius", "padding", "fontSize"]);

function styleOf(c: Component): CSSProperties | undefined {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(c.style ?? {})) {
    if (!styled[k] || !v) continue;
    out[styled[k]] = lengths.has(k) && /^\d+(\.\d+)?$/.test(v) ? v + "px" : v;
  }
  if (out.borderColor || out.borderWidth) {
    out.borderStyle = "solid";
    out.borderWidth ??= "1px";
  }
  return Object.keys(out).length ? (out as CSSProperties) : undefined;
}

// Boundary keeps one component that breaks from taking the app with it.
class Boundary extends ReactComponent<
  { name: string; again: number; children: ReactNode },
  { error: string }
> {
  state = { error: "" };
  static getDerivedStateFromError(e: unknown) {
    return { error: e instanceof Error ? e.message : String(e) };
  }
  componentDidUpdate(before: { again: number }) {
    if (before.again !== this.props.again && this.state.error)
      this.setState({ error: "" });
  }
  render() {
    return this.state.error ? (
      <div className="wv-problem" role="alert">
        {this.props.name}: {this.state.error}
      </div>
    ) : (
      this.props.children
    );
  }
}

type Editor = {
  selected: string;
  drop: Drop | null;
  dragged: string;
  down: (e: ReactPointer, c: Component) => void;
  resize: (e: ReactPointer, c: Component) => void;
  revision: number;
};

function Item({
  engine,
  custom,
  c,
  editor,
}: {
  engine: Engine;
  custom: Custom;
  c: Component;
  editor?: Editor;
}) {
  const shown = engine.shown(c);
  if (!shown && !editor) return null;
  const grid = (slot = 0) => (
    <Grid
      engine={engine}
      custom={custom}
      parent={c.id}
      slot={slot}
      editor={editor}
    />
  );
  let body: ReactNode;
  if (c.type.startsWith(customPrefix)) {
    const name = c.type.slice(customPrefix.length);
    const Own = custom[name]?.default;
    const props = Object.fromEntries(
      Object.keys(c.props ?? {}).map((k) => [k, engine.prop(c, k)]),
    );
    body = Own ? (
      <Own
        {...props}
        id={c.id}
        set={(output: string, value: unknown) =>
          engine.setLocal(c.id, output, value)
        }
        emit={(event: string, detail?: unknown) =>
          void engine.emit(c.id, event, detail)
        }
      />
    ) : (
      <div className="wv-problem">
        components/{name}.tsx has no default export, or is missing
      </div>
    );
  } else {
    const View = views[c.type];
    body = View ? (
      <View engine={engine} c={c} grid={grid} editing={!!editor} />
    ) : (
      <div className="wv-problem">There is no component {c.type}</div>
    );
  }
  const selected = editor?.selected === c.id;
  const dialog = c.type === "dialog";
  if (dialog && !editor) return <div id={c.id}>{body}</div>;
  return (
    <div
      id={c.id}
      className={
        "wv-item wv-is-" +
        c.type.replace(":", "-") +
        (selected ? " selected" : "") +
        (editor && !shown ? " hidden" : "") +
        (editor?.dragged === c.id ? " dragged" : "")
      }
      data-component={editor ? c.id : undefined}
      data-top={editor && c.y === 0 && c.parent ? true : undefined}
      tabIndex={editor ? 0 : undefined}
      aria-label={editor ? c.id : undefined}
      style={
        {
          gridColumn: `${c.x + 1} / span ${c.w}`,
          gridRow: `${c.y + 1} / span ${c.h}`,
          "--tall": `${c.h * (ROW + GAP) - GAP}px`,
          ...(dialog ? { height: c.h * (ROW + GAP) - GAP } : {}),
        } as CSSProperties
      }
      onPointerDown={editor ? (e) => editor.down(e, c) : undefined}
    >
      <div className="wv-body" style={styleOf(c)}>
        <Boundary name={c.id} again={editor?.revision ?? 0}>
          {body}
        </Boundary>
      </div>
      {selected && (
        <>
          <span className="wv-tag">{c.id}</span>
          <span
            className="wv-corner"
            onPointerDown={(e) => editor!.resize(e, c)}
          />
        </>
      )}
    </div>
  );
}

function Grid({
  engine,
  custom,
  parent = "",
  slot = 0,
  editor,
}: {
  engine: Engine;
  custom: Custom;
  parent?: string;
  slot?: number;
  editor?: Editor;
}) {
  const items = engine.def.components
    .filter(
      (c) =>
        (c.parent ?? "") === parent &&
        (c.slot ?? 0) === slot &&
        c.type !== "dialog",
    )
    .sort((a, b) => a.y - b.y || a.x - b.x);
  const drop = editor?.drop;
  const here =
    drop && (drop.parent ?? "") === parent && drop.slot === slot ? drop : null;
  return (
    <div className="wv-grid" data-grid={parent} data-slot={slot}>
      {editor && (
        <div className="wv-columns" aria-hidden="true">
          {Array.from({ length: COLUMNS }, (_, i) => (
            <i key={i} />
          ))}
        </div>
      )}
      {items.map((c) => (
        <Item
          key={c.id}
          engine={engine}
          custom={custom}
          c={c}
          editor={editor}
        />
      ))}
      {editor && !parent && items.length === 0 && !here && (
        <div className="wv-hint">Drag a component here</div>
      )}
      {here && (
        <div
          className="wv-ghost"
          style={{
            gridColumn: `${here.x + 1} / span ${here.w}`,
            gridRow: `${here.y + 1} / span ${here.h}`,
          }}
        />
      )}
    </div>
  );
}

const Dialogs = ({
  engine,
  custom,
  editor,
}: {
  engine: Engine;
  custom: Custom;
  editor?: Editor;
}) => {
  const list = engine.def.components.filter((c) => c.type === "dialog");
  return list.map((c) => (
    <div key={c.id}>
      {editor && <p className="wv-below">Dialog: {c.id}</p>}
      <Item engine={engine} custom={custom} c={c} editor={editor} />
    </div>
  ));
};

const Toasts = ({ list }: { list: Toast[] }) => (
  <div className="wv-toasts" role="status">
    {list.map((t) => (
      <div key={t.id} className={t.tone}>
        {t.text}
      </div>
    ))}
  </div>
);

const send = (message: Record<string, unknown>) =>
  window.parent.postMessage({ wmi: 1, ...message }, "*");

function makeEngine(
  def: Definition,
  context: Context,
  toast: (text: string, tone: string) => void,
  editing: boolean,
) {
  return new Engine(def, context, {
    runQuery: (q, args) =>
      q.kind === "backend"
        ? callHost({ op: "backend", name: q.target, args })
        : q.kind === "table"
          ? callHost({
              op: "table",
              table: q.target,
              action: "select",
              query: args,
            })
          : callHost({
              op: "query",
              name: q.id,
              args,
              // The editor runs what it shows, saved or not.
              ...(editing ? { kind: q.kind, target: q.target } : {}),
            }),
    setUrl: (query) => void callHost({ op: "url", query }).catch(() => {}),
    message: toast,
    openLink: (href) => {
      if (/^(https?:|mailto:|\/)/i.test(href))
        void callHost({ op: "link", href }).catch(() => {});
      else toast("This is not an address: " + href, "bad");
    },
  });
}

function useToasts() {
  const [list, setList] = useState<Toast[]>([]);
  const next = useRef(0);
  const toast = (text: string, tone: string) => {
    const id = ++next.current;
    setList((l) => [...l.slice(-3), { id, text, tone }]);
    setTimeout(() => setList((l) => l.filter((t) => t.id !== id)), 6000);
  };
  return [list, toast] as const;
}

function useTheme(theme?: string) {
  useEffect(() => {
    const dark = matchMedia("(prefers-color-scheme: dark)");
    const apply = () =>
      (document.documentElement.dataset.theme =
        theme === "dark" || (theme === "auto" && dark.matches)
          ? "dark"
          : "light");
    apply();
    dark.addEventListener("change", apply);
    return () => dark.removeEventListener("change", apply);
  }, [theme]);
}

const useVersion = (engine: Engine) =>
  useSyncExternalStore(engine.subscribe, () => engine.version);

function componentCSS(def: Definition) {
  // A component's own CSS applies inside it: & is the component.
  return def.components
    .filter((c) => c.css?.trim())
    .map((c) => `#${c.id} {\n${c.css}\n}`)
    .join("\n");
}

function Live({
  def,
  css,
  custom,
  context,
}: {
  def: Definition;
  css: string;
  custom: Custom;
  context: Context;
}) {
  const [toasts, toast] = useToasts();
  const [engine] = useState(() => makeEngine(def, context, toast, false));
  useVersion(engine);
  useTheme(def.theme);
  useEffect(() => {
    void engine.start();
    // A report waits until nothing loads any more.
    let quiet = 0;
    const timer = setInterval(() => {
      quiet = engine.busy ? 0 : quiet + 1;
      if (quiet < 3) return;
      clearInterval(timer);
      send({ ready: true, height: document.documentElement.scrollHeight });
    }, 200);
    return () => clearInterval(timer);
  }, [engine]);
  return (
    <div className="wv-app">
      <style>{css + "\n" + componentCSS(def)}</style>
      <Grid engine={engine} custom={custom} />
      <Dialogs engine={engine} custom={custom} />
      <Toasts list={toasts} />
    </div>
  );
}

// cellAt finds the grid under a point and the cell in it, skipping the
// component that is being dragged and what is in it.
function cellAt(def: Definition, x: number, y: number, moving?: string) {
  for (const el of document.elementsFromPoint(x, y)) {
    const grid = (el as HTMLElement).closest<HTMLElement>("[data-grid]");
    if (!grid) continue;
    const parent = grid.dataset.grid || undefined;
    if (moving && parent && within(def.components, parent, moving)) continue;
    const box = grid.getBoundingClientRect();
    const column = (box.width + GAP) / COLUMNS;
    return {
      parent,
      slot: Number(grid.dataset.slot) || 0,
      x: (x - box.left) / column,
      y: (y - box.top) / (ROW + GAP),
      column,
    };
  }
  return null;
}

function Canvas({ custom, context }: { custom: Custom; context: Context }) {
  const [toasts, toast] = useToasts();
  const [engine] = useState(() =>
    makeEngine(
      { version: 1, components: [], queries: [], state: {} },
      context,
      toast,
      true,
    ),
  );
  const [css, setCss] = useState(""),
    [selected, setSelected] = useState(""),
    [live, setLive] = useState(false),
    [loaded, setLoaded] = useState(false),
    [drop, setDrop] = useState<Drop | null>(null),
    [dragged, setDragged] = useState(""),
    [revision, setRevision] = useState(0);
  const version = useVersion(engine);
  useTheme(engine.def.theme);
  const latest = useRef({ selected, drop });
  latest.current = { selected, drop };
  const dropping = (d: Drop | null) => {
    latest.current.drop = d;
    setDrop(d);
  };

  const choose = (id: string) => {
    setSelected(id);
    latest.current.selected = id;
    send({ edit: "selected", id });
  };
  const change = (def: Definition, id = latest.current.selected) => {
    engine.edit(def);
    setRevision((n) => n + 1);
    setSelected(id);
    latest.current.selected = id;
    send({ edit: "changed", def, selected: id });
  };

  useEffect(() => {
    const target = (type: string, x: number, y: number): Drop | null => {
      const cell = cellAt(engine.def, x, y);
      if (!cell) return null;
      const spec = specs.get(type);
      const w = Math.min(COLUMNS, spec?.w ?? 6);
      return {
        parent: type === "dialog" ? undefined : cell.parent,
        slot: cell.slot,
        w,
        h: spec?.h ?? 5,
        x: Math.max(0, Math.min(COLUMNS - w, Math.floor(cell.x - 0.5))),
        y: Math.max(0, Math.floor(cell.y)),
      };
    };
    const listen = (e: MessageEvent) => {
      const d = e.data;
      if (e.source !== window.parent || !d || d.wmi !== 1 || !d.edit) return;
      switch (d.edit) {
        case "load":
          engine.edit(d.def);
          setCss(d.css ?? "");
          setLive(!!d.live);
          setRevision((n) => n + 1);
          if (typeof d.selected === "string") {
            setSelected(d.selected);
            latest.current.selected = d.selected;
          }
          setLoaded(true);
          break;
        case "drag":
          dropping(target(d.type, d.x, d.y));
          break;
        case "drop": {
          const to = target(d.type, d.x, d.y);
          dropping(null);
          if (!to) break;
          const next = add(engine.def, d.type, to);
          change(
            {
              ...next.def,
              components: place(next.def.components, next.id, {
                w: to.w,
                h: to.h,
                ...(d.type === "dialog" ? {} : { x: to.x, y: to.y }),
              }),
            },
            next.id,
          );
          break;
        }
        case "cancel":
          dropping(null);
          break;
        case "add": {
          // Into the chosen container, or beside the chosen component.
          const at = engine.component(latest.current.selected);
          const into = at && isContainer(at.type) ? at.id : at?.parent;
          const slot =
            at && at.id === into
              ? at.type === "tabs"
                ? Number(engine.output(at.id, "active")) || 0
                : 0
              : (at?.slot ?? 0);
          const next = add(engine.def, d.type, { parent: into, slot });
          change(next.def, next.id);
          setTimeout(
            () =>
              document
                .getElementById(next.id)
                ?.scrollIntoView({ block: "nearest" }),
            50,
          );
          break;
        }
        case "remove":
          change(remove(engine.def, d.id), "");
          break;
        case "duplicate": {
          const next = duplicate(engine.def, d.id);
          change(next.def, next.id);
          break;
        }
        case "rename":
          change(
            rename(engine.def, d.from, d.to),
            latest.current.selected === d.from ? d.to : undefined,
          );
          break;
        case "run":
          void engine.run(d.query).catch(() => undefined);
      }
    };
    addEventListener("message", listen);
    send({
      edit: "ready",
      custom: Object.entries(custom).map(([name, m]) => ({
        name,
        inputs: m.inputs ?? {},
        outputs: m.outputs ?? [],
        events: m.events ?? [],
      })),
    });
    return () => removeEventListener("message", listen);
  }, []);

  // What runs when the page opens runs once the editor sent the app.
  useEffect(() => {
    if (loaded) void engine.start();
  }, [loaded]);

  useEffect(() => {
    if (!loaded) return;
    const timer = setTimeout(() => {
      const errors: Record<string, Record<string, string>> = {};
      for (const c of engine.def.components)
        for (const name of Object.keys(c.props ?? {})) {
          const error = engine.propError(c, name);
          if (error) (errors[c.id] ??= {})[name] = error;
        }
      send({ edit: "state", state: brief(engine.snapshot()), errors });
    }, 120);
    return () => clearTimeout(timer);
  }, [version, loaded, revision]);

  // Moving and resizing follow the pointer until it is let go; Escape
  // puts everything back.
  function track(
    e: ReactPointer,
    move: (x: number, y: number) => void,
    done: (moved: boolean) => void,
  ) {
    const el = e.currentTarget as HTMLElement;
    const id = e.pointerId,
      x0 = e.clientX,
      y0 = e.clientY;
    let moved = false;
    el.setPointerCapture(id);
    const onMove = (m: PointerEvent) => {
      // Let go outside this frame, which may not have been told.
      if (!m.buttons) return end(true);
      if (!moved && Math.hypot(m.clientX - x0, m.clientY - y0) < 5) return;
      moved = true;
      move(m.clientX, m.clientY);
    };
    const end = (keep: boolean) => {
      el.removeEventListener("pointermove", onMove);
      el.removeEventListener("pointerup", up);
      el.removeEventListener("pointercancel", cancel);
      removeEventListener("keydown", key, true);
      if (el.hasPointerCapture(id)) el.releasePointerCapture(id);
      done(keep && moved);
    };
    const up = () => end(true),
      cancel = () => end(false),
      key = (k: KeyboardEvent) => {
        if (k.key === "Escape") {
          k.stopPropagation();
          end(false);
        }
      };
    el.addEventListener("pointermove", onMove);
    el.addEventListener("pointerup", up);
    el.addEventListener("pointercancel", cancel);
    addEventListener("keydown", key, true);
  }

  const editor: Editor | undefined = live
    ? undefined
    : {
        selected,
        drop,
        dragged,
        revision,
        down: (e, c) => {
          if (e.button !== 0) return;
          e.stopPropagation();
          (e.currentTarget as HTMLElement).focus({ preventScroll: true });
          choose(c.id);
          // A tab opens with a click, also here.
          if ((e.target as HTMLElement).closest("[role=tablist]")) return;
          if (c.type === "dialog") return;
          const box = (e.currentTarget as HTMLElement).getBoundingClientRect();
          const dx = e.clientX - box.left,
            dy = e.clientY - box.top;
          track(
            e,
            (x, y) => {
              setDragged(c.id);
              const cell = cellAt(engine.def, x, y, c.id);
              if (!cell) return dropping(null);
              dropping({
                parent: cell.parent,
                slot: cell.slot,
                w: c.w,
                h: c.h,
                x: Math.max(
                  0,
                  Math.min(
                    COLUMNS - c.w,
                    Math.round(cell.x - dx / cell.column),
                  ),
                ),
                y: Math.max(0, Math.round(cell.y - dy / (ROW + GAP))),
              });
            },
            (moved) => {
              const to = latest.current.drop;
              setDragged("");
              dropping(null);
              if (moved && to)
                change(
                  {
                    ...engine.def,
                    components: place(engine.def.components, c.id, {
                      parent: to.parent,
                      slot: to.slot,
                      x: to.x,
                      y: to.y,
                    }),
                  },
                  c.id,
                );
            },
          );
        },
        resize: (e, c) => {
          if (e.button !== 0) return;
          e.stopPropagation();
          const box = document.getElementById(c.id)!.getBoundingClientRect();
          const column = (box.width + GAP) / c.w;
          track(
            e,
            (x, y) =>
              dropping({
                // A dialog is in no grid, so nothing is drawn for it.
                parent: c.type === "dialog" ? c.id + "/" : c.parent,
                slot: c.slot ?? 0,
                x: c.x,
                y: c.y,
                w: Math.max(
                  1,
                  Math.min(
                    COLUMNS - c.x,
                    Math.round((x - box.left + GAP) / column),
                  ),
                ),
                h: Math.max(1, Math.round((y - box.top + GAP) / (ROW + GAP))),
              }),
            (moved) => {
              const to = latest.current.drop;
              dropping(null);
              if (moved && to)
                change(
                  {
                    ...engine.def,
                    components: place(engine.def.components, c.id, {
                      w: to.w,
                      h: to.h,
                    }),
                  },
                  c.id,
                );
            },
          );
        },
      };

  function keys(e: React.KeyboardEvent) {
    const mod = e.ctrlKey || e.metaKey;
    if (mod && ["z", "y"].includes(e.key.toLowerCase())) {
      e.preventDefault();
      send({
        edit: e.key.toLowerCase() === "y" || e.shiftKey ? "redo" : "undo",
      });
      return;
    }
    if (live) return;
    const el = (e.target as HTMLElement).closest<HTMLElement>(
      "[data-component]",
    );
    const c = el && engine.component(el.dataset.component!);
    if (!c) return;
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      return choose(c.id);
    }
    if (e.key === "Delete" || e.key === "Backspace") {
      e.preventDefault();
      return change(remove(engine.def, c.id), "");
    }
    if (mod && e.key.toLowerCase() === "d") {
      e.preventDefault();
      const next = duplicate(engine.def, c.id);
      return change(next.def, next.id);
    }
    const by = {
      ArrowLeft: [-1, 0],
      ArrowRight: [1, 0],
      ArrowUp: [0, -1],
      ArrowDown: [0, 1],
    }[e.key];
    if (!by) return;
    e.preventDefault();
    // Arrows move a component, and with Shift they size it.
    change(
      {
        ...engine.def,
        components: place(
          engine.def.components,
          c.id,
          e.shiftKey
            ? { w: c.w + by[0], h: c.h + by[1] }
            : { x: c.x + by[0], y: c.y + by[1] },
        ),
      },
      c.id,
    );
  }

  return (
    <div
      className={"wv-app" + (live ? "" : " editing")}
      onKeyDown={keys}
      onPointerDown={() => {
        if (!live) choose("");
      }}
    >
      <style>{css + "\n" + componentCSS(engine.def)}</style>
      <Grid engine={engine} custom={custom} editor={editor} />
      <Dialogs engine={engine} custom={custom} editor={editor} />
      <Toasts list={toasts} />
    </div>
  );
}

export function start({
  def,
  css,
  custom,
}: {
  def: Definition;
  css: string;
  custom: Custom;
}) {
  const style = document.createElement("style");
  style.textContent = base;
  document.head.prepend(style);
  const root = createRoot(document.getElementById("app")!);
  const editing = /[?&]edit=1/.test(location.search);
  callHost({ op: "context" }).then(
    (context) =>
      root.render(
        editing ? (
          <Canvas custom={custom} context={context as Context} />
        ) : (
          <Live
            def={def}
            css={css}
            custom={custom}
            context={context as Context}
          />
        ),
      ),
    (e) =>
      root.render(
        <div className="wv-app">
          <div className="wv-problem" role="alert">
            {String(e?.message ?? e)}
          </div>
        </div>,
      ),
  );
}
