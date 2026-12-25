import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import BarChart from "../../components/BarChart";
import LineChart from "../../components/LineChart";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  boardApi,
  gadgetFieldLabels,
  gadgetLabels,
  issueHash,
  searchApi,
  type Board,
  type Dashboard,
  type Gadget,
  type GadgetData,
  type SavedFilter,
} from "./model";
import { ItemStar, MarkedOptions } from "./ProjectBadge";
import { gadgetBasis, gadgetHref } from "./basis";
import { useVisit } from "./store";
import { IssueTable } from "./ui";
import { ShareEditor, shareSummary } from "./share";
import { ViewBlocks } from "../marketplace/Blocks";
import "./work.css";

const blankGadget = (kind: string): Gadget => ({
  id: "",
  kind,
  title: "",
  filterId: "",
  wql: "",
  field: kind === "stats" || kind === "table" ? "status" : "",
  yField: kind === "table" ? "priority" : "",
  chart: "",
  days: kind === "created-resolved" ? 30 : 0,
  boardId: "",
  limit: kind === "results" ? 10 : 0,
});

function fromHash() {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("dashboard") ??
    ""
  );
}

/** WorkDashboards shows dashboards of gadgets: charts and lists of issues,
 * each computed with the viewer's own rights. Owners add, arrange and
 * share gadgets. */
export default function WorkDashboards() {
  const [list, setList] = useState<Dashboard[] | null>(null);
  const [id, setId] = useState(fromHash);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Dashboard | "new" | null>(null);
  const load = () =>
    searchApi
      .dashboards()
      .then((d) => {
        setList(d);
        setError("");
        if (!d.some((x) => x.id === id)) setId(d[0]?.id ?? "");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  useEffect(() => {
    if (id) history.replaceState(null, "", "#Work dashboards?dashboard=" + id);
  }, [id]);
  const current = list?.find((d) => d.id === id) ?? null;
  useVisit("dashboard", current?.id);

  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Work Dashboards"
        description="Gadgets that chart and list issues. Each shows only what you may browse."
        action={
          <Button className="primary" onClick={() => setEditing("new")}>
            Create Dashboard
          </Button>
        }
      />
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading dashboards" />
      ) : list.length === 0 ? (
        <Empty title="No Dashboards Yet">
          Create a dashboard and add gadgets such as statistics, filter results
          and created vs resolved.
        </Empty>
      ) : (
        <>
          <div className="work-toolbar">
            <Field label="Dashboard">
              <select value={id} onChange={(e) => setId(e.target.value)}>
                <MarkedOptions
                  kind="dashboard"
                  items={list.map((d) => ({
                    id: d.id,
                    label: d.name + (d.mine ? "" : ` (${d.ownerName})`),
                  }))}
                />
              </select>
            </Field>
            {current && (
              <ItemStar kind="dashboard" id={current.id} name={current.name} />
            )}
            {current?.mine && (
              <Button onClick={() => setEditing(current)}>
                Edit Dashboard
              </Button>
            )}
          </div>
          {current && (
            <>
              <p className="work-note">
                {current.description || "A dashboard."} Shared with{" "}
                {shareSummary(current.shares).toLowerCase()}
                {current.mine ? "" : `, by ${current.ownerName}`}.
              </p>
              {current.gadgets.length === 0 ? (
                <Empty title="No Gadgets Yet">
                  {current.mine
                    ? "Choose Edit Dashboard to add gadgets."
                    : "Its owner has not added gadgets yet."}
                </Empty>
              ) : (
                <div className="work-gadgets">
                  {current.gadgets.map((g) => (
                    <GadgetView key={g.id} dashboard={current.id} gadget={g} />
                  ))}
                </div>
              )}
            </>
          )}
        </>
      )}
      {editing && (
        <EditDashboard
          dashboard={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={(d) => {
            setEditing(null);
            setId(d.id);
            void load();
          }}
          onRemoved={() => {
            setEditing(null);
            setId("");
            void load();
          }}
        />
      )}
    </div>
  );
}

function GadgetView({
  dashboard,
  gadget,
}: {
  dashboard: string;
  gadget: Gadget;
}) {
  const [data, setData] = useState<GadgetData | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    searchApi
      .gadget(dashboard, gadget.id)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [dashboard, gadget.id]);
  useLive(["api:/work/issues", "api:/work/sprints"], load, { enabled: true });
  const title = gadget.title || gadgetLabels[gadget.kind] || gadget.kind;
  if (gadget.kind === "plugin")
    return (
      <ViewBlocks
        title={title}
        load={() =>
          api<{ result?: unknown; error?: string }>(
            `/work/dashboards/${encodeURIComponent(dashboard)}/gadgets/${encodeURIComponent(gadget.id)}/plugin`,
            "POST",
          ).then((r) => {
            if (r.error) throw new Error(r.error);
            return r.result;
          })
        }
        run={() =>
          Promise.reject(new Error("Plugin gadgets only show information."))
        }
        deps={[dashboard, gadget.id]}
      />
    );
  return (
    <Panel title={title}>
      <ErrorBox error={error} />
      {!data ? (
        !error && <LoadingPlaceholder label={`Loading ${title}`} />
      ) : data.note ? (
        <p className="work-note">{data.note}</p>
      ) : (
        <>
          <GadgetBody gadget={gadget} data={data} title={title} />
          {data.caveat && <p className="work-note">{data.caveat}</p>}
          <p className="work-note">
            {gadgetBasis(gadget, data)}
            {gadgetHref(gadget) && (
              <>
                {" "}
                <a href={gadgetHref(gadget)}>Show Issues</a>
              </>
            )}
          </p>
        </>
      )}
    </Panel>
  );
}

function GadgetBody({
  gadget,
  data,
  title,
}: {
  gadget: Gadget;
  data: GadgetData;
  title: string;
}) {
  switch (data.kind) {
    case "stats":
    case "sla":
      return data.total === 0 ? (
        <p className="work-note">No issues.</p>
      ) : gadget.chart === "pie" ? (
        <ShareOfTotal
          label={title}
          categories={data.categories}
          values={data.bars[0]?.values ?? []}
          total={data.total}
        />
      ) : gadget.chart === "table" ? (
        <TableWrap label={title}>
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">
                  {gadgetFieldLabels[gadget.field] ?? "Group"}
                </th>
                <th scope="col">Issues</th>
              </tr>
            </thead>
            <tbody>
              {data.categories.map((c, i) => (
                <tr key={c}>
                  <td>{c}</td>
                  <td>{data.bars[0]?.values[i] ?? 0}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      ) : (
        <BarChart
          label={title}
          categories={data.categories}
          series={data.bars}
          unit=""
        />
      );
    case "table":
      return (
        <TableWrap label={title}>
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">
                  {gadgetFieldLabels[gadget.field] ?? ""} by{" "}
                  {gadgetFieldLabels[gadget.yField] ?? ""}
                </th>
                {data.categories.map((c) => (
                  <th key={c} scope="col">
                    {c}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {data.rows.map((r, i) => (
                <tr key={r}>
                  <th scope="row">{r}</th>
                  {data.cells[i]?.map((n, j) => (
                    <td key={j}>{n}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      );
    case "results":
    case "assigned":
      return (
        <>
          <IssueTable
            rows={data.items}
            label={title}
            empty={<p className="work-note">No issues.</p>}
          />
          {data.total > data.items.length && (
            <p className="work-note">
              {data.items.length} of {data.total} issues.
            </p>
          )}
        </>
      );
    case "created-resolved":
      return (
        <LineChart label={title} series={data.series} unit="" max={0} utc />
      );
    case "burndown":
      return data.report ? (
        <LineChart
          label={title}
          series={data.report.series}
          unit=""
          max={0}
          utc
        />
      ) : null;
    case "activity":
      return data.activity.length === 0 ? (
        <p className="work-note">Nothing changed lately.</p>
      ) : (
        <ul className="work-activity">
          {data.activity.map((a, i) => (
            <li key={i}>
              <a href={issueHash(a.key)}>{a.key}</a> {a.summary}: {a.actorName}{" "}
              changed {a.field}
              {a.to ? ` to ${a.to}` : ""}{" "}
              <time dateTime={a.at}>{formatDateTime(a.at)}</time>
            </li>
          ))}
        </ul>
      );
    case "health":
      return data.assets.length === 0 ? (
        <p className="work-note">No open issues name assets you may read.</p>
      ) : (
        <ul className="work-activity">
          {data.assets.map((a) => (
            <li key={a.id}>
              <a href={`#inventory/asset/${encodeURIComponent(a.id)}`}>
                {a.name}
              </a>{" "}
              <Badge
                tone={
                  a.health === "healthy"
                    ? "good"
                    : a.health === "critical" || a.health === "down"
                      ? "bad"
                      : a.health
                        ? "warn"
                        : "neutral"
                }
              >
                {a.health || a.state || "Unknown"}
              </Badge>{" "}
              {a.open} open {a.open === 1 ? "issue" : "issues"}
            </li>
          ))}
        </ul>
      );
  }
  return null;
}

/** ShareOfTotal shows each group's part of the whole (what a pie chart
 * shows) as labelled bars with percentages, so no colour is needed to
 * tell groups apart. */
function ShareOfTotal({
  label,
  categories,
  values,
  total,
}: {
  label: string;
  categories: string[];
  values: number[];
  total: number;
}) {
  return (
    <ul className="work-share" aria-label={label}>
      {categories.map((c, i) => {
        const pct = total ? Math.round(((values[i] ?? 0) / total) * 100) : 0;
        return (
          <li key={c}>
            <span className="work-share-label">
              {c}: {values[i] ?? 0} ({pct}%)
            </span>
            <span className="work-share-track" aria-hidden="true">
              <span className="work-share-fill" style={{ width: `${pct}%` }} />
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function EditDashboard({
  dashboard,
  onClose,
  onSaved,
  onRemoved,
}: {
  dashboard: Dashboard | null;
  onClose: () => void;
  onSaved: (d: Dashboard) => void;
  onRemoved: () => void;
}) {
  const [form, setForm] = useState({
    name: dashboard?.name ?? "",
    description: dashboard?.description ?? "",
    shares: dashboard?.shares ?? [],
    gadgets: dashboard?.gadgets ?? [],
  });
  const [filters, setFilters] = useState<SavedFilter[]>([]);
  const [boards, setBoards] = useState<Board[]>([]);
  const [add, setAdd] = useState("stats");
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [moved, setMoved] = useState("");
  const named = (g: Gadget) => g.title || (gadgetLabels[g.kind] ?? g.kind);
  useEffect(() => {
    void searchApi
      .filters()
      .then(setFilters)
      .catch(() => setFilters([]));
    void boardApi
      .list()
      .then(setBoards)
      .catch(() => setBoards([]));
  }, []);
  const setGadget = (i: number, p: Partial<Gadget>) =>
    setForm({
      ...form,
      gadgets: form.gadgets.map((g, j) => (j === i ? { ...g, ...p } : g)),
    });
  const move = (i: number, by: number) => {
    const g = [...form.gadgets];
    const [x] = g.splice(i, 1);
    g.splice(i + by, 0, x);
    setForm({ ...form, gadgets: g });
    setMoved(`${named(x)} is now gadget ${i + by + 1} of ${g.length}.`);
  };
  async function save() {
    setError("");
    try {
      onSaved(
        await searchApi.saveDashboard(
          { ...form, version: dashboard?.version },
          dashboard?.id,
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      title={dashboard ? "Edit Dashboard" : "Create Dashboard"}
      onClose={onClose}
      wide
    >
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={80}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={form.description}
            maxLength={500}
            onChange={(e) => setForm({ ...form, description: e.target.value })}
          />
        </Field>
        <ShareEditor
          shares={form.shares}
          onChange={(shares) => setForm({ ...form, shares })}
        />
        <fieldset className="work-fieldset">
          <legend>Gadgets</legend>
          <p className="sr-only" role="status">
            {moved}
          </p>
          {form.gadgets.map((g, i) => (
            <div key={i} className="work-gadget-edit">
              <p>
                <strong>
                  {i + 1}. {gadgetLabels[g.kind] ?? g.kind}
                </strong>
              </p>
              <Field label="Title">
                <input
                  value={g.title}
                  maxLength={80}
                  onChange={(e) => setGadget(i, { title: e.target.value })}
                />
              </Field>
              {g.kind === "plugin" && (
                <>
                  <Field
                    label="Plugin Gadget"
                    hint="The plugin and its gadget, such as example-plugin/deploys. It shows where an administrator granted the plugin gadgets and the project shows plugin extensions."
                  >
                    <input
                      value={g.plugin ?? ""}
                      maxLength={140}
                      spellCheck={false}
                      onChange={(e) =>
                        setGadget(i, { plugin: e.target.value.trim() })
                      }
                    />
                  </Field>
                  <Field
                    label="Project"
                    hint="The project key the gadget reads, such as OPS. Only people who may browse it see the gadget."
                  >
                    <input
                      value={g.project ?? ""}
                      maxLength={10}
                      spellCheck={false}
                      onChange={(e) =>
                        setGadget(i, { project: e.target.value.toUpperCase() })
                      }
                    />
                  </Field>
                </>
              )}
              {!["burndown", "assigned", "plugin"].includes(g.kind) && (
                <>
                  <Field label="Saved Filter">
                    <select
                      value={g.filterId}
                      onChange={(e) =>
                        setGadget(i, { filterId: e.target.value })
                      }
                    >
                      <option value="">Its Own Query</option>
                      {filters.map((f) => (
                        <option key={f.id} value={f.id}>
                          {f.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                  {!g.filterId && (
                    <Field
                      label="Query (WQL)"
                      hint="Empty counts every issue you may browse."
                    >
                      <input
                        value={g.wql}
                        maxLength={2000}
                        spellCheck={false}
                        onChange={(e) => setGadget(i, { wql: e.target.value })}
                      />
                    </Field>
                  )}
                </>
              )}
              {(g.kind === "stats" || g.kind === "table") && (
                <Field label={g.kind === "table" ? "Rows" : "Group By"}>
                  <select
                    value={g.field}
                    onChange={(e) => setGadget(i, { field: e.target.value })}
                  >
                    {Object.entries(gadgetFieldLabels).map(([k, l]) => (
                      <option key={k} value={k}>
                        {l}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              {g.kind === "stats" && (
                <Field label="Show As">
                  <select
                    value={g.chart}
                    onChange={(e) => setGadget(i, { chart: e.target.value })}
                  >
                    <option value="">Bar Chart</option>
                    <option value="pie">Share of Total</option>
                    <option value="table">Table</option>
                  </select>
                </Field>
              )}
              {g.kind === "table" && (
                <Field label="Columns">
                  <select
                    value={g.yField}
                    onChange={(e) => setGadget(i, { yField: e.target.value })}
                  >
                    {Object.entries(gadgetFieldLabels).map(([k, l]) => (
                      <option key={k} value={k}>
                        {l}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              {g.kind === "created-resolved" && (
                <Field label="Period">
                  <select
                    value={g.days || 30}
                    onChange={(e) =>
                      setGadget(i, { days: Number(e.target.value) })
                    }
                  >
                    {[7, 14, 30, 90, 180].map((d) => (
                      <option key={d} value={d}>
                        Last {d} Days
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              {(g.kind === "results" || g.kind === "assigned") && (
                <Field label="Issues Shown">
                  <input
                    type="number"
                    min={1}
                    max={50}
                    value={g.limit || 10}
                    onChange={(e) =>
                      setGadget(i, { limit: Number(e.target.value) })
                    }
                  />
                </Field>
              )}
              {g.kind === "burndown" && (
                <Field label="Board">
                  <select
                    value={g.boardId}
                    onChange={(e) => setGadget(i, { boardId: e.target.value })}
                  >
                    <option value="">Choose a Board</option>
                    {boards
                      .filter((b) => b.kind === "scrum")
                      .map((b) => (
                        <option key={b.id} value={b.id}>
                          {b.projectKey}: {b.name}
                        </option>
                      ))}
                  </select>
                </Field>
              )}
              <div className="form-actions">
                <button
                  type="button"
                  disabled={i === 0}
                  aria-label={`Move ${named(g)} Up`}
                  onClick={() => move(i, -1)}
                >
                  Move Up
                </button>
                <button
                  type="button"
                  disabled={i === form.gadgets.length - 1}
                  aria-label={`Move ${named(g)} Down`}
                  onClick={() => move(i, 1)}
                >
                  Move Down
                </button>
                <button
                  type="button"
                  aria-label={`Remove Gadget ${named(g)}`}
                  onClick={() =>
                    setForm({
                      ...form,
                      gadgets: form.gadgets.filter((_, j) => j !== i),
                    })
                  }
                >
                  Remove Gadget
                </button>
              </div>
            </div>
          ))}
          {form.gadgets.length < 20 && (
            <div className="work-toolbar">
              <Field label="New Gadget">
                <select value={add} onChange={(e) => setAdd(e.target.value)}>
                  {Object.entries(gadgetLabels).map(([k, l]) => (
                    <option key={k} value={k}>
                      {l}
                    </option>
                  ))}
                </select>
              </Field>
              <button
                type="button"
                onClick={() =>
                  setForm({
                    ...form,
                    gadgets: [...form.gadgets, blankGadget(add)],
                  })
                }
              >
                Add Gadget
              </button>
            </div>
          )}
        </fieldset>
        <ErrorBox error={error} />
        <div className="form-actions">
          {dashboard &&
            (confirm ? (
              <Button
                className="danger"
                onClick={async () => {
                  try {
                    await searchApi.removeDashboard(dashboard.id);
                    onRemoved();
                  } catch (e) {
                    setError(message(e));
                  }
                }}
              >
                Confirm Remove Dashboard
              </Button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                Remove Dashboard
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={save}>
            Save Dashboard
          </Button>
        </div>
      </div>
    </Modal>
  );
}
