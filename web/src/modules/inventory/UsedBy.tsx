import { TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { useList } from "../../lib/liststate";
import { usedAs, type DatabaseUse } from "./databaseUse";
import { assetHash } from "./types";

function Stacks({ of }: { of: DatabaseUse }) {
  return (
    <>
      {of.stacks.length === 0 && of.hidden === 0 && "None found"}
      {of.stacks.length > 0 && (
        <ul className="plain-list">
          {of.stacks.map((s) => (
            <li key={s.id}>
              <a href={assetHash(s.id)}>{s.name}</a>{" "}
              <span className="muted small">{usedAs(s)}</span>
            </li>
          ))}
        </ul>
      )}
      {of.hidden > 0 && (
        <span className="muted small">
          {of.hidden === 1
            ? "1 Stack you may not see"
            : `${of.hidden} Stacks you may not see`}
        </span>
      )}
    </>
  );
}

/** DatabaseUseTable is the overlay's table, for the map's table view. */
export function DatabaseUseTable({ list }: { list: DatabaseUse[] }) {
  return (
    <TableWrap label="Database use">
      <table>
        <thead>
          <tr>
            <th scope="col">Database</th>
            <th scope="col">Stacks</th>
          </tr>
        </thead>
        <tbody>
          {list.map((d) => (
            <tr key={d.id}>
              <th scope="row">
                <a href={assetHash(d.id)}>{d.name}</a>
              </th>
              <td>
                <Stacks of={d} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** UsedBy lists the Stacks that use one database, on its page. */
export function UsedBy({ database }: { database: string }) {
  const read = useList<DatabaseUse[]>("/inventory/database-use");
  const of = read.data?.find((d) => d.databaseId === database);
  if (!of) return null;
  return (
    <Panel title="Used By" meta="Stacks whose settings name it">
      <Stacks of={of} />
    </Panel>
  );
}
