// The preview of the Integrations page a plugin adds, shown before it is
// installed. It is drawn from the manifest alone: every tab can be opened,
// and each section is a read-only mock with sample values (tables with a
// few placeholder rows, facts, forms with their fields disabled, charts,
// views), so people see what each tab will show. Nothing here calls the
// plugin, and the sample data is labelled as such.
import {
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { ExternalLink, Search } from "lucide-react";
import { Status, type Tone } from "../../components/workspace";
import {
  lands,
  type Column,
  type Field,
  type Manifest,
  type Tab,
  type View,
} from "./types";

const firstShown = 4;

export function LandsIn({ manifest: m }: { manifest: Manifest }) {
  const id = useId(),
    [active, setActive] = useState(0),
    [all, setAll] = useState(false),
    tabs = useRef<(HTMLButtonElement | null)[]>([]);
  if (!m.page || m.page.tabs.length === 0)
    return (
      <figure className="lands-in none">
        <figcaption>
          No page of its own; its handlers run where WeManageIt calls them.
        </figcaption>
      </figure>
    );
  const page = m.page,
    list = page.tabs,
    // The chosen tab always shows, even beyond the first few.
    shown = all
      ? list.map((_, i) => i)
      : [...new Set([...list.slice(0, firstShown).map((_, i) => i), active])],
    more = list.length - shown.length;
  const choose = (i: number, focus = false) => {
    setActive(i);
    if (i >= firstShown) setAll(true);
    // After React draws the tab, which may have been hidden behind "more".
    if (focus) setTimeout(() => tabs.current[i]?.focus(), 0);
  };
  function key(e: KeyboardEvent<HTMLButtonElement>, i: number) {
    const next =
      e.key === "ArrowRight"
        ? (i + 1) % list.length
        : e.key === "ArrowLeft"
          ? (i - 1 + list.length) % list.length
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? list.length - 1
              : -1;
    if (next < 0) return;
    e.preventDefault();
    choose(next, true);
  }
  const tab = list[active] ?? list[0];
  // An area of the plugin's own (API 25), listed under Products.
  const own = m.ownArea;
  return (
    <figure className="lands-in" aria-labelledby={id + "-caption"}>
      <figcaption id={id + "-caption"}>
        Lands in <strong>{lands(m)}</strong>
        <span> · preview with sample data</span>
      </figcaption>
      <div className="lands-frame">
        <div className="lands-head">
          <span className="lands-crumb">
            {own ? own.title : `Integrations / ${page.title}`}
          </span>
          <span className="lands-sample">Sample data</span>
        </div>
        <span className="lands-title">{page.title}</span>
        <div
          className={all ? "lands-tabs all" : "lands-tabs"}
          role="tablist"
          aria-label={`${page.title} tabs, previewed`}
        >
          {shown.map((i) => (
            <button
              key={list[i].id}
              ref={(el) => {
                tabs.current[i] = el;
              }}
              type="button"
              role="tab"
              id={`${id}-tab-${i}`}
              aria-selected={i === active}
              aria-controls={id + "-panel"}
              tabIndex={i === active ? 0 : -1}
              className={i === active ? "on" : ""}
              onClick={() => choose(i)}
              onKeyDown={(e) => key(e, i)}
            >
              {list[i].label}
            </button>
          ))}
          {more > 0 && (
            <button
              type="button"
              className="more"
              aria-expanded={false}
              onClick={() => setAll(true)}
            >
              +{more} More
            </button>
          )}
        </div>
        <div
          className="lands-panel"
          role="tabpanel"
          id={id + "-panel"}
          aria-labelledby={`${id}-tab-${active}`}
          tabIndex={0}
        >
          {tab.requires && (
            <p className="lands-note">
              Shown when the service{" "}
              {tab.requires.startsWith("!") ? "lacks" : "offers"}{" "}
              <code>{tab.requires.replace(/^!/, "")}</code>.
            </p>
          )}
          {tab.sections.map((v, i) => (
            <MockSection key={i} view={v} />
          ))}
        </div>
      </div>
      <TabOutline tabs={list} active={active} onChoose={(i) => choose(i)} />
    </figure>
  );
}

// TabOutline lists every tab with what its first section shows; choosing
// one opens it in the preview.
function TabOutline({
  tabs,
  active,
  onChoose,
}: {
  tabs: Tab[];
  active: number;
  onChoose: (i: number) => void;
}) {
  return (
    <ul className="lands-outline" aria-label="Every tab">
      {tabs.map((t, i) => (
        <li key={t.id}>
          <button
            type="button"
            className="lands-row"
            aria-current={i === active ? "true" : undefined}
            onClick={() => onChoose(i)}
          >
            <span className="lands-tab">{t.label}</span>
            <span>{outline(t.sections[0])}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

function outline(s: View | undefined) {
  if (!s) return "Nothing yet";
  const parts = (s.columns ?? s.items ?? s.fields ?? []).map((c) => c.label);
  switch (s.type) {
    case "form":
      return `${s.title ?? "Form"}: ${parts.join(", ")}`;
    case "chart":
      return `${s.title ?? "Chart"}: ${s.chart === "bar" ? "bar" : "line"} chart of ${(s.series ?? []).map((x) => x.label).join(" and ")}`;
    case "view":
      return `${s.title ?? "View"}: drawn by the plugin`;
    case "console":
      return `${s.title ?? "Console"}: a live console`;
    case "frame":
      return `${s.title}: a page of the service itself`;
    case "quiet":
      return "Quiet Times: when Servers are left alone";
  }
  return (
    parts.slice(0, 4).join(" · ") +
    (parts.length > 4 ? ` +${parts.length - 4}` : "")
  );
}

function MockSection({ view: v }: { view: View }) {
  const title =
    v.title ??
    {
      table: "Items",
      facts: "Details",
      form: "Form",
      chart: "Chart",
      view: "View",
      console: "Console",
      frame: "Page",
      quiet: "Quiet Times",
    }[v.type];
  return (
    <section className={"lands-section" + (v.danger ? " danger" : "")}>
      <header>
        <span className="lands-section-title">{title}</span>
        {v.type === "table" && (v.toolbar ?? []).length > 0 && (
          <span className="lands-tools">
            {(v.toolbar ?? []).map((a) => (
              <Inert key={a.label} danger={a.danger}>
                {a.label}
              </Inert>
            ))}
          </span>
        )}
      </header>
      {v.requires && (
        <p className="lands-note">
          Shown when the service{" "}
          {v.requires.startsWith("!") ? "lacks" : "offers"}{" "}
          <code>{v.requires.replace(/^!/, "")}</code>.
        </p>
      )}
      {v.type === "table" ? (
        <MockTable view={v} />
      ) : v.type === "facts" ? (
        <dl className="lands-facts">
          {(v.items ?? []).map((c) => (
            <div key={c.key}>
              <dt>{c.label}</dt>
              <dd>{sample(c, 0)}</dd>
            </div>
          ))}
        </dl>
      ) : v.type === "form" ? (
        <div className="lands-form">
          {v.help && <p className="lands-note">{v.help}</p>}
          {(v.fields ?? []).map((f) => (
            <MockField key={f.id} field={f} />
          ))}
          <Inert primary={!v.danger} danger={v.danger}>
            {v.submit ?? "Submit"}
          </Inert>
        </div>
      ) : v.type === "chart" ? (
        <MockChart view={v} />
      ) : v.type === "console" ? (
        <p className="lands-drawn">
          A live console WeManageIt connects to, shown as plain text.
        </p>
      ) : v.type === "quiet" ? (
        <p className="lands-drawn">
          WeManageIt draws this: which Servers are left alone, when, and what
          waits. Nothing is held back until an administrator turns it on.
        </p>
      ) : v.type === "frame" ? (
        <p className="lands-drawn">
          A page of the service itself, in a closed frame. You sign in there as
          yourself.
        </p>
      ) : (
        <p className="lands-drawn">
          The plugin draws this section when it runs, from what its{" "}
          <code>{v.source}</code> handler returns.
        </p>
      )}
    </section>
  );
}

function MockTable({ view: v }: { view: View }) {
  const columns = v.columns ?? [],
    visible = columns.slice(0, 5),
    hidden = columns.length - visible.length;
  return (
    <>
      {(v.search || (v.filters ?? []).length > 0) && (
        <div className="lands-filters">
          {(v.filters ?? []).map((f) => (
            <span key={f.id} className="lands-input">
              {f.label}
            </span>
          ))}
          {v.search && (
            <span className="lands-input lands-search">
              <Search size={14} aria-hidden="true" />
              Search{v.search === "server" ? " (by the service)" : ""}
            </span>
          )}
        </div>
      )}
      <div className="lands-table">
        <table>
          <thead>
            <tr>
              {visible.map((c) => (
                <th key={c.key} scope="col">
                  {c.label}
                </th>
              ))}
              {hidden > 0 && <th scope="col">+{hidden}</th>}
            </tr>
          </thead>
          <tbody>
            {[0, 1, 2].map((r) => (
              <tr key={r}>
                {visible.map((c, ci) => (
                  <td
                    key={c.key}
                    className={ci === 0 && v.detail ? "link" : ""}
                  >
                    {sample(c, r)}
                  </td>
                ))}
                {hidden > 0 && <td>…</td>}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="lands-note">
        {[
          v.detail &&
            `Each row opens ${v.detail.title ? `“${v.detail.title}”` : "a detail"} with ${v.detail.sections.length} ${v.detail.sections.length === 1 ? "section" : "sections"}.`,
          (v.actions ?? []).length > 0 &&
            `Row actions: ${(v.actions ?? []).map((a) => a.label).join(", ")}.`,
          v.paging === "server" && "Paged by the service.",
        ]
          .filter(Boolean)
          .join(" ") || "Sample rows; the plugin fills the real ones."}
      </p>
    </>
  );
}

function MockField({ field: f }: { field: Field }) {
  const kind =
    f.type === "select"
      ? f.multiple
        ? `Choose several${
            f.options?.length
              ? `: ${f.options
                  .map((o) => o.label)
                  .slice(0, 3)
                  .join(", ")}`
              : ""
          }`
        : (f.options?.[0]?.label ?? "Choose…")
      : f.type === "boolean"
        ? null
        : f.type === "list"
          ? `A list of ${(f.fields ?? []).map((x) => x.label).join(", ")}`
          : f.type === "code"
            ? `${f.language ?? "text"} code`
            : f.type === "file"
              ? `A file${f.accept ? ` (${f.accept})` : ""}`
              : f.type === "secret"
                ? "••••••••"
                : (f.placeholder ?? "");
  return (
    <div className="lands-field">
      {kind === null ? (
        <span className="lands-check">
          <span className="lands-box" aria-hidden="true" />
          {f.label}
        </span>
      ) : (
        <>
          <span className="lands-label">
            {f.label}
            {f.required && <span className="muted"> (required)</span>}
          </span>
          <span
            className={
              "lands-input" +
              (f.type === "code" || f.type === "list" ? " tall" : "")
            }
          >
            {kind}
          </span>
        </>
      )}
    </div>
  );
}

function MockChart({ view: v }: { view: View }) {
  const series = (v.series ?? []).slice(0, 2),
    bar = v.chart === "bar";
  const values = [
    [4, 7, 5, 9, 6, 8],
    [2, 3, 4, 3, 5, 4],
  ];
  return (
    <div className="lands-chart">
      <svg
        viewBox="0 0 120 44"
        role="img"
        aria-label={`Sample ${bar ? "bar" : "line"} chart`}
      >
        {series.map((s, si) =>
          bar ? (
            values[si].map((y, i) => (
              <rect
                key={s.key + i}
                className={si ? "second" : "first"}
                x={4 + i * 19 + si * 7}
                y={44 - y * 4.4}
                width={6}
                height={y * 4.4}
                rx={1}
              />
            ))
          ) : (
            <polyline
              key={s.key}
              className={si ? "second" : "first"}
              points={values[si]
                .map((y, i) => `${4 + i * 22},${42 - y * 4.2}`)
                .join(" ")}
            />
          ),
        )}
      </svg>
      <span className="lands-legend">
        {series.map((s, si) => (
          <span key={s.key} className={si ? "second" : "first"}>
            {s.label}
          </span>
        ))}
        {v.unit && <span className="muted">{v.unit}</span>}
      </span>
    </div>
  );
}

// Inert is an action as it will appear, which does nothing in the preview.
function Inert({
  children,
  primary,
  danger,
}: {
  children: ReactNode;
  primary?: boolean;
  danger?: boolean;
}) {
  return (
    <span
      className={
        "lands-button" + (danger ? " is-danger" : primary ? " is-primary" : "")
      }
    >
      {children}
    </span>
  );
}

const statusSamples = ["Active", "Pending", "Disabled"];
const tones: Record<string, Tone> = {
  good: "good",
  warn: "warn",
  bad: "bad",
  neutral: "neutral",
};

// sample is a placeholder value for a column, by its format, so a
// previewed table reads like the real one without pretending to be data.
function sample(c: Column, row: number) {
  switch (c.format) {
    case "number":
      return [12, 3, 48][row];
    case "bytes":
      return ["1.2 GB", "340 MB", "8.4 GB"][row];
    case "date":
      return ["2 hours ago", "yesterday", "3 days ago"][row];
    case "bool":
      return row === 1 ? "No" : "Yes";
    case "mono":
      return <code>{["a1b2c3", "d4e5f6", "0a9b8c"][row]}</code>;
    case "list":
      return ["one, two", "three", "four, five"][row];
    case "link":
      return (
        <span className="plugin-link">
          example.com
          <ExternalLink size={12} aria-hidden="true" />
        </span>
      );
    case "status": {
      const tonesGiven = Object.entries(c.tones ?? {});
      const [label, tone] = tonesGiven[
        row % Math.max(tonesGiven.length, 1)
      ] ?? [statusSamples[row], row === 0 ? "good" : "neutral"];
      return <Status tone={tones[tone] ?? "neutral"}>{label}</Status>;
    }
  }
  return `${c.label} ${row + 1}`;
}
