// The engine of drag-and-drop apps: the definition kept in page.json, its
// formulas, the state of its components and queries, and the changes the
// editor makes to its layout. It touches no page, so tests run it in Node.
import catalog from "./components.json";

export type Json =
  null | boolean | number | string | Json[] | { [key: string]: Json };
// A bound value is a formula, worked out again whenever anything changes.
export type Value = Json | { expr: string };
export type Step =
  | { do: "run"; query: string }
  | { do: "state"; name: string; value: Value }
  | { do: "message"; text: Value; tone?: string }
  | { do: "open" | "close"; dialog: string }
  | { do: "url"; query: Record<string, Value> }
  | { do: "link"; href: Value }
  | { do: "code"; code: string };
export type Component = {
  id: string;
  type: string;
  // parent is the container it is in, and slot the tab of a Tabs.
  parent?: string;
  slot?: number;
  x: number;
  y: number;
  w: number;
  h: number;
  props?: Record<string, Value>;
  events?: Record<string, Step[]>;
  style?: Record<string, string>;
  css?: string;
  shown?: string;
};
export type Query = {
  id: string;
  // kind is script, flow, backend, table or code (which runs here).
  kind: string;
  // target is the script's or Flow's ID, or the backend's or table's name.
  target?: string;
  code?: string;
  args?: Record<string, Value>;
  onLoad?: boolean;
  onChange?: boolean;
  everySeconds?: number;
  success?: Step[];
  failure?: Step[];
};
export type Definition = {
  version: 1;
  components: Component[];
  queries: Query[];
  state: Record<string, Json>;
  // theme is light (the default), dark, or auto for what the device uses.
  theme?: string;
};
export type PropSpec = {
  name: string;
  label: string;
  kind: string;
  default?: unknown;
  hint?: string;
  options?: string[][];
};
export type Spec = {
  type: string;
  name: string;
  group: string;
  icon: string;
  w: number;
  h: number;
  container?: boolean;
  main?: string;
  props: PropSpec[];
  outputs?: string[];
  events?: string[][];
};
export type Context = {
  user: Record<string, unknown>;
  workspace: Record<string, unknown>;
  url: { path: string; query: Record<string, string> };
};
export type Host = {
  runQuery(query: Query, args: Record<string, unknown>): Promise<unknown>;
  setUrl(query: Record<string, string>): void;
  message(text: string, tone: string): void;
  openLink(href: string): void;
};

export const COLUMNS = 12;
export const specs = new Map(
  (catalog.components as unknown as Spec[]).map((s) => [s.type, s]),
);
// A component of the app's own is "custom:<Name>".
export const customPrefix = "custom:";

export const isExpr = (v: unknown): v is { expr: string } =>
  !!v &&
  typeof v === "object" &&
  !Array.isArray(v) &&
  typeof (v as { expr?: unknown }).expr === "string" &&
  Object.keys(v as object).length === 1;

// ---- Layout ----

const siblings = (list: Component[], c: Component) =>
  list.filter(
    (o) =>
      o.id !== c.id &&
      (o.parent ?? "") === (c.parent ?? "") &&
      (o.slot ?? 0) === (c.slot ?? 0) &&
      o.type !== "dialog",
  );
const overlaps = (a: Component, b: Component) =>
  a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

export function isContainer(type: string) {
  return !!specs.get(type)?.container;
}

// within says whether id is ancestor itself or inside it.
export function within(list: Component[], id: string, ancestor: string) {
  for (let at: string | undefined = id, n = 0; at && n < 100; n++) {
    if (at === ancestor) return true;
    at = list.find((c) => c.id === at)?.parent;
  }
  return false;
}

// place puts one component somewhere and pushes what it lands on down, so
// that nothing overlaps. A move into itself, or a dialog into a container,
// changes nothing.
export function place(
  list: Component[],
  id: string,
  to: Partial<Pick<Component, "x" | "y" | "w" | "h" | "parent" | "slot">>,
): Component[] {
  const current = list.find((c) => c.id === id);
  if (!current) return list;
  if (to.parent && within(list, to.parent, id)) return list;
  if (current.type === "dialog" && to.parent) return list;
  const c: Component = { ...current, ...to };
  if (!c.parent) {
    delete c.parent;
    delete c.slot;
  } else if (!c.slot) delete c.slot;
  c.w = Math.max(1, Math.min(COLUMNS, Math.round(c.w)));
  c.h = Math.max(1, Math.min(60, Math.round(c.h)));
  c.x = Math.max(0, Math.min(COLUMNS - c.w, Math.round(c.x)));
  c.y = Math.max(0, Math.round(c.y));
  const next = list.map((o) => (o.id === id ? c : o));
  if (c.type === "dialog") return next;
  const settled: Component[] = [c];
  for (const o of siblings(next, c).sort((a, b) => a.y - b.y || a.x - b.x)) {
    const moved = { ...o };
    for (let hit; (hit = settled.find((s) => overlaps(s, moved)));)
      moved.y = hit.y + hit.h;
    settled.push(moved);
  }
  const by = new Map(settled.map((o) => [o.id, o]));
  return next.map((o) => by.get(o.id) ?? o);
}

// bottom is the first free row of a grid.
export function bottom(list: Component[], parent?: string, slot = 0) {
  return list
    .filter(
      (c) =>
        (c.parent ?? "") === (parent ?? "") &&
        (c.slot ?? 0) === slot &&
        c.type !== "dialog",
    )
    .reduce((n, c) => Math.max(n, c.y + c.h), 0);
}

const reserved = new Set([
  "state",
  "user",
  "workspace",
  "url",
  "today",
  "now",
  "message",
  "app",
]);
export const nameProblem = (def: Definition, name: string, except = "") =>
  !/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(name)
    ? "Use letters, digits and underscores, starting with a letter"
    : reserved.has(name) || Object.hasOwn(Object.prototype, name)
      ? `${name} is taken by the app itself`
      : name !== except &&
          [...def.components, ...def.queries].some((x) => x.id === name)
        ? `${name} is already used`
        : "";

export function freeName(def: Definition, base: string) {
  const clean = base.replace(/[^A-Za-z0-9_]/g, "") || "item";
  const start = clean[0].toLowerCase() + clean.slice(1);
  for (let n = 1; ; n++) if (!nameProblem(def, start + n)) return start + n;
}

// add puts a new component on a grid, at a cell or below everything.
export function add(
  def: Definition,
  type: string,
  at: { parent?: string; slot?: number; x?: number; y?: number } = {},
): { def: Definition; id: string } {
  const spec = specs.get(type);
  const id = freeName(def, type.replace(customPrefix, ""));
  const parent = type === "dialog" ? undefined : at.parent;
  const slot = parent ? (at.slot ?? 0) : 0;
  const w = Math.min(
    COLUMNS,
    parent && spec && at.x === undefined
      ? Math.max(spec.w, 6)
      : (spec?.w ?? 6),
  );
  const c: Component = {
    id,
    type,
    ...(parent ? { parent, ...(slot ? { slot } : {}) } : {}),
    x: at.x ?? 0,
    y: at.y ?? bottom(def.components, parent, slot),
    w,
    h: spec?.h ?? 5,
    props: {},
  };
  return {
    def: { ...def, components: place([...def.components, c], id, {}) },
    id,
  };
}

// remove takes a component away with everything in it.
export function remove(def: Definition, id: string): Definition {
  return {
    ...def,
    components: def.components.filter((c) => !within(def.components, c.id, id)),
  };
}

// duplicate copies a component, with everything in it, below itself.
export function duplicate(def: Definition, id: string) {
  const source = def.components.find((c) => c.id === id);
  if (!source) return { def, id };
  const names = new Map<string, string>();
  let next = def;
  for (const c of def.components.filter((c) =>
    within(def.components, c.id, id),
  )) {
    const name = freeName(next, c.id.replace(/\d+$/, "") || c.type);
    names.set(c.id, name);
    next = {
      ...next,
      components: [...next.components, { ...structuredClone(c), id: name }],
    };
  }
  const copies = new Set(names.values());
  const components = next.components.map((c) =>
    copies.has(c.id) && c.parent && names.has(c.parent)
      ? { ...c, parent: names.get(c.parent) }
      : c,
  );
  const copy = names.get(id)!;
  return {
    def: {
      ...next,
      components: place(components, copy, { y: source.y + source.h }),
    },
    id: copy,
  };
}

// rename gives a component or query another name, in formulas too.
export function rename(def: Definition, from: string, to: string): Definition {
  const word = new RegExp(`(?<![\\w$.])${from}(?![\\w$])`, "g");
  const visit = (v: unknown, code: boolean): unknown => {
    if (typeof v === "string")
      return code
        ? v.replace(word, to)
        : v.replace(/\{\{([\s\S]*?)\}\}/g, (all) => all.replace(word, to));
    if (Array.isArray(v)) return v.map((x) => visit(x, code));
    if (v && typeof v === "object")
      return Object.fromEntries(
        Object.entries(v).map(([k, x]) => {
          if (["query", "dialog"].includes(k) && x === from) return [k, to];
          return [k, visit(x, code || k === "expr" || k === "code")];
        }),
      );
    return v;
  };
  return {
    ...def,
    components: def.components.map((c) => ({
      ...c,
      id: c.id === from ? to : c.id,
      ...(c.parent ? { parent: c.parent === from ? to : c.parent } : {}),
      ...(c.props
        ? { props: visit(c.props, false) as Component["props"] }
        : {}),
      ...(c.events
        ? { events: visit(c.events, false) as Component["events"] }
        : {}),
      ...(c.shown ? { shown: c.shown.replace(word, to) } : {}),
    })),
    queries: def.queries.map((q) => ({
      ...(visit(q, false) as Query),
      id: q.id === from ? to : q.id,
      ...(q.target ? { target: q.target } : {}),
    })),
  };
}

// ---- Formulas ----

type Scope = Record<string, unknown>;
type Fn = (scope: Scope) => unknown;
const compiled = new Map<string, Fn | Error>();

// compile makes a formula, or a script, a function of the names it may use.
// It runs inside the app's own frame, which holds no session.
function compile(source: string, script = false): Fn {
  const key = (script ? "s" : "e") + source;
  let fn = compiled.get(key);
  if (!fn) {
    try {
      fn = new Function(
        "$",
        script
          ? `with($){return (async function(){${source}\n}).call(undefined)}`
          : `with($){return (${source}\n)}`,
      ) as Fn;
    } catch (e) {
      fn = e as Error;
    }
    if (compiled.size > 2000) compiled.clear();
    compiled.set(key, fn);
  }
  if (fn instanceof Error) throw fn;
  return fn;
}

export const problem = (e: unknown) =>
  e instanceof Error ? e.message : String(e);

const pad = (n: number) => String(n).padStart(2, "0");
export const today = (days = 0) => {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
};

// asText shows a value in text: objects as JSON, nothing as nothing.
export const asText = (v: unknown): string =>
  v === null || v === undefined
    ? ""
    : typeof v === "object"
      ? JSON.stringify(v)
      : String(v);

export type QueryState = {
  loading: boolean;
  error: string | null;
  result: unknown;
  ranAt: string | null;
  ms: number | null;
};
const idle: QueryState = {
  loading: false,
  error: null,
  result: undefined,
  ranAt: null,
  ms: null,
};

// A query whose inputs change more often than this in ten seconds keeps
// starting itself, so it stops.
const MAX_RESTARTS = 20;

// Engine holds a running app: what people typed and chose, the results of
// its queries and its state.
export class Engine {
  def: Definition;
  context: Context;
  // local is what people changed, by component and output.
  private local = new Map<string, Record<string, unknown>>();
  private queries = new Map<string, QueryState>();
  private state: Record<string, unknown>;
  private listeners = new Set<() => void>();
  private lastArgs = new Map<string, string>();
  private starts = new Map<string, number[]>();
  private runs = new Map<string, number>();
  private timers = new Map<string, ReturnType<typeof setInterval>>();
  private depth = 0;
  private notifying = false;
  private stopped = false;
  private started = false;
  private debounce?: ReturnType<typeof setTimeout>;
  version = 0;

  constructor(
    def: Definition,
    context: Context,
    readonly host: Host,
  ) {
    this.def = def;
    this.context = context;
    this.state = structuredClone(def.state ?? {});
  }

  subscribe = (f: () => void) => {
    this.listeners.add(f);
    return () => void this.listeners.delete(f);
  };

  // changed tells the page, once however many changes one step makes, and
  // then runs the queries whose inputs changed.
  changed() {
    this.version++;
    if (this.notifying) return;
    this.notifying = true;
    queueMicrotask(() => {
      this.notifying = false;
      for (const f of this.listeners) f();
      if (!this.started || this.stopped) return;
      clearTimeout(this.debounce);
      this.debounce = setTimeout(() => this.follow(), 150);
    });
  }

  component(id: string) {
    return this.def.components.find((c) => c.id === id);
  }

  // setLocal records what a person did to a component.
  setLocal(id: string, output: string, value: unknown) {
    this.local.set(id, { ...this.local.get(id), [output]: value });
    this.changed();
  }

  reset(id: string) {
    for (const c of this.def.components)
      if (within(this.def.components, c.id, id)) this.local.delete(c.id);
    this.changed();
  }

  // output is one output of a component, as people left it or as it starts.
  output(id: string, name: string): unknown {
    const c = this.component(id);
    if (!c) return undefined;
    const local = this.local.get(id);
    if (c.type === "table") {
      if (name === "rows") return this.rows(c);
      if (name === "selectedIndex") return local?.selectedIndex ?? null;
      if (name === "selected") {
        // The row people chose, as it is in the rows shown now.
        const index = local?.selectedIndex as number | undefined;
        return index === undefined || index === null
          ? null
          : (this.rows(c)[index] ?? null);
      }
      if (name === "search") return local?.search ?? "";
    }
    if (c.type === "form") {
      const inside = this.def.components.filter(
        (o) =>
          o.id !== id &&
          within(this.def.components, o.id, id) &&
          specs.get(o.type)?.outputs?.[0] === "value",
      );
      if (name === "values")
        return Object.fromEntries(
          inside.map((o) => [o.id, this.output(o.id, "value")]),
        );
      if (name === "valid")
        return inside.every(
          (o) =>
            !this.prop(o, "required") ||
            !["", null, undefined].includes(
              this.output(o.id, "value") as string | null | undefined,
            ),
        );
    }
    if (local && Object.hasOwn(local, name)) return local[name];
    if (c.type === "tabs" && name === "active") return 0;
    if (c.type === "dialog" && name === "open") return false;
    if (name === "value") {
      const v = this.prop(c, "value");
      if (c.type === "checkbox") return !!v;
      if (c.type === "numberInput")
        return v === "" || v === null || v === undefined ? null : Number(v);
      return v ?? "";
    }
    return undefined;
  }

  private rows(c: Component): unknown[] {
    const rows = this.prop(c, "rows");
    return Array.isArray(rows) ? rows : [];
  }

  // handle is a component as formulas see it.
  private handle(c: Component): Scope {
    const spec = specs.get(c.type);
    const out: Scope = {};
    const names = spec
      ? (spec.outputs ?? [])
      : Object.keys(this.local.get(c.id) ?? {});
    for (const name of names)
      Object.defineProperty(out, name, {
        enumerable: true,
        get: () => this.output(c.id, name),
      });
    const method = (name: string, f: (...args: never[]) => unknown) =>
      Object.defineProperty(out, name, { value: f });
    if (names.includes("value"))
      method("setValue", (v: unknown) => this.setLocal(c.id, "value", v));
    method("reset", () => this.reset(c.id));
    if (c.type === "dialog") {
      // A dialog's "open" is both what it is and how to open it.
      method("show", () => this.setLocal(c.id, "open", true));
      method("close", () => this.setLocal(c.id, "open", false));
    }
    if (c.type === "tabs")
      method("setActive", (n: number) => this.setLocal(c.id, "active", n));
    if (c.type === "table")
      method("select", (n: number | null) =>
        this.setLocal(c.id, "selectedIndex", n),
      );
    return out;
  }

  // scope is every name formulas and scripts use.
  scope(): Scope {
    const own: Scope = Object.create(null);
    const define = (name: string, get: () => unknown) =>
      Object.defineProperty(own, name, { enumerable: true, get });
    for (const c of this.def.components) define(c.id, () => this.handle(c));
    for (const q of this.def.queries)
      define(q.id, () => ({
        ...(this.queries.get(q.id) ?? idle),
        run: (args?: Record<string, unknown>) => this.run(q.id, args),
      }));
    define("state", () => this.stateProxy);
    define("user", () => this.context.user);
    define("workspace", () => this.context.workspace);
    define("url", () => ({
      ...this.context.url,
      set: (query: Record<string, unknown>) => this.setUrl(query),
    }));
    define("today", () => today);
    define("now", () => () => new Date().toISOString());
    define(
      "message",
      () =>
        (text: unknown, tone = "neutral") =>
          this.host.message(asText(text), tone),
    );
    return own;
  }

  private stateProxy = new Proxy({} as Record<string, unknown>, {
    get: (_, k) => this.state[k as string],
    has: (_, k) => k in this.state,
    ownKeys: () => Reflect.ownKeys(this.state),
    getOwnPropertyDescriptor: (_, k) =>
      Object.hasOwn(this.state, k)
        ? {
            value: this.state[k as string],
            enumerable: true,
            configurable: true,
            writable: true,
          }
        : undefined,
    set: (_, k, v) => {
      this.state = { ...this.state, [k as string]: v };
      this.changed();
      return true;
    },
    deleteProperty: (_, k) => {
      const { [k as string]: _gone, ...rest } = this.state;
      this.state = rest;
      this.changed();
      return true;
    },
  });

  // evaluate works out a formula. Formulas that go round in a circle stop.
  evaluate(expr: string, extra?: Scope): unknown {
    if (!expr.trim()) return undefined;
    if (this.depth > 40) throw new Error("This formula refers to itself");
    this.depth++;
    try {
      const scope = this.scope();
      if (extra)
        for (const [k, v] of Object.entries(extra))
          Object.defineProperty(scope, k, { value: v, enumerable: true });
      return compile(expr)(scope);
    } finally {
      this.depth--;
    }
  }

  // resolve works out a value: a formula, text with {{formulas}} in it, or
  // the value itself.
  resolve(v: Value | undefined, extra?: Scope): unknown {
    if (isExpr(v)) return this.evaluate(v.expr, extra);
    if (typeof v === "string" && v.includes("{{")) {
      const whole = /^\{\{([\s\S]*?)\}\}$/.exec(v);
      if (whole && !whole[1].includes("{{"))
        return this.evaluate(whole[1], extra);
      return v.replace(/\{\{([\s\S]*?)\}\}/g, (_, e) =>
        asText(this.evaluate(e, extra)),
      );
    }
    return v;
  }

  // prop is a component's setting now; one that cannot be worked out is its
  // default, and propError says why.
  prop(c: Component, name: string): unknown {
    const spec = specs.get(c.type)?.props.find((p) => p.name === name);
    const v = c.props?.[name];
    if (v === undefined) return spec?.default;
    try {
      const out = this.resolve(v);
      return out === undefined ? spec?.default : out;
    } catch {
      return spec?.default;
    }
  }

  propError(c: Component, name: string): string {
    try {
      this.resolve(c.props?.[name]);
      return "";
    } catch (e) {
      return problem(e);
    }
  }

  shown(c: Component): boolean {
    if (!c.shown?.trim()) return true;
    try {
      return !!this.evaluate(c.shown);
    } catch {
      return false;
    }
  }

  args(q: Query): Record<string, unknown> {
    const out: Record<string, unknown> = {};
    for (const [name, v] of Object.entries(q.args ?? {})) {
      const value = this.resolve(v);
      if (value !== undefined) out[name] = value;
    }
    return out;
  }

  query(id: string): QueryState {
    return this.queries.get(id) ?? idle;
  }

  // run runs a query and gives its result. Only the newest run's answer is
  // kept: a slow old one never replaces it.
  async run(id: string, extra?: Record<string, unknown>): Promise<unknown> {
    const q = this.def.queries.find((x) => x.id === id);
    if (!q) throw new Error("There is no query named " + id);
    const n = (this.runs.get(id) ?? 0) + 1;
    this.runs.set(id, n);
    const since = Date.now();
    const settle = (patch: Partial<QueryState>) => {
      if (this.runs.get(id) !== n) return false;
      this.queries.set(id, {
        ...this.query(id),
        ...patch,
        loading: false,
        ranAt: new Date().toISOString(),
        ms: Date.now() - since,
      });
      this.changed();
      return true;
    };
    this.queries.set(id, { ...this.query(id), loading: true, error: null });
    this.changed();
    try {
      let result: unknown;
      if (q.kind === "code") result = await this.script(q.code ?? "");
      else {
        const args = { ...this.args(q), ...extra };
        this.lastArgs.set(id, JSON.stringify(args));
        result = await this.host.runQuery(q, args);
      }
      if (settle({ result, error: null })) await this.steps(q.success);
      return result;
    } catch (e) {
      if (settle({ error: problem(e) })) await this.steps(q.failure);
      throw e;
    }
  }

  // quietly runs a query for an event: its state holds what went wrong.
  private async quietly(id: string) {
    try {
      await this.run(id);
      return true;
    } catch {
      return false;
    }
  }

  script(code: string, extra?: Scope): Promise<unknown> {
    const scope = this.scope();
    for (const [k, v] of Object.entries(extra ?? {}))
      Object.defineProperty(scope, k, { value: v, enumerable: true });
    return Promise.resolve(compile(code, true)(scope));
  }

  // steps does what an event asks, in order. A query that fails stops the
  // rest.
  async steps(steps: Step[] | undefined, extra?: Scope) {
    for (const s of steps ?? []) {
      try {
        switch (s.do) {
          case "run":
            if (!(await this.quietly(s.query))) return;
            break;
          case "state":
            this.stateProxy[s.name] = this.resolve(s.value, extra);
            break;
          case "message":
            this.host.message(
              asText(this.resolve(s.text, extra)),
              s.tone ?? "neutral",
            );
            break;
          case "open":
          case "close":
            this.setLocal(s.dialog, "open", s.do === "open");
            break;
          case "url":
            this.setUrl(
              Object.fromEntries(
                Object.entries(s.query).map(([k, v]) => [
                  k,
                  this.resolve(v, extra),
                ]),
              ),
            );
            break;
          case "link":
            this.host.openLink(asText(this.resolve(s.href, extra)));
            break;
          case "code":
            await this.script(s.code, extra);
        }
      } catch (e) {
        this.host.message(problem(e), "bad");
        return;
      }
    }
  }

  // emit is an event of a component.
  emit(id: string, event: string, detail?: unknown) {
    return this.steps(this.component(id)?.events?.[event], { event: detail });
  }

  setUrl(query: Record<string, unknown>) {
    const next: Record<string, string> = { ...this.context.url.query };
    for (const [k, v] of Object.entries(query))
      if (v === undefined || v === null || v === "") delete next[k];
      else next[k] = asText(v);
    this.context = {
      ...this.context,
      url: { ...this.context.url, query: next },
    };
    this.host.setUrl(next);
    this.changed();
  }

  // start runs what runs when the page opens: scripts first, which may set
  // what the other queries read.
  async start() {
    const load = this.def.queries.filter((q) => q.onLoad);
    for (const q of load.filter((q) => q.kind === "code"))
      await this.quietly(q.id);
    // From here on, a query's inputs count as changed only when they differ
    // from what they are now.
    for (const q of this.def.queries)
      if (q.kind !== "code" && !this.lastArgs.has(q.id))
        this.lastArgs.set(q.id, this.argsKey(q));
    await Promise.all(
      load.filter((q) => q.kind !== "code").map((q) => this.quietly(q.id)),
    );
    if (this.stopped) return;
    this.started = true;
    this.intervals();
    this.follow();
  }

  private argsKey(q: Query) {
    try {
      return JSON.stringify(this.args(q));
    } catch (e) {
      return "error: " + problem(e);
    }
  }

  // follow runs the queries that follow their inputs, where those changed.
  private follow() {
    for (const q of this.def.queries) {
      if (!q.onChange || q.kind === "code") continue;
      const key = this.argsKey(q);
      if (key === this.lastArgs.get(q.id)) continue;
      this.lastArgs.set(q.id, key);
      if (key.startsWith("error: ")) continue;
      const now = Date.now();
      const recent = (this.starts.get(q.id) ?? []).filter(
        (t) => now - t < 10_000,
      );
      if (recent.length >= MAX_RESTARTS) {
        this.queries.set(q.id, {
          ...this.query(q.id),
          loading: false,
          error: "This query keeps starting itself, so it was stopped",
        });
        this.changed();
        continue;
      }
      this.starts.set(q.id, [...recent, now]);
      void this.quietly(q.id);
    }
  }

  // Queries on a clock wait while the last run is still going.
  private intervals() {
    for (const t of this.timers.values()) clearInterval(t);
    this.timers.clear();
    for (const q of this.def.queries)
      if (q.everySeconds && q.everySeconds >= 1)
        this.timers.set(
          q.id,
          setInterval(() => {
            if (!this.query(q.id).loading) void this.quietly(q.id);
          }, q.everySeconds * 1000),
        );
  }

  // edit takes a changed definition while the app runs, keeping what people
  // typed and the results so far.
  edit(def: Definition) {
    const before = JSON.stringify(this.def.state ?? {});
    const old = this.def;
    this.def = def;
    if (JSON.stringify(def.state ?? {}) !== before)
      this.state = structuredClone(def.state ?? {});
    for (const q of def.queries) {
      const was = old.queries.find((x) => x.id === q.id);
      if (was && JSON.stringify(was) === JSON.stringify(q)) continue;
      // Changing a query runs it only when someone presses Run.
      this.lastArgs.set(q.id, this.argsKey(q));
    }
    if (this.started) this.intervals();
    this.changed();
  }

  stop() {
    this.stopped = true;
    clearTimeout(this.debounce);
    for (const t of this.timers.values()) clearInterval(t);
    this.timers.clear();
  }

  // busy says whether anything still loads, which a report waits for.
  get busy() {
    return !this.started || [...this.queries.values()].some((q) => q.loading);
  }

  // snapshot is everything formulas can read, for the editor's State tab.
  snapshot(): Record<string, unknown> {
    const out: Record<string, unknown> = {};
    for (const c of this.def.components) {
      const h = this.handle(c);
      if (Object.keys(h).length)
        out[c.id] = Object.fromEntries(
          Object.keys(h).map((k) => {
            try {
              return [k, h[k]];
            } catch (e) {
              return [k, "Error: " + problem(e)];
            }
          }),
        );
    }
    for (const q of this.def.queries) out[q.id] = this.query(q.id);
    out.state = this.state;
    out.user = this.context.user;
    out.workspace = this.context.workspace;
    out.url = this.context.url;
    return out;
  }
}

// brief shortens values for the State tab: long lists and texts are cut.
export function brief(v: unknown, depth = 0): unknown {
  if (typeof v === "string") return v.length > 500 ? v.slice(0, 500) + "…" : v;
  if (v === undefined) return "undefined";
  if (typeof v === "function") return "function";
  if (!v || typeof v !== "object") return v;
  if (depth > 5) return "…";
  if (Array.isArray(v)) {
    const out = v.slice(0, 20).map((x) => brief(x, depth + 1));
    if (v.length > 20) out.push(`… ${v.length - 20} more`);
    return out;
  }
  return Object.fromEntries(
    Object.entries(v)
      .slice(0, 60)
      .map(([k, x]) => [k, brief(x, depth + 1)]),
  );
}
