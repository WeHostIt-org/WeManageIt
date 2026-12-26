// Releasing versions: what is still open in one, merging versions, and
// releases across projects.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { SettingScope } from "../../components/SettingsSection";
import { can, issueHash, type Project, type Version } from "./model";
import { workHash } from "../../lib/workroute";

type ReleaseRef = { key: string; title: string; url: string };
type ReleaseCheck = {
  open: number;
  issues: { key: string; summary: string; statusName: string }[];
  mergeRequests: ReleaseRef[];
  pipelines: ReleaseRef[];
};

const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

/** openOnes are the versions issues may move to from v. */
const openOnes = (versions: Version[], v: Version) =>
  versions.filter((x) => x.id !== v.id && !x.released && !x.archived);

/** ReleaseVersion shows what is not finished in a version, then releases
 * it. The warnings inform; the person decides. */
export function ReleaseVersion({
  version,
  versions,
  onClose,
  onDone,
}: {
  version: Version;
  versions: Version[];
  onClose: () => void;
  onDone: (said: string) => void;
}) {
  const [check, setCheck] = useState<ReleaseCheck | null>(null);
  const [date, setDate] = useState("");
  const [moveTo, setMoveTo] = useState("");
  const [error, setError] = useState("");
  const path = `/work/versions/${version.id}/release`;
  useEffect(() => {
    api<ReleaseCheck>(path)
      .then(setCheck)
      .catch((e) => setError(message(e)));
  }, []);
  async function release() {
    setError("");
    try {
      const r = await api<{ issues: number }>(path, "POST", { date, moveTo });
      onDone(
        `${version.name} is released.` +
          (r.issues ? ` ${plural(r.issues, "issue", "issues")} moved.` : ""),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const refs = (list: ReleaseRef[]) => (
    <ul className="work-list">
      {list.map((x) => (
        <li key={x.key + x.title}>
          <a href={issueHash(x.key)}>{x.key}</a>
          {x.url ? (
            <a href={x.url} target="_blank" rel="noreferrer">
              {x.title}
            </a>
          ) : (
            <span>{x.title}</span>
          )}
        </li>
      ))}
    </ul>
  );
  return (
    <Modal title={`Release ${version.name}`} onClose={onClose} medium>
      <div className="work-form">
        {!check ? (
          !error && <LoadingPlaceholder label="Checking the version" />
        ) : (
          <>
            {check.open === 0 &&
              check.mergeRequests.length === 0 &&
              check.pipelines.length === 0 && (
                <p>Every issue is done, and nothing linked stands open.</p>
              )}
            {check.mergeRequests.length > 0 && (
              <div className="work-wide">
                <h3>Open Merge Requests</h3>
                {refs(check.mergeRequests)}
              </div>
            )}
            {check.pipelines.length > 0 && (
              <div className="work-wide">
                <h3>Failed Pipelines</h3>
                {refs(check.pipelines)}
              </div>
            )}
            {check.open > 0 && (
              <div className="work-wide">
                <h3>{plural(check.open, "Issue", "Issues")} Not Done</h3>
                <ul className="work-list">
                  {check.issues.map((i) => (
                    <li key={i.key}>
                      <a href={issueHash(i.key)}>{i.key}</a>
                      <span className="work-summary">{i.summary}</span>
                      <span className="work-muted">{i.statusName}</span>
                    </li>
                  ))}
                </ul>
                {check.open > check.issues.length && (
                  <p className="work-note">
                    {check.open - check.issues.length} more are not listed.
                  </p>
                )}
                <Field label="Issues Not Done">
                  <select
                    value={moveTo}
                    onChange={(e) => setMoveTo(e.target.value)}
                  >
                    <option value="">Stay in {version.name}</option>
                    {openOnes(versions, version).map((v) => (
                      <option key={v.id} value={v.id}>
                        Move to {v.name}
                      </option>
                    ))}
                    <option value="none">Leave the Version</option>
                  </select>
                </Field>
              </div>
            )}
            <Field label="Release Date" hint="Empty is today.">
              <input
                type="date"
                value={date}
                onChange={(e) => setDate(e.target.value)}
              />
            </Field>
          </>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" disabled={!check} onClick={release}>
            Release
          </Button>
        </div>
      </div>
    </Modal>
  );
}

/** MergeVersion puts a version's issues in another one. */
export function MergeVersion({
  version,
  versions,
  onClose,
  onDone,
}: {
  version: Version;
  versions: Version[];
  onClose: () => void;
  onDone: (said: string) => void;
}) {
  const others = openOnes(versions, version);
  const [into, setInto] = useState(others[0]?.id ?? "");
  const [error, setError] = useState("");
  async function merge() {
    setError("");
    try {
      const r = await api<{ issues: number }>(
        `/work/versions/${version.id}/merge`,
        "POST",
        { into },
      );
      onDone(
        `${plural(r.issues, "issue", "issues")} moved to ${others.find((v) => v.id === into)?.name}. ${version.name} is archived.`,
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Merge ${version.name}`} onClose={onClose}>
      <div className="work-form">
        <p>
          Every issue that names {version.name} will name the other version
          instead, and {version.name} is archived.
        </p>
        <Field label="Merge Into">
          <select value={into} onChange={(e) => setInto(e.target.value)}>
            {others.map((v) => (
              <option key={v.id} value={v.id}>
                {v.name}
              </option>
            ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" disabled={!into} onClick={merge}>
            Merge Version
          </Button>
        </div>
      </div>
    </Modal>
  );
}

type SharedRelease = {
  id: string;
  name: string;
  description: string;
  releaseDate: string | null;
  releasedAt: string | null;
  archived: boolean;
  version: number;
  versions: {
    id: string;
    name: string;
    projectKey: string;
    projectName: string;
    releaseDate: string | null;
    released: boolean;
    open: number;
    done: number;
  }[];
  canEdit: boolean;
};

/** SharedReleases lists the releases that hold a version of this project,
 * and ties versions of several projects together. */
export function SharedReleases({ project }: { project: Project }) {
  const [list, setList] = useState<SharedRelease[] | null>(null);
  const [editing, setEditing] = useState<SharedRelease | "new" | null>(null);
  const [releasing, setReleasing] = useState<SharedRelease | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    api<SharedRelease[]>("/work/releases")
      .then((l) =>
        setList(
          l.filter((r) => r.versions.some((v) => v.projectKey === project.key)),
        ),
      )
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  const body = (r: SharedRelease) => ({
    name: r.name,
    description: r.description,
    releaseDate: r.releaseDate ?? "",
    versionIds: r.versions.map((v) => v.id),
    archived: r.archived,
    version: r.version,
  });
  async function change(r: SharedRelease, p: object) {
    setError("");
    try {
      await api("/work/releases/" + r.id, "PUT", { ...body(r), ...p });
      setReleasing(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const mayAdd = can(project, "administer") && !project.archivedAt;
  if (list?.length === 0 && !mayAdd) return null;
  return (
    <Panel
      title="Releases Across Projects"
      action={
        mayAdd && (
          <button type="button" onClick={() => setEditing("new")}>
            Create Release
          </button>
        )
      }
    >
      <SettingScope
        scope="workspace"
        detail="in the projects each release names"
      />
      <p className="help-text">
        One release of versions from several projects, with one date.
      </p>
      <ErrorBox error={error} />
      {!list
        ? !error && <LoadingPlaceholder label="Loading releases" />
        : list.length === 0 && <p className="muted">No shared releases yet.</p>}
      {list?.map((r) => (
        <section key={r.id} className="work-release" aria-label={r.name}>
          <div className="work-actions">
            <strong>{r.name}</strong>
            {r.releaseDate && (
              <span className="work-muted">{r.releaseDate}</span>
            )}
            {r.releasedAt && <Badge tone="good">Released</Badge>}
            {r.archived && <Badge>Archived</Badge>}
            {r.canEdit && (
              <>
                {!r.releasedAt && !r.archived && (
                  <button type="button" onClick={() => setReleasing(r)}>
                    Release All
                  </button>
                )}
                <button type="button" onClick={() => setEditing(r)}>
                  Edit Release
                </button>
                <button
                  type="button"
                  onClick={() => change(r, { archived: !r.archived })}
                >
                  {r.archived ? "Restore" : "Archive"}
                </button>
              </>
            )}
          </div>
          {r.description && <p>{r.description}</p>}
          <ul className="work-list">
            {r.versions.map((v) => (
              <li key={v.id}>
                <a href={workHash(v.projectKey, "settings")}>{v.projectName}</a>
                <span>{v.name}</span>
                <span className="work-muted">
                  {v.done} of {v.open + v.done} done
                </span>
                {v.released && <Badge tone="good">Released</Badge>}
              </li>
            ))}
          </ul>
        </section>
      ))}
      {releasing && (
        <Modal
          title={`Release ${releasing.name}`}
          onClose={() => setReleasing(null)}
        >
          <p>
            {plural(
              releasing.versions.filter((v) => !v.released).length,
              "version is",
              "versions are",
            )}{" "}
            released today. Issues not done stay in their versions.
          </p>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setReleasing(null)}>
              Cancel
            </button>
            <Button
              className="primary"
              onClick={() => change(releasing, { release: true })}
            >
              Release All
            </Button>
          </div>
        </Modal>
      )}
      {editing && (
        <SharedReleaseForm
          project={project}
          release={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function SharedReleaseForm({
  project,
  release,
  onClose,
  onSaved,
}: {
  project: Project;
  release: SharedRelease | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({
    name: release?.name ?? "",
    description: release?.description ?? "",
    releaseDate: release?.releaseDate ?? "",
    versionIds: release?.versions.map((v) => v.id) ?? [],
  });
  const [projects, setProjects] = useState<Project[]>([]);
  const [from, setFrom] = useState(project.key);
  const [offered, setOffered] = useState<Version[]>([]);
  // Names of the versions chosen, also those of projects not shown now.
  const [names, setNames] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      (release?.versions ?? []).map((v) => [v.id, `${v.projectKey} ${v.name}`]),
    ),
  );
  const [error, setError] = useState("");
  useEffect(() => {
    api<Project[]>("/work/projects")
      .then((l) =>
        setProjects(l.filter((p) => can(p, "administer") && !p.archivedAt)),
      )
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    let live = true;
    api<Version[]>(`/work/projects/${encodeURIComponent(from)}/versions`)
      .then((l) => live && setOffered(l.filter((v) => !v.archived)))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [from]);
  async function save() {
    setError("");
    try {
      await api(
        "/work/releases" + (release ? "/" + release.id : ""),
        release ? "PUT" : "POST",
        {
          ...form,
          archived: release?.archived ?? false,
          version: release?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      title={release ? "Edit Release" : "Create Release"}
      onClose={onClose}
      medium
    >
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={80}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Release Date">
          <input
            type="date"
            value={form.releaseDate}
            onChange={(e) => setForm({ ...form, releaseDate: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={form.description}
            maxLength={500}
            onChange={(e) => setForm({ ...form, description: e.target.value })}
          />
        </Field>
        <div className="work-wide">
          <h3>Versions</h3>
          {form.versionIds.length === 0 && (
            <p className="muted">None chosen yet.</p>
          )}
          <ul className="work-list">
            {form.versionIds.map((id) => (
              <li key={id}>
                {names[id] ?? "A version"}
                <button
                  type="button"
                  aria-label={`Take Out ${names[id] ?? "version"}`}
                  onClick={() =>
                    setForm({
                      ...form,
                      versionIds: form.versionIds.filter((x) => x !== id),
                    })
                  }
                >
                  Take Out
                </button>
              </li>
            ))}
          </ul>
        </div>
        <Field label="Project">
          <select value={from} onChange={(e) => setFrom(e.target.value)}>
            {projects.map((p) => (
              <option key={p.id} value={p.key}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Add a Version">
          <select
            value=""
            onChange={(e) => {
              const v = offered.find((x) => x.id === e.target.value);
              if (!v) return;
              setNames({ ...names, [v.id]: `${from} ${v.name}` });
              setForm({ ...form, versionIds: [...form.versionIds, v.id] });
            }}
          >
            <option value="">Choose a Version</option>
            {offered
              .filter((v) => !form.versionIds.includes(v.id))
              .map((v) => (
                <option key={v.id} value={v.id}>
                  {v.name}
                </option>
              ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            className="primary"
            disabled={!form.name.trim() || form.versionIds.length === 0}
            onClick={save}
          >
            {release ? "Save Release" : "Create Release"}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
