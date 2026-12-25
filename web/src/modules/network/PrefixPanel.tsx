import { useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { ListState } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { DeleteDialog, ObjectDialog, RefSelect } from "./dialogs";
import {
  freeText,
  statusTone,
  title,
  usedTone,
  type Branch,
  type Kind,
  type NetObject,
  type Reservation,
  type Values,
} from "./model";
import ObjectPanel from "./ObjectPanel";

// PrefixPanel is the tree of prefixes, how full each is, and what is in the
// one chosen.
export default function PrefixPanel({
  kinds,
  write,
}: {
  kinds: Kind[];
  write: boolean;
}) {
  const [domain, setDomain] = useState(""),
    [open, setOpen] = useState<Branch | null>(null),
    [edit, setEdit] = useState<{ object?: NetObject; preset?: Values } | null>(
      null,
    ),
    [gone, setGone] = useState<NetObject | null>(null),
    [take, setTake] = useState<Branch | null>(null);
  const tree = useList<Branch[]>(
    `/ipam/tree?routingDomain=${domain || "none"}`,
  );
  const kind = (key: string) => kinds.find((k) => k.key === key)!;
  const prefixes = kind("prefixes");
  const reload = () => void tree.retry();
  const add = write && (
    <button
      type="button"
      onClick={() => setEdit({ preset: { routingDomain: domain } })}
    >
      <Plus size={16} aria-hidden="true" />
      Add Prefix
    </button>
  );
  return (
    <>
      {edit && (
        <ObjectDialog
          kind={prefixes}
          object={edit.object}
          preset={edit.preset}
          onClose={() => setEdit(null)}
          onSaved={() => {
            setEdit(null);
            reload();
          }}
        />
      )}
      {gone && (
        <DeleteDialog
          kind={prefixes}
          kinds={kinds}
          object={gone}
          onClose={() => setGone(null)}
          onDeleted={() => {
            setGone(null);
            setOpen(null);
            reload();
          }}
        />
      )}
      {take && (
        <ReserveDialog
          prefix={take}
          onClose={() => setTake(null)}
          onDone={reload}
        />
      )}
      <section className="panel" aria-label="Prefixes">
        <div className="panel-heading">
          <h2>Prefixes</h2>
          {!!tree.data?.length && add}
        </div>
        <div className="toolbar">
          <RefSelect
            aria-label="Routing domain"
            kind="routing-domains"
            value={domain}
            none="Global Routing Domain"
            onChange={(id) => {
              setDomain(id);
              setOpen(null);
            }}
          />
        </div>
        <ListState
          read={tree}
          loading="Loading prefixes"
          empty={
            <Empty title="No Prefixes Yet" action={add || undefined}>
              Write down your networks here, such as 192.0.2.0/24. Smaller ones
              are shown inside the larger ones.
            </Empty>
          }
        >
          <TableWrap>
            <table aria-label="Prefixes">
              <thead>
                <tr>
                  <th>PREFIX</th>
                  <th>ROLE</th>
                  <th>STATUS</th>
                  <th>USED</th>
                  <th>NEXT FREE</th>
                  <th>SITE AND VLAN</th>
                  <th>ACTIONS</th>
                </tr>
              </thead>
              <tbody>
                {tree.data?.map((b) => {
                  const status = String(b.values.status);
                  return (
                    <tr key={b.id}>
                      <td>
                        <div
                          className="net-branch"
                          data-depth={Math.min(b.depth, 6)}
                        >
                          <strong className="mono">{b.name}</strong>
                          {b.depth > 0 && (
                            <span className="net-hidden">
                              , level {b.depth + 1}
                            </span>
                          )}
                          {b.description && <small>{b.description}</small>}
                        </div>
                      </td>
                      <td>
                        {String(b.values.role || "") || (
                          <span className="muted">None</span>
                        )}
                      </td>
                      <td>
                        <Badge tone={statusTone(status)}>{title(status)}</Badge>
                      </td>
                      <td className="net-used">
                        <div className="meter-track" aria-hidden="true">
                          <i
                            className={usedTone(b.used)}
                            style={{ width: Math.min(100, b.used) + "%" }}
                          />
                        </div>
                        {b.used > 0 && b.used < 1
                          ? "Under 1%"
                          : Math.round(b.used) + "%"}
                        <small>{freeText(b)}</small>
                      </td>
                      <td className="mono">
                        {b.next || <span className="muted">None</span>}
                      </td>
                      <td>
                        {b.refs.site?.name}
                        {b.refs.vlan && <small>VLAN {b.refs.vlan.name}</small>}
                        {!b.refs.site && !b.refs.vlan && (
                          <span className="muted">None</span>
                        )}
                      </td>
                      <td>
                        <ActionGroup
                          target={b.name}
                          main={[
                            {
                              label: "Addresses",
                              onSelect: () => setOpen(b),
                            },
                          ]}
                          more={[
                            ...(b.canReserve
                              ? [
                                  {
                                    label: "Reserve",
                                    onSelect: () => setTake(b),
                                  },
                                ]
                              : []),
                            ...(b.canWrite
                              ? [
                                  {
                                    label: "Add Prefix Inside",
                                    onSelect: () =>
                                      setEdit({
                                        preset: {
                                          prefix: b.name,
                                          routingDomain: domain,
                                          site: b.refs.site?.id ?? "",
                                        },
                                      }),
                                  },
                                  {
                                    label: "Edit",
                                    onSelect: () => setEdit({ object: b }),
                                  },
                                  {
                                    label: "Delete Prefix",
                                    danger: true,
                                    onSelect: () => setGone(b),
                                  },
                                ]
                              : []),
                          ]}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        </ListState>
      </section>
      {open && (
        <ObjectPanel
          key={open.id}
          kind={kind("addresses")}
          kinds={kinds}
          write={open.canWrite}
          query={{ within: open.name, routingDomain: domain || "none" }}
          heading={"Addresses in " + open.name}
          empty="Nothing in this prefix is written down yet."
          preset={{ address: open.next, routingDomain: domain }}
          presetNames={{ routingDomain: open.refs.routingDomain?.name ?? "" }}
          onChanged={reload}
        />
      )}
      <ObjectPanel
        kind={kind("ranges")}
        kinds={kinds}
        write={write}
        empty="Ranges keep addresses from being handed out, such as those of a DHCP server."
        onChanged={reload}
      />
      <ObjectPanel
        kind={kind("routing-domains")}
        kinds={kinds}
        write={write}
        empty="You only need these when two networks use the same addresses (VRFs)."
      />
    </>
  );
}

function ReserveDialog({
  prefix,
  onClose,
  onDone,
}: {
  prefix: Branch;
  onClose: () => void;
  onDone: () => void;
}) {
  const container = prefix.values.status === "container";
  const own = Number(prefix.name.split("/")[1]);
  const longest = prefix.name.includes(":") ? 128 : 32;
  const [what, setWhat] = useState(container ? "network" : "addresses"),
    [count, setCount] = useState(1),
    [length, setLength] = useState(Math.min(own + 1, longest)),
    [name, setName] = useState(""),
    [description, setDescription] = useState(""),
    [hours, setHours] = useState(0),
    // One key per dialog: sending it twice reserves once.
    [key] = useState(
      () => `web-${Date.now()}-${Math.random().toString(36).slice(2)}`,
    ),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [done, setDone] = useState<Reservation | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setDone(
        await api<Reservation>("/ipam/reservations", "POST", {
          prefixId: prefix.id,
          key,
          count: what === "network" ? 0 : count,
          length: what === "network" ? length : 0,
          dnsName: what === "network" || count > 1 ? "" : name,
          description,
          minutes: hours * 60,
        }),
      );
      onDone();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (done)
    return (
      <Modal title={"Reserved in " + prefix.name} onClose={onClose}>
        <ul className="net-taken" role="status">
          {[...done.addresses, ...done.prefixes].map((o) => (
            <li key={o.id} className="mono">
              {o.name}
            </li>
          ))}
        </ul>
        <div className="button-row">
          <button className="primary" type="button" onClick={onClose}>
            Done
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal title={"Reserve in " + prefix.name} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Reserve">
          <select value={what} onChange={(e) => setWhat(e.target.value)}>
            {!container && <option value="addresses">Free Addresses</option>}
            <option value="network">A Free Network</option>
          </select>
        </Field>
        {what === "network" ? (
          <Field label="Length" hint="24 is a network such as 192.0.2.0/24.">
            <input
              type="number"
              required
              min={own + 1}
              max={longest}
              value={length}
              onChange={(e) => setLength(Number(e.target.value))}
            />
          </Field>
        ) : (
          <Field label="How Many">
            <input
              type="number"
              required
              min={1}
              max={64}
              value={count}
              onChange={(e) => setCount(Number(e.target.value))}
            />
          </Field>
        )}
        {what === "addresses" && count === 1 && (
          <Field label="DNS Name">
            <input
              className="mono"
              placeholder="web.example.com"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        )}
        <Field label="Description">
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field label="Keep For">
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            <option value={0}>Until Released</option>
            <option value={1}>1 Hour</option>
            <option value={24}>1 Day</option>
            <option value={168}>7 Days</option>
          </select>
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Reserve
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
