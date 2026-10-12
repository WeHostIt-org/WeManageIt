import { useEffect, useRef, useState } from "react";
import {
  GitBranch,
  Workflow,
  CalendarClock,
  BadgeCheck,
  AppWindow,
  Globe,
  FileText,
  Image,
  FileCode2,
  ClipboardCheck,
  GitPullRequest,
  Rocket,
  LayoutDashboard,
  LayoutGrid,
  FolderTree,
  Trash2,
  SlidersHorizontal,
  Server,
  Box,
  Layers3,
  Settings as SettingsIcon,
  History,
  ChevronRight,
  ArrowUpRight,
  Plus,
  RefreshCw,
  ShieldCheck,
  ShieldAlert,
  Activity,
  Menu,
  X,
  Code2,
  Cpu,
  Gauge,
  Zap,
  PackageOpen,
  Waypoints,
  SquareTerminal,
  Package,
  Disc3,
  Ship,
  Repeat,
  FolderGit2,
  Network,
  HardDrive,
  Hammer,
  BellRing,
  Siren,
  Tags,
  DatabaseBackup,
  Import as ImportIcon,
  Radio,
  Boxes,
  GitCompare,
  GitMerge,
  Settings2,
  ScrollText,
} from "lucide-react";
import {
  api,
  message,
  type User,
  type Environment,
  type Health,
  type Settings as General,
  type TerminalRequest,
  type Resource,
  type ResourceKind,
} from "./lib/api";
import WorkspaceSwitcher from "./components/WorkspaceSwitcher";
import {
  pageAreas,
  pageFromLocation,
  workspaceAreas,
  type Page,
  type WorkspaceArea,
} from "./lib/workspaces";
import AccountActions from "./components/AccountActions";
import Resources from "./modules/resources/Resources";
import GlobalSearch, {
  type Destination,
} from "./modules/resources/GlobalSearch";
import StatusSummary from "./modules/resources/StatusSummary";
import { Brand, Badge, SectionTitle, Empty, ErrorBox } from "./components/ui";
import Security from "./modules/auth/Security";
import Auth from "./modules/auth/Auth";
import Environments, {
  EnvironmentForm,
} from "./modules/environments/Environments";
import Containers from "./modules/containers/Containers";
import Images from "./modules/containers/Images";
import Networks from "./modules/containers/Networks";
import Volumes from "./modules/containers/Volumes";
import Kubernetes from "./modules/kubernetes/Kubernetes";
import Stacks from "./modules/stacks/Stacks";
import { SharedValues } from "./modules/stacks/StackConfiguration";
import Settings from "./modules/settings/Settings";
import Audit from "./modules/settings/Audit";
import GitIntegration from "./modules/git/GitIntegration";
import ResourceSyncs from "./modules/gitops/ResourceSyncs";
import Automation from "./modules/gitops/Automation";
import Checkouts from "./modules/checkouts/Checkouts";
import Builds from "./modules/builds/Builds";
import ImageUpdates from "./modules/updates/ImageUpdates";
import Servers from "./modules/agents/Servers";
import Hosts from "./modules/hosts/Hosts";
import Proxmox from "./modules/proxmox/Proxmox";
import Pangolin from "./modules/pangolin/Pangolin";
import Sites, { type Site } from "./modules/websites/Sites";
import Content from "./modules/websites/Content";
import Changes from "./modules/websites/Changes";
import Releases from "./modules/websites/Releases";
import Assets from "./modules/websites/Assets";
import Code from "./modules/websites/Code";
import SiteReport from "./modules/websites/Report";
import Monitoring from "./modules/monitoring/Monitoring";
import Executions from "./modules/jobs/Executions";
import Procedures from "./modules/procedures/Procedures";
import Actions from "./modules/actions/Actions";
import DependencySettings from "./modules/actions/DependencySettings";
import Flows from "./modules/flows/Flows";
import Schedules from "./modules/schedules/Schedules";
import Approvals from "./modules/approvals/Approvals";
import Apps from "./modules/apps/Apps";
import HTTPRoutes from "./modules/routes/Routes";
import APIExplorer from "./modules/api/APIExplorer";
import Webhooks from "./modules/webhooks/Webhooks";
import Terminals from "./modules/terminals/Terminals";
import Registries from "./modules/registries/Registries";
import Backups from "./modules/backups/Backups";
import Vulnerabilities from "./modules/vulnerabilities/Vulnerabilities";
import Import from "./modules/imports/Import";
import Alerts from "./modules/alerts/Alerts";
import WorkspaceHome from "./modules/workspaces/WorkspaceHome";
import WorkspaceFolders from "./modules/workspaces/Folders";
import WorkspaceTrash from "./modules/workspaces/Trash";
import WorkspaceSettings from "./modules/workspaces/Settings";
import Triggers from "./modules/triggers/Triggers";
import Workers from "./modules/workers/Workers";
import ServiceLogs from "./modules/workers/ServiceLogs";
import Versions from "./modules/delivery/Versions";
import Promotions from "./modules/delivery/Promotions";
import DeliverySettings from "./modules/delivery/DeliverySettings";
import SharedRun from "./modules/delivery/SharedRun";
import {
  editors,
  type Invitation,
  type Workspace,
} from "./modules/workspaces/shared";
export default function App() {
  const [user, setUser] = useState<User | null>(null),
    [setup, setSetup] = useState(false),
    [ready, setReady] = useState(false),
    [page, setPage] = useState<Page>(pageFromLocation),
    [area, setArea] = useState<WorkspaceArea>(() => {
      const p = pageFromLocation();
      return p === "Settings" ? "Overview" : pageAreas[p];
    }),
    [environments, setEnvironments] = useState<Environment[]>([]),
    [health, setHealth] = useState<Record<string, Health>>({}),
    [failures, setFailures] = useState<Record<string, string>>({}),
    [selected, setSelected] = useState(""),
    [settings, setSettings] = useState<General>({
      instanceName: "WeManageIt",
      refreshSeconds: 15,
      allowContainerRemoval: false,
    }),
    [error, setError] = useState(""),
    [connect, setConnect] = useState(false),
    [mobile, setMobile] = useState(false),
    [narrow, setNarrow] = useState(
      () => window.matchMedia("(max-width: 800px)").matches,
    ),
    [refreshing, setRefreshing] = useState(false),
    [terminal, setTerminal] = useState<TerminalRequest | null>(null),
    [cluster, setCluster] = useState(""),
    [stackFocus, setStackFocus] = useState<{
      stack: string;
      service?: string;
    }>(),
    [containerQuery, setContainerQuery] = useState(""),
    // Automation workspaces (not product areas): the selected one scopes
    // Actions, Procedures, Schedules and the workspace pages.
    [automation, setAutomation] = useState<Workspace[]>([]),
    [invitations, setInvitations] = useState<Invitation[]>([]),
    [workspaceId, setWorkspaceId] = useState(""),
    [homeFolder, setHomeFolder] = useState<string>(),
    [openAction, setOpenAction] = useState(""),
    // Websites the user administers or is a member of; one is selected.
    [sites, setSites] = useState<Site[]>([]),
    [siteId, setSiteId] = useState(""),
    // The content file to open, from the onboarding report.
    [contentFile, setContentFile] = useState("");
  const lastPages = useRef<Partial<Record<WorkspaceArea, Page>>>({});
  useEffect(() => {
    const navigate = () => {
      const next = pageFromLocation();
      setPage(next);
      if (next !== "Settings") {
        setArea(pageAreas[next]);
        lastPages.current[pageAreas[next]] = next;
      }
      setMobile(false);
    };
    window.addEventListener("popstate", navigate);
    window.addEventListener("hashchange", navigate);
    return () => {
      window.removeEventListener("popstate", navigate);
      window.removeEventListener("hashchange", navigate);
    };
  }, []);
  useEffect(() => {
    if (
      user &&
      user.role !== "admin" &&
      [
        "Activity",
        "Backups",
        "Import",
        "Shared configuration",
        "Compose stacks",
        "Registries",
        "Executions",
        "Git repositories",
        "Checkouts",
        "Image builds",
        "Resource syncs",
        "GitOps automation",
        "Procedures",
        "Actions",
        "Flows",
        "Apps",
        "Dependencies",
        "Terminals",
        "Schedules",
        "HTTP routes",
        "Git webhooks",
        "Triggers",
        "Workers",
        "Service logs",
        "Versions",
        "Changes & promotion",
        "Delivery settings",
      ].includes(page)
    )
      go("Overview");
  }, [user, page]);
  useEffect(() => {
    const media = window.matchMedia("(max-width: 800px)");
    const update = () => setNarrow(media.matches);
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  async function initialise() {
    setError("");
    try {
      const status = await api<{ setupRequired: boolean }>("/auth/status");
      setSetup(status.setupRequired);
      if (!status.setupRequired) {
        try {
          setUser(await api<User>("/me"));
        } catch {
          setUser(null);
        }
      }
      setReady(true);
    } catch (e) {
      setError(message(e));
      setReady(true);
    }
  }
  useEffect(() => {
    void initialise();
    const expired = () => {
      setUser(null);
      setSetup(false);
      setEnvironments([]);
      setHealth({});
      setFailures({});
      setSelected("");
      setPage("Overview");
      setArea("Overview");
      lastPages.current = {};
      history.replaceState(null, "", location.pathname + location.search);
    };
    window.addEventListener("session-expired", expired);
    return () => window.removeEventListener("session-expired", expired);
  }, []);
  async function refresh() {
    setRefreshing(true);
    try {
      const [envs, s] = await Promise.all([
        api<Environment[]>("/environments"),
        api<General>("/settings"),
      ]);
      setEnvironments(envs);
      setSettings(s);
      // Docker pages select Docker environments only.
      const engines = envs.filter((e) => e.kind !== "kubernetes");
      setSelected((old) =>
        engines.some((e) => e.id === old) ? old : engines[0]?.id || "",
      );
      const results = await Promise.all(
        envs.map(async (e) => {
          try {
            return {
              id: e.id,
              data: await api<Health>("/environments/" + e.id + "/health"),
            };
          } catch (error) {
            return { id: e.id, error: message(error) };
          }
        }),
      );
      const healthy: Record<string, Health> = {},
        failed: Record<string, string> = {};
      results.forEach((r) => {
        if (r.data) healthy[r.id] = r.data;
        else failed[r.id] = r.error || "Connection failed";
      });
      setHealth(healthy);
      setFailures(failed);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setRefreshing(false);
    }
  }
  useEffect(() => {
    if (!user) return;
    void refresh();
    const timer = setInterval(refresh, settings.refreshSeconds * 1000);
    return () => clearInterval(timer);
  }, [user?.id, settings.refreshSeconds]);
  const siteKey = (id: string) => "wmi.website." + id;
  async function loadSites(prefer?: string) {
    if (!user) return;
    try {
      const list = await api<Site[]>("/websites/sites");
      let stored = "";
      try {
        stored = localStorage.getItem(siteKey(user.id)) ?? "";
      } catch {
        /* Storage can be unavailable; fall back to the first site. */
      }
      setSites(list);
      setSiteId(
        (old) =>
          [prefer, old, stored].find(
            (id) => id && list.some((s) => s.id === id),
          ) ??
          list[0]?.id ??
          "",
      );
    } catch {
      setSites([]);
    }
  }
  useEffect(() => {
    void loadSites();
  }, [user?.id]);
  useEffect(() => {
    if (!user || !siteId) return;
    try {
      localStorage.setItem(siteKey(user.id), siteId);
    } catch {
      /* Remembering the site is a convenience. */
    }
  }, [siteId]);
  const workspaceKey = (id: string) => "wmi.automationWorkspace." + id;
  async function loadWorkspaces(prefer?: string) {
    if (!user) return;
    try {
      const [list, pending] = await Promise.all([
        api<Workspace[]>("/workspaces"),
        api<Invitation[]>("/invitations"),
      ]);
      let stored = "";
      try {
        stored = localStorage.getItem(workspaceKey(user.id)) ?? "";
      } catch {
        /* Storage can be unavailable; fall back to the first workspace. */
      }
      setAutomation(list);
      setInvitations(pending);
      setWorkspaceId(
        (old) =>
          [prefer, old, stored].find(
            (id) => id && list.some((w) => w.id === id),
          ) ??
          list[0]?.id ??
          "",
      );
    } catch {
      setAutomation([]);
      setInvitations([]);
    }
  }
  useEffect(() => {
    void loadWorkspaces();
  }, [user?.id]);
  useEffect(() => {
    if (!user || !workspaceId) return;
    try {
      localStorage.setItem(workspaceKey(user.id), workspaceId);
    } catch {
      /* Remembering the workspace is a convenience. */
    }
  }, [workspaceId]);
  function go(p: Page) {
    setPage(p);
    if (p !== "Settings") {
      setArea(pageAreas[p]);
      lastPages.current[pageAreas[p]] = p;
    }
    if (location.hash !== "#" + encodeURIComponent(p))
      history.pushState(null, "", "#" + encodeURIComponent(p));
    setMobile(false);
  }
  function containers(id: string) {
    setSelected(id);
    go("Containers");
  }
  function openCluster(id: string) {
    setCluster(id);
    go("Kubernetes");
  }
  // Each resource kind opens on its own page.
  const kindPages: Record<ResourceKind, Page> = {
    environment: "Environments",
    stack: "Compose stacks",
    repository: "Git repositories",
    checkout: "Checkouts",
    build: "Image builds",
    sync: "Resource syncs",
    automation: "GitOps automation",
    procedure: "Procedures",
    flow: "Flows",
    action: "Actions",
    schedule: "Schedules",
    registry: "Registries",
    webhook: "Git webhooks",
  };
  function openResource(r: Pick<Resource, "kind" | "id">) {
    if (r.kind === "environment") {
      const e = environments.find((e) => e.id === r.id);
      if (e?.kind === "kubernetes") return openCluster(r.id);
    }
    if (r.kind === "stack") setStackFocus({ stack: r.id });
    go(kindPages[r.kind]);
  }
  function open(d: Destination) {
    if (d.kind === "page") return go(d.page as Page);
    const r = d.result;
    if (r.kind === "container") {
      setSelected(r.environmentId!);
      setContainerQuery(r.name);
      return go("Containers");
    }
    if (r.kind === "service") {
      setStackFocus({ stack: r.stackId!, service: r.name });
      return go("Compose stacks");
    }
    if (r.kind === "website") {
      setSiteId(r.id);
      return go("Content");
    }
    openResource(r as Resource);
  }
  function openTerminal(request: TerminalRequest) {
    setTerminal(request);
    go("Terminals");
  }
  async function logout() {
    try {
      await api("/auth/logout", "POST");
      window.dispatchEvent(new Event("session-expired"));
    } catch (e) {
      setError(message(e));
    }
  }
  // Runs shared by public link need no account.
  const shared = /^#\/shared\/run\/([A-Za-z0-9_]+)$/.exec(location.hash);
  if (shared) return <SharedRun token={shared[1]} />;
  if (!ready)
    return (
      <div className="boot">
        <Brand />
        <p>Opening your workspace…</p>
      </div>
    );
  if (!user)
    return error ? (
      <div className="boot">
        <Brand />
        <ErrorBox error={error} />
        <button onClick={initialise}>Try again</button>
      </div>
    ) : (
      <Auth
        setup={setup}
        onLogin={(u) => {
          setUser(u);
          setSetup(false);
        }}
      />
    );
  const docker = environments.filter((e) => e.kind !== "kubernetes"),
    clusters = environments.filter((e) => e.kind === "kubernetes");
  const admin = user.role === "admin",
    connected = Object.keys(health).length,
    running = Object.values(health).reduce((n, h) => n + h.running, 0),
    total = Object.values(health).reduce((n, h) => n + h.containers, 0);
  const nav: [Page, typeof Server][] = [
    ["Overview", LayoutDashboard],
    ["Resources", Tags],
    ["Environments", Server],
    ...(clusters.length ? [["Kubernetes", Ship] as [Page, typeof Server]] : []),
    ["Servers", Server],
    ["Hosts", Cpu],
    ["Monitoring", Gauge],
    ["Alerts", Siren],
    ["Security", ShieldCheck],
    ["API", Code2],
    ["Containers", Box],
    ["Images", Disc3],
    ["Networks", Network],
    ["Volumes", HardDrive],
    ["Image updates", BellRing],
    ["Vulnerabilities", ShieldAlert],
    ...(admin
      ? [
          ["Shared configuration", SettingsIcon] as [Page, typeof Server],
          ["Compose stacks", Layers3] as [Page, typeof Server],
          ["Registries", Package] as [Page, typeof Server],
          ["Proxmox", Server] as [Page, typeof Server],
          ["Pangolin", Waypoints] as [Page, typeof Server],
          ["Workspace home", LayoutGrid] as [Page, typeof Server],
          ["Executions", History] as [Page, typeof Server],
          ["Git repositories", GitBranch] as [Page, typeof Server],
          ["Checkouts", FolderGit2] as [Page, typeof Server],
          ["Image builds", Hammer] as [Page, typeof Server],
          ["Resource syncs", Workflow] as [Page, typeof Server],
          ["GitOps automation", Repeat] as [Page, typeof Server],
          ["Procedures", Workflow] as [Page, typeof Server],
          ["Actions", Zap] as [Page, typeof Server],
          ["Flows", Waypoints] as [Page, typeof Server],
          ["Apps", AppWindow] as [Page, typeof Server],
          ["Dependencies", PackageOpen] as [Page, typeof Server],
          ["Terminals", SquareTerminal] as [Page, typeof Server],
          ["Schedules", CalendarClock] as [Page, typeof Server],
          ["HTTP routes", Globe] as [Page, typeof Server],
          ["Triggers", Radio] as [Page, typeof Server],
          ["Workers", Boxes] as [Page, typeof Server],
          ["Versions", GitCompare] as [Page, typeof Server],
          ["Changes & promotion", GitMerge] as [Page, typeof Server],
          ["Delivery settings", Settings2] as [Page, typeof Server],
          ["Git webhooks", GitBranch] as [Page, typeof Server],
        ]
      : []),
    // Administrators and members of a site work in Websites.
    ...(sites.length > 0
      ? ([
          ["Content", FileText],
          ["Assets", Image],
          ...(admin ? ([["Code", FileCode2]] as [Page, typeof Server][]) : []),
          ["Changes", GitPullRequest],
          ["Releases", Rocket],
          ["Onboarding report", ClipboardCheck],
        ] as [Page, typeof Server][])
      : []),
    ...(admin || sites.length > 0
      ? [["Sites", Globe] as [Page, typeof Server]]
      : []),
    // Members of a workspace, or people invited to one, read it here.
    ...(!admin && (automation.length > 0 || invitations.length > 0)
      ? [["Workspace home", LayoutGrid] as [Page, typeof Server]]
      : []),
    ...(admin || automation.length > 0
      ? ([
          ["Approvals", BadgeCheck],
          ["Folders", FolderTree],
          ["Trash", Trash2],
          ["Workspace settings", SlidersHorizontal],
        ] as [Page, typeof Server][])
      : []),
  ];
  const workspace = automation.find((w) => w.id === workspaceId) ?? null;
  const allNav: typeof nav = [
    ...nav,
    ...(admin
      ? ([
          ["Activity", History],
          ["Service logs", ScrollText],
          ["Backups", DatabaseBackup],
          ["Import", ImportIcon],
        ] as typeof nav)
      : []),
  ];
  const available = workspaceAreas.filter((a) =>
    allNav.some(([p]) => p !== "Settings" && pageAreas[p] === a),
  );
  const areaNav = allNav.filter(
    ([p]) => p !== "Settings" && pageAreas[p] === area,
  );
  function changeArea(next: WorkspaceArea) {
    const remembered = lastPages.current[next];
    const destination =
      remembered && allNav.some(([p]) => p === remembered)
        ? remembered
        : allNav.find(([p]) => p !== "Settings" && pageAreas[p] === next)?.[0];
    if (destination) go(destination);
  }
  return (
    <div className="app-shell">
      <aside
        className={"sidebar " + (mobile ? "open" : "")}
        inert={narrow && !mobile}
      >
        <Brand />
        <button
          className="mobile-close icon-button"
          aria-label="Close navigation"
          onClick={() => setMobile(false)}
        >
          <X />
        </button>
        <div className="nav-label">{area}</div>
        {area === "Automation" && automation.length > 0 && (
          <label className="workspace-select">
            <span>Automation workspace</span>
            <select
              aria-label="Automation workspace"
              value={workspaceId}
              onChange={(e) => {
                setWorkspaceId(e.target.value);
                setHomeFolder(undefined);
              }}
            >
              {automation.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {area === "Websites" && sites.length > 0 && (
          <label className="workspace-select">
            <span>Website</span>
            <select
              aria-label="Website"
              value={siteId}
              onChange={(e) => setSiteId(e.target.value)}
            >
              {sites.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </label>
        )}
        <nav aria-label="Main navigation">
          {areaNav.map(([label, Icon]) => (
            <button
              key={label}
              aria-current={page === label ? "page" : undefined}
              className={page === label ? "active" : ""}
              onClick={() => {
                setStackFocus(undefined);
                setContainerQuery("");
                go(label);
              }}
            >
              <Icon size={19} />
              {label}
              {label === "Environments" && (
                <span className="nav-count">{environments.length}</span>
              )}
              {label === "Workspace home" && invitations.length > 0 && (
                <span
                  className="nav-count"
                  aria-label={invitations.length + " invitations"}
                >
                  {invitations.length}
                </span>
              )}
            </button>
          ))}
        </nav>
        <div className="nav-label lower">Workspace</div>
        <nav aria-label="Administration">
          <button
            className={page === "Settings" ? "active" : ""}
            onClick={() => go("Settings")}
          >
            <SettingsIcon size={19} />
            Settings
          </button>
        </nav>
      </aside>
      <div className="main-shell">
        <header className="topbar">
          <button
            className="mobile-menu icon-button"
            aria-label="Open navigation"
            onClick={() => setMobile(true)}
          >
            <Menu />
          </button>
          <WorkspaceSwitcher
            area={area}
            available={available}
            onChange={changeArea}
          />
          <GlobalSearch
            pages={[...allNav.map(([p]) => p), "Settings"]}
            onOpen={open}
          />
          <AccountActions
            user={user}
            refreshSeconds={settings.refreshSeconds}
            onAdd={
              area === "Infrastructure" || area === "Overview"
                ? () => setConnect(true)
                : undefined
            }
            onSecurity={() => go("Security")}
            onReading={() => go("Settings")}
            onAlerts={() => go("Alerts")}
            onLogout={logout}
          />
        </header>
        <main>
          <ErrorBox error={error} />
          {page === "Overview" && (
            <>
              <SectionTitle
                eyebrow="THE BIG PICTURE"
                title="Overview"
                description="Your infrastructure at a glance."
                action={
                  <button
                    className="icon-button"
                    aria-label="Refresh workspace"
                    disabled={refreshing}
                    onClick={refresh}
                  >
                    <RefreshCw size={18} className={refreshing ? "spin" : ""} />
                  </button>
                }
              />
              {(environments.length === 0 ||
                Object.keys(failures).length > 0) && (
                <section className="welcome-strip">
                  <div className="welcome-mark">
                    <Activity size={27} />
                  </div>
                  <div>
                    <strong>
                      {environments.length === 0
                        ? "Let’s give your infrastructure a home."
                        : Object.keys(failures).length
                          ? "A connection needs your attention."
                          : connected === environments.length
                            ? "Your connected engines are reporting in."
                            : "Getting a read on your infrastructure."}
                    </strong>
                    <p>
                      {environments.length === 0
                        ? "Connect your first Docker engine. We’ll take it from there."
                        : Object.keys(failures).length
                          ? "Open Environments to review connection details."
                          : "Manage your workloads, check their status, and keep moving."}
                    </p>
                  </div>
                  <span className="strip-label">YOUR WORKSPACE</span>
                </section>
              )}
              <section className="stats-grid">
                <article>
                  <span>Environments</span>
                  <Server size={20} />
                  <strong>
                    {environments.length.toString().padStart(2, "0")}
                  </strong>
                  <small>
                    {connected} connected
                    {Object.keys(failures).length
                      ? ` · ${Object.keys(failures).length} unreachable`
                      : ""}
                  </small>
                </article>
                <article>
                  <span>Running containers</span>
                  <Box size={20} />
                  <strong>{running.toString().padStart(2, "0")}</strong>
                  <small>Across connected engines</small>
                </article>
                <article>
                  <span>Other containers</span>
                  <Layers3 size={20} />
                  <strong>
                    {Math.max(0, total - running)
                      .toString()
                      .padStart(2, "0")}
                  </strong>
                  <small>Stopped, paused, or created</small>
                </article>
                <article className="accent-stat">
                  <span>Your access</span>
                  <ShieldCheck size={20} />
                  <strong className="role-stat">
                    {user.role === "admin"
                      ? "Admin"
                      : user.role === "operator"
                        ? "Operator"
                        : "Viewer"}
                  </strong>
                  <small>Workspace-wide role</small>
                </article>
              </section>
              <StatusSummary
                refreshSeconds={settings.refreshSeconds}
                onOpen={(p) => go(p as Page)}
              />
              <div className="overview-columns">
                <section className="panel fleet-panel">
                  <div className="panel-heading">
                    <h2>
                      Your environments <span>{environments.length}</span>
                    </h2>
                    <button
                      className="text-button"
                      onClick={() => go("Environments")}
                    >
                      View all
                      <ArrowUpRight size={16} />
                    </button>
                  </div>
                  {environments.length === 0 ? (
                    <Empty
                      title="Every fleet starts with one"
                      action={
                        admin && (
                          <button onClick={() => setConnect(true)}>
                            Connect your first engine
                            <ArrowUpRight size={16} />
                          </button>
                        )
                      }
                    >
                      Add a local or remote Docker engine to start managing your
                      containers.
                    </Empty>
                  ) : (
                    environments.slice(0, 6).map((e) => (
                      <button
                        className="fleet-row"
                        key={e.id}
                        onClick={() => containers(e.id)}
                      >
                        <span className="tile-icon">
                          <Server size={20} />
                        </span>
                        <div>
                          <strong>{e.name}</strong>
                          <small>
                            {e.tags.join(" · ") || "Docker environment"}
                          </small>
                        </div>
                        <Badge
                          tone={
                            health[e.id]
                              ? "good"
                              : failures[e.id]
                                ? "bad"
                                : "neutral"
                          }
                        >
                          {health[e.id]
                            ? "Connected"
                            : failures[e.id]
                              ? "Unreachable"
                              : "Checking"}
                        </Badge>
                        <ChevronRight size={17} />
                      </button>
                    ))
                  )}
                </section>
                <aside className="getting-started">
                  <div className="eyebrow">A GOOD PLACE TO START</div>
                  <h2>
                    From connection
                    <br />
                    to confidence.
                  </h2>
                  <p>A few small steps to make this workspace your own.</p>
                  <button onClick={() => go("Environments")}>
                    <span>01</span>
                    <div>
                      <strong>Connect an environment</strong>
                      <small>Bring your Docker engines together</small>
                    </div>
                    <ArrowUpRight size={16} />
                  </button>
                  <button onClick={() => go("Containers")}>
                    <span>02</span>
                    <div>
                      <strong>Get to know your workloads</strong>
                      <small>Containers, status, and logs</small>
                    </div>
                    <ArrowUpRight size={16} />
                  </button>
                  <button onClick={() => go("Settings")}>
                    <span>03</span>
                    <div>
                      <strong>Make room for your team</strong>
                      <small>People and clear access boundaries</small>
                    </div>
                    <ArrowUpRight size={16} />
                  </button>
                </aside>
              </div>
            </>
          )}
          {page === "Resources" && (
            <Resources admin={admin} onOpen={openResource} />
          )}
          {page === "Environments" && (
            <Environments
              environments={environments}
              health={health}
              failures={failures}
              admin={admin}
              onRefresh={refresh}
              onSelect={containers}
              onCluster={openCluster}
            />
          )}
          {page === "Containers" && (
            <Containers
              environments={docker}
              selected={selected}
              onSelect={setSelected}
              user={user}
              refreshSeconds={settings.refreshSeconds}
              settings={settings}
              onTerminal={openTerminal}
              search={containerQuery}
              onSearch={setContainerQuery}
            />
          )}
          {page === "Images" && (
            <Images
              environments={docker}
              selected={selected}
              onSelect={setSelected}
              user={user}
            />
          )}
          {page === "Compose stacks" && admin && (
            <Stacks
              environments={docker}
              onTerminal={openTerminal}
              focus={stackFocus}
            />
          )}
          {page === "Settings" && (
            <Settings settings={settings} onSaved={setSettings} user={user} />
          )}
          {page === "Executions" && admin && <Executions />}
          {page === "Workspace home" && (
            <WorkspaceHome
              workspace={workspace}
              workspaces={automation}
              invitations={invitations}
              folder={homeFolder}
              onAnswered={(id, accepted) =>
                void loadWorkspaces(accepted ? id : undefined)
              }
              onChanged={() => void loadWorkspaces()}
              onEdit={(item) => {
                setOpenAction(item.kind === "action" ? item.id : "");
                go(editors[item.kind]);
              }}
            />
          )}
          {page === "Folders" && workspace && (
            <WorkspaceFolders
              workspace={workspace}
              onShow={(folder) => {
                setHomeFolder(folder);
                go("Workspace home");
              }}
            />
          )}
          {page === "Trash" && workspace && (
            <WorkspaceTrash
              workspace={workspace}
              onChanged={() => void loadWorkspaces()}
            />
          )}
          {page === "Workspace settings" && workspace && (
            <WorkspaceSettings
              workspace={workspace}
              userId={user.id}
              onChanged={() => void loadWorkspaces()}
              onCreated={(id) => void loadWorkspaces(id)}
              onLeft={() => {
                void loadWorkspaces();
                go("Workspace home");
              }}
            />
          )}
          {page === "Procedures" && admin && (
            <Procedures workspace={workspaceId || undefined} />
          )}
          {page === "Actions" && admin && (
            <Actions
              workspace={workspaceId || undefined}
              username={user.username}
              initial={openAction}
              servers={docker}
            />
          )}
          {page === "Flows" && admin && (
            <Flows workspace={workspaceId || undefined} servers={docker} />
          )}
          {page === "Apps" && admin && (
            <Apps workspace={workspaceId || undefined} servers={docker} />
          )}
          {page === "Dependencies" && admin && (
            <DependencySettings workspace={workspaceId || undefined} />
          )}
          {page === "Registries" && admin && (
            <Registries environments={docker} />
          )}
          {page === "Terminals" && admin && (
            <Terminals
              environments={docker}
              request={terminal}
              onRequestHandled={() => setTerminal(null)}
            />
          )}
          {page === "Schedules" && admin && (
            <Schedules workspace={workspaceId || undefined} />
          )}
          {page === "HTTP routes" && admin && (
            <HTTPRoutes workspace={workspaceId || undefined} />
          )}
          {page === "Triggers" && admin && workspaceId && (
            <Triggers workspaceId={workspaceId} />
          )}
          {page === "Workers" && admin && <Workers />}
          {page === "Service logs" && admin && <ServiceLogs />}
          {page === "Versions" && admin && workspaceId && (
            <Versions workspaceId={workspaceId} />
          )}
          {page === "Changes & promotion" && admin && workspaceId && (
            <Promotions
              workspaceId={workspaceId}
              workspaces={automation}
              me={user.username}
            />
          )}
          {page === "Delivery settings" && admin && workspaceId && (
            <DeliverySettings
              workspaceId={workspaceId}
              workspaces={automation}
              onForked={(id) => void loadWorkspaces(id)}
            />
          )}
          {page === "Approvals" && (admin || automation.length > 0) && (
            <Approvals workspace={workspaceId || undefined} />
          )}
          {page === "Git webhooks" && admin && <Webhooks />}
          {page === "Security" && <Security user={user} />}
          {page === "API" && <APIExplorer />}
          {page === "Servers" && (
            <Servers
              admin={admin}
              onChanged={refresh}
              onSelect={containers}
              onCluster={openCluster}
            />
          )}
          {page === "Kubernetes" && (
            <Kubernetes
              clusters={clusters}
              selected={cluster}
              onSelect={setCluster}
            />
          )}
          {page === "Monitoring" && <Monitoring admin={admin} />}
          {page === "Alerts" && (
            <Alerts user={user} environments={environments} />
          )}
          {page === "Proxmox" && admin && <Proxmox />}
          {page === "Pangolin" && admin && <Pangolin />}
          {page === "Content" &&
            (() => {
              const site = sites.find((s) => s.id === siteId);
              return site ? (
                <Content
                  key={site.id}
                  site={site}
                  file={contentFile}
                  onReview={() => go("Changes")}
                />
              ) : null;
            })()}
          {page === "Onboarding report" &&
            (() => {
              const site = sites.find((s) => s.id === siteId);
              return site ? (
                <SiteReport
                  key={site.id}
                  site={site}
                  onContent={(file) => {
                    setContentFile(file);
                    go("Content");
                  }}
                  onChanges={() => go("Changes")}
                />
              ) : null;
            })()}
          {page === "Code" &&
            admin &&
            (() => {
              const site = sites.find((s) => s.id === siteId);
              return site ? (
                <Code
                  key={site.id}
                  site={site}
                  onContent={() => go("Content")}
                />
              ) : null;
            })()}
          {page === "Assets" &&
            (() => {
              const site = sites.find((s) => s.id === siteId);
              return site ? <Assets key={site.id} site={site} /> : null;
            })()}
          {(page === "Changes" || page === "Releases") &&
            (() => {
              const site = sites.find((s) => s.id === siteId);
              if (!site) return null;
              return page === "Changes" ? (
                <Changes
                  key={site.id}
                  site={site}
                  onEdit={() => go("Content")}
                  onReleases={() => go("Releases")}
                  onCode={admin ? () => go("Code") : undefined}
                />
              ) : (
                <Releases key={site.id} site={site} />
              );
            })()}
          {page === "Sites" && (admin || sites.length > 0) && (
            <Sites
              user={user}
              sites={sites}
              siteId={siteId}
              onSelect={setSiteId}
              onChanged={(select) => void loadSites(select)}
            />
          )}
          {page === "Hosts" && (
            <Hosts
              environments={docker}
              selected={selected}
              onSelect={setSelected}
              admin={admin}
            />
          )}
          {page === "Git repositories" && admin && (
            <GitIntegration environments={docker} />
          )}
          {page === "Checkouts" && admin && <Checkouts />}
          {page === "Shared configuration" && admin && (
            <>
              <SectionTitle
                eyebrow="Workspace"
                title="Shared configuration"
                description="Manage variables and secrets used by containers, Compose stacks, and builds."
              />
              <SharedValues />
            </>
          )}
          {page === "Image updates" && <ImageUpdates admin={admin} />}
          {page === "Vulnerabilities" && (
            <Vulnerabilities
              role={user.role}
              username={user.username}
              environments={environments}
            />
          )}
          {page === "Networks" && (
            <Networks
              environments={docker}
              selected={selected}
              onSelect={setSelected}
              user={user}
            />
          )}
          {page === "Volumes" && (
            <Volumes
              environments={docker}
              selected={selected}
              onSelect={setSelected}
              user={user}
            />
          )}
          {page === "Resource syncs" && admin && <ResourceSyncs />}
          {page === "GitOps automation" && admin && <Automation />}
          {page === "Activity" && admin && <Audit />}
          {page === "Backups" && admin && (
            <Backups environments={environments} />
          )}
          {page === "Import" && admin && <Import environments={environments} />}
          <footer className="main-footer">
            <span>
              WeManageIt <b> / </b> Infrastructure, together.
            </span>
            <span>Self-hosted · AGPL-3.0 licensed</span>
          </footer>
        </main>
      </div>
      {connect && (
        <EnvironmentForm onClose={() => setConnect(false)} onSaved={refresh} />
      )}
    </div>
  );
}
