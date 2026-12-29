import { ItemStar } from "../../components/QuickAccessStar";
import { siteItem } from "../../lib/quickaccess";
import { useEffect, useState, type FormEvent } from "react";
import { Globe, Plus, Trash2, UserPlus } from "lucide-react";
import { DangerGroup } from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message, type User } from "../../lib/api";
import { targetTitle } from "../../lib/target";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { AISettingsPanel } from "./Extraction";
import { PreviewSettingsPanel } from "./PreviewSettings";
import Visits from "./Visits";
import { HelpTip } from "../../components/HelpTip";
import SetupChecklist, { NotSetUp } from "../../components/SetupChecklist";
import { siteSteps, websiteSteps } from "../../lib/setupsteps";

export type SiteRole = "admin" | "publisher" | "editor";
export type Site = {
  id: string;
  name: string;
  domains: string[];
  repositoryId: string;
  repository: string;
  branch: string;
  contentDir: string;
  assetDirs: string[];
  environmentId: string;
  environment: string;
  container: string;
  image: string;
  checkUrl: string;
  previewEnvironmentId: string;
  previewDockerfile: string;
  previewPort: number;
  version: number;
  updatedAt: string;
  role: SiteRole;
};
type Member = {
  userId: string;
  username: string;
  role: "editor" | "publisher";
};
type Repository = { id: string; name: string; branch: string };
type Environment = { id: string; name: string; kind: string };
type Person = { id: string; username: string; status?: string };

export const roleLabels: Record<SiteRole, string> = {
  admin: "Administrator",
  publisher: "Publisher",
  editor: "Editor",
};

const blank = (repositoryId = ""): Site => ({
  id: "",
  name: "",
  domains: [],
  repositoryId,
  repository: "",
  branch: "",
  contentDir: "src/content",
  assetDirs: ["public"],
  environmentId: "",
  environment: "",
  container: "",
  image: "",
  checkUrl: "",
  previewEnvironmentId: "",
  previewDockerfile: "Dockerfile",
  previewPort: 80,
  version: 0,
  updatedAt: "",
  role: "admin",
});

function SiteForm({
  site,
  onClose,
  onSaved,
}: {
  site: Site;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [form, setForm] = useState(site),
    [domains, setDomains] = useState(site.domains.join("\n")),
    [assets, setAssets] = useState(site.assetDirs.join("\n")),
    [repositories, setRepositories] = useState<Repository[]>([]),
    [environments, setEnvironments] = useState<Environment[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    Promise.all([
      api<Repository[]>("/git/repositories"),
      api<Environment[]>("/environments"),
    ])
      .then(([r, e]) => {
        setRepositories(r);
        setEnvironments(e.filter((x) => x.kind !== "kubernetes"));
        setForm((f) => ({
          ...f,
          repositoryId: f.repositoryId || r[0]?.id || "",
        }));
      })
      .catch((e) => setError(message(e)));
  }, []);
  const set = (patch: Partial<Site>) => setForm({ ...form, ...patch });
  const lines = (s: string) =>
    s
      .split(/[\n,]/)
      .map((x) => x.trim())
      .filter(Boolean);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = {
        name: form.name,
        domains: lines(domains),
        repositoryId: form.repositoryId,
        branch: form.branch,
        contentDir: form.contentDir,
        assetDirs: lines(assets),
        environmentId: form.environmentId,
        container: form.environmentId ? form.container : "",
        image: form.environmentId ? form.image : "",
        checkUrl: form.checkUrl,
        previewEnvironmentId: form.previewEnvironmentId,
        previewDockerfile: form.previewDockerfile,
        previewPort: Number(form.previewPort) || 80,
        version: form.version,
      };
      const saved = await api<{ id: string }>(
        site.id ? "/websites/sites/" + site.id : "/websites/sites",
        site.id ? "PUT" : "POST",
        body,
      );
      onSaved(saved.id);
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const repository = repositories.find((r) => r.id === form.repositoryId);
  return (
    <Modal
      title={site.id ? "Edit Connection" : "Connect a Website"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        {!site.id && (
          <HelpTip doc="websites" className="notice">
            Connecting only reads the repository. Nothing changes until someone
            publishes a reviewed change.
          </HelpTip>
        )}
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              maxLength={80}
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
              placeholder="Example Shop"
            />
          </Field>
          <Field label="Domains" hint="One per line, such as example.com.">
            <textarea
              rows={2}
              value={domains}
              onChange={(e) => setDomains(e.target.value)}
            />
          </Field>
        </div>
        <h3 className="form-section">Source</h3>
        <div className="form-grid">
          <Field
            label="Git repository"
            keepHint={!repositories.length}
            hint={
              repositories.length
                ? "A repository saved in Integrations › Git repositories."
                : "Add the site's repository in Integrations › Git repositories first."
            }
          >
            <select
              required
              value={form.repositoryId}
              onChange={(e) => set({ repositoryId: e.target.value })}
            >
              {repositories.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="websites"
            label="Branch"
            hint={`Published changes are committed here. Empty uses ${repository?.branch || "the repository's branch"}.`}
          >
            <input
              value={form.branch}
              onChange={(e) => set({ branch: e.target.value })}
              placeholder={repository?.branch || "main"}
            />
          </Field>
          <Field
            label="Content directory"
            hint="Where the site keeps its content files."
          >
            <input
              className="mono"
              required
              value={form.contentDir}
              onChange={(e) => set({ contentDir: e.target.value })}
            />
          </Field>
          <Field label="Asset directories" hint="One per line, such as public.">
            <textarea
              className="mono"
              rows={2}
              value={assets}
              onChange={(e) => setAssets(e.target.value)}
            />
          </Field>
        </div>
        <h3 className="form-section">Where It Runs</h3>
        <div className="form-grid">
          <Field
            helpDoc="websites"
            label="Server"
            hint="Optional until you publish. The environment running the site."
          >
            <select
              value={form.environmentId}
              onChange={(e) => set({ environmentId: e.target.value })}
            >
              <option value="">Not set</option>
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="websites"
            label="Container or Compose service"
            hint="The site's container, such as site-web-1. A Compose project must be saved under Stacks."
          >
            <input
              disabled={!form.environmentId}
              value={form.container}
              onChange={(e) => set({ container: e.target.value })}
              placeholder="public_website"
            />
          </Field>
          <Field
            label="Image repository"
            hint="The image CI pushes, without a tag."
          >
            <input
              className="mono"
              disabled={!form.environmentId}
              value={form.image}
              onChange={(e) => set({ image: e.target.value })}
              placeholder="registry.example.com/team/site"
            />
          </Field>
          <Field
            helpDoc="websites"
            label="Check address"
            hint="Fetched after each release starts; it must answer below 400 or the release goes back. Empty uses the first domain over HTTPS."
          >
            <input
              className="mono"
              type="url"
              value={form.checkUrl}
              onChange={(e) => set({ checkUrl: e.target.value })}
              placeholder={
                lines(domains)[0]
                  ? "https://" + lines(domains)[0] + "/"
                  : "https://example.com/health"
              }
            />
          </Field>
        </div>
        <h3 className="form-section">Previews</h3>
        <div className="form-grid">
          <Field
            helpDoc="websites"
            label="Preview Server"
            hint="Previews are built and run here, with the agent started with -builds. Empty uses the site's Server."
          >
            <select
              value={form.previewEnvironmentId}
              onChange={(e) => set({ previewEnvironmentId: e.target.value })}
            >
              <option value="">Same as the site's Server</option>
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="websites"
            label="Dockerfile"
            hint="Its path in the repository. The build gets no secrets or production settings."
          >
            <input
              className="mono"
              value={form.previewDockerfile}
              onChange={(e) => set({ previewDockerfile: e.target.value })}
              placeholder="Dockerfile"
            />
          </Field>
          <Field
            helpDoc="websites"
            label="Port"
            hint="The port the built image serves the site on."
          >
            <input
              type="number"
              min={1}
              max={65535}
              value={form.previewPort}
              onChange={(e) => set({ previewPort: Number(e.target.value) })}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || repositories.length === 0}
          >
            {site.id ? "Save Connection" : "Connect Website"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Members({ site, admin }: { site: Site; admin: boolean }) {
  const [members, setMembers] = useState<Member[]>([]),
    [people, setPeople] = useState<Person[]>([]),
    [adding, setAdding] = useState({
      userId: "",
      role: "editor" as Member["role"],
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      setMembers(await api<Member[]>(`/websites/sites/${site.id}/members`));
      if (admin) setPeople(await api<Person[]>("/users"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [site.id]);
  async function save(next: Member[]) {
    setBusy(true);
    try {
      await api(`/websites/sites/${site.id}/members`, "PUT", {
        members: next.map(({ userId, role }) => ({ userId, role })),
      });
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const candidates = people.filter(
    (p) => p.status !== "disabled" && !members.some((m) => m.userId === p.id),
  );
  return (
    <section className="panel site-members" aria-labelledby="site-members">
      <div className="panel-heading">
        <h2 id="site-members">People</h2>
      </div>
      <ErrorBox error={error} />
      <HelpTip doc="websites" className="muted site-roles-note">
        Editors change content and request review. Publishers also approve and
        publish.
      </HelpTip>
      {members.length === 0 ? (
        <p className="muted">Only administrators can open this site.</p>
      ) : (
        <TableWrap>
          <table>
            <thead>
              <tr>
                <th scope="col">Person</th>
                <th scope="col">Role</th>
                {admin && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {members.map((m) => (
                <tr key={m.userId}>
                  <td>{m.username}</td>
                  <td>
                    {admin ? (
                      <select
                        aria-label={`Role for ${m.username}`}
                        value={m.role}
                        disabled={busy}
                        onChange={(e) =>
                          void save(
                            members.map((x) =>
                              x.userId === m.userId
                                ? {
                                    ...x,
                                    role: e.target.value as Member["role"],
                                  }
                                : x,
                            ),
                          )
                        }
                      >
                        <option value="editor">Editor</option>
                        <option value="publisher">Publisher</option>
                      </select>
                    ) : (
                      roleLabels[m.role]
                    )}
                  </td>
                  {admin && (
                    <td className="cell-actions">
                      <button
                        type="button"
                        aria-label={`Remove ${m.username}`}
                        disabled={busy}
                        onClick={async () => {
                          if (
                            await confirmAction({
                              title: targetTitle("Remove", {
                                kind: "Member",
                                names: [m.username],
                              }),
                              target: {
                                kind: "Member",
                                names: [m.username],
                                on: site.name,
                              },
                              confirmLabel: "Remove Member",
                              danger: true,
                            })
                          )
                            void save(
                              members.filter((x) => x.userId !== m.userId),
                            );
                        }}
                      >
                        <Trash2 size={16} aria-hidden="true" />
                        Remove
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {admin && (
        <form
          className="site-member-add"
          onSubmit={(e) => {
            e.preventDefault();
            if (adding.userId)
              void save([
                ...members,
                { userId: adding.userId, role: adding.role, username: "" },
              ]).then(() => setAdding({ userId: "", role: "editor" }));
          }}
        >
          <Field label="Add a person">
            <select
              value={adding.userId}
              onChange={(e) => setAdding({ ...adding, userId: e.target.value })}
            >
              <option value="">Choose someone</option>
              {candidates.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.username}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Role">
            <select
              value={adding.role}
              onChange={(e) =>
                setAdding({ ...adding, role: e.target.value as Member["role"] })
              }
            >
              <option value="editor">Editor</option>
              <option value="publisher">Publisher</option>
            </select>
          </Field>
          <button disabled={busy || !adding.userId}>
            <UserPlus size={18} />
            Add
          </button>
        </form>
      )}
    </section>
  );
}

// Sites lists connected websites; the selected one shows its connection and
// the people who can work on it.
export default function Sites({
  user,
  sites,
  siteId,
  onSelect,
  onChanged,
}: {
  user: User;
  sites: Site[];
  siteId: string;
  onSelect: (id: string) => void;
  onChanged: (select?: string) => void;
}) {
  const admin = user.role === "admin";
  const [editing, setEditing] = useState<Site | null>(null),
    [confirm, setConfirm] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const site = sites.find((s) => s.id === siteId);
  // What a first website needs, read only while there is none.
  const [ready, setReady] = useState<{
    repositories: number | null;
    environments: number | null;
  }>({ repositories: null, environments: null });
  const none = admin && sites.length === 0;
  useEffect(() => {
    if (!none) return;
    api<Repository[]>("/git/repositories")
      .then((r) => setReady((f) => ({ ...f, repositories: r.length })))
      .catch(() => undefined);
    api<Environment[]>("/environments")
      .then((e) =>
        setReady((f) => ({
          ...f,
          environments: e.filter((x) => x.kind !== "kubernetes").length,
        })),
      )
      .catch(() => undefined);
  }, [none]);
  async function disconnect() {
    if (!site) return;
    setBusy(true);
    try {
      await api("/websites/sites/" + site.id, "DELETE");
      setConfirm(false);
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        helpDoc="websites"
        eyebrow="WEBSITES"
        title="Sites"
        description="Websites you run with WeManageIt. Git keeps the source; the container runs the image built from it."
        action={
          admin && (
            <button className="primary" onClick={() => setEditing(blank())}>
              <Plus size={18} />
              Connect a Website
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {none ? (
        <NotSetUp
          title="No Websites Yet"
          steps={websiteSteps(ready, () => setEditing(blank()))}
        >
          Connect a site from its Git repository.
        </NotSetUp>
      ) : sites.length === 0 ? (
        <Empty title="No Websites Yet">
          You have not been added to a site.
        </Empty>
      ) : (
        <TableWrap className="panel sites-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Site</th>
                <th scope="col">Source</th>
                <th scope="col">Runs On</th>
                <th scope="col">Your Role</th>
              </tr>
            </thead>
            <tbody>
              {sites.map((s) => (
                <tr
                  key={s.id}
                  className={s.id === siteId ? "selected" : undefined}
                >
                  <td>
                    <button
                      className="row-link"
                      aria-pressed={s.id === siteId}
                      onClick={() => onSelect(s.id)}
                    >
                      <Globe size={18} />
                      <span>
                        <strong>{s.name}</strong>
                        <small>{s.domains.join(", ") || "No domain"}</small>
                      </span>
                    </button>
                    <ItemStar item={siteItem(s.id)} name={s.name} />
                  </td>
                  <td>
                    <span className="mono-inline">{s.repository}</span>
                    <small className="block muted">
                      {s.branch || "repository branch"} · {s.contentDir}
                    </small>
                  </td>
                  <td>
                    {s.environment ? (
                      <>
                        {s.environment}
                        <small className="block muted">
                          {s.container || "Container not set"}
                        </small>
                      </>
                    ) : (
                      <span className="muted">Not set</span>
                    )}
                  </td>
                  <td>
                    <Badge>{roleLabels[s.role]}</Badge>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {site && (
        <div className="site-detail">
          {admin && (
            <SetupChecklist
              id={"site." + site.id}
              title={`Publish Setup for ${site.name}`}
              steps={siteSteps(site, () => setEditing(site))}
            />
          )}
          <section
            className="panel site-connection"
            aria-labelledby="site-connection"
          >
            <div className="panel-heading">
              <h2 id="site-connection">Connection</h2>
              {admin && (
                <div className="button-row">
                  <button onClick={() => setEditing(site)}>Edit</button>
                  <DangerGroup>
                    <button className="danger" onClick={() => setConfirm(true)}>
                      Disconnect
                    </button>
                  </DangerGroup>
                </div>
              )}
            </div>
            <dl className="facts">
              <dt>Repository</dt>
              <dd className="mono-inline">{site.repository}</dd>
              <dt>Branch</dt>
              <dd>{site.branch || "The repository's branch"}</dd>
              <dt>Content</dt>
              <dd className="mono-inline">{site.contentDir}</dd>
              <dt>Assets</dt>
              <dd className="mono-inline">
                {site.assetDirs.join(", ") || "None"}
              </dd>
              <dt>Server</dt>
              <dd>{site.environment || "Not set"}</dd>
              <dt>Container</dt>
              <dd className="mono-inline">{site.container || "Not set"}</dd>
              <dt>Image</dt>
              <dd className="mono-inline">
                {site.image ? site.image + ":<commit>" : "Not set"}
              </dd>
              <dt>Check</dt>
              <dd className="mono-inline">
                {site.checkUrl ||
                  (site.domains[0]
                    ? "https://" + site.domains[0] + "/"
                    : "Not checked over HTTP")}
              </dd>
            </dl>
          </section>
          <Visits key={site.id} site={site} />
          <Members site={site} admin={admin} />
        </div>
      )}
      {admin && <PreviewSettingsPanel />}
      {admin && <AISettingsPanel />}
      {editing && (
        <SiteForm
          site={editing}
          onClose={() => setEditing(null)}
          onSaved={(id) => onChanged(id)}
        />
      )}
      {confirm && site && (
        <Modal
          title={`Disconnect ${site.name}?`}
          onClose={() => setConfirm(false)}
        >
          <p>
            WeManageIt forgets the site, its members and any unpublished drafts.
            The repository and the running container stay exactly as they are.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Cancel</button>
            <button className="danger" disabled={busy} onClick={disconnect}>
              Disconnect
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
