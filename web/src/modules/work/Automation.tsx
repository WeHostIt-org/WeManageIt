import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, Empty, ErrorBox, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { SettingScope } from "../../components/SettingsSection";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import RowMenu from "../../components/RowMenu";
import { RuleBuilder } from "./RuleBuilder";
import {
  eventLabel,
  fromGraph,
  toGraph,
  type Rule,
  type RuleGraph,
} from "./rules";
import "./work.css";

type Saved = { id: string; version: number; rule: Rule };
type Flow = {
  id: string;
  version: number;
  name: string;
  description: string;
  graph?: RuleGraph;
};

type WorkRule = {
  id: string;
  name: string;
  description: string;
  events: string[];
  scheduled: boolean;
  operations: string[];
  projects: string[];
  disabled: boolean;
  updatedBy: string;
  updatedAt: string;
  audit: { action: string; actor: string; outcome: string; at: string }[];
};

/** WorkRules lists the Flows that automate Work, each opening in the Flow
 * editor, with its own recent audit entries: every rule, or with a project
 * those that name it and those that may act in any. For administrators. */
export function WorkRules({ project }: { project?: string }) {
  const [all, setRules] = useState<WorkRule[] | null>(null);
  const [error, setError] = useState("");
  const [forbidden, setForbidden] = useState(false);
  const [building, setBuilding] = useState<"new" | Saved | null>(null);
  const [notice, setNotice] = useState("");
  const load = () =>
    api<WorkRule[]>("/flows/work-rules")
      .then(setRules)
      .catch((e) => {
        if ((e as { status?: number })?.status === 403) setForbidden(true);
        else setError(message(e));
      });
  useEffect(() => {
    void load();
  }, []);
  /** read is a rule as the builder knows it; null when it has become more
   * than that in Flows. */
  async function read(id: string): Promise<Saved | null> {
    const f = await api<Flow>("/flows/" + id);
    const rule = f.graph && fromGraph(f.name, f.description, f.graph);
    return rule ? { id, version: f.version, rule } : null;
  }
  async function act(r: WorkRule, what: "edit" | "toggle" | "remove") {
    setError("");
    setNotice("");
    try {
      if (what === "remove") {
        const sure = await confirmAction({
          title: `Remove Rule “${r.name}”?`,
          body: "Its Flow goes to the trash. What it did to issues stays.",
          confirmLabel: "Remove Rule",
          danger: true,
        });
        if (!sure) return;
        const { version } = await api<Flow>("/flows/" + r.id);
        await api("/flows/" + r.id, "DELETE", { version });
        setNotice(`${r.name} is removed.`);
        return void load();
      }
      const saved = await read(r.id);
      if (!saved) {
        // Only Flows can show all of it.
        location.hash = "#Flows?flow=" + encodeURIComponent(r.id);
        return;
      }
      if (what === "edit") return setBuilding(saved);
      const rule = { ...saved.rule, on: !saved.rule.on };
      await api("/flows/" + r.id, "PUT", {
        name: rule.name,
        description: rule.description,
        kind: "graph",
        graph: toGraph(rule),
        version: saved.version,
      });
      setNotice(`${r.name} is ${rule.on ? "on" : "off"}.`);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  const rules =
    all?.filter(
      (r) =>
        !project || r.projects.length === 0 || r.projects.includes(project),
    ) ?? null;
  if (forbidden)
    return (
      <Panel title="Automation Rules">
        <p className="muted">
          Only administrators see automation rules, which are Flows.
        </p>
      </Panel>
    );
  return (
    <Panel
      title="Automation Rules"
      meta={rules ? String(rules.length) : undefined}
      action={
        <Button className="primary" onClick={() => setBuilding("new")}>
          New Rule
        </Button>
      }
    >
      <SettingScope
        scope="workspace"
        detail="in the projects each rule names, or in all"
      />
      <p className="help-text">
        Rules are Flows that start on Work events or a schedule and change
        issues as the person who saved them. Edit opens the simple ones here,
        and the others in Flows.
        {project &&
          " These name this project, or name none and may act in any."}
      </p>
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {notice}
      </p>
      {building && (
        <RuleBuilder
          project={project}
          saved={building === "new" ? undefined : building}
          onClose={() => setBuilding(null)}
          onSaved={(name) => {
            setBuilding(null);
            setNotice(`${name} is saved.`);
            void load();
          }}
        />
      )}
      {!rules ? (
        !error && <LoadingPlaceholder label="Loading automation rules" />
      ) : rules.length === 0 ? (
        <Empty title="No Rules Yet">
          Choose New Rule and start from a ready-made one, such as Close Stale
          Issues or Assign New Bugs.
        </Empty>
      ) : (
        <TableWrap label="Automation rules">
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Rule</th>
                <th scope="col">Projects</th>
                <th scope="col">Starts On</th>
                <th scope="col">Does</th>
                <th scope="col">Recent Audit</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rules.map((r) => (
                <tr key={r.id}>
                  <td>
                    <a href={"#Flows?flow=" + encodeURIComponent(r.id)}>
                      {r.name}
                    </a>{" "}
                    {r.disabled && <Badge>Off</Badge>}
                    {r.description && (
                      <p className="work-muted">{r.description}</p>
                    )}
                  </td>
                  <td>{r.projects.join(", ") || "Any"}</td>
                  <td>
                    {[
                      ...r.events.map((e) => eventLabel(e)),
                      ...(r.scheduled ? ["Schedule"] : []),
                    ].join(", ") || "Other triggers"}
                  </td>
                  <td>{r.operations.join(", ") || "Reads only"}</td>
                  <td>
                    {r.audit.length === 0 ? (
                      "None"
                    ) : (
                      <ul className="work-list">
                        {r.audit.map((a, i) => (
                          <li key={i}>
                            {formatDateTime(a.at)} {a.action} by {a.actor}
                            {a.outcome !== "success" && ` (${a.outcome})`}
                          </li>
                        ))}
                      </ul>
                    )}
                  </td>
                  <td>
                    <div className="work-actions">
                      <Button
                        aria-label={"Edit " + r.name}
                        onClick={() => act(r, "edit")}
                      >
                        Edit
                      </Button>
                      <RowMenu
                        label={r.name}
                        actions={[
                          {
                            label: r.disabled ? "Turn On" : "Turn Off",
                            onSelect: () => void act(r, "toggle"),
                          },
                          {
                            label: "Remove",
                            danger: true,
                            onSelect: () => void act(r, "remove"),
                          },
                        ]}
                      />
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}
