// What other workspaces know about customers, shown here and kept there: the
// requests in Work, the servers in the inventory, and the incidents. Each
// reads its own API, so everyone sees what their rights there allow.
import { useDeferredValue, useState } from "react";
import { Link2, Unlink } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Status, type Tone } from "../../components/workspace";
import { incidentHash, stateTone, stateWord } from "../incidents/model";
import type { IncidentState } from "../incidents/model";
import { HealthBadge } from "../inventory/shared";
import {
  assetHash,
  type AssetSummary,
  type InventoryPage,
} from "../inventory/types";
import { issueHash } from "../work/model";
import {
  pageHash,
  wqlText,
  type Asset,
  type IncidentRow,
  type Links,
  type Page,
  type Request,
} from "./model";
import { NoRight, changed, maxAge, useAddress, useMe } from "./parts";
import "./business.css";

const orgOf = (name: string) => "organisation = " + wqlText(name);

/** useRequests reads the requests of an organisation in Work, or of all.
 * open leaves out those that are resolved. */
export const useRequests = (
  name: string | null,
  { open = false, limit = 100 }: { open?: boolean; limit?: number } = {},
) =>
  useList<{ items: Request[]; total: number }>(
    name === null
      ? null
      : "/work/search?" +
          new URLSearchParams({
            wql:
              (name ? orgOf(name) : "organisation IS NOT EMPTY") +
              (open ? " AND resolution IS EMPTY" : "") +
              " ORDER BY created DESC",
            limit: String(limit),
          }),
    { maxAge },
  );

/** useIncidents reads the incidents of a company's servers, or of every
 * company's. */
export const useIncidents = (company = "") =>
  useList<{ items: IncidentRow[]; next: number }>(
    "/business/incidents" + (company && "?company=" + company),
    { maxAge },
  );

export const useLinks = (company?: string) =>
  useList<Links>(
    company ? `/business/companies/${company}/links` : "/business/links",
    { maxAge, isEmpty: (d) => d.assets.length === 0 && d.hidden === 0 },
  );

const requestTone: Record<string, Tone> = {
  todo: "neutral",
  in_progress: "warn",
  done: "good",
};

export function RequestTable({ list }: { list: Request[] }) {
  return (
    <TableWrap label="Requests" className="bz-table">
      <table>
        <thead>
          <tr>
            <th scope="col">Request</th>
            <th scope="col">Assigned To</th>
            <th scope="col">Raised</th>
            <th scope="col">State</th>
          </tr>
        </thead>
        <tbody>
          {list.map((r) => (
            <tr key={r.key}>
              <th scope="row">
                <a href={issueHash(r.key)}>{r.summary}</a>
                <small>{r.key}</small>
              </th>
              <td>{r.assigneeName || "Nobody"}</td>
              <td>
                <Ago at={r.createdAt} />
              </td>
              <td>
                <Status tone={requestTone[r.statusCategory] ?? "neutral"}>
                  {r.statusName}
                </Status>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

export function IncidentTable({ list }: { list: IncidentRow[] }) {
  return (
    <TableWrap label="Incidents" className="bz-table">
      <table>
        <thead>
          <tr>
            <th scope="col">Incident</th>
            <th scope="col">Began</th>
            <th scope="col">Ended</th>
            <th scope="col">State</th>
          </tr>
        </thead>
        <tbody>
          {list.map((i) => (
            <tr key={i.number}>
              <th scope="row">
                <a href={incidentHash(i.number)}>{i.title}</a>
                <small>INC-{i.number}</small>
              </th>
              <td>
                <Ago at={i.triggeredAt} />
              </td>
              <td>{i.resolvedAt ? <Ago at={i.resolvedAt} /> : "—"}</td>
              <td>
                <Status tone={stateTone[i.state as IncidentState]}>
                  {stateWord[i.state as IncidentState]}
                </Status>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

const kindWord = (kind: string) =>
  kind === "uptime-monitor"
    ? "Monitor"
    : kind.replace(
        /(^|-)([a-z])/g,
        (_, dash, c) => (dash && " ") + c.toUpperCase(),
      );

export function AssetTable({
  list,
  companies,
  unlink,
}: {
  list: Asset[];
  companies?: Links["companies"];
  unlink?: (a: Asset) => void;
}) {
  return (
    <TableWrap label="Servers and monitors" className="bz-table">
      <table>
        <thead>
          <tr>
            <th scope="col">Name</th>
            {companies && <th scope="col">Company</th>}
            <th scope="col">Kind</th>
            <th scope="col">Health</th>
            {unlink && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {list.map((a) => (
            <tr key={a.id}>
              <th scope="row">
                <a href={assetHash(a.id)}>{a.name}</a>
                {a.location && <small>{a.location}</small>}
              </th>
              {companies && (
                <td>
                  {(companies[a.id] ?? []).map((c, i) => (
                    <span key={c.id}>
                      {i > 0 && ", "}
                      <a href={pageHash("companies", { company: c.id })}>
                        {c.name}
                      </a>
                    </span>
                  ))}
                </td>
              )}
              <td>{kindWord(a.kind)}</td>
              <td>
                <HealthBadge state={a.health} />
              </td>
              {unlink && (
                <td className="num">
                  <RowMenu
                    label={"Actions for " + a.name}
                    actions={[
                      {
                        label: "Unlink",
                        icon: Unlink,
                        onSelect: () => unlink(a),
                      },
                    ]}
                  />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** Hidden says that there is more than the person may see. */
export const Hidden = ({ n }: { n: number }) =>
  n > 0 ? (
    <p className="muted small">
      {n === 1 ? "1 more is" : `${n} more are`} not shown, because you may not
      see {n === 1 ? "it" : "them"} in the inventory or{" "}
      {n === 1 ? "it is" : "they are"} gone.
    </p>
  ) : null;

/** LinkDialog links servers and monitors of the inventory to a company. */
export function LinkDialog({
  company,
  linked,
  onClose,
}: {
  company: { id: string; name: string };
  linked: Asset[];
  onClose: () => void;
}) {
  const [search, setSearch] = useState(""),
    [done, setDone] = useState<string[]>([]),
    [error, setError] = useState(""),
    q = useDeferredValue(search);
  const read = useList<InventoryPage>(
    "/inventory/assets?" +
      new URLSearchParams([
        ["q", q],
        ["limit", "50"],
        ...[
          "server",
          "cluster",
          "proxmox-guest",
          "cloud-server",
          "website",
          "uptime-monitor",
        ].map((k) => ["kind", k]),
      ]),
    { maxAge, keep: "business-assets" },
  );
  const has = (a: AssetSummary) =>
    done.includes(a.id) || linked.some((l) => l.id === a.id);
  return (
    <Modal title="Link Servers and Monitors" onClose={onClose} medium>
      <p>
        They stay in the inventory. Their health, uptime and incidents show for{" "}
        {company.name}.
      </p>
      <Field label="Search">
        <input
          type="search"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
      </Field>
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading="Loading the inventory…"
        empty={<Empty title="No Matches">Nothing in the inventory fits.</Empty>}
      >
        <ul className="bz-pick bz-link">
          {read.data?.items.map((a) => (
            <li key={a.id}>
              <span>
                {a.name}
                <small>
                  {[kindWord(a.kind), a.location].filter(Boolean).join(", ")}
                </small>
              </span>
              {has(a) ? (
                <Status tone="good">Linked</Status>
              ) : (
                <button
                  type="button"
                  aria-label={"Link " + a.name}
                  onClick={async () => {
                    setError("");
                    try {
                      await api(
                        `/business/companies/${company.id}/links/${a.id}`,
                        "PUT",
                      );
                      setDone((l) => [...l, a.id]);
                      changed();
                    } catch (e) {
                      setError(message(e));
                    }
                  }}
                >
                  <Link2 size={16} aria-hidden="true" />
                  Link
                </button>
              )}
            </li>
          ))}
        </ul>
      </ListState>
      <div className="form-actions">
        <button type="button" className="primary" onClick={onClose}>
          Done
        </button>
      </div>
    </Modal>
  );
}

type About = "requests" | "servers" | "incidents";
const about: Record<About, [string, string]> = {
  requests: ["Requests", "What customers have asked for."],
  servers: ["Servers", "Servers and monitors that belong to a customer."],
  incidents: [
    "Incidents",
    "What went wrong on customers' servers and monitors.",
  ],
};

/** RelatedPage lists one of them for every company, or a chosen one. */
export default function RelatedPage({ page }: { page: About & Page }) {
  const me = useMe(),
    [title, description] = about[page];
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title={title}
        description={description}
      />
      {me.data?.customers === "" ? (
        <NoRight what={title} right="Read customers" />
      ) : page === "requests" ? (
        me.data?.work === false ? (
          <Empty title="Work Is Not Part of This Edition">
            Requests live in Work's service desk.
          </Empty>
        ) : (
          <AllRequests />
        )
      ) : page === "servers" ? (
        <AllServers />
      ) : (
        <AllIncidents />
      )}
    </>
  );
}

function AllRequests() {
  const at = useAddress("requests"),
    open = at.get("state") !== "all",
    read = useRequests("", { open, limit: 200 });
  return (
    <>
      <div className="bz-bar">
        <label className="check">
          <input
            type="checkbox"
            checked={!open}
            onChange={(e) => at.set({ state: e.target.checked ? "all" : "" })}
          />
          Resolved requests too
        </label>
      </div>
      <ListState
        read={read}
        loading="Loading requests…"
        empty={
          <Empty title="No Requests">
            Requests that a customer shared with their organisation in Work
            appear here.
          </Empty>
        }
      >
        <RequestTable list={read.data?.items ?? []} />
        <Count shown={read.data?.items.length} total={read.data?.total} />
      </ListState>
    </>
  );
}

export const Count = ({ shown, total }: { shown?: number; total?: number }) =>
  shown !== undefined && total !== undefined && shown < total ? (
    <p className="muted small">
      The newest {shown} of {total}.
    </p>
  ) : null;

const rank: Record<string, number> = { down: 0, degraded: 1 };

function AllServers() {
  const links = useLinks();
  return (
    <ListState
      read={links}
      loading="Loading servers…"
      empty={
        <Empty title="No Servers Linked Yet">
          Open a company, then Servers, to link what you run for it.
        </Empty>
      }
    >
      <AssetTable
        list={[...(links.data?.assets ?? [])].sort(
          (a, b) => (rank[a.health] ?? 2) - (rank[b.health] ?? 2),
        )}
        companies={links.data?.companies}
      />
      <Hidden n={links.data?.hidden ?? 0} />
    </ListState>
  );
}

function AllIncidents() {
  const found = useIncidents();
  return (
    <ListState
      read={found}
      loading="Loading incidents…"
      empty={
        <Empty title="No Incidents">
          Nothing went wrong on the servers and monitors linked to customers.
        </Empty>
      }
    >
      <IncidentTable list={found.data?.items ?? []} />
    </ListState>
  );
}
