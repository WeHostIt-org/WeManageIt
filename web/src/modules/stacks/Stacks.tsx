import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { Button } from "../../components/Button";
import { JobDialog, type Job } from "../jobs/Executions";
import LogViewer from "../containers/LogViewer";
import MoveDialog from "../moves/MoveDialog";
import AdoptDirectories from "./AdoptDirectories";
import TakeOver from "./TakeOver";
import RelocateDialog, {
  KeptDirectories,
  RelocateRow,
  RelocateStacks,
  RemoveOldDirectory,
} from "./Relocate";
import PullImages from "./PullImages";
import { CheckDialog } from "../deploypolicies/CheckPolicy";
import { BulkBar, BulkDialog } from "./BulkStacks";
import RepositoryMove from "../git/RepositoryMove";
import { DriftNotice } from "./GitDrift";
import StackServices, { type Service } from "./StackServices";
import { StackButtons, StackConfirm, allRunning } from "./StackControls";
import { held, type Held } from "./changes";
import { setLeaveGuard } from "../../lib/leave-guard";
import { drifted, withUpdates, type BulkAction } from "./bulk";
import { filtersOf, onStacksPage, stackOf, stacksHash } from "./address";
import { pinnedEntry, stackItem, useQuickAccess } from "../../lib/quickaccess";
import { routeEvent } from "../../lib/workroute";
import { ItemStar } from "../../components/QuickAccessStar";
import {
  Fragment,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
} from "react";
import {
  ArrowLeft,
  Plus,
  Layers3,
  Server as ServerIcon,
  ArrowUpRight,
  GitCompareArrows,
  CircleArrowUp,
  ShieldCheck,
} from "lucide-react";
import FilterBar, {
  CheckGroup,
  SelectFilter,
} from "../../components/FilterBar";
import {
  DEPLOY_LABELS,
  SORTS,
  SORT_LABELS,
  SOURCE_LABELS,
  STATES,
  STATE_LABELS,
  WITHIN,
  breakable,
  chips,
  cleared,
  grouped,
  matches,
  options,
  serviceMatches,
  sorted,
  source,
  type Filters,
  type Row,
  type StackStatus,
} from "./filters";
import {
  api,
  message,
  type Environment,
  type Stack,
  type StackConfiguration,
  type TerminalRequest,
  type Resource,
} from "../../lib/api";
import { blockedReason, hostConnection } from "../../lib/connection";
import type { EnvironmentHealth } from "../../lib/healthpoll";
import { useFormErrors } from "../../lib/formErrors";
import { useLive } from "../../lib/live";
import {
  isEngine,
  listState,
  useKnownList,
  type Read,
} from "../../lib/liststate";
import { knownCount, ListState, ReadStatus } from "../../components/ListState";
import { deployText, stateText } from "./landing";
import { commandFor } from "./commands";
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
  AddEnvironment,
  SectionTitle,
  Empty,
  Field,
  ErrorBox,
  Modal,
  Badge,
  BreakableName,
} from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { usePane } from "../../lib/panes";
import { workPane } from "../../lib/workpane";
import SetupChecklist from "../../components/SetupChecklist";
import { gitStackSteps } from "../../lib/setupsteps";
import Splitter from "../../components/Splitter";
const example =
  'services:\n  web:\n    image: nginx:alpine\n    ports:\n      - "127.0.0.1:8081:80"\n    restart: unless-stopped\n';
type Project = {
  name: string;
  services: number;
  containers: number;
  tool?: string;
};
type ImageUpdates = {
  images: { state: string; targets?: { kind: string; id: string }[] }[];
  policies: { kind: string; target: string }[];
};
// Name shows a long name breaking only after "-", "_" and ".".
// projectName is Compose's rule for a project name, as Core checks it.
const projectName = /^[a-z0-9][a-z0-9_-]{0,62}$/;
function Name({ children }: { children: string }) {
  return (
    <>
      {breakable(children).map((part, i) => (
        <Fragment key={i}>
          {part}
          <wbr />
        </Fragment>
      ))}
    </>
  );
}
export default function Stacks({
  environments,
  onTerminal,
  only,
  blocked: pageBlocked = "",
  checks,
  onOpen,
  onConnect,
}: {
  environments: Environment[];
  // onConnect opens Add Environment (the page is for administrators).
  onConnect?: () => void;
  onTerminal: (request: TerminalRequest) => void;
  // only edits one stack, on its own page: no list or page title.
  only?: string;
  // blocked says why the Stack's Server cannot be used now.
  blocked?: string;
  // checks are the Servers' last connection checks, for the list.
  checks?: Record<string, EnvironmentHealth>;
  // onOpen opens a saved stack's own page.
  onOpen?: (id: string) => void;
}) {
  // None here may only mean the app has not read them yet.
  const known = useKnownList(environments, "/environments", isEngine);
  const [stacks, setStacks] = useState<Stack[]>([]),
    // stacksRead is when a successful answer last came: a failed read is
    // not an empty list.
    [stacksRead, setStacksRead] = useState(0),
    [stacksError, setStacksError] = useState<unknown>(null),
    // The list's filters and the open Stack live in the address (address.ts).
    [filters, setFilters] = useState<Filters>(() => filtersOf(location.hash)),
    // gone says the address named a Stack that is no longer saved.
    [gone, setGone] = useState(false),
    [statuses, setStatuses] = useState<Record<string, StackStatus>>({}),
    [updates, setUpdates] = useState<ImageUpdates>({
      images: [],
      policies: [],
    }),
    [describing, setDescribing] = useState<Resource | null>(null),
    [selected, setSelected] = useState(""),
    // creating is a new Stack in the editor. The page opens on the list:
    // the editor shows for that, or for a chosen Stack.
    [creating, setCreating] = useState(false),
    [name, setName] = useState(""),
    [env, setEnv] = useState(environments[0]?.id || ""),
    [definition, setDefinition] = useState(example),
    [busy, setBusy] = useState(false),
    [jobId, setJobId] = useState(""),
    [output, setOutput] = useState(""),
    [confirm, setConfirm] = useState("");
  // Errors from Core and the project name check show under their field.
  const [listSize, setListSize] = usePane("stacks/list", 18);
  const errs = useFormErrors({
      name: ["project name", "name"],
      // Named only so an error about both stays above the form.
      definition: ["definition", "compose file"],
    }),
    error = errs.error,
    setError = errs.setForm;
  const [configuration, setConfiguration] =
      useState<StackConfiguration>(emptyConfiguration),
    [version, setVersion] = useState(0),
    [editorKey, setEditorKey] = useState(0);
  // baseline is what was opened or last saved. The editor has changes when
  // it holds something else, so undoing a change leaves nothing to save.
  const [baseline, setBaseline] = useState<Held>(() => ({
    name: "",
    env: "",
    definition: example,
    configuration: emptyConfiguration(),
  }));
  const [adopting, setAdopting] = useState(false),
    [takingOver, setTakingOver] = useState("");
  const [shared, setShared] = useState(false),
    [importing, setImporting] = useState(false),
    [importCandidate, setImportCandidate] = useState(false),
    [projects, setProjects] = useState<Project[] | null>(null),
    // projectsOn is the Server whose projects Not Managed Yet lists.
    [projectsOn, setProjectsOn] = useState(""),
    [projectError, setProjectError] = useState(""),
    [projectFilter, setProjectFilter] = useState("");
  const changed = useMemo(
    () =>
      held({ name, env, definition, configuration }) !==
      // The first Server is chosen for a new Stack, not by the person.
      held({ ...baseline, env: baseline.env || env }),
    [name, env, definition, configuration, baseline],
  );
  // An import has nothing saved yet, even before it is edited.
  const dirty = changed || importCandidate;
  // The same between renders, for the questions asked on leaving.
  const dirtyNow = useRef(dirty);
  dirtyNow.current = dirty;
  const [logService, setLogService] = useState<string | null>(null);
  const [repositories, setRepositories] = useState<Repository[]>([]);
  useEffect(() => {
    // Git Stacks choose a saved repository; without access the list is empty.
    void api<Repository[]>("/git/repositories")
      .then(setRepositories)
      .catch(() => setRepositories([]));
  }, []);
  const [moving, setMoving] = useState(false);
  // relocating is the Stack Relocate Stack is open for, relocatingAll opens
  // it for a Server's; removing is the old directory to remove.
  const [relocating, setRelocating] = useState<Stack | null>(null),
    [relocatingAll, setRelocatingAll] = useState(false),
    [removing, setRemoving] = useState("");
  // picked are the Stacks ticked for a bulk action; bulk the action open.
  const [picked, setPicked] = useState<string[]>([]),
    [bulk, setBulk] = useState<BulkAction | null>(null),
    // rehoming opens Change Repository for the ticked Git Stacks.
    [rehoming, setRehoming] = useState(false);
  // pulling holds the services Pull Images opens with (all when empty).
  const [pulling, setPulling] = useState<string[] | null>(null);
  // Check Policy, over what the editor holds, saved or not.
  const [checking, setChecking] = useState(false);
  const [services, setServices] = useState<Service[]>([]),
    [health, setHealth] = useState("unknown"),
    [serviceError, setServiceError] = useState(""),
    [serviceTarget, setServiceTarget] = useState("");
  function changeConfiguration(value: StackConfiguration) {
    setConfiguration(value);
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
  // The environments may arrive after the page.
  useEffect(() => {
    if (!env && environments[0]) setEnv(environments[0].id);
  }, [env, environments]);
  const asked = useRef("");
  async function discover(on: string) {
    asked.current = on;
    setProjectsOn(on);
    setProjectError("");
    setProjectFilter("");
    setProjects(null);
    setImporting(true);
    try {
      const list = await api<Project[]>(`/environments/${on}/compose-projects`);
      // A late answer for another Server is not this one's.
      if (asked.current === on) setProjects(list);
    } catch (e) {
      if (asked.current === on) setProjectError(message(e));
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
  // readOk says whether the last read of the list succeeded: after a failed
  // one the Stack asked for is not gone.
  const readOk = useRef(false);
  async function load() {
    readOk.current = false;
    try {
      const list = await api<Stack[]>("/stacks");
      readOk.current = true;
      setStacks(list);
      setStacksRead(Date.now());
      setStacksError(null);
      // The list shows at once; status and image updates fill in after.
      if (!only) {
        void api<StackStatus[]>("/stacks/status")
          .then((all) =>
            setStatuses(Object.fromEntries(all.map((s) => [s.id, s]))),
          )
          .catch(() => setStatuses({}));
        void api<ImageUpdates>("/image-updates")
          .then(setUpdates)
          .catch(() => setUpdates({ images: [], policies: [] }));
      }
      return list;
    } catch (e) {
      setStacksError(e);
      return [];
    }
  }
  // wanted is the Stack to open once the list is read: this page's own
  // (only), or the one the address names.
  const wanted = useRef(only ?? stackOf(location.hash));
  const open = () =>
    load().then((list) => {
      const id = wanted.current;
      if (!id || !readOk.current) return;
      const s = list.find((s) => s.id === id);
      if (s) return choose(s);
      wanted.current = "";
      if (only) return;
      setGone(true);
      choose();
      setCreating(false);
      if (onStacksPage(location.hash))
        history.replaceState(
          null,
          "",
          stacksHash("", filtersOf(location.hash)),
        );
    });
  useEffect(() => {
    if (only) wanted.current = only;
    void open();
  }, [only]);
  const snap = {
    data: stacksRead ? stacks : undefined,
    error: stacksError,
    waiting: false,
    loading: false,
    fetchedAt: stacksRead,
    state: null,
  };
  const read: Read<Stack[]> = {
    ...snap,
    ...listState(snap),
    // Retry also opens the Stack asked for, when it is not open yet.
    retry: async () => {
      setStacksError(null);
      await open();
    },
  };
  // The list and its states follow saves, deploys and other Stack jobs, by
  // anyone; the editor keeps its own input. Reading every state asks each
  // Server, so it polls only once a minute while the stream is down.
  useLive(["api:/stacks", "job@compose:*"], load, { poll: 60_000 });
  // The open Stack's services follow what runs on it, such as a restart.
  useLive(["job@compose:*"], () => loadServices(), {
    enabled: !!selected,
    poll: 0,
  });
  // Config drift of Git Stacks (Compliance), counted per Stack; checks
  // publish what they find, so the counts follow them.
  const [drift, setDrift] = useState<Record<string, number>>({});
  const loadDrift = () =>
    void api<{ asset: string; detector: string; key: string }[]>(
      "/compliance/drift?state=open",
    )
      .then((list) => {
        const counts: Record<string, number> = {};
        for (const d of list) {
          if (!d.asset.startsWith("stack:") || d.key === "behind") continue;
          if (d.detector !== "git-stack" && d.detector !== "stack") continue;
          const id = d.asset.slice(6);
          counts[id] = (counts[id] ?? 0) + 1;
        }
        setDrift(counts);
      })
      .catch(() => setDrift({}));
  useEffect(() => {
    if (!only) loadDrift();
  }, [only]);
  useLive(["api:/compliance/drift"], loadDrift, { enabled: !only });
  // The address follows the filters and the open Stack, and Back, Forward or
  // a link sets them. Opening or closing a Stack is a step in the history;
  // changing a filter is not, nor is forgetting the open Stack (replace).
  const replace = useRef(false),
    asking = useRef(false);
  async function follow() {
    const id = stackOf(location.hash);
    if (asking.current || id === (wanted.current || selected)) return;
    if (dirtyNow.current) {
      asking.current = true;
      const leave = await confirmDiscard();
      asking.current = false;
      if (!leave) {
        history.pushState(null, "", stacksHash(selected, filters));
        return;
      }
    }
    // The address may have moved on while the question was open.
    const to = stackOf(location.hash),
      s = stacks.find((s) => s.id === to);
    if (s) {
      focusOn.current = "editor";
      choose(s);
    } else if (to) {
      wanted.current = to;
      void open();
    } else {
      focusOn.current = { stack: selected };
      choose();
      setCreating(false);
    }
  }
  const latest = useRef(follow);
  latest.current = follow;
  useEffect(() => {
    if (only) return;
    const read = () => {
      if (!onStacksPage(location.hash)) return;
      void latest.current();
      setFilters(filtersOf(location.hash));
    };
    // The app opens this page from its own menus without a popstate.
    const opened = () => {
      if (onStacksPage(location.hash)) void latest.current();
    };
    window.addEventListener("popstate", read);
    window.addEventListener("hashchange", read);
    window.addEventListener(routeEvent, opened);
    return () => {
      window.removeEventListener("popstate", read);
      window.removeEventListener("hashchange", read);
      window.removeEventListener(routeEvent, opened);
    };
  }, [only]);
  useEffect(() => {
    if (only || asking.current || !onStacksPage(location.hash)) return;
    const stack = wanted.current || selected,
      hash = stacksHash(stack, filters),
      step = stack !== stackOf(location.hash) && !replace.current;
    replace.current = false;
    if (location.hash === hash) return;
    if (step) history.pushState(null, "", hash);
    else history.replaceState(null, "", hash);
  }, [filters, selected, only]);
  const { details, reload } = useResourceDetails(
    "stack",
    stacks.map((s) => s.id).join(),
  );
  const quick = useQuickAccess();
  const rows: Row[] = useMemo(
    () =>
      stacks.map((s) => ({
        stack: s,
        server: environments.find((e) => e.id === s.environmentId)?.name ?? "",
        repository:
          source(s) === "git"
            ? (repositories.find(
                (r) => r.id === s.configuration.git?.repositoryId,
              )?.name ?? "")
            : "",
        status: statuses[s.id],
        tags: details[s.id]?.tags ?? [],
        autoUpdate: updates.policies.some(
          (p) => p.kind === "stack" && p.target === s.id,
        ),
        updates: updates.images.some(
          (i) =>
            i.state === "available" &&
            !!i.targets?.some((t) => t.kind === "stack" && t.id === s.id),
        ),
        drift: drift[s.id] ?? 0,
        starred: !!pinnedEntry(quick, stackItem(s.id).href),
      })),
    [
      quick,
      stacks,
      environments,
      repositories,
      statuses,
      details,
      updates,
      drift,
    ],
  );
  const listed = sorted(
    rows.filter((r) => matches(r, filters)),
    filters.sort,
  );
  const groups = filters.group
    ? grouped(listed)
    : [{ server: "", rows: listed }];
  // The selection keeps Stacks a filter hides; acting asks about all of them.
  const pickedRows = rows.filter((r) => picked.includes(r.stack.id));
  const allShown =
    listed.length > 0 && listed.every((r) => picked.includes(r.stack.id));
  const toggle = (id: string, on: boolean) =>
    setPicked((p) => (on ? [...p, id] : p.filter((x) => x !== id)));
  const select = (ids: string[]) =>
    setPicked((p) => [...new Set([...p, ...ids])]);
  const set = (over: Partial<Filters>) =>
    setFilters((f) => ({ ...f, ...over }));
  const gitRows = rows.filter((r) => source(r.stack) === "git");
  const counted = (
    values: readonly string[],
    labels: Record<string, string>,
    of: (r: Row) => string,
  ) =>
    values
      .map((v) => ({
        value: v,
        label: labels[v],
        count: rows.filter((r) => of(r) === v).length,
      }))
      .filter((o) => o.count > 0);
  const shownProjects = (projects ?? []).filter((p) =>
    p.name.toLowerCase().includes(projectFilter.trim().toLowerCase()),
  );
  // After opening or closing the editor, focus goes to its heading or back
  // to what opened it.
  const layout = useRef<HTMLDivElement>(null),
    newStack = useRef<HTMLButtonElement>(null),
    focusOn = useRef<{ stack?: string } | "editor" | null>(null);
  useEffect(() => {
    const to = focusOn.current;
    if (!to) return;
    focusOn.current = null;
    if (to === "editor")
      layout.current?.querySelector<HTMLElement>(".stack-editor h2")?.focus();
    else
      (
        layout.current?.querySelector<HTMLElement>(
          `[data-stack="${to.stack}"]`,
        ) ?? newStack.current
      )?.focus();
  }, [selected, creating]);
  const confirmDiscard = () =>
    confirmAction({
      title: `Discard Changes to “${name || "New Compose Stack"}”?`,
      body: "What was changed since the last save is lost.",
      confirmLabel: "Discard Changes",
      danger: true,
    });
  // Leaving the page with unsaved changes asks first, in the app and in the
  // browser; moves within the page are asked about by follow.
  const discard = useRef(async () => true);
  discard.current = async () => {
    if (!(await confirmDiscard())) return false;
    dirtyNow.current = false;
    if (creating) {
      choose();
      setCreating(false);
    } else choose(stacks.find((s) => s.id === selected));
    return true;
  };
  useEffect(() => {
    // Only while there are changes: the list under a Stack's own page is a
    // second editor, whose guard would take this one's place.
    if (!dirty) return;
    const remove = setLeaveGuard({
      dirty: () => (dirtyNow.current ? ["This Stack"] : []),
      ask: async (_names, proceed, stay) => {
        // Back can arrive as two events; it is one question.
        if (asking.current) return;
        asking.current = true;
        const go = await discard.current();
        asking.current = false;
        if (go) proceed();
        else stay();
      },
    });
    const unload = (e: BeforeUnloadEvent) => {
      if (dirtyNow.current) e.preventDefault();
    };
    window.addEventListener("beforeunload", unload);
    return () => {
      remove();
      window.removeEventListener("beforeunload", unload);
    };
  }, [dirty]);
  // pick opens a Stack of the list, or a new one, beside it.
  async function pick(s?: Stack) {
    if (s ? s.id === selected : creating) return;
    if (dirty && !(await confirmDiscard())) return;
    focusOn.current = "editor";
    choose(s);
  }
  // close goes back to the list, asking first when there are changes.
  async function close() {
    if (dirty && !(await confirmDiscard())) return;
    focusOn.current = { stack: selected };
    choose();
    setCreating(false);
  }
  // choose opens a saved Stack in the editor, or a new one.
  function choose(s?: Stack) {
    wanted.current = "";
    if (s) setGone(false);
    setCreating(!s);
    setSelected(s?.id || "");
    setName(s?.name || "");
    setEnv(s?.environmentId || environments[0]?.id || "");
    setDefinition(s?.definition || example);
    setOutput("");
    setError("");
    setConfiguration(normalizeConfiguration(s?.configuration));
    setBaseline({
      name: s?.name || "",
      env: s?.environmentId || "",
      definition: s?.definition || example,
      configuration: normalizeConfiguration(s?.configuration),
    });
    setVersion(s?.version || 0);
    setEditorKey((k) => k + 1);
    setImportCandidate(false);
    setServiceTarget("");
  }
  async function save() {
    if (!selected && !projectName.test(name)) {
      errs.setField(
        "name",
        name.trim()
          ? "Use lowercase letters, digits, dashes and underscores, starting with a letter or digit"
          : "Enter a project name",
      );
      return;
    }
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
      setCreating(false);
      setVersion(result.version);
      setConfiguration(cleaned);
      setImportCandidate(false);
      setEditorKey((k) => k + 1);
      setBaseline({ name, env, definition, configuration: cleaned });
      await load();
      setOutput(
        configuration.source === "git"
          ? "Git Stack saved. Validate fetches the repository and checks its Compose files."
          : "Definition saved. Validate it before deploying.",
      );
    } catch (e) {
      errs.fail(e);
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
        focusOn.current = {};
        replace.current = true;
        choose();
        setCreating(false);
        await load();
      } else {
        const result = await api<Job>(
          "/stacks/" + selected + "/" + action,
          "POST",
          {
            version,
            services: serviceTarget ? [serviceTarget] : [],
          },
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
  const current = stacks.find((x) => x.id === selected);
  // Pull Images lists the services the definition declares and those
  // running (a Git Stack's definition is in its repository).
  const serviceNames = [
    ...new Set([
      ...(current?.services ?? []).map((s) => s.name),
      ...services.map((s) => s.name),
    ]),
  ].sort();
  const updatesAvailable = !!rows.find((r) => r.stack.id === selected)?.updates;
  const editing = !!selected || creating;
  // blockedOn says why a Server cannot be used now, blocked the same for the
  // open Stack's. A new Stack can always be saved.
  const blockedOn = (id: string) =>
    blockedReason(
      hostConnection(
        environments.find((e) => e.id === id)?.name ?? "This Server",
        checks?.[id],
      ),
    );
  const blocked =
    pageBlocked || (current ? blockedOn(current.environmentId) : "");
  // The Server the open Stack runs on, or a new one is for.
  const serverName =
    environments.find((e) => e.id === env)?.name ?? "Unknown environment";
  return (
    <>
      {checking && (
        <CheckDialog
          name={name}
          files={[definition]}
          envFile={configuration.envFile}
          environmentId={env}
          onClose={() => setChecking(false)}
        />
      )}
      {pulling && current && (
        <PullImages
          stack={current.id}
          name={current.name}
          server={
            environments.find((e) => e.id === current.environmentId)?.name ?? ""
          }
          version={version}
          services={serviceNames}
          initial={pulling}
          scripts={{
            update: commandFor(current.configuration, "update")?.command,
            pull: commandFor(current.configuration, "pull")?.command,
          }}
          onClose={() => setPulling(null)}
          onQueued={(id) => {
            setPulling(null);
            setJobId(id);
          }}
        />
      )}
      {jobId && (
        <JobDialog
          id={jobId}
          onClose={() => {
            setJobId("");
            void load().then((list) => {
              // A move changes where the Stack runs, so the editor follows.
              const now = list.find((s) => s.id === selected);
              if (now && !dirty && now.version !== version) choose(now);
            });
          }}
        />
      )}
      {relocating && (
        <RelocateDialog
          stack={relocating}
          onClose={() => setRelocating(null)}
          onQueued={(id) => {
            setRelocating(null);
            setJobId(id);
          }}
        />
      )}
      {removing && current && (
        <RemoveOldDirectory
          stack={current}
          path={removing}
          onClose={() => setRemoving("")}
          onQueued={(id) => {
            setRemoving("");
            setJobId(id);
          }}
        />
      )}
      {relocatingAll && (
        <RelocateStacks
          stacks={stacks}
          environments={environments}
          initial={env}
          blockedOn={blockedOn}
          onClose={() => setRelocatingAll(false)}
          onDone={() =>
            void load().then((list) => {
              const now = list.find((s) => s.id === selected);
              if (now && !dirty && now.version !== version) choose(now);
            })
          }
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
          helpDoc="stacks"
          eyebrow="APPLICATIONS"
          title="Compose Stacks"
          description="A definition, a few services, and a home on your infrastructure."
          action={
            <div className="stack-top-actions">
              <button onClick={() => setShared(true)}>Shared Values</button>
              <button onClick={() => setAdopting(true)}>
                Adopt Running Directories
              </button>
              {stacks.some((s) => s.relocatable) && (
                <button
                  disabled={dirty || busy}
                  onClick={() => setRelocatingAll(true)}
                >
                  Relocate Stacks
                </button>
              )}
              <Button
                busyLabel="Importing…"
                disabled={dirty || busy || !env}
                onClick={() => discover(env)}
              >
                Not Managed Yet
              </Button>
              <button
                className="primary"
                ref={newStack}
                disabled={busy || known.phase !== "loaded"}
                onClick={() => void pick()}
              >
                <Plus size={18} />
                New Compose Stack
              </button>
            </div>
          }
        />
      )}
      {known.phase !== "loaded" ? (
        <ListState
          read={known}
          loading="Loading environments…"
          empty={
            <Empty
              title="An Environment Comes First"
              action={
                // The header has New Compose Stack as its primary.
                onConnect && <AddEnvironment onClick={onConnect} />
              }
            >
              Connect a Docker engine before creating a Stack.
            </Empty>
          }
        />
      ) : (
        <div
          ref={layout}
          className={
            "stack-layout" +
            (only ? " single" : editing ? " pane-split" : " browse")
          }
          style={{ "--side": listSize + "%" } as CSSProperties}
        >
          {!only && (
            <section className="stack-list" aria-label="Saved Stacks">
              <h2 className="eyebrow">
                Saved Stacks{" "}
                <span className="stack-count">
                  {knownCount(read, stacks.length)}
                </span>
              </h2>
              <HelpTip doc="stacks" className="muted small">
                Drifted From Git means a Stack runs with other settings than its
                repository has. Image Update Available means a registry has a
                newer image for a tag it uses. Each is an icon after the name,
                and a Stack can have both.
              </HelpTip>
              {!editing && read.phase === "loaded" && (
                <SetupChecklist
                  id="stacks.git"
                  title="Deploy a Stack From Git"
                  hideWhenDone
                  steps={gitStackSteps(
                    {
                      environments: environments.filter(isEngine).length,
                      repositories: repositories.length,
                      stacks: stacks.filter(
                        (s) => s.configuration.git?.repositoryId,
                      ).length,
                    },
                    () => newStack.current?.click(),
                  )}
                />
              )}
              {gone && (
                <p className="notice" role="status">
                  The Stack this link opens is no longer saved.
                </p>
              )}
              <ListState
                read={read}
                loading={
                  <LoadingPlaceholder
                    label="Loading Stacks…"
                    rows={3}
                    columns={editing ? 1 : 4}
                  />
                }
                empty={
                  // The header has the actions.
                  <Empty title="No Stacks Yet">
                    New Compose Stack starts one. Not Managed Yet takes over a
                    project that already runs.
                  </Empty>
                }
              />
              {stacks.length > 0 && (
                <FilterBar
                  search={filters.text}
                  onSearch={(text) => set({ text })}
                  searchLabel="Search Stacks and services"
                  placeholder="Stack, service, image or path…"
                  chips={chips(filters).map((c) => ({
                    key: c.key,
                    label: c.label,
                    remove: () => setFilters(c.without),
                  }))}
                  sort={{
                    value: filters.sort,
                    options: SORTS.map((s) => ({
                      value: s,
                      label: SORT_LABELS[s],
                    })),
                    onChange: (sort) => set({ sort }),
                  }}
                  shown={listed.length}
                  total={stacks.length}
                  noun={stacks.length === 1 ? "Stack" : "Stacks"}
                  onClear={() => setFilters(cleared(filters))}
                >
                  <CheckGroup
                    legend="Server"
                    options={options(rows, (r) => [r.server]).map((o) => ({
                      ...o,
                      label: o.value,
                    }))}
                    value={filters.servers}
                    onChange={(servers) => set({ servers })}
                  />
                  <CheckGroup
                    legend="Status"
                    options={counted(
                      STATES,
                      STATE_LABELS,
                      (r) => r.status?.state ?? "unknown",
                    )}
                    value={filters.states}
                    onChange={(states) => set({ states })}
                  />
                  <CheckGroup
                    legend="Source"
                    options={counted(
                      Object.keys(SOURCE_LABELS),
                      SOURCE_LABELS,
                      (r) => source(r.stack),
                    )}
                    value={filters.sources}
                    onChange={(sources) => set({ sources })}
                  />
                  {gitRows.length > 0 && (
                    <>
                      <SelectFilter
                        label="Git Repository"
                        options={options(gitRows, (r) => [r.repository]).map(
                          (o) => ({ value: o.value, label: o.value }),
                        )}
                        value={filters.repository}
                        onChange={(repository) => set({ repository })}
                      />
                      <SelectFilter
                        label="Git Branch"
                        options={options(gitRows, (r) => [
                          r.stack.configuration.git?.branch ?? "",
                        ]).map((o) => ({ value: o.value, label: o.value }))}
                        value={filters.branch}
                        onChange={(branch) => set({ branch })}
                      />
                    </>
                  )}
                  <SelectFilter
                    label="Auto Update"
                    options={[
                      { value: "on", label: "On" },
                      { value: "off", label: "Off" },
                    ]}
                    value={filters.auto}
                    onChange={(auto) => set({ auto })}
                  />
                  <fieldset className="filter-field">
                    <legend>Show Only</legend>
                    <label className="filter-check">
                      <input
                        type="checkbox"
                        checked={filters.starred}
                        onChange={(e) => set({ starred: e.target.checked })}
                      />
                      <span>Starred</span>
                    </label>
                    {gitRows.length > 0 && (
                      <label className="filter-check">
                        <input
                          type="checkbox"
                          checked={filters.behind}
                          onChange={(e) => set({ behind: e.target.checked })}
                        />
                        <span>Git Behind</span>
                      </label>
                    )}
                    {gitRows.length > 0 && (
                      <label className="filter-check">
                        <input
                          type="checkbox"
                          checked={filters.drifted}
                          onChange={(e) => set({ drifted: e.target.checked })}
                        />
                        <span>Drifted From Git</span>
                      </label>
                    )}
                    <label className="filter-check">
                      <input
                        type="checkbox"
                        checked={filters.updates}
                        onChange={(e) => set({ updates: e.target.checked })}
                      />
                      <span>Image Updates Available</span>
                    </label>
                    <label className="filter-check">
                      <input
                        type="checkbox"
                        checked={filters.webhook}
                        onChange={(e) => set({ webhook: e.target.checked })}
                      />
                      <span>Webhook On</span>
                    </label>
                  </fieldset>
                  <CheckGroup
                    legend="Tag"
                    options={options(rows, (r) => r.tags).map((o) => ({
                      ...o,
                      label: o.value,
                    }))}
                    value={filters.tags}
                    onChange={(tags) => set({ tags })}
                  />
                  <SelectFilter
                    label="Last Deploy"
                    options={Object.entries(DEPLOY_LABELS).map(
                      ([value, label]) => ({ value, label }),
                    )}
                    value={filters.deploy}
                    onChange={(deploy) => set({ deploy })}
                  />
                  <SelectFilter
                    label="Deployed Within"
                    any="Any Time"
                    options={WITHIN.map((d) => ({
                      value: String(d),
                      label: d === 1 ? "1 Day" : `${d} Days`,
                    }))}
                    value={filters.within ? String(filters.within) : ""}
                    onChange={(v) => set({ within: Number(v) || 0 })}
                  />
                  <label className="filter-check filter-group-toggle">
                    <input
                      type="checkbox"
                      checked={filters.group}
                      onChange={(e) => set({ group: e.target.checked })}
                    />
                    <span>Group by Server</span>
                  </label>
                </FilterBar>
              )}
              {listed.length > 0 && (
                <div className="stack-select">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={allShown}
                      onChange={(e) => {
                        const ids = listed.map((r) => r.stack.id);
                        if (e.target.checked) select(ids);
                        else
                          setPicked((p) => p.filter((x) => !ids.includes(x)));
                      }}
                    />
                    Select All Shown ({listed.length})
                  </label>
                  {withUpdates(listed).length > 0 && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => select(withUpdates(listed))}
                    >
                      Select Stacks with Updates ({withUpdates(listed).length})
                    </button>
                  )}
                  {drifted(listed).length > 0 && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => select(drifted(listed))}
                    >
                      Select Drifted Stacks ({drifted(listed).length})
                    </button>
                  )}
                </div>
              )}
              {pickedRows.length > 0 && (
                <BulkBar
                  rows={pickedRows}
                  onAction={setBulk}
                  onChangeRepository={
                    pickedRows.some((r) => source(r.stack) === "git")
                      ? () => setRehoming(true)
                      : undefined
                  }
                  onClear={() => setPicked([])}
                />
              )}
              {groups.map((g) => (
                <Fragment key={g.server}>
                  {filters.group && (
                    <h3 className="stack-group">
                      <Name>{g.server || "Server hidden"}</Name>
                      <span>{g.rows.length}</span>
                    </h3>
                  )}
                  {g.rows.map((r) => {
                    const s = r.stack;
                    const state = r.status?.state ?? "unknown";
                    return (
                      <Fragment key={s.id}>
                        <div className="stack-row">
                          <input
                            type="checkbox"
                            className="stack-pick"
                            aria-label={`Select ${s.name}`}
                            checked={picked.includes(s.id)}
                            onChange={(e) => toggle(s.id, e.target.checked)}
                          />
                          <button
                            disabled={busy}
                            data-stack={s.id}
                            aria-current={
                              selected === s.id ? "true" : undefined
                            }
                            className={
                              selected === s.id
                                ? "stack-item active"
                                : "stack-item"
                            }
                            title={
                              r.server ? `${s.name} on ${r.server}` : s.name
                            }
                            onClick={() => void pick(s)}
                          >
                            <Layers3 size={19} aria-hidden="true" />
                            <span className="stack-item-text">
                              <span className="stack-item-name">
                                <strong>
                                  <Name>{s.name}</Name>
                                </strong>
                                {!!r.drift && (
                                  <span
                                    className="stack-flag drift"
                                    title="Drifted From Git"
                                  >
                                    <GitCompareArrows
                                      size={15}
                                      aria-hidden="true"
                                    />
                                    <span className="sr-only">
                                      Drifted From Git
                                    </span>
                                  </span>
                                )}
                                {r.updates && (
                                  <span
                                    className="stack-flag update"
                                    title="Image Update Available"
                                  >
                                    <CircleArrowUp
                                      size={15}
                                      aria-hidden="true"
                                    />
                                    <span className="sr-only">
                                      Image Update Available
                                    </span>
                                  </span>
                                )}
                              </span>
                              {!filters.group && (
                                <small>
                                  <Name>
                                    {r.server || "Unknown environment"}
                                  </Name>
                                </small>
                              )}
                              {serviceMatches(r, filters.text).map((v) => (
                                <small className="service-match" key={v.name}>
                                  <Name>{v.name}</Name> ·{" "}
                                  <Name>
                                    {v.image ||
                                      (v.build ? "built" : "no image")}
                                  </Name>
                                </small>
                              ))}
                            </span>
                            {!editing && (
                              <>
                                <span className="stack-fact">
                                  {SOURCE_LABELS[source(s)]}
                                  {r.repository && (
                                    <>
                                      {": "}
                                      <Name>{r.repository}</Name>
                                    </>
                                  )}
                                </span>
                                <span className="stack-fact">
                                  {deployText(r.status)}
                                </span>
                              </>
                            )}
                            {r.status && (
                              <span className={"stack-state " + state}>
                                <i aria-hidden="true" />
                                <span className={editing ? "sr-only" : ""}>
                                  {editing
                                    ? STATE_LABELS[state]
                                    : stateText(r.status)}
                                </span>
                              </span>
                            )}
                          </button>
                          <ItemStar item={stackItem(s.id)} name={s.name} />
                        </div>
                        {!editing && (
                          <RelocateRow
                            stack={s}
                            blocked={blockedOn(s.environmentId)}
                            disabled={busy}
                            onRelocate={setRelocating}
                          />
                        )}
                      </Fragment>
                    );
                  })}
                </Fragment>
              ))}
              {stacks.length > 0 && listed.length === 0 && (
                <p className="muted">No Stack matches these filters.</p>
              )}
            </section>
          )}
          {only &&
            !editing &&
            (read.phase === "empty" ||
            (read.phase === "loaded" && !stacks.some((s) => s.id === only)) ? (
              <Empty title="Stack Not Found">
                This Stack is no longer saved.
              </Empty>
            ) : (
              <>
                <ReadStatus read={read} />
                {read.phase !== "error" && (
                  <LoadingPlaceholder label="Loading Stack…" kind="card" />
                )}
              </>
            ))}
          {!only && editing && (
            <Splitter
              label="Resize the Stack list"
              orientation="vertical"
              value={listSize}
              min={10}
              max={35}
              floor={240}
              grow={1}
              onChange={setListSize}
            />
          )}
          {editing && (
            <section
              className="editor-panel stack-editor"
              aria-label={selected ? "Stack " + name : "New Compose Stack"}
              ref={errs.formRef}
            >
              <div className="stack-editor-bar">
                {!only && (
                  <header className="stack-editor-head">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => close()}
                    >
                      <ArrowLeft size={16} aria-hidden="true" />
                      All Stacks
                    </button>
                    <div className="stack-editor-target">
                      <div className="title-with-star">
                        <h2 tabIndex={-1}>
                          {selected || importCandidate ? (
                            <Name>{name}</Name>
                          ) : (
                            "New Compose Stack"
                          )}
                        </h2>
                        {selected && (
                          <ItemStar item={stackItem(selected)} name={name} />
                        )}
                      </div>
                      <p>
                        <ServerIcon size={15} aria-hidden="true" />
                        <span className="sr-only">Server: </span>
                        <Name>{serverName}</Name>
                      </p>
                    </div>
                    <span role="status">
                      <Badge tone={dirty || !selected ? "warn" : "good"}>
                        {dirty
                          ? "Unsaved Changes"
                          : selected
                            ? "Saved"
                            : "Not Saved Yet"}
                      </Badge>
                    </span>
                  </header>
                )}
                <div className="stack-controls">
                  <div
                    className="editor-actions stack-actions"
                    role="group"
                    aria-label="Stack Controls"
                  >
                    <button
                      className="primary"
                      title={
                        selected && !dirty
                          ? "Nothing has changed since the last save"
                          : undefined
                      }
                      disabled={busy || !name || !env || (!!selected && !dirty)}
                      onClick={save}
                    >
                      {busy
                        ? "Working…"
                        : importCandidate
                          ? "Import Stack"
                          : "Save Definition"}
                    </button>
                    {only && dirty && (
                      <Badge tone="warn">Unsaved Changes</Badge>
                    )}
                    {configuration.source === "editor" && (
                      <button
                        type="button"
                        aria-label="Check Policy"
                        title="Check Policy: see what the deploy policies say, without deploying"
                        disabled={busy || !env || !definition.trim()}
                        onClick={() => setChecking(true)}
                      >
                        <ShieldCheck size={16} aria-hidden="true" />
                        <span className="button-label">Check Policy</span>
                      </button>
                    )}
                    {!selected && (
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() => close()}
                      >
                        Cancel
                      </button>
                    )}
                    {selected && (
                      <StackButtons
                        actions={[
                          "validate",
                          "deploy",
                          "pull",
                          "restart",
                          "start",
                          "stop",
                          "down",
                          "move",
                          ...(current?.relocatable
                            ? (["relocate"] as const)
                            : []),
                          "forget",
                        ]}
                        busy={busy}
                        reason={blocked}
                        running={!serviceError && allRunning(services)}
                        dirty={dirty}
                        onAction={(a) => {
                          setServiceTarget("");
                          if (a === "validate") void run(a);
                          else if (a === "pull") setPulling([]);
                          else if (a === "move") setMoving(true);
                          else if (a === "relocate")
                            setRelocating(current ?? null);
                          else setConfirm(a);
                        }}
                      />
                    )}
                  </div>
                  {blocked && (
                    <p className="muted small" role="status">
                      {blocked}
                    </p>
                  )}
                </div>
              </div>
              {only && read.error != null && <ReadStatus read={read} />}
              <ErrorBox error={error} stay />
              {output && (
                <pre className="log-output" role="status">
                  {output}
                </pre>
              )}
              {/* The Stack's own page has the notice above its tabs. */}
              {!only && current?.configuration.source === "git" && !dirty && (
                <DriftNotice key={current.id} stack={current} />
              )}
              {selected && updatesAvailable && !dirty && (
                <p className="notice pull-notice">
                  A newer image is available for this Stack.{" "}
                  <button
                    className="text-button"
                    disabled={busy}
                    onClick={() => setPulling([])}
                  >
                    Pull Images
                  </button>
                </p>
              )}
              {selected && (
                <Details
                  actions={
                    onOpen &&
                    !only && (
                      <button type="button" onClick={() => onOpen(selected)}>
                        <ArrowUpRight size={16} aria-hidden="true" />
                        Open {name}'s Page
                      </button>
                    )
                  }
                  resource={details[selected]}
                  onEdit={
                    details[selected]
                      ? () => setDescribing(details[selected])
                      : undefined
                  }
                />
              )}
              {current && (
                <KeptDirectories
                  stack={current}
                  disabled={busy || !!blocked}
                  onRemove={setRemoving}
                />
              )}
              {importCandidate && (
                <p className="notice">
                  Importing existing project{" "}
                  <strong>
                    <BreakableName name={name} />
                  </strong>
                  . Saving does not change running containers; a later deploy
                  may recreate them.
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
                onRelocate={
                  current?.relocatable && !dirty
                    ? () => setRelocating(current)
                    : undefined
                }
                blocked={blocked}
                server={
                  <Field label="Server">
                    <select
                      value={env}
                      disabled={!!selected || busy || importCandidate}
                      onChange={(e) => {
                        setEnv(e.target.value);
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
                  <Field label="Project name" {...errs.field("name")}>
                    <input
                      required
                      maxLength={63}
                      value={name}
                      disabled={!!selected || busy || importCandidate}
                      placeholder="my-application"
                      onChange={(e) => {
                        setName(e.target.value);
                      }}
                    />
                  </Field>
                }
                editor={
                  <>
                    <Field
                      label="Upload Compose files"
                      keepHint
                      hint="The first file becomes compose.yaml. This replaces the current editor files."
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
                      ref={workPane}
                      spellCheck={false}
                      value={definition}
                      disabled={busy}
                      onChange={(e) => {
                        setDefinition(e.target.value);
                      }}
                    />
                  </>
                }
              />
              <HelpTip doc="stacks" className="muted small">
                Editor files use a temporary directory; host files use the first
                file’s directory for relative paths.
              </HelpTip>
              {selected && (
                <StackServices
                  key={selected}
                  services={services}
                  health={health}
                  error={serviceError}
                  busy={busy}
                  dirty={dirty}
                  blocked={blocked}
                  environment={current?.environmentId ?? ""}
                  onRefresh={() => void loadServices()}
                  onLogs={(service = "") => setLogService(service)}
                  onAction={(action, service) => {
                    setServiceTarget(service);
                    setConfirm(action);
                  }}
                  onPull={(service) => setPulling([service])}
                  onIgnore={(s) =>
                    changeConfiguration({
                      ...configuration,
                      ignoredServices: s.ignored
                        ? configuration.ignoredServices.filter(
                            (n) => n !== s.name,
                          )
                        : [
                            ...configuration.ignoredServices.filter(Boolean),
                            s.name,
                          ],
                    })
                  }
                  onTerminal={(c, service) =>
                    onTerminal({
                      environmentId: current?.environmentId || "",
                      target: "container",
                      container: c.Id,
                      name: service,
                    })
                  }
                />
              )}
            </section>
          )}
        </div>
      )}
      {confirm && current && (
        <StackConfirm
          action={confirm}
          service={serviceTarget}
          stack={current}
          onClose={() => setConfirm("")}
          onRun={() => void run(confirm)}
        />
      )}
      {bulk && (
        <BulkDialog
          action={bulk}
          rows={pickedRows}
          blockedOn={blockedOn}
          onClose={() => setBulk(null)}
          onDone={(failed) => {
            setPicked(failed);
            void load();
          }}
        />
      )}
      {rehoming && (
        <RepositoryMove
          stacks={pickedRows
            .filter((r) => source(r.stack) === "git")
            .map((r) => ({ id: r.stack.id, name: r.stack.name }))}
          onClose={() => setRehoming(false)}
          onMoved={() => void load()}
        />
      )}
      {shared && <SharedValues close={() => setShared(false)} />}
      {adopting && (
        <AdoptDirectories
          onClose={() => setAdopting(false)}
          onDone={() => void load()}
        />
      )}
      {importing && (
        <Modal
          title="Compose Projects Not Managed Yet"
          onClose={() => setImporting(false)}
          medium
        >
          <HelpTip doc="stacks">
            Take Over adopts a project where it runs, with its files and
            directory. Supply Definition imports it with a Compose definition
            you give.
          </HelpTip>
          <Field label="Server">
            <select
              value={projectsOn}
              onChange={(e) => void discover(e.target.value)}
            >
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <ErrorBox error={projectError} />
          {projects && projects.length > 8 && (
            <Field label="Find a Project">
              <input
                type="search"
                placeholder="Project name…"
                value={projectFilter}
                onChange={(e) => setProjectFilter(e.target.value)}
              />
            </Field>
          )}
          {projects === null ? (
            !projectError && (
              <LoadingPlaceholder
                label="Loading projects…"
                kind="list"
                rows={3}
              />
            )
          ) : projects.length === 0 ? (
            <p>No projects found.</p>
          ) : shownProjects.length === 0 ? (
            <p>No projects match.</p>
          ) : (
            <ul className="pick-list">
              {shownProjects.map((p) => {
                const managed = stacks.some(
                  (s) => s.environmentId === projectsOn && s.name === p.name,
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
                        {p.tool && " · from " + p.tool}
                      </p>
                    </div>
                    {managed ? (
                      <Badge>Already a Stack</Badge>
                    ) : (
                      <div className="form-actions">
                        <button
                          className="primary"
                          aria-label={"Take Over " + p.name}
                          onClick={() => setTakingOver(p.name)}
                        >
                          Take Over
                        </button>
                        <button
                          aria-label={"Supply a definition for " + p.name}
                          onClick={() => {
                            choose();
                            setEnv(projectsOn);
                            setName(p.name);
                            setDefinition("");
                            setImportCandidate(true);
                            setImporting(false);
                          }}
                        >
                          Supply Definition
                        </button>
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </Modal>
      )}
      {takingOver && (
        <TakeOver
          environment={projectsOn}
          project={takingOver}
          onClose={() => setTakingOver("")}
          onDone={() => void load()}
        />
      )}
    </>
  );
}
