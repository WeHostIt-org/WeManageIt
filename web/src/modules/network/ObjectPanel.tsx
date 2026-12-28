import { useDeferredValue, useState } from "react";
import { Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { ListState } from "../../components/ListState";
import { Badge, Empty, TableWrap } from "../../components/ui";
import { Ago } from "../../components/workspace";
import { useList } from "../../lib/liststate";
import { DeleteDialog, ObjectDialog } from "./dialogs";
import {
  columnsOf,
  showValue,
  statusTone,
  type Kind,
  type NetObject,
  type Page,
  type Values,
} from "./model";
import { titleCase } from "../../lib/workspaces";

const pageSize = 100;

const sources: Record<string, string> = {
  agent: "Agent",
  cloud: "Cloud",
  dhcp: "DHCP",
  import: "Import",
};

// ObjectPanel is the list of one kind of object, with adding, editing and
// deleting for those who may.
export default function ObjectPanel({
  kind,
  kinds,
  write,
  query = {},
  heading,
  empty,
  preset,
  presetNames,
  extra,
  onChanged,
}: {
  kind: Kind;
  kinds: Kind[];
  /** The caller may add objects; which rows they may change, each row says. */
  write: boolean;
  /** Narrows the list, such as { within: "192.0.2.0/24" }. */
  query?: Record<string, string>;
  heading?: string;
  empty: string;
  preset?: Values;
  presetNames?: Record<string, string>;
  extra?: (o: NetObject) => { label: string; onSelect: () => void } | null;
  onChanged?: () => void;
}) {
  const [q, setQ] = useState(""),
    [page, setPage] = useState(0),
    [edit, setEdit] = useState<NetObject | "new" | null>(null),
    [gone, setGone] = useState<NetObject | null>(null);
  const asked = useDeferredValue(q.trim());
  const params = new URLSearchParams({
    ...query,
    limit: String(pageSize),
    offset: String(page * pageSize),
  });
  if (asked) params.set("q", asked);
  const read = useList<Page>(`/ipam/objects/${kind.key}?${params}`);
  const columns = columnsOf(kind);
  const total = read.data?.total ?? 0;
  const reload = () => {
    void read.retry();
    onChanged?.();
  };
  const add = write && (
    <button type="button" onClick={() => setEdit("new")}>
      <Plus size={16} aria-hidden="true" />
      Add {kind.singular}
    </button>
  );
  const label = heading ?? kind.label;
  return (
    <section className="panel" aria-label={label}>
      <div className="panel-heading">
        <h2>{label}</h2>
        {(total > 0 || asked) && add}
      </div>
      {edit && (
        <ObjectDialog
          kind={kind}
          object={edit === "new" ? undefined : edit}
          preset={preset}
          presetNames={presetNames}
          onClose={() => setEdit(null)}
          onSaved={() => {
            setEdit(null);
            reload();
          }}
        />
      )}
      {gone && (
        <DeleteDialog
          kind={kind}
          kinds={kinds}
          object={gone}
          onClose={() => setGone(null)}
          onDeleted={() => {
            setGone(null);
            reload();
          }}
        />
      )}
      {(total > 10 || q) && (
        <div className="toolbar">
          <input
            type="search"
            className="search"
            aria-label={"Search " + label}
            placeholder={"Search " + kind.label}
            value={q}
            onChange={(e) => {
              setQ(e.target.value);
              setPage(0);
            }}
          />
        </div>
      )}
      <ListState
        read={read}
        loading={"Loading " + kind.label}
        empty={
          asked ? (
            <Empty
              title="Nothing Matches"
              action={
                <button type="button" onClick={() => setQ("")}>
                  Clear Search
                </button>
              }
            >
              Nothing here matches “{asked}”.
            </Empty>
          ) : (
            <Empty title={`No ${kind.label} Yet`} action={add || undefined}>
              {empty}
            </Empty>
          )
        }
      >
        <TableWrap>
          <table aria-label={label}>
            <thead>
              <tr>
                <th>{titleCase(kind.singular)}</th>
                {columns.map((c) => (
                  <th key={c.key}>{titleCase(c.label)}</th>
                ))}
                <th>Source</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {read.data?.items.map((o) => {
                const more = extra?.(o);
                return (
                  <tr key={o.id}>
                    <td>
                      <strong
                        className={
                          ["prefixes", "ranges", "addresses"].includes(kind.key)
                            ? "mono"
                            : undefined
                        }
                      >
                        {o.name}
                      </strong>
                      {o.description && <small>{o.description}</small>}
                      {o.tags.length > 0 && <small>{o.tags.join(", ")}</small>}
                    </td>
                    {columns.map((c) => {
                      const v = showValue(o, c);
                      return (
                        <td
                          key={c.key}
                          className={
                            c.type === "mac" || c.type === "dns"
                              ? "mono"
                              : undefined
                          }
                        >
                          {c.key === "status" ? (
                            <Badge tone={statusTone(String(o.values.status))}>
                              {v}
                            </Badge>
                          ) : (
                            v || <span className="muted">None</span>
                          )}
                        </td>
                      );
                    })}
                    <td>
                      {sources[o.source] ?? "Manual"}
                      {o.lastSeen && (
                        <small>
                          Seen <Ago at={o.lastSeen} />
                        </small>
                      )}
                      {o.reservedUntil && (
                        <small>
                          Ends <Ago at={o.reservedUntil} />
                        </small>
                      )}
                    </td>
                    <td>
                      {(more || o.canWrite) && (
                        <ActionGroup
                          target={o.name}
                          main={[
                            ...(more ? [more] : []),
                            ...(o.canWrite
                              ? [{ label: "Edit", onSelect: () => setEdit(o) }]
                              : []),
                          ]}
                          more={
                            o.canWrite
                              ? [
                                  {
                                    label: "Delete " + kind.singular,
                                    danger: true,
                                    onSelect: () => setGone(o),
                                  },
                                ]
                              : []
                          }
                        />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      {total > pageSize && (
        <div className="button-row" role="group" aria-label="Pages">
          <button
            type="button"
            disabled={page === 0}
            onClick={() => setPage(page - 1)}
          >
            Previous
          </button>
          <span className="muted">
            {page * pageSize + 1} to {Math.min(total, (page + 1) * pageSize)} of{" "}
            {total}
          </span>
          <button
            type="button"
            disabled={(page + 1) * pageSize >= total}
            onClick={() => setPage(page + 1)}
          >
            Next
          </button>
        </div>
      )}
    </section>
  );
}
