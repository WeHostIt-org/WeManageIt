import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import {
  Code2,
  Download,
  Layers,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
} from "lucide-react";
import { every } from "../environments/Environments";
import { api, message, type Environment, type User } from "../../lib/api";
import {
  AddEnvironment,
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import ActionGroup, { DangerGroup } from "../../components/ActionGroup";
import { TargetScope } from "../../components/ConfirmDialog";
import { CellLine } from "../../components/StackedCell";
import { targetTitle } from "../../lib/target";
import { JobDialog } from "../jobs/Executions";
import { useRemembered, useScrollMemory } from "../../lib/remember";
import { ListState, ReadStatus } from "../../components/ListState";
import { isEngine, useKnownList, useList } from "../../lib/liststate";
import { formatDate, formatDateTime, formatTime } from "../../lib/datetime";

type Image = {
  id: string;
  tags: string[];
  digests: string[];
  created: string;
  size: number;
  containers: number;
  dangling: boolean;
};
type Update = {
  imageId: string;
  tag: string;
  status: "current" | "available" | "local" | "error";
  remote?: string;
  message?: string;
};
type Layer = {
  id: string;
  created: string;
  createdBy: string;
  size: number;
  tags: string[];
  comment: string;
};

export const bytes = (n: number) => {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return (i === 0 ? n : n.toFixed(1)) + " " + units[i];
};
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;
const short = (id: string) => id.replace(/^sha256:/, "").slice(0, 12);
const updateTone = (s: Update["status"]) =>
  s === "current" ? "good" : s === "available" ? "warn" : "neutral";
const updateLabel = (u: Update) =>
  u.status === "current"
    ? "Up to date"
    : u.status === "available"
      ? "Update available"
      : u.status === "local"
        ? "Local only"
        : "Check failed";

export default function Images({
  environments,
  selected,
  onSelect,
  user,
  onConnect,
}: {
  environments: Environment[];
  selected: string;
  onSelect: (id: string) => void;
  user: User;
  // onConnect opens Add Environment, for those who may add one.
  onConnect?: () => void;
}) {
  const admin = user.role === "admin",
    operator = user.role !== "viewer";
  const [updates, setUpdates] = useState<Record<string, Update>>({}),
    [checking, setChecking] = useState(false),
    [error, setError] = useState(""),
    [search, setSearch] = useRemembered("images:search", ""),
    [filter, setFilter] = useRemembered("images:filter", "all"),
    [detail, setDetail] = useState<{
      title: string;
      text?: string;
      layers?: Layer[];
    } | null>(null),
    [remove, setRemove] = useState<Image | null>(null),
    [prune, setPrune] = useState(false),
    [pull, setPull] = useState(""),
    [job, setJob] = useState("");
  const base = "/environments/" + selected + "/images",
    serverName = environments.find((e) => e.id === selected)?.name;
  // The page cache shows the last list at once and reads it again when the
  // Server's images or containers change (lib/pagecache.ts).
  const list = useList<Image[]>(selected ? base : null);
  // No engines here may only mean the app has not read them yet.
  const known = useKnownList(environments, "/environments", isEngine);
  const images = list.data ?? [],
    loading = list.phase === "loading",
    load = list.reload;
  useScrollMemory("images:" + selected, images.length > 0);
  useEffect(() => setUpdates({}), [selected]);
  async function check() {
    setChecking(true);
    try {
      const list = await api<Update[]>(base + "/updates", "POST");
      setUpdates(Object.fromEntries(list.map((u) => [u.tag, u])));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setChecking(false);
    }
  }
  async function show(image: Image, kind: "inspect" | "history") {
    const title =
      (image.tags[0] || short(image.id)) +
      (kind === "inspect" ? " · inspection" : " · layers");
    setDetail({ title, text: "Loading…" });
    try {
      if (kind === "inspect")
        setDetail({
          title,
          text: JSON.stringify(
            await api(base + "/" + image.id + "/inspect"),
            null,
            2,
          ),
        });
      else
        setDetail({
          title,
          layers: await api<Layer[]>(base + "/" + image.id + "/history"),
        });
    } catch (e) {
      setDetail({ title, text: message(e) });
    }
  }
  const available = (i: Image) =>
    i.tags.some((t) => updates[t]?.status === "available");
  const visible = images.filter(
    (i) =>
      [...i.tags, i.id]
        .join(" ")
        .toLowerCase()
        .includes(search.toLowerCase()) &&
      (filter === "all" ||
        (filter === "used" && i.containers > 0) ||
        (filter === "unused" && i.containers === 0) ||
        (filter === "dangling" && i.dangling) ||
        (filter === "updates" && available(i))),
  );
  const total = images.reduce((n, i) => n + i.size, 0),
    unused = images
      .filter((i) => i.containers === 0)
      .reduce((n, i) => n + i.size, 0);
  const checked = Object.keys(updates).length > 0;
  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      <SectionTitle
        helpDoc="containers"
        eyebrow="WORKLOADS"
        title="Images"
        description="What each engine has pulled or built, what uses it, and what is out of date."
        action={
          selected && (
            <div className="button-row">
              {operator && (
                <button disabled={checking} onClick={() => void check()}>
                  <Sparkles size={16} />
                  {checking ? "Checking…" : "Check For Updates"}
                </button>
              )}
              {admin && (
                <button className="primary" onClick={() => setPull(" ")}>
                  <Download size={16} />
                  Pull Image
                </button>
              )}
              {admin && (
                <DangerGroup>
                  <button className="danger" onClick={() => setPrune(true)}>
                    <Trash2 size={16} />
                    Prune
                  </button>
                </DangerGroup>
              )}
            </div>
          )
        }
      />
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
            <div className="search">
              <Search size={17} />
              <input
                placeholder="Find an image…"
                aria-label="Search images"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
            <select
              aria-label="Image filter"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            >
              <option value="all">All images</option>
              <option value="used">In use</option>
              <option value="unused">Unused</option>
              <option value="dangling">Dangling</option>
              {checked && <option value="updates">Updates available</option>}
            </select>
            <button
              aria-label="Refresh images"
              onClick={() => void load()}
              disabled={loading}
            >
              <RefreshCw size={17} />
            </button>
          </div>
          <ErrorBox error={error} />
          <ReadStatus read={list} />
          {(() => {
            const c = environments.find((e) => e.id === selected)?.connection;
            return c?.mode === "async" && c.asleep ? (
              <p className="notice" role="note">
                This server checks in every {every(c.checkinSeconds)} and is
                asleep. The list is its snapshot from{" "}
                {c.snapshotAt ? formatTime(c.snapshotAt) : "its next check-in"};
                changes wake it and run after its next check-in.
              </p>
            ) : null;
          })()}
          <p className="muted image-summary" role="status">
            {list.data
              ? `${images.length} images · ${bytes(total)} · ${bytes(unused)} not used by any container`
              : list.phase === "error"
                ? "Images not counted"
                : "Counting images…"}
            {checked &&
              ` · ${plural(Object.values(updates).filter((u) => u.status === "available").length, "update")} available`}
          </p>
          <TableWrap>
            <table aria-label="Images">
              <thead>
                <tr>
                  <th>IMAGE</th>
                  <th className="numeric">SIZE</th>
                  <th>USED BY</th>
                  <th>ACTIONS</th>
                </tr>
              </thead>
              <tbody>
                {visible.length === 0 && (
                  <tr>
                    <td colSpan={4} className="muted">
                      {loading ? (
                        <LoadingPlaceholder
                          label="Loading images…"
                          headers={false}
                          columns={4}
                          rows={4}
                          inset
                        />
                      ) : list.phase === "waiting" ? (
                        "Waiting for the Server's images."
                      ) : list.phase === "error" ? (
                        "The images could not be read."
                      ) : list.phase === "empty" ? (
                        "No images on this engine yet."
                      ) : (
                        "No images match."
                      )}
                    </td>
                  </tr>
                )}
                {visible.map((i) => (
                  <tr key={i.id}>
                    <td>
                      {i.tags.length === 0 ? (
                        <strong>Untagged</strong>
                      ) : (
                        i.tags.map((t) => (
                          <div key={t} className="image-tag">
                            <strong>{t}</strong>
                            {updates[t] && (
                              <span title={updates[t].message}>
                                <Badge tone={updateTone(updates[t].status)}>
                                  {updateLabel(updates[t])}
                                </Badge>
                              </span>
                            )}
                            {admin && updates[t]?.status === "available" && (
                              <button onClick={() => setPull(t)}>
                                Pull Update
                              </button>
                            )}
                          </div>
                        ))
                      )}
                      <CellLine label="ID" mono>
                        {short(i.id)}
                      </CellLine>
                      <CellLine label="Created">
                        {formatDate(i.created)}
                      </CellLine>
                    </td>
                    <td className="numeric">{bytes(i.size)}</td>
                    <td>
                      {i.containers > 0 ? (
                        <Badge tone="good">
                          {i.containers} container{i.containers > 1 ? "s" : ""}
                        </Badge>
                      ) : (
                        <Badge tone="neutral">
                          {i.dangling ? "Dangling" : "Unused"}
                        </Badge>
                      )}
                    </td>
                    <td>
                      {admin && (
                        <ActionGroup
                          target={i.tags[0] || short(i.id)}
                          main={[
                            {
                              label: "Layers",
                              icon: Layers,
                              onSelect: () => show(i, "history"),
                            },
                            {
                              label: "Inspect",
                              icon: Code2,
                              onSelect: () => show(i, "inspect"),
                            },
                          ]}
                          more={[
                            {
                              label: "Remove Image",
                              icon: Trash2,
                              danger: true,
                              onSelect: () => setRemove(i),
                            },
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      {detail && (
        <Modal title={detail.title} onClose={() => setDetail(null)} wide>
          {detail.layers ? (
            <TableWrap>
              <table aria-label="Image layers">
                <thead>
                  <tr>
                    <th>CREATED BY</th>
                    <th>SIZE</th>
                    <th>CREATED</th>
                  </tr>
                </thead>
                <tbody>
                  {detail.layers.map((l, n) => (
                    <tr key={n}>
                      <td>
                        <code className="layer-command">
                          {l.createdBy || "—"}
                        </code>
                        {l.comment && <small>{l.comment}</small>}
                      </td>
                      <td>{bytes(l.size)}</td>
                      <td>{formatDateTime(l.created)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          ) : (
            <pre className="log-output">{detail.text}</pre>
          )}
        </Modal>
      )}
      {remove && (
        <RemoveDialog
          server={serverName}
          image={remove}
          base={base}
          onClose={() => setRemove(null)}
          onRemoved={() => {
            setRemove(null);
            void load();
          }}
        />
      )}
      {prune && (
        <PruneDialog
          server={serverName}
          base={base}
          onClose={() => setPrune(false)}
          onQueued={(id) => {
            setPrune(false);
            setJob(id);
          }}
        />
      )}
      {pull && (
        <PullDialog
          base={base}
          initial={pull.trim()}
          onClose={() => setPull("")}
          onQueued={(id) => {
            setPull("");
            setJob(id);
          }}
        />
      )}
    </>
  );
}

function RemoveDialog({
  image,
  base,
  server,
  onClose,
  onRemoved,
}: {
  image: Image;
  server?: string;
  base: string;
  onClose: () => void;
  onRemoved: () => void;
}) {
  const [tag, setTag] = useState(""),
    [force, setForce] = useState(false),
    [error, setError] = useState("");
  const target = {
    kind: "Image",
    names: [image.tags[0] || short(image.id)],
    on: server,
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(base + "/" + image.id, "DELETE", { tag, force });
      onRemoved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={targetTitle("Remove", target)} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <TargetScope target={target} />
        {image.tags.length > 1 && (
          <Field
            label="Remove"
            keepHint
            hint="Removing one tag keeps the image while other tags point to it."
          >
            <select value={tag} onChange={(e) => setTag(e.target.value)}>
              <option value="">The whole image (all tags)</option>
              {image.tags.map((t) => (
                <option key={t} value={t}>
                  Only the tag {t}
                </option>
              ))}
            </select>
          </Field>
        )}
        {image.containers > 0 && (
          <p className="notice" role="note">
            {image.containers} container
            {image.containers > 1 ? "s use" : " uses"} this image. Docker
            refuses unless you force removal; existing containers keep running
            but cannot be recreated without pulling it again.
          </p>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={force}
            onChange={(e) => setForce(e.target.checked)}
          />
          Force removal
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger">Remove Image</button>
        </div>
      </form>
    </Modal>
  );
}

function PruneDialog({
  base,
  server,
  onClose,
  onQueued,
}: {
  base: string;
  server?: string;
  onClose: () => void;
  onQueued: (id: string) => void;
}) {
  const [all, setAll] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const job = await api<{ id: string }>(base + "/prune", "POST", { all });
      onQueued(job.id);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={"Prune Images" + (server ? " on " + server : "")}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <fieldset className="terminal-choice">
          <legend>Remove</legend>
          <label>
            <input type="radio" checked={!all} onChange={() => setAll(false)} />
            Dangling images only
          </label>
          <label>
            <input type="radio" checked={all} onChange={() => setAll(true)} />
            Every image no container uses
          </label>
        </fieldset>
        <p className="muted">
          {all
            ? "Removed images are pulled again the next time something needs them. Stopped containers count as using their image."
            : "Dangling images are untagged leftovers of rebuilt or re-pulled tags."}
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger">Prune Images</button>
        </div>
      </form>
    </Modal>
  );
}

function PullDialog({
  base,
  initial,
  onClose,
  onQueued,
}: {
  base: string;
  initial: string;
  onClose: () => void;
  onQueued: (id: string) => void;
}) {
  const [image, setImage] = useState(initial),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const job = await api<{ id: string }>(base + "/pull", "POST", { image });
      onQueued(job.id);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Pull an Image" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field
          helpDoc="containers"
          label="Image reference"
          hint="Private images use the credentials of a matching registry. Containers keep their current image until they are redeployed."
        >
          <input
            value={image}
            required
            placeholder="nginx:alpine"
            onChange={(e) => setImage(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">
            <Download size={16} />
            Pull Image
          </button>
        </div>
      </form>
    </Modal>
  );
}
