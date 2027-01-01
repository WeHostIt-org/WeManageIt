import { LoadingPlaceholder } from "../../components/Skeleton";
// Blocks are what a plugin's view handler returns: headings, text,
// callouts, facts, tables, lists, steps, code, badges, actions, forms,
// groups, tabs, links and charts. Core draws them; plugins never run code
// in the browser. Actions call the plugin's handlers and then refresh the
// view, open what the handler returned (such as a plan to review) or
// replace the open dialog's blocks with it, download a file or follow a
// queued Execution.
import {
  useEffect,
  useMemo,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { ExternalLink, RefreshCw, Search } from "lucide-react";
import { message } from "../../lib/api";
import { titleCase } from "../../lib/workspaces";
import { Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  Tabs,
  type Tone,
} from "../../components/workspace";
import { DangerGroup } from "../../components/ActionGroup";
import RowMenu, { splitActions } from "../../components/RowMenu";
import { JobDialog } from "../jobs/Executions";
import {
  FieldInputs,
  OptionsContext,
  initial,
  problem,
  toArgs,
  type Options,
  type Values,
} from "./Fields";
import {
  AppLink,
  ActionDialog,
  Failure,
  SecretDialog,
  asksNothing,
  confirmDanger,
  format,
  saveFile,
  secretOf,
  text,
  type Row,
  type Secret,
} from "./parts";
import { PluginChart } from "./Chart";
import type { Column, Field, FileOut, Series } from "./types";

export type BlockAction = {
  label: string;
  handler: string;
  args?: Record<string, unknown>;
  // bind copies row values into the input (input field to row key).
  bind?: Record<string, string>;
  // when shows a row action only on rows whose values match.
  when?: Record<string, string>;
  fields?: Field[];
  confirm?: string;
  danger?: boolean;
  primary?: boolean;
  // then is what happens after: refresh the view (default), open the
  // returned blocks in a dialog, replace the open dialog's blocks with
  // them (API 4; outside a dialog it opens one), or nothing.
  then?: "refresh" | "open" | "replace" | "none";
};

type Item = {
  title: string;
  detail?: string;
  status?: string;
  tone?: Tone;
  badges?: { text: string; tone?: Tone }[];
  actions?: BlockAction[];
};

export type Block =
  | { type: "heading"; text: string }
  | { type: "text"; text: string; muted?: boolean }
  | { type: "callout"; tone?: Tone; title?: string; text: string }
  | {
      type: "facts";
      items: {
        label: string;
        value: unknown;
        format?: Column["format"];
        tone?: Tone;
      }[];
    }
  | { type: "badges"; items: { text: string; tone?: Tone }[] }
  | {
      type: "table";
      title?: string;
      columns: Column[];
      rows: Row[];
      key?: string;
      actions?: BlockAction[];
      toolbar?: BlockAction[];
      empty?: string;
      search?: boolean;
    }
  | { type: "list"; title?: string; items: Item[]; empty?: string }
  | {
      type: "steps";
      items: { label: string; state?: string; detail?: string }[];
    }
  | { type: "code"; text: string; title?: string }
  | { type: "actions"; items: BlockAction[] }
  | {
      type: "form";
      title?: string;
      fields: Field[];
      handler: string;
      args?: Record<string, unknown>;
      submit?: string;
      help?: string;
      then?: BlockAction["then"];
    }
  | {
      type: "group";
      title: string;
      meta?: string;
      blocks: Block[];
      collapsed?: boolean;
    }
  | { type: "tabs"; tabs: { id: string; label: string; blocks: Block[] }[] }
  | { type: "link"; label: string; href: string }
  | {
      type: "chart";
      title?: string;
      chart: "line" | "bar";
      x: string;
      series: Series[];
      unit?: string;
      rows: Row[];
    };

// Runner calls the plugin's handlers for the blocks it drew.
export type Runner = (
  handler: string,
  args: Record<string, unknown>,
) => Promise<unknown>;

type Outcome = {
  message?: string;
  blocks?: Block[];
  title?: string;
  job?: string;
  download?: { name: string; type?: string; content: string };
  file?: FileOut;
};

// Replace swaps the open dialog's blocks for an action's result.
type Replace = (title: string | undefined, blocks: Block[]) => void;

const stateTone: Record<string, Tone> = {
  done: "good",
  ok: "good",
  passed: "good",
  available: "good",
  running: "neutral",
  pending: "unknown",
  skipped: "unknown",
  unverified: "warn",
  warning: "warn",
  denied: "bad",
  failed: "bad",
  conflict: "bad",
};

// ViewBlocks loads a view handler's blocks and draws them.
export function ViewBlocks({
  load,
  run,
  title,
  deps = [],
  options,
  hideEmpty,
}: {
  load: () => Promise<unknown>;
  run: Runner;
  title?: string;
  deps?: unknown[];
  // options loads optionsFrom choices for the blocks' fields, where no
  // surrounding OptionsContext does (contributed panels).
  options?: Options;
  // hideEmpty draws a loading line, then nothing unless there are blocks to
  // show (or an error).
  hideEmpty?: boolean;
}) {
  const loader = useMemo(() => options, deps);
  const [blocks, setBlocks] = useState<Block[] | null>(null),
    [error, setError] = useState<unknown>(null),
    [loading, setLoading] = useState(false),
    [at, setAt] = useState<number>(),
    [shown, setShown] = useState(false);
  async function reload() {
    setLoading(true);
    setError(null);
    try {
      const r = (await load()) as { blocks?: Block[] } | null;
      const next = Array.isArray(r?.blocks) ? r.blocks : [];
      setBlocks(next);
      // Once drawn it stays, so an action that empties it can say so.
      if (next.length > 0) setShown(true);
      setAt(Date.now());
    } catch (e) {
      setError(e);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void reload();
  }, deps);
  if (hideEmpty && !shown && !error)
    return blocks === null ? (
      <p className="muted" role="status">
        Loading {title ?? "details"}…
      </p>
    ) : null;
  const body = error ? (
    <Failure error={error} onRetry={() => void reload()} />
  ) : blocks === null ? (
    <LoadingPlaceholder label="Loading…" />
  ) : (
    <Blocks blocks={blocks} run={run} reload={reload} />
  );
  if (!title)
    return (
      <Provide options={loader}>
        <div className="plugin-blocks">{body}</div>
      </Provide>
    );
  return (
    <Provide options={loader}>
      <Panel
        title={title}
        meta={
          at ? (
            <>
              Read <Ago at={at} />
            </>
          ) : undefined
        }
        action={
          <button
            type="button"
            className="icon-button"
            aria-label={`Refresh ${title}`}
            onClick={() => void reload()}
            disabled={loading}
          >
            <RefreshCw size={16} aria-hidden="true" />
          </button>
        }
      >
        {body}
      </Panel>
    </Provide>
  );
}

// Provide sets the options loader for the fields below, when there is one.
function Provide({
  options,
  children,
}: {
  options?: Options;
  children: ReactNode;
}) {
  return options ? (
    <OptionsContext.Provider value={options}>
      {children}
    </OptionsContext.Provider>
  ) : (
    <>{children}</>
  );
}

// Blocks draws a list of blocks; its actions run through run, then reload.
export function Blocks({
  blocks,
  run,
  reload,
  replace,
}: {
  blocks: Block[];
  run: Runner;
  reload: () => void;
  // replace is set inside a dialog, for actions that replace its blocks.
  replace?: Replace;
}) {
  const [notice, setNotice] = useState<{ tone: Tone; text: string } | null>(
      null,
    ),
    [running, setRunning] = useState<{ action: BlockAction; row?: Row } | null>(
      null,
    ),
    [opened, setOpened] = useState<{ title: string; blocks: Block[] } | null>(
      null,
    ),
    [job, setJob] = useState(""),
    [secret, setSecret] = useState<Secret | null>(null);
  async function perform(
    action: BlockAction,
    row: Row | undefined,
    values: Values,
  ) {
    const args: Record<string, unknown> = { ...(action.args ?? {}) };
    for (const [field, key] of Object.entries(action.bind ?? {}))
      args[field] = row?.[key];
    Object.assign(args, toArgs(action.fields, values));
    const result = ((await run(action.handler, args)) ?? {}) as Outcome;
    if (result.download) save(result.download);
    saveFile(result);
    if (result.job) setJob(result.job);
    // API 5: a secret is shown once.
    const secret = secretOf(result);
    if (secret) setSecret(secret);
    if (Array.isArray(result.blocks) && action.then === "replace" && replace) {
      replace(result.title, result.blocks);
      return;
    }
    if (Array.isArray(result.blocks) && action.then !== "none") {
      setOpened({ title: result.title ?? action.label, blocks: result.blocks });
    }
    if (result.message) setNotice({ tone: "good", text: result.message });
    if (
      action.then !== "none" &&
      action.then !== "open" &&
      action.then !== "replace"
    )
      reload();
  }
  async function start(action: BlockAction, row?: Row) {
    setNotice(null);
    // A destructive action always asks, also when its plugin does not.
    if (
      asksNothing(action) &&
      action.danger &&
      !(await confirmDanger(titleCase(action.label), row ? rowLabel(row) : ""))
    )
      return;
    if (asksNothing(action)) {
      perform(action, row, {}).catch((e) =>
        setNotice({ tone: "bad", text: message(e) }),
      );
      return;
    }
    setRunning({ action, row });
  }
  return (
    <div className="plugin-blocks">
      {notice && (
        <div className="plugin-notice" role="status">
          <Status tone={notice.tone}>{notice.text}</Status>
        </div>
      )}
      {blocks.map((b, i) => (
        <BlockView
          key={i}
          block={b}
          start={start}
          run={run}
          reload={reload}
          replace={replace}
        />
      ))}
      {running && (
        <ActionDialog
          action={running.action}
          subject={running.row ? rowLabel(running.row) : undefined}
          onClose={() => setRunning(null)}
          onRun={(values) =>
            perform(running.action, running.row, values).then(() =>
              setRunning(null),
            )
          }
        />
      )}
      {opened && (
        <Modal
          title={opened.title}
          onClose={() => {
            setOpened(null);
            reload();
          }}
        >
          <Blocks
            blocks={opened.blocks}
            run={run}
            reload={() => {
              setOpened(null);
              reload();
            }}
            replace={(title, blocks) =>
              setOpened((o) => ({ title: title ?? o?.title ?? "", blocks }))
            }
          />
        </Modal>
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            reload();
          }}
        />
      )}
      {secret && (
        <SecretDialog secret={secret} onClose={() => setSecret(null)} />
      )}
    </div>
  );
}

const rowLabel = (r: Row) => text(r.name ?? r.title ?? r.id) || "this row";

function save(d: NonNullable<Outcome["download"]>) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(
    new Blob([d.content], { type: d.type ?? "application/octet-stream" }),
  );
  a.download = d.name;
  a.click();
  URL.revokeObjectURL(a.href);
}

function ActionButtons({
  actions,
  start,
}: {
  actions: BlockAction[];
  start: (a: BlockAction) => void;
}) {
  const { routine, danger } = splitActions(actions);
  const button = (a: BlockAction) => (
    <button
      key={a.label}
      type="button"
      className={a.danger ? "danger" : a.primary ? "primary" : ""}
      onClick={() => start(a)}
    >
      {titleCase(a.label)}
    </button>
  );
  return (
    <div className="plugin-block-actions">
      {routine.map(button)}
      {danger.length > 0 && <DangerGroup>{danger.map(button)}</DangerGroup>}
    </div>
  );
}

function BlockView({
  block: b,
  start,
  run,
  reload,
  replace,
}: {
  block: Block;
  start: (a: BlockAction, row?: Row) => void;
  run: Runner;
  reload: () => void;
  replace?: Replace;
}): ReactNode {
  switch (b.type) {
    case "heading":
      return <h3 className="plugin-block-heading">{titleCase(b.text)}</h3>;
    case "text":
      return <p className={b.muted ? "muted" : undefined}>{b.text}</p>;
    case "callout":
      // An untitled failure reads as the app's own error box, icon and all.
      if (b.tone === "bad" && !b.title)
        return (
          <p className="error plugin-error" role="alert">
            {b.text}
          </p>
        );
      return (
        <div
          className={`plugin-callout state-surface tone-${b.tone ?? "neutral"}`}
          role="note"
        >
          {b.title && (
            <Status tone={b.tone ?? "neutral"}>{titleCase(b.title)}</Status>
          )}
          <p>{b.text}</p>
        </div>
      );
    case "facts":
      return (
        <Facts
          items={b.items.map((f) => [
            f.label,
            f.tone ? (
              <Status tone={f.tone}>{text(f.value) || "—"}</Status>
            ) : (
              format({ key: "", label: f.label, format: f.format }, f.value)
            ),
          ])}
        />
      );
    case "badges":
      return (
        <div className="plugin-badges">
          {b.items.map((x, i) => (
            <Status key={i} tone={x.tone ?? "neutral"}>
              {x.text}
            </Status>
          ))}
        </div>
      );
    case "table":
      return <TableBlock block={b} start={start} />;
    case "list":
      return (
        <section className="plugin-list">
          {b.title && (
            <h3 className="plugin-block-heading">{titleCase(b.title)}</h3>
          )}
          {b.items.length === 0 ? (
            <p className="muted">{b.empty ?? "Nothing here yet."}</p>
          ) : (
            <ul>
              {b.items.map((item, i) => (
                <li key={i}>
                  <div className="plugin-list-head">
                    <strong>{item.title}</strong>
                    {item.status && (
                      <Status
                        tone={item.tone ?? stateTone[item.status] ?? "neutral"}
                      >
                        {item.status}
                      </Status>
                    )}
                    {(item.badges ?? []).map((x, j) => (
                      <Status key={j} tone={x.tone ?? "neutral"}>
                        {x.text}
                      </Status>
                    ))}
                  </div>
                  {item.detail && <p className="muted">{item.detail}</p>}
                  {item.actions && item.actions.length > 0 && (
                    <ActionButtons actions={item.actions} start={start} />
                  )}
                </li>
              ))}
            </ul>
          )}
        </section>
      );
    case "steps":
      return (
        <ol className="plugin-steps">
          {b.items.map((s, i) => (
            <li key={i}>
              <span>{s.label}</span>
              {s.state && (
                <Status tone={stateTone[s.state] ?? "neutral"}>
                  {s.state}
                </Status>
              )}
              {s.detail && <p className="muted">{s.detail}</p>}
            </li>
          ))}
        </ol>
      );
    case "code":
      return (
        <figure className="plugin-code">
          {b.title && <figcaption>{b.title}</figcaption>}
          <pre>{b.text}</pre>
        </figure>
      );
    case "actions":
      return <ActionButtons actions={b.items} start={start} />;
    case "form":
      return (
        <FormBlock block={b} run={run} reload={reload} replace={replace} />
      );
    case "group":
      return (
        <details className="plugin-group" open={!b.collapsed}>
          <summary>
            <span>{titleCase(b.title)}</span>
            {b.meta && <span className="muted">{b.meta}</span>}
          </summary>
          <Blocks
            blocks={b.blocks}
            run={run}
            reload={reload}
            replace={replace}
          />
        </details>
      );
    case "tabs":
      return (
        <TabsBlock block={b} run={run} reload={reload} replace={replace} />
      );
    case "chart":
      return (
        <section className="plugin-chart-block">
          {b.title && (
            <h3 className="plugin-block-heading">{titleCase(b.title)}</h3>
          )}
          <PluginChart
            chart={b.chart === "bar" ? "bar" : "line"}
            x={b.x}
            series={b.series ?? []}
            unit={b.unit}
            rows={b.rows}
            label={b.title ?? "Chart"}
          />
        </section>
      );
    case "link":
      return /^https:\/\//.test(b.href) ? (
        <a
          href={b.href}
          target="_blank"
          rel="noopener noreferrer"
          className="plugin-link"
        >
          {b.label}
          <ExternalLink size={14} aria-hidden="true" />
        </a>
      ) : b.href.startsWith("#") ? (
        <AppLink href={b.href} label={b.label} />
      ) : null;
  }
  return null;
}

function TableBlock({
  block: b,
  start,
}: {
  block: Extract<Block, { type: "table" }>;
  start: (a: BlockAction, row?: Row) => void;
}) {
  const [query, setQuery] = useState("");
  const columns = b.columns ?? [],
    rows = Array.isArray(b.rows) ? b.rows : [],
    actions = b.actions ?? [];
  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q
      ? rows.filter((r) =>
          columns.some((c) => text(r[c.key]).toLowerCase().includes(q)),
        )
      : rows;
  }, [rows, query]);
  return (
    <section className="plugin-table-block">
      {(b.title || b.search || b.toolbar?.length) && (
        <div className="plugin-table-block-head">
          {b.title && (
            <h3 className="plugin-block-heading">{titleCase(b.title)}</h3>
          )}
          {b.toolbar && (
            <ActionButtons actions={b.toolbar} start={(a) => start(a)} />
          )}
          {b.search && (
            <label className="plugin-search">
              <Search size={16} aria-hidden="true" />
              <span className="sr-only">Search {b.title ?? "rows"}</span>
              <input
                type="search"
                value={query}
                placeholder="Search"
                onChange={(e) => setQuery(e.target.value)}
              />
            </label>
          )}
        </div>
      )}
      {rows.length === 0 ? (
        <p className="muted">{b.empty ?? "Nothing here yet."}</p>
      ) : (
        <div className="table-scroll" tabIndex={0}>
          <table>
            <thead>
              <tr>
                {columns.map((c) => (
                  <th key={c.key} scope="col">
                    {c.label}
                  </th>
                ))}
                {actions.length > 0 && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {visible.map((r, i) => {
                const available = actions.filter((a) =>
                  Object.entries(a.when ?? {}).every(
                    ([k, v]) => text(r[k]) === v,
                  ),
                );
                return (
                  <tr key={text(r[b.key ?? ""]) || i}>
                    {columns.map((c, ci) =>
                      ci === 0 ? (
                        <th key={c.key} scope="row">
                          {format(c, r[c.key])}
                        </th>
                      ) : (
                        <td key={c.key}>{format(c, r[c.key])}</td>
                      ),
                    )}
                    {actions.length > 0 && (
                      <td className="plugin-row-actions">
                        {available.length > 0 && (
                          <RowMenu
                            label={
                              text(r[b.key ?? columns[0]?.key ?? ""]) ||
                              "this row"
                            }
                            actions={available.map((a) => ({
                              label: a.label,
                              danger: a.danger,
                              onSelect: () => start(a as BlockAction, r),
                            }))}
                          />
                        )}
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function FormBlock({
  block: b,
  run,
  reload,
  replace,
}: {
  block: Extract<Block, { type: "form" }>;
  run: Runner;
  reload: () => void;
  replace?: Replace;
}) {
  const fields = b.fields ?? [];
  const [values, setValues] = useState<Values>(() => initial(fields)),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null),
    [opened, setOpened] = useState<{ title: string; blocks: Block[] } | null>(
      null,
    ),
    [done, setDone] = useState(""),
    [job, setJob] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    const gap = problem(fields, values);
    if (gap) return setError(new Error(gap));
    setBusy(true);
    setError(null);
    setDone("");
    try {
      const result = ((await run(b.handler, {
        ...(b.args ?? {}),
        ...toArgs(fields, values),
      })) ?? {}) as Outcome;
      if (result.download) save(result.download);
      saveFile(result);
      if (result.job) setJob(result.job);
      if (Array.isArray(result.blocks) && b.then === "replace" && replace) {
        replace(result.title, result.blocks);
        return;
      }
      if (Array.isArray(result.blocks))
        setOpened({
          title: result.title ?? b.title ?? "Result",
          blocks: result.blocks,
        });
      setDone(result.message ?? (result.blocks ? "" : "Done"));
      if (b.then !== "none" && b.then !== "open" && !result.blocks) reload();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="plugin-form" onSubmit={submit}>
      {b.title && (
        <h3 className="plugin-block-heading">{titleCase(b.title)}</h3>
      )}
      {b.help && <p className="muted">{b.help}</p>}
      <FieldInputs fields={fields} values={values} onChange={setValues} />
      <div>
        <button type="submit" className="primary" disabled={busy}>
          {busy ? "Working…" : (b.submit ?? "Submit")}
        </button>
      </div>
      {error !== null && <Failure error={error} />}
      {done && <Status tone="good">{done}</Status>}
      {opened && (
        <Modal
          title={opened.title}
          onClose={() => {
            setOpened(null);
            reload();
          }}
        >
          <Blocks
            blocks={opened.blocks}
            run={run}
            reload={() => {
              setOpened(null);
              reload();
            }}
            replace={(title, blocks) =>
              setOpened((o) => ({ title: title ?? o?.title ?? "", blocks }))
            }
          />
        </Modal>
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            reload();
          }}
        />
      )}
    </form>
  );
}

function TabsBlock({
  block: b,
  run,
  reload,
  replace,
}: {
  block: Extract<Block, { type: "tabs" }>;
  run: Runner;
  reload: () => void;
  replace?: Replace;
}) {
  const [active, setActive] = useState(b.tabs[0]?.id ?? "");
  const tab = b.tabs.find((t) => t.id === active) ?? b.tabs[0];
  if (!tab) return null;
  return (
    <Tabs
      label="Sections"
      active={tab.id}
      onChange={setActive}
      tabs={b.tabs.map((t) => ({ id: t.id, label: t.label }))}
    >
      <Blocks blocks={tab.blocks} run={run} reload={reload} replace={replace} />
    </Tabs>
  );
}
