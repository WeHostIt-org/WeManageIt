import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { Hammer, Plus } from "lucide-react";
import { api, message, type Environment, type Resource } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  Details,
  DetailsEditor,
  useResourceDetails,
} from "../resources/Resources";
import { RunsOn, useBuilders, type Builder } from "../builders/Builders";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Source = "git" | "inline" | "host";
export type Build = {
  id: string;
  name: string;
  environmentId: string;
  environment: string;
  builderId: string;
  builderName: string;
  source: Source;
  repositoryId: string;
  repository: string;
  branch: string;
  commit: string;
  context: string;
  dockerfile: string;
  dockerfileContent: string;
  builder: "buildx" | "docker";
  args: Record<string, string>;
  secretNames: string[];
  labels: Record<string, string>;
  flags: string[];
  preBuild: string;
  image: string;
  tags: string[];
  push: boolean;
  number: number;
  version: number;
  lastCommit: string;
  lastBuiltAt: string | null;
  lastImages: string[];
};
type Repository = { id: string; name: string; branch: string; commit: string };

const blank = (): Build => ({
  id: "",
  name: "",
  environmentId: "",
  environment: "",
  builderId: "",
  builderName: "",
  source: "git",
  repositoryId: "",
  repository: "",
  branch: "",
  commit: "",
  context: ".",
  dockerfile: "Dockerfile",
  dockerfileContent: "FROM alpine:3\n",
  builder: "buildx",
  args: {},
  secretNames: [],
  labels: {},
  flags: [],
  preBuild: "",
  image: "",
  tags: ["latest", "{number}"],
  push: false,
  number: 0,
  version: 0,
  lastCommit: "",
  lastBuiltAt: null,
  lastImages: [],
});

const toLines = (m: Record<string, string>) =>
  Object.entries(m)
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");
function fromLines(label: string, text: string) {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const at = line.indexOf("=");
    if (at < 1) throw new Error(`Write ${label} as NAME=value: ${line}`);
    out[line.slice(0, at).trim()] = line.slice(at + 1);
  }
  return out;
}
const list = (text: string, separator: RegExp) =>
  text
    .split(separator)
    .map((s) => s.trim())
    .filter(Boolean);

function BuildForm({
  build,
  environments,
  builders,
  repositories,
  onClose,
  onSaved,
}: {
  build: Build;
  environments: Environment[];
  builders: Builder[];
  repositories: Repository[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({
      ...build,
      environmentId: build.builderId
        ? ""
        : build.environmentId || environments[0]?.id || "",
      repositoryId: build.repositoryId || repositories[0]?.id || "",
    }),
    [args, setArgs] = useState(toLines(build.args)),
    [labels, setLabels] = useState(toLines(build.labels)),
    [secrets, setSecrets] = useState(""),
    [kept, setKept] = useState(build.secretNames),
    [flags, setFlags] = useState(build.flags.join("\n")),
    [tags, setTags] = useState(build.tags.join(", ")),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<Build>) => setForm({ ...form, ...patch });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      // Kept secrets are sent with empty values, which keeps them.
      const secretValues: Record<string, string> = Object.fromEntries(
        kept.map((name) => [name, ""]),
      );
      Object.assign(secretValues, fromLines("secrets", secrets));
      await api(
        build.id ? "/builds/" + build.id : "/builds",
        build.id ? "PUT" : "POST",
        {
          ...form,
          args: fromLines("build arguments", args),
          labels: fromLines("labels", labels),
          secrets: secretValues,
          flags: list(flags, /\n/),
          tags: list(tags, /[,\s]+/),
        },
      );
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={build.id ? "Edit Image Build" : "New Image Build"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <RunsOn
            label="Build on"
            hint={
              form.builderId
                ? "The Build Runner picks a Server for each build. Builds on a Build Runner push their images."
                : "A Docker engine, a Server whose agent runs with -builds, or a Build Runner."
            }
            environments={environments}
            builders={builders}
            environmentId={form.environmentId}
            builderId={form.builderId}
            onChange={(environmentId, builderId) =>
              set({
                environmentId,
                builderId,
                ...(builderId
                  ? {
                      push: true,
                      source: form.source === "host" ? "git" : form.source,
                    }
                  : {}),
              })
            }
          />
        </div>
        <fieldset className="segmented">
          <legend>Source</legend>
          {(
            [
              ["git", "Git repository"],
              ["inline", "Dockerfile written here"],
              ["host", "Context on the Server"],
            ] as const
          ).map(([value, label]) => (
            <label key={value}>
              <input
                type="radio"
                name="source"
                checked={form.source === value}
                disabled={value === "host" && !!form.builderId}
                onChange={() => set({ source: value })}
              />
              {label}
            </label>
          ))}
        </fieldset>
        {form.source === "git" && (
          <div className="form-grid">
            <Field label="Git repository">
              <select
                value={form.repositoryId}
                onChange={(e) => set({ repositoryId: e.target.value })}
              >
                {repositories.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name} ·{" "}
                    {r.commit ? "pinned " + r.commit.slice(0, 12) : r.branch}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Branch" hint="Empty uses the repository's branch.">
              <input
                value={form.branch}
                onChange={(e) => set({ branch: e.target.value })}
              />
            </Field>
            <Field
              label="Pinned commit"
              hint="A full SHA; empty follows the branch."
            >
              <input
                className="mono"
                value={form.commit}
                onChange={(e) => set({ commit: e.target.value })}
              />
            </Field>
          </div>
        )}
        {form.source === "inline" ? (
          <Field
            label="Dockerfile"
            keepHint
            hint="The build context is empty; use remote sources such as images or ADD with a URL."
          >
            <textarea
              className="mono"
              rows={8}
              value={form.dockerfileContent}
              onChange={(e) => set({ dockerfileContent: e.target.value })}
            />
          </Field>
        ) : (
          <div className="form-grid">
            <Field
              helpDoc="builds"
              label="Build context"
              hint={
                form.source === "host"
                  ? "An absolute path on the build Server."
                  : "A directory in the repository, such as . or app."
              }
            >
              <input
                required
                value={form.context}
                onChange={(e) => set({ context: e.target.value })}
              />
            </Field>
            <Field label="Dockerfile path" hint="Relative to the context.">
              <input
                required
                value={form.dockerfile}
                onChange={(e) => set({ dockerfile: e.target.value })}
              />
            </Field>
          </div>
        )}
        <div className="form-grid">
          <Field
            label="Image"
            hint="Without a tag, such as registry.example.org/team/app."
          >
            <input
              required
              value={form.image}
              onChange={(e) => set({ image: e.target.value })}
            />
          </Field>
          <Field
            label="Tags"
            keepHint
            hint="Comma separated; may use {number}, {commit}, {branch} and {date}."
          >
            <input value={tags} onChange={(e) => setTags(e.target.value)} />
          </Field>
          <Field label="Builder">
            <select
              value={form.builder}
              onChange={(e) =>
                set({ builder: e.target.value as Build["builder"] })
              }
            >
              <option value="buildx">docker buildx build</option>
              <option value="docker">docker build</option>
            </select>
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={form.push}
            disabled={!!form.builderId}
            onChange={(e) => set({ push: e.target.checked })}
          />
          Push to the registry after building, with matching registry
          credentials
        </label>
        <div className="form-grid">
          <Field label="Build arguments" hint="NAME=value, one per line.">
            <textarea
              className="mono"
              rows={3}
              value={args}
              onChange={(e) => setArgs(e.target.value)}
            />
          </Field>
          <Field label="Labels" hint="key=value, one per line.">
            <textarea
              className="mono"
              rows={3}
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
            />
          </Field>
        </div>
        <Field
          label="Build secrets"
          keepHint
          hint="id=value, one per line, for RUN --mount=type=secret. Stored encrypted and never shown again."
        >
          <textarea
            className="mono"
            rows={2}
            value={secrets}
            onChange={(e) => setSecrets(e.target.value)}
            placeholder={
              build.secretNames.length ? "Add or replace secrets" : ""
            }
          />
        </Field>
        {build.secretNames.length > 0 && (
          <fieldset className="segmented">
            <legend>Saved secrets</legend>
            {build.secretNames.map((name) => (
              <label key={name}>
                <input
                  type="checkbox"
                  checked={kept.includes(name)}
                  onChange={(e) =>
                    setKept(
                      e.target.checked
                        ? [...kept, name]
                        : kept.filter((k) => k !== name),
                    )
                  }
                />
                Keep {name}
              </label>
            ))}
          </fieldset>
        )}
        <div className="form-grid">
          <Field
            label="Extra flags"
            hint="One per line, such as --platform=linux/amd64,linux/arm64."
          >
            <textarea
              className="mono"
              rows={3}
              value={flags}
              onChange={(e) => setFlags(e.target.value)}
            />
          </Field>
          <Field
            helpDoc="builds"
            label="Pre-build command"
            hint="Runs with sh in the context on the build host first."
          >
            <textarea
              className="mono"
              rows={3}
              value={form.preBuild}
              onChange={(e) => set({ preBuild: e.target.value })}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Build
          </button>
        </div>
      </form>
    </Modal>
  );
}

const sourceText = (b: Build) =>
  b.source === "git"
    ? `${b.repository}${b.commit ? " @ " + b.commit.slice(0, 12) : b.branch ? " · " + b.branch : ""} · ${b.context}`
    : b.source === "inline"
      ? "Dockerfile written here"
      : `${b.context} on the Server`;

// Builds builds Docker images and pushes them to registries.
export default function Builds({
  environments,
}: {
  environments: Environment[];
}) {
  const [builds, setBuilds] = useState<Build[]>([]),
    [repositories, setRepositories] = useState<Repository[]>([]),
    [editing, setEditing] = useState<Build | null>(null),
    [removing, setRemoving] = useState<Build | null>(null),
    [describing, setDescribing] = useState<Resource | null>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [loaded, setLoaded] = useState(false);
  const builders = useBuilders();
  const { details, reload } = useResourceDetails(
    "build",
    builds.map((b) => b.id).join(),
  );
  async function load() {
    try {
      const [b, r] = await Promise.all([
        api<Build[]>("/builds"),
        api<Repository[]>("/git/repositories"),
      ]);
      setBuilds(b);
      setRepositories(r);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoaded(true);
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function run(b: Build) {
    setBusy(true);
    try {
      const j = await api<Job>(`/builds/${b.id}/run`, "POST");
      setJob(j.id);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(b: Build) {
    setBusy(true);
    try {
      await api("/builds/" + b.id, "DELETE");
      setRemoving(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        helpDoc="builds"
        eyebrow="IMAGES FROM SOURCE"
        title="Image Builds"
        description="Build Docker images from Git, a Dockerfile or a folder on a Server, and push them to your registries."
        action={
          <button
            className="primary"
            disabled={environments.length === 0}
            onClick={() => setEditing(blank())}
          >
            <Plus size={18} />
            New Build
          </button>
        }
      />
      <ErrorBox error={error} />
      {!loaded ? (
        <LoadingPlaceholder label="Loading Builds…" />
      ) : builds.length === 0 ? (
        <Empty
          title="No Builds Yet"
          action={
            <button
              type="button"
              disabled={environments.length === 0}
              onClick={() => setEditing(blank())}
            >
              New Build
            </button>
          }
        >
          <HelpTip as="span" doc="builds">
            Builds run on a Docker engine or on a Server whose agent runs with
            -builds.
          </HelpTip>
        </Empty>
      ) : (
        <div className="git-grid">
          {builds.map((b) => (
            <article className="git-card" key={b.id} aria-label={b.name}>
              <div className="git-card-heading">
                <Hammer size={23} />
                <div>
                  <h2>{b.name}</h2>
                  <small>
                    {sourceText(b)} →{" "}
                    {b.builderId
                      ? "Build Runner " + b.builderName
                      : b.environment}
                  </small>
                </div>
                <Badge tone={b.lastBuiltAt ? "good" : "neutral"}>
                  {b.lastBuiltAt ? `Build #${b.number}` : "Not built"}
                </Badge>
              </div>
              <Details
                resource={details[b.id]}
                onEdit={
                  details[b.id] ? () => setDescribing(details[b.id]) : undefined
                }
              />
              <dl>
                <dt>Image</dt>
                <dd className="mono">
                  {b.image}:{b.tags.join(", ")}
                </dd>
                <dt>Builder</dt>
                <dd>
                  {b.builder === "buildx" ? "Buildx" : "docker build"}
                  {b.push ? " · pushes" : " · keeps the image on the host"}
                </dd>
                <dt>Last build</dt>
                <dd>
                  {b.lastBuiltAt
                    ? `${formatDateTime(b.lastBuiltAt)}${b.lastCommit ? " · " + b.lastCommit.slice(0, 12) : ""}`
                    : "—"}
                </dd>
                {b.lastImages.length > 0 && (
                  <>
                    <dt>Images</dt>
                    <dd className="mono">{b.lastImages.join(", ")}</dd>
                  </>
                )}
              </dl>
              <div className="button-row">
                <Button
                  busyLabel="Building…"
                  className="primary"
                  disabled={busy}
                  onClick={() => run(b)}
                >
                  Build
                </Button>
                <button onClick={() => setEditing(b)}>Edit</button>
                <button onClick={() => setRemoving(b)}>Delete</button>
              </div>
            </article>
          ))}
        </div>
      )}
      {editing && (
        <BuildForm
          build={editing}
          environments={environments}
          builders={builders}
          repositories={repositories}
          onClose={() => setEditing(null)}
          onSaved={() => void load()}
        />
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.name}?`}
          onClose={() => setRemoving(null)}
        >
          <p>
            This forgets the build. Images it built stay on the build host and
            in your registries.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <Button
              busyLabel="Deleting…"
              className="danger"
              disabled={busy}
              onClick={() => remove(removing)}
            >
              Delete
            </Button>
          </div>
        </Modal>
      )}
      {describing && (
        <DetailsEditor
          resource={describing}
          onClose={() => setDescribing(null)}
          onSaved={() => void reload()}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
    </>
  );
}
