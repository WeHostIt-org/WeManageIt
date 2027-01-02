// The environments as a table: one line each, sorted by any column. The
// sort is kept per person.
import type { ReactNode } from "react";
import { ArrowDown, ArrowUp } from "lucide-react";
import type { Environment } from "../../lib/api";
import { useViewChoice } from "../../lib/viewChoices";
import { serverItem } from "../../lib/quickaccess";
import { ItemStar } from "../../components/QuickAccessStar";
import { TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { parseSort, sortRows, type EnvironmentRow, type SortKey } from "./rows";
import "./environments.css";

const columns: [SortKey, string][] = [
  ["name", "Name"],
  ["connection", "Connection"],
  ["seen", "Last Seen"],
  ["engine", "Engine"],
  ["workloads", "Workloads"],
  ["tags", "Tags"],
];

export default function EnvironmentTable({
  rows,
  onOpen,
  actions,
}: {
  rows: EnvironmentRow[];
  onOpen: (e: Environment) => void;
  actions?: (e: Environment) => ReactNode;
}) {
  const [saved, save] = useViewChoice("environments-sort");
  const sort = parseSort(saved);
  return (
    <TableWrap label="Environments">
      <table className="environment-table">
        <thead>
          <tr>
            {columns.map(([key, title]) => {
              const on = sort.key === key;
              const Icon = sort.down ? ArrowDown : ArrowUp;
              return (
                <th
                  key={key}
                  scope="col"
                  aria-sort={
                    on ? (sort.down ? "descending" : "ascending") : undefined
                  }
                >
                  <button
                    type="button"
                    className="sort-button"
                    onClick={() => save((on && !sort.down ? "-" : "") + key)}
                  >
                    {title}
                    {on && <Icon size={14} aria-hidden="true" />}
                  </button>
                </th>
              );
            })}
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {sortRows(rows, sort).map(
            ({ environment: e, state, seen, engine, running }) => (
              <tr key={e.id}>
                <th scope="row">
                  <button
                    type="button"
                    className="link-button"
                    onClick={() => onOpen(e)}
                  >
                    {e.name}
                  </button>
                  {e.kind !== "kubernetes" && (
                    <ItemStar item={serverItem(e.id)} name={e.name} />
                  )}
                </th>
                <td>
                  <Status
                    tone={
                      state === "Connected" || state === "Online"
                        ? "good"
                        : state === "Unreachable"
                          ? "bad"
                          : "neutral"
                    }
                  >
                    {state}
                  </Status>
                  {e.connection?.mode === "async" && (
                    <small className="muted">
                      {e.connection.asleep ? "Asleep" : "Async agent"}
                    </small>
                  )}
                </td>
                <td>{seen === null ? "—" : <Ago at={seen} />}</td>
                <td>{engine}</td>
                <td>
                  {running === null
                    ? "—"
                    : `${running} ${e.kind === "kubernetes" ? "pods" : "running"}`}
                </td>
                <td>
                  <span className="tags">
                    {e.tags.map((t) => (
                      <span key={t}>{t}</span>
                    ))}
                  </span>
                </td>
                {actions && <td>{actions(e)}</td>}
              </tr>
            ),
          )}
        </tbody>
      </table>
    </TableWrap>
  );
}
