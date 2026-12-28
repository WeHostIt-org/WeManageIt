import { ItemStar } from "../../components/QuickAccessStar";
import { containerItem } from "../../lib/quickaccess";
import { LoadingPlaceholder } from "../../components/Skeleton";
import ContainerEditor from "./ContainerEditor";
import ContainerActions from "./ContainerActions";
import { RemoveContainers } from "./RemoveContainer";
import { removalOff, settingsLink } from "./removal";
import { useRemembered, useScrollMemory } from "../../lib/remember";
import { ListState, ReadStatus } from "../../components/ListState";
import { isEngine, useKnownList, useList } from "../../lib/liststate";
import { every } from "../environments/Environments";
import { JobDialog, type Job } from "../jobs/Executions";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Search, RefreshCw, Trash2 } from "lucide-react";
import {
  api,
  message,
  type Environment,
  type Container,
  type TerminalRequest,
  type User,
  type ContainerPage,
  type Settings,
} from "../../lib/api";
import { Pager, SortHeader } from "../resources/Resources";
import { DangerGroup } from "../../components/ActionGroup";
import { CellLine, StackedSortHeader } from "../../components/StackedCell";
import {
  AddEnvironment,
  Modal,
  Field,
  ErrorBox,
  Empty,
  Badge,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { formatDate, formatTime } from "../../lib/datetime";
type SortField = "name" | "image" | "state" | "created";
const pageSize = 50;
export default function Containers({
  environments,
  selected,
  onSelect,
  user,
  settings,
  onTerminal,
  search,
  onSearch,
  onOpen,
  onConnect,
  scoped = false,
  blocked,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (s: string) => void;
  user: User;
  // refreshSeconds is no longer used: the list follows change signals.
  refreshSeconds?: number;
  settings: Settings;
  onTerminal: (request: TerminalRequest) => void;
  search: string;
  onSearch: (search: string) => void;
  // onOpen opens a container's own page.
  onOpen?: (environment: string, name: string) => void;
  // onConnect opens Add Environment, for those who may add one.
  onConnect?: () => void;
  // scoped hides the page title and environment picker inside a server page.
  scoped?: boolean;
  // blocked says why the containers cannot be acted on now, such as a
  // Server that cannot be reached.
  blocked?: string;
}) {
  const [offset, setOffset] = useRemembered(
      "containers:" + selected + ":offset",
      0,
    ),
    [sort, setSort] = useRemembered<{ field: SortField; desc: boolean }>(
      "containers:sort",
      { field: "name", desc: false },
    ),
    [error, setError] = useState(""),
    [filter, setFilter] = useRemembered("containers:filter", "all"),
    [create, setCreate] = useState(false),
    [busy, setBusy] = useState(false),
    [jobId, setJobId] = useState(""),
    [pull, setPull] = useState(false),
    [image, setImage] = useState(""),
    // Selection for bulk removal: standalone containers on this page.
    [picked, setPicked] = useState<string[]>([]),
    [removing, setRemoving] = useState<Container[] | null>(null),
    // The search reads a moment after typing stops.
    [query, setQuery] = useState(search.trim());
  const admin = user.role === "admin";
  const base = "/environments/" + selected + "/containers";
  useEffect(() => {
    const t = setTimeout(() => setQuery(search.trim()), 250);
    return () => clearTimeout(t);
  }, [search]);
  // Core filters, sorts and pages the list, so very large hosts send one
  // page. The page cache shows the last read at once and reads again when
  // the Server's containers change (lib/pagecache.ts): no polling.
  const params = new URLSearchParams({
    q: query,
    state: filter,
    sort: sort.field,
    order: sort.desc ? "desc" : "asc",
    limit: String(pageSize),
    offset: String(offset),
  });
  const page = useList<ContainerPage>(
    selected ? base + "/page?" + params : null,
    { keep: selected },
  );
  // No engines here may only mean the app has not read them yet.
  const known = useKnownList(environments, "/environments", isEngine);
  const rows = page.data?.items ?? [],
    total = page.data?.total ?? 0,
    states = page.data?.states ?? {},
    load = page.reload,
    filtered = !!search || filter !== "all";
  useScrollMemory("containers:" + selected, rows.length > 0);
  useEffect(() => setPicked([]), [selected]);
  const nameOf = (row: Container) =>
    row.Names[0]?.replace(/^\//, "") || row.Id.slice(0, 12);
  async function pullImage(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const job = await api<Job>(
        "/environments/" + selected + "/images/pull",
        "POST",
        {
          image,
        },
      );
      setPull(false);
      setJobId(job.id);
    } catch (e) {
      setError(message(e));
      setPull(false);
    } finally {
      setBusy(false);
    }
  }
  const visible = rows;
  const removable = admin ? visible.filter((c) => !c.ManagedBy) : [];
  const chosen = removable.filter((c) => picked.includes(c.Id));
  function sortBy(s: { field: SortField; desc: boolean }) {
    setSort(s);
    setOffset(0);
  }
  const all = Object.values(states).reduce((a, b) => a + b, 0);
  return (
    <>
      {jobId && (
        <JobDialog
          id={jobId}
          onClose={() => {
            setJobId("");
            void load();
          }}
        />
      )}
      {!scoped && (
        <SectionTitle
          helpDoc="containers"
          eyebrow="WORKLOADS"
          title="Containers"
          description="The things you run, and everything you need to keep them running."
          action={
            admin &&
            selected && (
              <div className="button-row">
                <button onClick={() => setPull(true)}>Pull Image</button>
                <button className="primary" onClick={() => setCreate(true)}>
                  <Plus size={18} />
                  Create Container
                </button>
              </div>
            )
          }
        />
      )}
      {known.phase !== "loaded" ? (
        <ListState
          read={known}
          loading="Loading environments…"
          empty={
            <Empty
              title="Connect an Environment First"
              action={
                onConnect && <AddEnvironment onClick={onConnect} primary />
              }
            >
              No engine is connected yet.
            </Empty>
          }
        />
      ) : (
        <>
          <div className="toolbar">
            {!scoped && (
              <select
                aria-label="Environment"
                value={selected}
                onChange={(e) => onSelect(e.target.value)}
              >
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            )}
            <div className="search">
              <Search size={17} />
              <input
                placeholder="Find a container or image…"
                aria-label="Search containers"
                value={search}
                onChange={(e) => {
                  onSearch(e.target.value);
                  setOffset(0);
                }}
              />
            </div>
            <select
              aria-label="Container state"
              value={filter}
              onChange={(e) => {
                setFilter(e.target.value);
                setOffset(0);
              }}
            >
              <option value="all">
                All states{page.data ? ` (${all})` : ""}
              </option>
              {["running", "exited", "paused", "created", "restarting", "dead"]
                .filter((s) => states[s] || s === filter || s === "running")
                .map((s) => (
                  <option key={s} value={s}>
                    {s[0].toUpperCase() + s.slice(1)}
                    {page.data ? ` (${states[s] ?? 0})` : ""}
                  </option>
                ))}
            </select>
            <button
              aria-label="Refresh containers"
              onClick={() => void load()}
              disabled={page.phase === "loading"}
            >
              <RefreshCw size={17} />
            </button>
            {admin && chosen.length > 0 && (
              <span className="bulk-actions">
                {chosen.length} selected
                <DangerGroup>
                  <button
                    className="danger"
                    disabled={!settings.allowContainerRemoval || !!blocked}
                    title={
                      settings.allowContainerRemoval
                        ? blocked || undefined
                        : removalOff
                    }
                    onClick={() => setRemoving(chosen)}
                  >
                    <Trash2 size={16} aria-hidden="true" />
                    Remove Selected
                  </button>
                </DangerGroup>
                {!settings.allowContainerRemoval && (
                  <a className="small" href={settingsLink}>
                    {removalOff}
                  </a>
                )}
              </span>
            )}
          </div>
          <ErrorBox error={error} />
          <ReadStatus read={page} />
          {(() => {
            const c = environments.find((e) => e.id === selected)?.connection;
            return c?.mode === "async" && c.asleep ? (
              <p className="notice" role="note">
                This Server checks in every {every(c.checkinSeconds)} and is
                asleep. The list is its snapshot from{" "}
                {c.snapshotAt ? formatTime(c.snapshotAt) : "its next check-in"};
                changes wake it and run after its next check-in.
              </p>
            ) : null;
          })()}
          <TableWrap>
            <table>
              <thead>
                <tr>
                  {admin && (
                    <th>
                      <input
                        type="checkbox"
                        aria-label="Select all standalone containers on this page"
                        disabled={!removable.length}
                        checked={
                          removable.length > 0 &&
                          removable.every((c) => picked.includes(c.Id))
                        }
                        onChange={(e) =>
                          setPicked(
                            e.target.checked ? removable.map((c) => c.Id) : [],
                          )
                        }
                      />
                    </th>
                  )}
                  <SortHeader
                    label="Container"
                    field="name"
                    sort={sort}
                    onSort={sortBy}
                  />
                  <StackedSortHeader
                    fields={[
                      { field: "state", label: "STATE" },
                      { field: "created", label: "CREATED" },
                    ]}
                    sort={sort}
                    onSort={sortBy}
                  />
                  <th>Ports</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {visible.map((c) => (
                  <tr key={c.Id}>
                    {admin && (
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`Select ${nameOf(c)}`}
                          title={c.ManagedBy?.reason}
                          disabled={!!c.ManagedBy}
                          checked={!c.ManagedBy && picked.includes(c.Id)}
                          onChange={(e) =>
                            setPicked((p) =>
                              e.target.checked
                                ? [...p, c.Id]
                                : p.filter((id) => id !== c.Id),
                            )
                          }
                        />
                      </td>
                    )}
                    <td>
                      {onOpen ? (
                        <button
                          type="button"
                          className="row-link"
                          onClick={() => onOpen(selected, nameOf(c))}
                        >
                          {nameOf(c)}
                        </button>
                      ) : (
                        <strong>{nameOf(c)}</strong>
                      )}
                      <ItemStar
                        item={containerItem(selected, nameOf(c))}
                        name={nameOf(c)}
                      />
                      <CellLine label="Image" mono>
                        {c.Image}
                      </CellLine>
                    </td>
                    <td>
                      <span className="cell-stack">
                        <Badge
                          tone={
                            c.State === "running"
                              ? "good"
                              : c.State === "exited"
                                ? "neutral"
                                : "warn"
                          }
                        >
                          {c.State}
                        </Badge>
                        <CellLine label="Status">{c.Status}</CellLine>
                        {c.Created ? (
                          <CellLine label="Created">
                            {formatDate(c.Created * 1000)}
                          </CellLine>
                        ) : null}
                      </span>
                    </td>
                    <td className="mono cell-list">
                      {c.Ports.some((p) => p.PublicPort)
                        ? c.Ports.filter((p) => p.PublicPort).map((p, i) => (
                            <span key={i}>
                              {p.PublicPort + " → " + p.PrivatePort}
                            </span>
                          ))
                        : "—"}
                    </td>
                    <td>
                      <ContainerActions
                        target={{
                          id: c.Id,
                          name: nameOf(c),
                          state: c.State,
                          project: c.Labels?.["com.docker.compose.project"],
                          managedBy: c.ManagedBy,
                          origin: c.Origin,
                        }}
                        environment={selected}
                        environments={environments.filter(
                          (e) => e.kind !== "kubernetes",
                        )}
                        user={user}
                        settings={settings}
                        variant="row"
                        blocked={blocked}
                        onTerminal={onTerminal}
                        onChanged={load}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <ListState
              read={page}
              status={false}
              loading={
                <LoadingPlaceholder
                  label="Loading containers…"
                  columns={4}
                  headers={false}
                  inset
                />
              }
              empty={
                <Empty
                  title={
                    filtered
                      ? "No Matching Containers"
                      : "Room for Something New"
                  }
                  action={
                    filtered ? (
                      <button
                        type="button"
                        onClick={() => {
                          onSearch("");
                          setFilter("all");
                          setOffset(0);
                        }}
                      >
                        Clear Filters
                      </button>
                    ) : !scoped && admin && selected ? (
                      <button type="button" onClick={() => setCreate(true)}>
                        Create Container
                      </button>
                    ) : undefined
                  }
                >
                  {filtered
                    ? "Try another search or state filter."
                    : "No containers on this engine yet."}
                </Empty>
              }
            />
            {page.phase === "error" && (
              <Empty title="Engine Unavailable">
                Check the environment connection and try again.
              </Empty>
            )}
          </TableWrap>
          <div className="table-footer">
            {/* Both counts come from the one answer the rows come from. */}
            {page.data
              ? `${total} of ${all} containers`
              : "Containers not counted yet"}
            <Pager
              offset={offset}
              limit={pageSize}
              total={total}
              label="Containers"
              onChange={setOffset}
            />
          </div>
        </>
      )}
      {removing && (
        <RemoveContainers
          environment={selected}
          environmentName={environments.find((e) => e.id === selected)?.name}
          containers={removing}
          onClose={() => setRemoving(null)}
          onDone={() => {
            setPicked([]);
            void load();
          }}
        />
      )}
      {create && (
        <ContainerEditor
          environment={selected}
          onClose={() => setCreate(false)}
          onQueued={(id) => {
            setCreate(false);
            setJobId(id);
          }}
        />
      )}
      {pull && (
        <Modal title="Pull an Image" onClose={() => setPull(false)}>
          <form onSubmit={pullImage}>
            <Field
              helpDoc="containers"
              label="Image reference"
              hint="Private images use the credentials of a matching registry under Registries."
            >
              <input
                value={image}
                onChange={(e) => setImage(e.target.value)}
                placeholder="nginx:alpine"
                required
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setPull(false)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                {busy ? "Queueing…" : "Pull Image"}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
