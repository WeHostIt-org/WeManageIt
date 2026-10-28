import { JobDialog, type Job } from "../jobs/Executions";
import LogViewer from "../containers/LogViewer";
import { ImpactGate } from "../../components/ImpactSummary";
import MoveDialog from "../moves/MoveDialog";
import { useEffect, useState } from "react";
import {
  Plus,
  Layers3,
  Play,
  Square,
  Check,
  Upload,
  Trash2,
  SquareTerminal,
  Search,
  ScrollText,
  ArrowRightLeft,
} from "lucide-react";
import {
  api,
  message,
  type Environment,
  type Stack,
  type StackConfiguration,
  type Container,
  type TerminalRequest,
  type Resource,
} from "../../lib/api";
import {
  Details,
  DetailsEditor,
  useResourceDetails,
} from "../resources/Resources";
import {
  StackSettings,
  cleanConfiguration,
  type Repository,
  SharedValues,
  emptyConfiguration,
  normalizeConfiguration,
} from "./StackConfiguration";
import {
  SectionTitle,
  Empty,
  Field,
  ErrorBox,
  Modal,
  Badge,
  BreakableName,
} from "../../components/ui";
const example =
  'services:\n  web:\n    image: nginx:alpine\n    ports:\n      - "127.0.0.1:8081:80"\n    restart: unless-stopped\n';
type Service = {
  name: string;
  state: string;
  ignored: boolean;
  containers: Container[];
};
type Project = { name: string; services: number; containers: number };
export default function Stacks({
  environments,
  onTerminal,
  focus: requested,
  only,
  onOpen,
}: {
  environments: Environment[];
  onTerminal: (request: TerminalRequest) => void;
  // focus opens a stack (from search), optionally filtering to a service.
  focus?: { stack: string; service?: string };
  // only edits one stack, on its own page: no list or page title.
  only?: string;
  // onOpen opens a saved stack's own page.
  onOpen?: (id: string) => void;
}) {
  const focus = only ? { stack: only } : requested;
  const [stacks, setStacks] = useState<Stack[]>([]),
    [query, setQuery] = useState(focus?.service ?? ""),
    [describing, setDescribing] = useState<Resource | null>(null),
    [selected, setSelected] = useState(""),
    [name, setName] = useState(""),
    [env, setEnv] = useState(environments[0]?.id || ""),
    [definition, setDefinition] = useState(example),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [jobId, setJobId] = useState(""),
    [output, setOutput] = useState(""),
    [confirm, setConfirm] = useState(""),
    [impactReady, setImpactReady] = useState(true),
    [dirty, setDirty] = useState(false);
  const [configuration, setConfiguration] =
      useState<StackConfiguration>(emptyConfiguration),
    [version, setVersion] = useState(0),
    [editorKey, setEditorKey] = useState(0);
  const [shared, setShared] = useState(false),
    [importing, setImporting] = useState(false),
    [importCandidate, setImportCandidate] = useState(false),
    [projects, setProjects] = useState<Project[]>([]),
    [projectError, setProjectError] = useState(""),
    [projectFilter, setProjectFilter] = useState("");
  const [logService, setLogService] = useState<string | null>(null);
  const [repositories, setRepositories] = useState<Repository[]>([]);
  useEffect(() => {
    // Git Stacks choose a saved repository; without access the list is empty.
    void api<Repository[]>("/git/repositories")
      .then(setRepositories)
      .catch(() => setRepositories([]));
  }, []);
  const [moving, setMoving] = useState(false);
  const [services, setServices] = useState<Service[]>([]),
    [health, setHealth] = useState("unknown"),
    [serviceError, setServiceError] = useState(""),
    [serviceTarget, setServiceTarget] = useState("");
  function changeConfiguration(value: StackConfiguration) {
    setConfiguration(value);
    setDirty(true);
  }
  async function loadServices() {
    if (!selected) return;
    try {
      const result = await api<{ services: Service[]; health: string }>(
        `/stacks/${selected}/services`,
      );
      setServices(result.services);
      setHealth(result.health);
      setServiceError("");
    } catch (e) {
      setServiceError(message(e));
    }
  }
  useEffect(() => {
    setServices([]);
    setHealth("unknown");
    setServiceError("");
    if (selected) void loadServices();
  }, [selected, version]);
  async function discover() {
    setProjectError("");
    setProjectFilter("");
    setProjects([]);
    setImporting(true);
    try {
      setProjects(
        await api<Project[]>(`/environments/${env}/compose-projects`),
      );
    } catch (e) {
      setProjectError(message(e));
    }
  }
  async function upload(files: FileList | null) {
    if (!files?.length) return;
    try {
      const uploads = Array.from(files);
      if (uploads.some((f) => f.size > 256 * 1024) || uploads.length > 8)
        throw new Error("Use at most eight YAML files up to 256 KiB each");
      const contents = await Promise.all(
        uploads.map(async (f) => ({ name: f.name, content: await f.text() })),
      );
      if (contents.some((f) => !/^[-a-zA-Z0-9_.]+\.ya?ml$/.test(f.name)))
        throw new Error("Choose YAML files with simple filenames");
      setDefinition(contents[0].content);
      changeConfiguration({
        ...configuration,
        source: "editor",
        hostFiles: [],
        files: contents.slice(1),
      });
      setEditorKey((k) => k + 1);
    } catch (e) {
      setError(message(e));
    }
  }
  async function load() {
    try {
      const list = await api<Stack[]>("/stacks");
      setStacks(list);
      return list;
    } catch (e) {
      setError(message(e));
      return [];
    }
  }
  useEffect(() => {
    void load().then((list) => {
      const s = list.find((s) => s.id === focus?.stack);
      if (s) choose(s);
    });
  }, [focus?.stack]);
  useEffect(() => {
    if (focus?.service) setQuery(focus.service);
  }, [focus]);
  const { details, reload } = useResourceDetails(
    "stack",
    stacks.map((s) => s.id).join(),
  );
  // Search matches stack and environment names, and each stack's services by
  // name or image.
  const needle = query.trim().toLowerCase();
  const matches = (s: string) => s.toLowerCase().includes(needle);
  const listed = stacks
    .map((s) => ({
      stack: s,
      services: needle
        ? (s.services ?? []).filter((v) => matches(v.name) || matches(v.image))
        : [],
    }))
    .filter(
      ({ stack, services }) =>
        !needle ||
        services.length > 0 ||
        matches(stack.name) ||
        matches(
          environments.find((e) => e.id === stack.environmentId)?.name ?? "",
        ),
    );
  const shownProjects = projects.filter((p) =>
    p.name.toLowerCase().includes(projectFilter.trim().toLowerCase()),
  );
  function choose(s?: Stack) {
    setSelected(s?.id || "");
    setName(s?.name || "");
    setEnv(s?.environmentId || environments[0]?.id || "");
    setDefinition(s?.definition || example);
    setOutput("");
    setError("");
    setDirty(false);
    setConfiguration(normalizeConfiguration(s?.configuration));
    setVersion(s?.version || 0);
    setEditorKey((k) => k + 1);
    setImportCandidate(false);
    setServiceTarget("");
  }
  async function save() {
    setBusy(true);
    setError("");
    try {
      const cleaned = cleanConfiguration(configuration);
      const result = await api<{ id: string; version: number }>(
        selected ? "/stacks/" + selected : "/stacks",
        selected ? "PUT" : "POST",
        {
          environmentId: env,
          name,
          definition: configuration.source === "editor" ? definition : "",
          configuration: cleaned,
          version,
          import: importCandidate,
        },
      );
      setSelected(result.id);
      setVersion(result.version);
      setConfiguration(cleaned);
      setImportCandidate(false);
      setEditorKey((k) => k + 1);
      setDirty(false);
      await load();
      setOutput(
        configuration.source === "git"
          ? "Git Stack saved. Validate fetches the repository and checks its Compose files."
          : "Definition saved. Validate it before deploying.",
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function run(action: string) {
    setBusy(true);
    setError("");
    setOutput("");
    setConfirm("");
    try {
      if (action === "forget") {
        await api("/stacks/" + selected, "DELETE");
        choose();
        await load();
      } else {
        const result = await api<Job>(
          "/stacks/" + selected + "/" + action,
          "POST",
          { version, services: serviceTarget ? [serviceTarget] : [] },
        );
        setOutput("Execution queued. Progress is available in Executions.");
        setJobId(result.id);
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      setServiceTarget("");
    }
  }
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
      {moving && selected && (
        <MoveDialog
          target={{ kind: "stack", id: selected }}
          name={stacks.find((x) => x.id === selected)?.name ?? "Stack"}
          sourceId={stacks.find((x) => x.id === selected)?.environmentId ?? ""}
          environments={environments}
          onClose={() => setMoving(false)}
          onQueued={(id) => {
            setMoving(false);
            setJobId(id);
          }}
        />
      )}
      {logService !== null && selected && (
        <LogViewer
          title={
            (stacks.find((x) => x.id === selected)?.name ?? "Stack") + " · logs"
          }
          path={`/stacks/${selected}/logs`}
          services={services.map((s) => s.name)}
          service={logService}
          onClose={() => setLogService(null)}
        />
      )}
      {describing && (
        <DetailsEditor
          resource={describing}
          onClose={() => setDescribing(null)}
          onSaved={() => void reload()}
        />
      )}
      {!only && (
        <SectionTitle
          eyebrow="APPLICATIONS"
          title="Compose Stacks"
          description="A definition, a few services, and a home on your infrastructure."
          action={
            <div className="stack-top-actions">
              <button onClick={() => setShared(true)}>Shared Values</button>
              <button
                disabled={dirty || busy || !env}
                onClick={() => void discover()}
              >
                Import Project
              </button>
              <button
                className="primary"
                disabled={dirty || busy}
                onClick={() => choose()}
              >
                <Plus size={18} />
                New Stack
              </button>
            </div>
          }
        />
      )}
      {environments.length === 0 ? (
        <Empty title="An Environment Comes First">
          Connect a Docker engine before creating a Stack.
        </Empty>
      ) : (
        <div className={only ? "stack-layout single" : "stack-layout"}>
          {!only && (
            <aside className="stack-list">
              <div className="eyebrow">
                SAVED STACKS <span>{stacks.length}</span>
              </div>
              <div className="search">
                <Search size={16} />
                <input
                  aria-label="Search Stacks and services"
                  placeholder="Stack, service or image…"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
              </div>
              {listed.map(({ stack: s, services: found }) => (
                <button
                  disabled={dirty || busy}
                  className={
                    selected === s.id ? "stack-item active" : "stack-item"
                  }
                  key={s.id}
                  onClick={() => choose(s)}
                >
                  <Layers3 size={19} />
                  <span>
                    <strong>{s.name}</strong>
                    <small>
                      {environments.find((e) => e.id === s.environmentId)
                        ?.name || "Unknown environment"}
                    </small>
                    {found.map((v) => (
                      <small className="service-match" key={v.name}>
                        {v.name} · {v.image || (v.build ? "built" : "no image")}
                      </small>
                    ))}
                  </span>
                </button>
              ))}
              {stacks.length === 0 && (
                <p className="muted">Saved definitions will appear here.</p>
              )}
              {stacks.length > 0 && listed.length === 0 && (
                <p className="muted">No Stack or service matches.</p>
              )}
              {dirty && (
                <p className="notice">
                  Save your changes before switching Stacks.
                </p>
              )}
            </aside>
          )}
          <section className="editor-panel">
            <ErrorBox error={error} />
            {selected && onOpen && !only && (
              <button
                type="button"
                className="text-button open-stack"
                onClick={() => onOpen(selected)}
              >
                Open {name}'s Page
              </button>
            )}
            {selected && (
              <Details
                resource={details[selected]}
                onEdit={
                  details[selected]
                    ? () => setDescribing(details[selected])
                    : undefined
                }
              />
            )}
            {importCandidate && (
              <p className="notice">
                Importing existing project{" "}
                <strong>
                  <BreakableName name={name} />
                </strong>
                . Supply its Compose definition, host file paths or Git
                repository. Saving does not change running containers; a later
                deploy may recreate them.
              </p>
            )}
            <StackSettings
              key={editorKey}
              value={configuration}
              onChange={changeConfiguration}
              disabled={busy}
              stack={stacks.find((s) => s.id === selected)}
              repositories={repositories}
              onReload={() => void load()}
              server={
                <Field label="Server">
                  <select
                    value={env}
                    disabled={!!selected || busy || importCandidate}
                    onChange={(e) => {
                      setEnv(e.target.value);
                      setDirty(true);
                    }}
                  >
                    {environments.map((e) => (
                      <option key={e.id} value={e.id}>
                        {e.name}
                      </option>
                    ))}
                  </select>
                </Field>
              }
              project={
                <Field label="Project name">
                  <input
                    required
                    value={name}
                    disabled={!!selected || busy || importCandidate}
                    placeholder="my-application"
                    onChange={(e) => {
                      setName(e.target.value);
                      setDirty(true);
                    }}
                  />
                </Field>
              }
              editor={
                <>
                  <Field
                    label="Upload Compose files"
                    hint="The first selected file becomes compose.yaml; remaining files are applied in order. This replaces the current editor files."
                  >
                    <input
                      type="file"
                      accept=".yaml,.yml"
                      multiple
                      disabled={busy}
                      onChange={(e) => {
                        void upload(e.target.files);
                        e.target.value = "";
                      }}
                    />
                  </Field>
                  <div className="editor-title">
                    <span>compose.yaml</span>
                    <span>
                      {dirty
                        ? "Unsaved changes"
                        : selected
                          ? "Saved definition"
                          : "NEW DEFINITION"}
                    </span>
                  </div>
                  <textarea
                    className="code-editor"
                    aria-label="Compose YAML"
                    spellCheck={false}
                    value={definition}
                    disabled={busy}
                    onChange={(e) => {
                      setDefinition(e.target.value);
                      setDirty(true);
                    }}
                  />
                </>
              }
            />
            <p className="muted small">
              Editor files use an isolated temporary directory. Host files use
              the first file’s directory for relative paths. Git Stacks keep the
              commit's files in a project directory on the Server. Deploying
              manages the exact project name on the selected engine. Upgrade
              agents before using advanced Stack settings.
            </p>
            <div className="editor-actions">
              <button
                className="primary"
                disabled={busy || !name || !env}
                onClick={save}
              >
                {busy
                  ? "Working…"
                  : importCandidate
                    ? "Import Stack"
                    : "Save Definition"}
              </button>
              <button
                disabled={busy || !selected || dirty}
                onClick={() => run("validate")}
              >
                <Check size={16} />
                Validate
              </button>
              <button
                disabled={busy || !selected || dirty}
                onClick={() => {
                  setServiceTarget("");
                  setConfirm("deploy");
                }}
              >
                <Upload size={16} />
                Deploy
              </button>
              <button
                title="Start existing services"
                aria-label="Start Stack"
                disabled={busy || !selected || dirty}
                onClick={() => {
                  setServiceTarget("");
                  setConfirm("start");
                }}
              >
                <Play size={16} />
              </button>
              <button
                title="Stop services"
                aria-label="Stop Stack"
                disabled={busy || !selected || dirty}
                onClick={() => {
                  setServiceTarget("");
                  setConfirm("stop");
                }}
              >
                <Square size={16} />
              </button>
              <button
                disabled={busy || !selected || dirty}
                onClick={() => setConfirm("down")}
              >
                Tear Down
              </button>
              <button
                title="Move to another Server with its data"
                disabled={busy || !selected || dirty}
                onClick={() => setMoving(true)}
              >
                <ArrowRightLeft size={16} />
                Move
              </button>
              <button
                title="Forget saved definition"
                aria-label="Forget Stack"
                disabled={busy || !selected || dirty}
                onClick={() => setConfirm("forget")}
              >
                <Trash2 size={16} />
              </button>
            </div>
            {output && (
              <pre className="log-output" role="status">
                {output}
              </pre>
            )}
            {selected && (
              <section className="stack-services">
                <div className="stack-subheading">
                  <h3>Services</h3>
                  <Badge
                    tone={
                      health === "healthy"
                        ? "good"
                        : health === "unhealthy"
                          ? "bad"
                          : "neutral"
                    }
                  >
                    {health}
                  </Badge>
                  <button disabled={busy} onClick={() => void loadServices()}>
                    Refresh Services
                  </button>
                  <button onClick={() => setLogService("")}>
                    <ScrollText size={16} />
                    All Logs
                  </button>
                </div>
                <ErrorBox error={serviceError} />
                <p className="muted small">
                  Health reflects discovered containers, excluding one-off
                  containers and ignored services. Services without containers
                  are not represented.
                </p>
                {services.length === 0 ? (
                  <p>No service containers discovered.</p>
                ) : (
                  services.map((s) => (
                    <article className="stack-service" key={s.name}>
                      <div className="stack-subheading">
                        <h4>{s.name}</h4>
                        <Badge
                          tone={
                            s.ignored
                              ? "neutral"
                              : s.state === "healthy"
                                ? "good"
                                : "warn"
                          }
                        >
                          {s.ignored ? "Ignored for health" : s.state}
                        </Badge>
                      </div>
                      {s.containers.map((c) => (
                        <div className="stack-container" key={c.Id}>
                          <strong>
                            {c.Names?.[0]?.replace(/^\//, "") ||
                              c.Id.slice(0, 12)}
                          </strong>
                          <span>{c.Image}</span>
                          <span>{c.Status}</span>
                          {c.State === "running" && (
                            <button
                              className="icon-button"
                              title="Terminal"
                              aria-label={"Open terminal in " + s.name}
                              onClick={() =>
                                onTerminal({
                                  environmentId:
                                    stacks.find((x) => x.id === selected)
                                      ?.environmentId || "",
                                  target: "container",
                                  container: c.Id,
                                  name: s.name,
                                })
                              }
                            >
                              <SquareTerminal size={16} />
                            </button>
                          )}
                        </div>
                      ))}
                      <div className="stack-service-actions">
                        <button onClick={() => setLogService(s.name)}>
                          <ScrollText size={16} />
                          Logs
                        </button>
                        {["deploy", "start", "stop"].map((action) => (
                          <button
                            key={action}
                            disabled={busy || dirty}
                            onClick={() => {
                              setServiceTarget(s.name);
                              setConfirm(action);
                            }}
                          >
                            {action[0].toUpperCase() + action.slice(1)} {s.name}
                          </button>
                        ))}
                        <button
                          disabled={busy}
                          onClick={() =>
                            changeConfiguration({
                              ...configuration,
                              ignoredServices: s.ignored
                                ? configuration.ignoredServices.filter(
                                    (n) => n !== s.name,
                                  )
                                : [
                                    ...configuration.ignoredServices.filter(
                                      Boolean,
                                    ),
                                    s.name,
                                  ],
                            })
                          }
                        >
                          {s.ignored
                            ? "Include in Health"
                            : "Ignore for Health"}
                        </button>
                      </div>
                    </article>
                  ))
                )}
              </section>
            )}
          </section>
        </div>
      )}
      {confirm && (
        <Modal
          title={
            confirm === "forget"
              ? "Forget Saved Definition?"
              : "Run Compose " +
                confirm +
                (serviceTarget ? " for " + serviceTarget : "") +
                "?"
          }
          onClose={() => setConfirm("")}
        >
          <p>
            {confirm === "forget"
              ? "This removes the saved definition only. Deployed services remain running. Accepted executions keep their saved configuration; cancel them in Executions first if you do not want them to run."
              : confirm === "down"
                ? "This removes this project’s containers and networks. Named volumes are preserved."
                : serviceTarget
                  ? `This ${confirm} targets only ${serviceTarget}. Service deployment does not start dependencies or remove project orphans.`
                  : confirm === "deploy"
                    ? "This applies the saved definition, pulls missing images, and may recreate services or remove orphan containers in this project."
                    : "This changes the state of the existing services in this project."}
          </p>
          {confirm !== "forget" && confirm !== "start" && !serviceTarget && (
            <ImpactGate
              route={{
                method: "POST",
                path: `/api/stacks/${selected}/${confirm}`,
              }}
              name={stacks.find((s) => s.id === selected)?.name ?? ""}
              onReady={(ok) => setImpactReady(ok)}
            />
          )}
          <div className="form-actions">
            <button onClick={() => setConfirm("")}>Cancel</button>
            <button
              className={
                confirm === "down" || confirm === "forget"
                  ? "danger"
                  : "primary"
              }
              disabled={!impactReady && confirm !== "forget"}
              onClick={() => run(confirm)}
            >
              Confirm {confirm}
            </button>
          </div>
        </Modal>
      )}
      {shared && <SharedValues close={() => setShared(false)} />}
      {importing && (
        <Modal
          title="Import Existing Compose Project"
          onClose={() => setImporting(false)}
          medium
        >
          <p>
            Projects discovered on{" "}
            {environments.find((e) => e.id === env)?.name}. Import by exact
            project name, then supply its configuration.
          </p>
          <ErrorBox error={projectError} />
          {projects.length > 8 && (
            <Field label="Find a Project">
              <input
                type="search"
                placeholder="Project name…"
                value={projectFilter}
                onChange={(e) => setProjectFilter(e.target.value)}
              />
            </Field>
          )}
          {projects.length === 0 ? (
            <p>No projects found.</p>
          ) : shownProjects.length === 0 ? (
            <p>No projects match.</p>
          ) : (
            <ul className="pick-list">
              {shownProjects.map((p) => {
                const managed = stacks.some(
                  (s) => s.environmentId === env && s.name === p.name,
                );
                return (
                  <li key={p.name}>
                    <div>
                      <strong>
                        <BreakableName name={p.name} />
                      </strong>
                      <p>
                        {p.services} {p.services === 1 ? "service" : "services"}{" "}
                        · {p.containers}{" "}
                        {p.containers === 1 ? "container" : "containers"}
                      </p>
                    </div>
                    {managed ? (
                      <Badge>Already a Stack</Badge>
                    ) : (
                      <button
                        aria-label={"Select " + p.name}
                        onClick={() => {
                          const environment = env;
                          choose();
                          setEnv(environment);
                          setName(p.name);
                          setDefinition("");
                          setImportCandidate(true);
                          setDirty(true);
                          setImporting(false);
                        }}
                      >
                        Select
                      </button>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </Modal>
      )}
    </>
  );
}
