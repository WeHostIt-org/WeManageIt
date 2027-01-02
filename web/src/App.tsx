import { LoadingPlaceholder } from "./components/Skeleton";
import {
  Fragment,
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  type ComponentType,
  type ReactNode,
} from "react";
import { RouteLoading, TopProgress } from "./components/TopProgress";
import {
  Bot,
  MessageSquare,
  MessagesSquare,
  FlaskConical,
  FileChartColumn,
  Building2,
  Handshake,
  Ticket,
  OctagonX,
  Brain,
  GitBranch,
  Workflow,
  BookOpenCheck,
  CalendarClock,
  CalendarRange,
  FileClock,
  CalendarDays,
  ChartGantt,
  Milestone,
  BadgeCheck,
  AppWindow,
  PanelsTopLeft,
  Activity,
  HeartPulse,
  Megaphone,
  MonitorSmartphone,
  Film,
  ScanSearch,
  Crosshair,
  KeyRound,
  KeySquare,
  LockKeyhole,
  Globe,
  FileText,
  Image,
  FileCode2,
  ClipboardCheck,
  ClipboardList,
  GitPullRequest,
  GitPullRequestArrow,
  Rocket,
  MonitorPlay,
  LayoutDashboard,
  ListFilter,
  LayoutGrid,
  FolderTree,
  FolderOpen,
  UserRound,
  Trash2,
  SlidersHorizontal,
  Cable,
  Bug,
  ChartNoAxesCombined,
  RadioTower,
  Server,
  Box,
  Layers3,
  Settings as SettingsIcon,
  History,
  ShieldCheck,
  ShieldAlert,
  PackageSearch,
  Signature,
  ShieldBan,
  BrickWall,
  Radar,
  FileCheck2,
  FolderSearch,
  Menu,
  X,
  Code2,
  Cpu,
  Library,
  LibraryBig,
  Gauge,
  Scaling,
  Zap,
  PackageOpen,
  Laptop,
  Receipt,
  ShoppingCart,
  FilePenLine,
  Waypoints,
  BookMarked,
  Flame,
  Plug,
  Archive,
  Sparkles,
  Table2,
  GitFork,
  Store,
  Puzzle,
  UserCog,
  Users,
  SquareTerminal,
  Package,
  Disc3,
  Ship,
  Hexagon,
  Repeat,
  FolderGit2,
  Network,
  HardDrive,
  Hammer,
  Factory,
  Cloud,
  CloudCog,
  BellRing,
  AlertOctagon as AlertOctagonIcon,
  Siren,
  Coins,
  Tags,
  DatabaseBackup,
  Import as ImportIcon,
  Radio,
  Boxes,
  Satellite,
  LayoutTemplate,
  GitCompare,
  GitMerge,
  Settings2,
  ScrollText,
  ReceiptText,
  ChartPie,
  PiggyBank,
  Search as SearchIcon,
  Telescope,
  BellOff,
  Route,
  FileInput,
  Target,
  Database,
  Inbox,
  Link2,
  Camera,
  Wrench,
  BookText,
  House,
  FolderKanban,
  CircleDot,
  Columns3,
  ChartLine,
  Images as ImagesIcon,
  Lightbulb,
  ListTodo,
  Palette,
  CircleUserRound,
  Clock,
  TreePalm,
} from "lucide-react";
import {
  api,
  message,
  type User,
  type Environment,
  type Settings as General,
  type TerminalRequest,
  type Resource,
  type ResourceKind,
  type Stack,
  maintenanceEvent,
} from "./lib/api";
import {
  DatabaseMaintenance,
  readMaintenance,
  type Maintenance,
} from "./components/DatabaseMaintenance";
import WorkspaceSwitcher, { areaIcons } from "./components/WorkspaceSwitcher";
import NavMap, { type NavMapGroup } from "./components/NavMap";
import AppHeader, {
  type Crumb as HeaderCrumb,
} from "./components/header/AppHeader";
import { switcherOf, type PluginArea } from "./components/switcher/areas";
import { tabIcon } from "./lib/tabicons";
import { ownPages } from "./modules/marketplace/types";
import {
  areaIds,
  areaCopies,
  areaOfHash,
  areaTitle,
  ownArea,
  copiedIn,
  copyHash,
  copyTitle,
  homeOf,
  livesIn,
  pageAreas,
  pageHash,
  pageGroup,
  pageKeywords,
  pageTitle,
  navTitle,
  pageFromLocation,
  unknownHash,
  workspaceAreas,
  detailFromLocation,
  detailHash,
  pluginFromLocation,
  pluginHash,
  pluginArea,
  detailParents,
  type Detail,
  type Page,
  type WorkspaceArea,
  clearAuthOutcome,
  isLinkOutcome,
  adminPages,
} from "./lib/workspaces";
import {
  parseSearchHash,
  searchHash,
  type Destination,
  type Hit,
} from "./lib/search";
import type { FindingFocus } from "./modules/vulnerabilities/Vulnerabilities";
import type { Crumb } from "./components/workspace";
import AccountActions from "./components/AccountActions";
import { ExecutionWatch } from "./modules/jobs/RunningExecutions";
import { useHeaderFit } from "./components/headerFit";
import QuickAccessMenu from "./components/QuickAccessMenu";
import HelpMenu from "./modules/onboarding/HelpMenu";
import { ChecklistRing, SetupChecklist } from "./modules/onboarding/Checklist";
import { Onboarding, PageTourBanner } from "./modules/onboarding/Onboarding";
import {
  changeOnboarding,
  openWhatsNew,
  startTour,
  useOnboarding,
} from "./modules/onboarding/model";
import {
  pagesTour,
  pageTours,
  pluginTour,
  stepsFor,
} from "./modules/onboarding/tours";
import {
  usePinView,
  useStarItem,
  useStarPage,
} from "./components/QuickAccessStar";
import {
  detailItem,
  loadQuickAccess,
  pinnedEntry,
  quickAccess,
  setQuickAccess,
  type QuickAccessEntry,
  openHref,
} from "./lib/quickaccess";
import FavouritesBlock from "./components/FavouritesBlock";
import { useLive } from "./lib/live";
import { forgetScroll } from "./lib/remember";
import { stacksHash } from "./modules/stacks/address";
import { forgetBrowser, refreshDevice } from "./lib/push";
import GlobalSearch from "./modules/resources/GlobalSearch";
// Overview is the default landing page, so it ships with the shell.
import Overview from "./modules/resources/Overview";
import { recordVisit } from "./lib/recent";
import { setReportingSignedIn } from "./lib/report";
import { takeConsentReturn } from "./modules/ai/access";
import { useAISettings } from "./modules/aisessions/api";
import { takeAppReturn } from "./modules/auth/appRequest";
import { takeSiteSignInReturn } from "./modules/docs/siteTicket";
import { HealthBanner } from "./modules/alerts/HealthBanner";
import { hostConnection } from "./lib/connection";
import { KillSwitchBanner } from "./modules/killswitches/KillSwitchBanner";
import { YoloBanner } from "./modules/ai/assistant/Yolo";
import { DemoBanner, type DemoStatus } from "./modules/demo/DemoBanner";
import { AssistantButton } from "./modules/ai/assistant/AssistantButton";
import { bindAssistantUser } from "./modules/ai/assistant/store";
import { Brand, SectionTitle, ErrorBox } from "./components/ui";
import Auth from "./modules/auth/Auth";
import { hasUnsaved, leave } from "./lib/leave-guard";
import { leavesSettings, settingsHash } from "./lib/settings-catalog";
import {
  UpgradeProgress,
  upgradeFromLocation,
} from "./modules/settings/UpgradeProgress";
import { UpdateNotice } from "./modules/settings/Versions";
import type { Installed as InstalledPlugin } from "./modules/marketplace/types";
import type { Site } from "./modules/websites/Sites";
import { loadPreferences as loadDashboardPreferences } from "./modules/dashboard/model";
import { setPickerWorkspace } from "./modules/actions/SchemaForm";
import { ChangeRefusedDialog, FreezeBanner } from "./modules/changes/Gate";
import StepUp from "./modules/auth/StepUp";
import {
  enterTenant,
  keepInvitation,
  loadTenancy,
  pendingInvitation,
} from "./modules/tenancy/enter";
import type { TenancyMe } from "./modules/tenancy/types";
import DesktopAuthorize from "./modules/desktop/DesktopAuthorize";
import { pendingDesktopRequest } from "./modules/desktop/handoff";
// Notifications is small and its page list decides which pages are
// placeholders, so it stays in the main bundle.
import {
  NotificationsOverview,
  Upcoming,
  upcomingPages,
  type UpcomingPage,
} from "./modules/notify/Notifications";
import { wikiFromLocation, wikiHash, type WikiRoute } from "./lib/wiki";
import { setHelpPage } from "./lib/help-docs";
import { setViewer } from "./lib/viewChoices";
import ErrorBoundary from "./components/ErrorBoundary";
import { keepTabWithin } from "./components/ConfirmDialog";
import {
  editors,
  type Invitation,
  type Workspace,
} from "./modules/workspaces/shared";
import { poll } from "./lib/poll";
import { healthOptions, useEnvironmentHealth } from "./lib/healthpoll";
import { setCacheScope } from "./lib/pagecache";
import { usePageTiming } from "./lib/pagetiming";
import { PageLayer, routeWidth, useOpenViews } from "./lib/pagewidth";
import {
  backupServers,
  currentEdition,
  editionFromStatus,
  editionHome,
  editionPages,
  detailServed,
  isStandalone,
  pageServed,
  serverTabServed,
  serves,
  setEdition,
  settingsViewer,
  useEdition,
  type EditionStatus,
} from "./lib/edition";
import { visibleCategories } from "./lib/settings-catalog";
import { loadDateTimePrefs, useDateTimePrefs } from "./lib/datetime-sync";
import {
  adminHidden,
  copySection,
  isOptional,
  tabIn,
  withSection,
  pageSection,
  pageVisible,
  saveSections,
  setOfferedPages,
  setSectionView,
  setSidebarCollapsed,
  useSectionView,
  visible,
  type SectionView,
} from "./lib/sections";
import { cameFrom, holdsOpen, opensIn, placeOf, setHere } from "./lib/place";
import { GuestBar } from "./components/GuestBar";
import { isProjectPage, routeEvent } from "./lib/workroute";
import { WorkCreateButton, WorkNav } from "./modules/work/WorkNav";
import { withChoices } from "./modules/work/choices";
import {
  PanelLeftClose,
  PanelLeftOpen,
  EyeOff,
  LifeBuoy,
  ListChecks,
  ListOrdered,
  PlayCircle,
  Hand,
} from "lucide-react";
import { NotIncludedPage } from "./components/Edition";
import { HiddenByAdministrator } from "./components/HiddenSection";

// named lazily loads a module's named export as a component.
function named<M extends Record<K, ComponentType<any>>, K extends keyof M>(
  load: () => Promise<M>,
  key: K,
) {
  return lazy(() => load().then((m) => ({ default: m[key] })));
}

// PageSuspense is the page area's Suspense, or instead, when given, what
// stands in the page's place: the Not Included card of a page the edition
// does not show (lib/edition), whose own page is then not rendered.
function PageSuspense({
  instead,
  fallback,
  children,
}: {
  instead?: ReactNode;
  fallback: ReactNode;
  children: ReactNode;
}) {
  return instead ?? <Suspense fallback={fallback}>{children}</Suspense>;
}

// missingRoute is the address, as text, when it names no page, resource,
// Wiki page or plugin page; else null.
function missingRoute(): string | null {
  if (wikiFromLocation() || detailFromLocation()) return null;
  const hash = unknownHash();
  if (!hash) return null;
  try {
    return decodeURIComponent(hash);
  } catch {
    return hash;
  }
}

// Every page loads on first use, so the first load carries the shell and
// the landing page only. A page's code that cannot be fetched (a new
// version was deployed meanwhile) shows New Version Available with Reload
// Page, from the page's ErrorBoundary.
const NotFound = lazy(() => import("./modules/notfound/NotFound"));
const ServerWorkspace = lazy(
  () => import("./modules/infrastructure/ServerWorkspace"),
);
const RecoverServer = lazy(() => import("./modules/agents/RecoverServer"));
const StackWorkspace = lazy(
  () => import("./modules/infrastructure/StackWorkspace"),
);
const ContainerWorkspace = lazy(
  () => import("./modules/infrastructure/ContainerWorkspace"),
);
const WorkloadWorkspace = named(
  () => import("./modules/kubernetes/KubeDetail"),
  "WorkloadWorkspace",
);
const PodWorkspace = named(
  () => import("./modules/kubernetes/KubeDetail"),
  "PodWorkspace",
);
const MyNotifications = named(
  () => import("./modules/notify/MyNotifications"),
  "MyNotifications",
);
const NotifyAddOns = named(() => import("./modules/notify/AddOns"), "AddOns");
const Inventory = lazy(() => import("./modules/inventory/Inventory"));
const ServiceMap = lazy(() => import("./modules/inventory/ServiceMap"));
const Hardware = lazy(() => import("./modules/inventory/Hardware"));
const NetworkInventory = lazy(
  () => import("./modules/network/NetworkInventory"),
);
const Devices = lazy(() => import("./modules/devices/Devices"));
const Readiness = lazy(() => import("./modules/readiness/Readiness"));
const RelatedPanel = lazy(() => import("./modules/inventory/RelatedPanel"));
const SearchPage = lazy(() => import("./modules/search/SearchPage"));
const SecurityOverview = lazy(() => import("./modules/auth/SecurityOverview"));
const Environments = lazy(() => import("./modules/environments/Environments"));
const EnvironmentForm = named(
  () => import("./modules/environments/Environments"),
  "EnvironmentForm",
);
const Containers = lazy(() => import("./modules/containers/Containers"));
const Images = lazy(() => import("./modules/containers/Images"));
const Networks = lazy(() => import("./modules/containers/Networks"));
const Volumes = lazy(() => import("./modules/containers/Volumes"));
const Kubernetes = lazy(() => import("./modules/kubernetes/Kubernetes"));
const SwarmPage = lazy(() => import("./modules/swarm/Swarm"));
const Stacks = lazy(() => import("./modules/stacks/Stacks"));
const SharedValues = named(
  () => import("./modules/stacks/StackConfiguration"),
  "SharedValues",
);
const Settings = lazy(() => import("./modules/settings/Settings"));
const Audit = lazy(() => import("./modules/settings/Audit"));
const GitIntegration = lazy(() => import("./modules/git/GitIntegration"));
const ResourceSyncs = lazy(() => import("./modules/gitops/ResourceSyncs"));
const Automation = lazy(() => import("./modules/gitops/Automation"));
const Checkouts = lazy(() => import("./modules/checkouts/Checkouts"));
const Builds = lazy(() => import("./modules/builds/Builds"));
const Builders = lazy(() => import("./modules/builders/Builders"));
const AzureContainers = lazy(() => import("./modules/aci/AzureContainers"));
const ImageUpdates = lazy(() => import("./modules/updates/ImageUpdates"));
const UpdateProposals = lazy(
  () => import("./modules/updatebot/UpdateProposals"),
);
const Servers = lazy(() => import("./modules/agents/Servers"));
const Hosts = lazy(() => import("./modules/hosts/Hosts"));
const SSHServerWorkspace = lazy(
  () => import("./modules/files/SSHServerWorkspace"),
);
const Proxmox = lazy(() => import("./modules/proxmox/Proxmox"));
const Databases = lazy(() => import("./modules/databases/Databases"));
const Marketplace = lazy(() => import("./modules/marketplace/Marketplace"));
const PluginWorkspace = lazy(
  () => import("./modules/marketplace/PluginWorkspace"),
);
const Sites = lazy(() => import("./modules/websites/Sites"));
const KillSwitches = lazy(() => import("./modules/killswitches/KillSwitches"));
const Tenants = lazy(() => import("./modules/tenancy/Tenants"));
const TenantShell = lazy(() =>
  import("./modules/tenancy/TenantHome").then((m) => ({
    default: m.TenantShell,
  })),
);
const TenantChooser = lazy(() =>
  import("./modules/tenancy/TenantHome").then((m) => ({
    default: m.TenantChooser,
  })),
);
const TenantSwitcher = lazy(() =>
  import("./modules/tenancy/TenantHome").then((m) => ({
    default: m.TenantSwitcher,
  })),
);
const Boards = lazy(() => import("./modules/webviews/Boards"));
const Shares = lazy(() => import("./modules/fileshare/Shares"));
// Work workspace (docs/WORK.md).
const WorkYourWork = lazy(() => withChoices(import("./modules/work/YourWork")));
const WorkProjects = lazy(() => withChoices(import("./modules/work/Projects")));
const WorkFilters = lazy(() => withChoices(import("./modules/work/Filters")));
const WorkDashboards = lazy(() =>
  withChoices(import("./modules/work/Dashboards")),
);
const WorkPlans = lazy(() => withChoices(import("./modules/work/Plans")));
const WorkProject = lazy(() =>
  withChoices(import("./modules/work/ProjectShell")),
);
const WorkIssues = lazy(() =>
  withChoices(
    import("./modules/work/Issues").then((m) => ({ default: m.IssueList })),
  ),
);
const WorkTeams = lazy(() => withChoices(import("./modules/work/TeamsPage")));
const WorkCreate = lazy(() => withChoices(import("./modules/work/Create")));
const WorkGoals = lazy(() => withChoices(import("./modules/work/Goals")));
const WorkSettingsPage = lazy(() =>
  withChoices(import("./modules/work/WorkSettings")),
);
// Docs workspace (docs/DOCS-WORKSPACE.md).
const DocsSpaces = lazy(() => import("./modules/docs/Spaces"));
const DocsSearchPage = lazy(() => import("./modules/docs/Search"));
const DocsTrash = lazy(() =>
  import("./modules/docs/Admin").then((m) => ({ default: m.DocsTrash })),
);
const DocsSettings = lazy(() =>
  import("./modules/docs/Admin").then((m) => ({
    default: m.DocsSettingsPage,
  })),
);
const ShareUsers = lazy(() => import("./modules/fileshare/ShareUsers"));
const Protocols = lazy(() => import("./modules/fileshare/Protocols"));
const FileConnections = lazy(() => import("./modules/fileshare/Connections"));
const Welcome = lazy(() => import("./modules/onboarding/Welcome"));
const DashboardPage = lazy(() => import("./modules/dashboard/Dashboard"));
const ManageDashboards = lazy(() => import("./modules/dashboard/Manage"));
const StatusOverview = lazy(() => import("./modules/status/Overview"));
const Monitors = lazy(() => import("./modules/status/Monitors"));
const StatusPages = lazy(() => import("./modules/status/StatusPages"));
const Incidents = lazy(() => import("./modules/status/Incidents"));
const EscalationPolicies = named(
  () => import("./modules/incidents"),
  "EscalationPolicies",
);
const IncidentIntegrations = named(
  () => import("./modules/incidents"),
  "IncidentIntegrations",
);
const IncidentReports = named(
  () => import("./modules/incidents"),
  "IncidentReports",
);
const IncidentRules = named(
  () => import("./modules/incidents"),
  "IncidentRules",
);
const IncidentSettings = named(
  () => import("./modules/incidents"),
  "IncidentSettings",
);
const IncidentsOverview = named(
  () => import("./modules/incidents"),
  "IncidentsOverview",
);
const IncidentsRoute = named(
  () => import("./modules/incidents"),
  "IncidentsRoute",
);
const MyOnCall = named(() => import("./modules/incidents"), "MyOnCall");
const OnCall = named(() => import("./modules/incidents"), "OnCall");
const UptimeMaintenance = lazy(() => import("./modules/status/Maintenance"));
const StatusSettings = lazy(() => import("./modules/status/StatusSettings"));
const DockerSockets = lazy(() => import("./modules/status/DockerSockets"));
const VantagePoints = lazy(() => import("./modules/status/Vantage"));
const KumaImport = lazy(() => import("./modules/status/KumaImport"));
const WebApps = lazy(() => import("./modules/webviews/WebApps"));
const EmbedPolicy = lazy(() => import("./modules/webviews/EmbedPolicy"));
const WebViewsBoundary = lazy(() => import("./modules/webviews/Boundary"));
const Content = lazy(() => import("./modules/websites/Content"));
const Changes = lazy(() => import("./modules/websites/Changes"));
const Releases = lazy(() => import("./modules/websites/Releases"));
const PreviewPage = lazy(() => import("./modules/websites/Preview"));
const Assets = lazy(() => import("./modules/websites/Assets"));
const Code = lazy(() => import("./modules/websites/Code"));
const SiteReport = lazy(() => import("./modules/websites/Report"));
const Monitoring = lazy(() => import("./modules/monitoring/Monitoring"));
const InfrastructureOverview = lazy(
  () => import("./modules/infrastructure/InfrastructureOverview"),
);
const Executions = lazy(() => import("./modules/jobs/Executions"));
const Procedures = lazy(() => import("./modules/procedures/Procedures"));
const Actions = lazy(() => import("./modules/actions/Actions"));
const DependencySettings = lazy(
  () => import("./modules/actions/DependencySettings"),
);
const Flows = lazy(() => import("./modules/flows/Flows"));
const Connections = lazy(() => import("./modules/connections/Connections"));
const SecretBackends = lazy(
  () => import("./modules/connections/SecretBackends"),
);
const StoragePage = lazy(() => import("./modules/connections/Storage"));
const AgentLibrary = lazy(() => import("./modules/agentlib/AgentLibrary"));
const ComponentCatalog = lazy(
  () => import("./modules/components/ComponentCatalog"),
);
const AISessions = lazy(() => import("./modules/aisessions/AISessions"));
const DataTables = lazy(() => import("./modules/connections/DataTables"));
const AIOverview = lazy(() => import("./modules/ai/AIOverview"));
const MyAI = lazy(() => import("./modules/ai/MyAI"));
const ConnectClient = lazy(() => import("./modules/ai/ConnectClient"));
const AIMemory = lazy(() => import("./modules/ai/memory/AIMemory"));
const AIToolsAccess = lazy(() => import("./modules/ai/AIToolsAccess"));
const AssistantPage = lazy(
  () => import("./modules/ai/assistant/AssistantPage"),
);
const AIProviders = lazy(() => import("./modules/ai/AIProviders"));
const AIPolicy = lazy(() => import("./modules/ai/AIPolicy"));
const AIPermissions = lazy(() => import("./modules/ai/AIPermissions"));
const AIUsagePage = lazy(() => import("./modules/ai/AIUsagePage"));
const AIEvaluations = lazy(() => import("./modules/ai/AIEvaluations"));
const AILocalModels = lazy(() => import("./modules/ai/AILocalModels"));
const AIKnowledge = lazy(() => import("./modules/ai/AIKnowledge"));
const IacOverview = lazy(() => import("./modules/iac/IacOverview"));
const IacProjects = lazy(() => import("./modules/iac/IacProjects"));
const IacRuns = lazy(() => import("./modules/iac/IacRuns"));
const IacRunners = lazy(() => import("./modules/iac/IacRunners"));
const IacPolicies = lazy(() => import("./modules/iac/IacPolicies"));
const IacDrift = lazy(() => import("./modules/iac/IacDrift"));
const IacResources = lazy(() => import("./modules/iac/IacResources"));
const Pipelines = lazy(() => import("./modules/connections/Pipelines"));
const Schedules = lazy(() => import("./modules/schedules/Schedules"));
const Approvals = lazy(() => import("./modules/approvals/Approvals"));
const Apps = lazy(() => import("./modules/apps/Apps"));
const HTTPRoutes = lazy(() => import("./modules/routes/Routes"));
const APIExplorer = lazy(() => import("./modules/api/APIExplorer"));
const Webhooks = lazy(() => import("./modules/webhooks/Webhooks"));
const Terminals = lazy(() => import("./modules/terminals/Terminals"));
const RemoteConnections = lazy(
  () => import("./modules/remote/RemoteConnections"),
);
const RemoteSessions = lazy(() => import("./modules/remote/RemoteSessions"));
const SessionRecordings = lazy(
  () => import("./modules/remote/SessionRecordings"),
);
const AccessRequests = lazy(() => import("./modules/remote/AccessRequests"));
const AccessPolicies = lazy(() => import("./modules/remote/AccessPolicies"));
const AccessReviews = lazy(() => import("./modules/remote/AccessReviews"));
const Registries = lazy(() => import("./modules/registries/Registries"));
const Fleets = lazy(() => import("./modules/fleets/Fleets"));
const AppCatalog = lazy(() => import("./modules/appcatalog/AppCatalog"));
const AppTemplates = lazy(() => import("./modules/templates/AppTemplates"));
const Backups = lazy(() => import("./modules/backups/Backups"));
const BackupServers = lazy(() => import("./modules/proxmox/pbs/BackupServers"));
const Recovery = lazy(() => import("./modules/recovery/Recovery"));
const RecoveryObjectives = lazy(
  () => import("./modules/recovery/RecoveryObjectives"),
);
const RecoveryPlans = lazy(() => import("./modules/recovery/RecoveryPlans"));
const RecoveryRuns = lazy(() => import("./modules/recovery/RecoveryRuns"));
const RecoveryDrills = lazy(() => import("./modules/recovery/RecoveryDrills"));
const RecoveryReports = lazy(
  () => import("./modules/recovery/RecoveryReports"),
);
const Identity = lazy(() => import("./modules/auth/Identity"));
const Vulnerabilities = lazy(
  () => import("./modules/vulnerabilities/Vulnerabilities"),
);
const Software = lazy(() => import("./modules/software/Software"));
const SupplyChain = lazy(() => import("./modules/supplychain/SupplyChain"));
const Compliance = lazy(() => import("./modules/compliance/Compliance"));
const DeployPolicies = lazy(
  () => import("./modules/deploypolicies/DeployPolicies"),
);
const Fail2banPage = lazy(() => import("./modules/fail2ban/Fail2ban"));
const FirewallPage = lazy(() => import("./modules/firewall/Firewall"));
const DetectionsPage = lazy(() => import("./modules/detections/Detections"));
const FileIntegrityPage = lazy(() => import("./modules/fim/FileIntegrity"));
const CasesPage = lazy(() => import("./modules/cases/Cases"));
const AssessmentsPage = lazy(() => import("./modules/assessments/Assessments"));
const HuntPage = lazy(() => import("./modules/hunt/Hunt"));
const SecretScanningPage = lazy(
  () => import("./modules/secretscan/SecretScanning"),
);
const SecretsPage = lazy(() => import("./modules/secrets/Secrets"));
const SecurityReportsPage = lazy(
  () => import("./modules/secreports/SecurityReports"),
);
const CrowdSecPage = lazy(() => import("./modules/crowdsec/CrowdSec"));
const IntrusionPage = lazy(() => import("./modules/crowdsec/Intrusion"));
const RightSizing = lazy(() => import("./modules/rightsizing/RightSizing"));
const CostPage = lazy(() => import("./modules/costs/Cost"));
const CloudPage = lazy(() => import("./modules/cloud/Cloud"));
const Import = lazy(() => import("./modules/imports/Import"));
const Alerts = lazy(() => import("./modules/alerts/Alerts"));
const ChannelDeliveries = named(
  () => import("./modules/alerts/Alerts"),
  "ChannelDeliveries",
);
const ChatOps = lazy(() => import("./modules/chatops/ChatOps"));
const Channels = named(() => import("./modules/alerts/Alerts"), "Channels");
const Sources = named(() => import("./modules/notify/Sources"), "Sources");
const Events = named(() => import("./modules/notify/Events"), "Events");
const Routes = named(() => import("./modules/notify/Routes"), "Routes");
const Subscribers = named(
  () => import("./modules/notify/Subscribers"),
  "Subscribers",
);
const NotificationSettings = named(
  () => import("./modules/notify/NotifySettings"),
  "NotificationSettings",
);
const Templates = named(
  () => import("./modules/notify/Templates"),
  "Templates",
);
const WorkspaceHome = lazy(() => import("./modules/workspaces/WorkspaceHome"));
const WorkspaceFolders = lazy(() => import("./modules/workspaces/Folders"));
const WorkspaceTrash = lazy(() => import("./modules/workspaces/Trash"));
const WorkspaceSettings = lazy(() => import("./modules/workspaces/Settings"));
const Triggers = lazy(() => import("./modules/triggers/Triggers"));
const Workers = lazy(() => import("./modules/workers/Workers"));
const ServiceLogs = lazy(() => import("./modules/workers/ServiceLogs"));
const Versions = lazy(() => import("./modules/delivery/Versions"));
const Promotions = lazy(() => import("./modules/delivery/Promotions"));
const DeliverySettings = lazy(
  () => import("./modules/delivery/DeliverySettings"),
);
// Runs shared by public link open without the workspace.
const SharedRun = lazy(() => import("./modules/delivery/SharedRun"));
const StartPage = lazy(() => import("./modules/start/StartPage"));
const StartWall = lazy(() => import("./modules/start/Wall"));
// The Wiki carries every page of the documentation, so it loads on first use.
const Wiki = lazy(() => import("./modules/wiki/Wiki"));
// Runbooks read step text with the Wiki's Markdown reader, so they load
// on first use too.
const Runbooks = lazy(() => import("./modules/runbooks/Runbooks"));
const ChangeCalendar = lazy(() => import("./modules/changes/ChangeCalendar"));
const RecentChanges = lazy(() => import("./modules/changes/RecentChanges"));
// Observe pages load on first use; Explore and the panels pull in Monaco,
// uPlot and Apache Arrow, which stay out of the main bundle.
const ObserveExplore = lazy(() => import("./modules/observe/pages/Explore"));
const ObserveMetrics = lazy(
  () => import("./modules/observe/pages/MetricsBrowser"),
);
const ObserveLogs = lazy(() => import("./modules/observe/pages/LogsBrowser"));
const ObserveTraces = lazy(() => import("./modules/observe/pages/Traces"));
const ObserveProfiles = lazy(() => import("./modules/observe/pages/Profiles"));
const ObserveRules = lazy(() => import("./modules/observe/pages/AlertRules"));
const ObserveSilences = lazy(() => import("./modules/observe/pages/Silences"));
const ObserveMigration = lazy(
  () => import("./modules/observe/pages/GrafanaMigration"),
);
const ObservePolicies = lazy(
  () => import("./modules/observe/pages/NotificationPolicies"),
);
const DeliveryMetrics = lazy(
  () => import("./modules/deliverymetrics/DeliveryMetrics"),
);
const CIPipelines = lazy(() => import("./modules/cipipelines/CIPipelines"));
const Errors = lazy(() => import("./modules/errors/Errors"));
const WebAnalytics = lazy(() => import("./modules/webanalytics/WebAnalytics"));
const BusinessCompanies = lazy(() => import("./modules/business/Companies"));
const BusinessDeals = lazy(() => import("./modules/business/Deals"));
const BusinessFollowUps = lazy(() => import("./modules/business/FollowUps"));
const BusinessPlaybooks = lazy(() => import("./modules/business/Playbooks"));
const BusinessReports = lazy(() => import("./modules/business/Reports"));
const BusinessRelated = lazy(() => import("./modules/business/Related"));
const BusinessDirectory = lazy(() => import("./modules/business/Directory"));
const BusinessMyPage = lazy(() => import("./modules/business/MyPage"));
const BusinessLeave = lazy(() => import("./modules/business/Leave"));
const BusinessJoining = lazy(() => import("./modules/business/Joining"));
const BusinessTimeSheets = lazy(() => import("./modules/business/TimeSheets"));
const BusinessEquipment = lazy(() => import("./modules/business/Equipment"));
const BusinessPapers = lazy(() => import("./modules/business/Papers"));
const BusinessContracts = lazy(() => import("./modules/business/Contracts"));
const BusinessQuotes = lazy(() => import("./modules/business/Quotes"));
const BusinessServices = lazy(() => import("./modules/business/Services"));
const BusinessPurchasing = lazy(() => import("./modules/business/Purchasing"));
const BusinessStock = lazy(() => import("./modules/business/Stock"));
const BusinessExpenses = lazy(() => import("./modules/business/Expenses"));
const BusinessInvoices = lazy(() => import("./modules/business/Invoices"));
const BusinessMargin = lazy(() => import("./modules/business/Margin"));
const BusinessBudgets = lazy(() => import("./modules/business/Budgets"));
const BusinessPersonalData = lazy(
  () => import("./modules/business/PersonalData"),
);
const AdvertisingOverview = lazy(
  () => import("./modules/advertising/Overview"),
);
const AdvertisingCampaigns = lazy(
  () => import("./modules/advertising/Campaigns"),
);
const AdvertisingCreate = lazy(() => import("./modules/advertising/Create"));
const AdvertisingLibrary = lazy(() => import("./modules/advertising/Library"));
const AdvertisingResearch = lazy(
  () => import("./modules/advertising/Research"),
);
const AdvertisingBrands = lazy(() => import("./modules/advertising/Brands"));
const AdvertisingQueue = lazy(() => import("./modules/advertising/Queue"));
const AdvertisingReports = lazy(() => import("./modules/advertising/Reports"));
const AdvertisingInsights = lazy(
  () => import("./modules/advertising/Insights"),
);
const AdvertisingRules = lazy(() => import("./modules/advertising/Rules"));
const AdvertisingConnections = lazy(
  () => import("./modules/advertising/Connections"),
);
const NetworkQuality = lazy(
  () => import("./modules/netquality/NetworkQuality"),
);
const ObserveSLOs = lazy(() => import("./modules/observe/pages/SLOs"));
const ObserveSources = lazy(
  () => import("./modules/observe/pages/DataSources"),
);
const ObserveIngestion = lazy(
  () => import("./modules/observe/pages/Ingestion"),
);
const ObserveStorage = lazy(
  () => import("./modules/observe/pages/TelemetryStorage"),
);
const ObserveCorrelations = lazy(
  () => import("./modules/observe/pages/Correlations"),
);
const ObserveSnapshots = lazy(
  () => import("./modules/observe/pages/Snapshots"),
);
const ObserveQueryLibrary = lazy(
  () => import("./modules/observe/pages/QueryLibrary"),
);
// bootRead reads a start-up endpoint within 10 seconds, returning its
// status on failure so a signed-out answer is told apart from an outage.
async function bootRead<T>(
  path: string,
): Promise<
  { ok: true; data: T } | { ok: false; status: number; maintenance: boolean }
> {
  const res = await fetch("/api" + path, {
    credentials: "same-origin",
    headers: { "X-WMI-Request": "1" },
    signal: AbortSignal.timeout(10000),
  });
  if (!res.ok)
    return {
      ok: false,
      status: res.status,
      // Core is updating its database before it starts (pgmaint).
      maintenance: res.headers.get("X-WMI-Maintenance") === "1",
    };
  return { ok: true, data: (await res.json()) as T };
}

const bootReason = (e: unknown) =>
  e instanceof DOMException && e.name === "TimeoutError"
    ? "no answer within 10 seconds"
    : e instanceof TypeError
      ? "it cannot be reached"
      : message(e);

// landingPages are what the start page preference opens.
const landingPages = {
  overview: "Overview",
  dashboard: "Dashboard",
  start: "Start",
} as const;
export default function App() {
  const [account, setUser] = useState<User | null>(null),
    // Installed plugins add pages to Integrations; pluginRoute is the open one.
    [plugins, setPlugins] = useState<InstalledPlugin[]>([]),
    [pluginRoute, setPluginRoute] = useState(pluginFromLocation),
    // The tabs the open plugin's connection offers, for its own area.
    [tabsOffered, setTabsOffered] = useState<{ id: string; tabs: string[] }>(),
    [setup, setSetup] = useState(false),
    // Set only by a read-only demo or the sample data view (docs/DEMO.md).
    [demo, setDemo] = useState<DemoStatus | null>(null),
    [ready, setReady] = useState(false),
    // maintenance is set while Core updates its database before starting.
    [maintenance, setMaintenance] = useState<Maintenance | null>(null),
    // reconnecting is set while WeManageIt does not answer at start-up.
    [reconnecting, setReconnecting] = useState<{
      attempt: number;
      wait: number;
      reason: string;
    } | null>(null),
    [detail, setDetail] = useState<Detail | null>(detailFromLocation),
    // The Wiki opens over the current page, which stays as it was.
    [wiki, setWiki] = useState<WikiRoute | null>(wikiFromLocation),
    // The address when it names no page: Page Not Found shows instead.
    [missing, setMissing] = useState<string | null>(missingRoute),
    [page, setPage] = useState<Page>(() => {
      const d = detailFromLocation();
      return d ? detailParents[d.kind] : pageFromLocation();
    }),
    [area, setArea] = useState<WorkspaceArea>(() => {
      const d = detailFromLocation();
      const p = d ? detailParents[d.kind] : pageFromLocation();
      // Reloading keeps the workspace the page was open in.
      return placeOf(history.state).area ?? homeOf(p, location.hash);
    }),
    [stacks, setStacks] = useState<Stack[]>([]),
    [stacksLoaded, setStacksLoaded] = useState(false),
    [findingFocus, setFindingFocus] = useState<FindingFocus>(),
    [backupServer, setBackupServer] = useState<string>(),
    // backupTab opens Backups on a tab, from WeRecoverIt's Server page.
    [backupTab, setBackupTab] = useState<"policies" | "repositories">(),
    [environments, setEnvironments] = useState<Environment[]>([]),
    [selected, setSelected] = useState(""),
    [settings, setSettings] = useState<General>({
      instanceName: "WeManageIt",
      refreshSeconds: 15,
      allowContainerRemoval: false,
    }),
    [error, setError] = useState(""),
    // The Add Environment form: true, or "kubernetes" to open it on a
    // cluster's choice.
    [connect, setConnect] = useState<boolean | "kubernetes">(false),
    [mobile, setMobile] = useState(false),
    [narrow, setNarrow] = useState(
      () => window.matchMedia("(max-width: 800px)").matches,
    ),
    [refreshing, setRefreshing] = useState(false),
    [terminal, setTerminal] = useState<TerminalRequest | null>(null),
    [cluster, setCluster] = useState(""),
    [containerQuery, setContainerQuery] = useState(""),
    // Automation workspaces (not product areas): the selected one scopes
    // Actions, Procedures, Schedules and the workspace pages.
    [automation, setAutomation] = useState<Workspace[]>([]),
    [invitations, setInvitations] = useState<Invitation[]>([]),
    [workspaceId, setWorkspaceId] = useState(""),
    [homeFolder, setHomeFolder] = useState<string>(),
    [openAction, setOpenAction] = useState(""),
    [openSession, setOpenSession] = useState(""),
    // Websites the user administers or is a member of; one is selected.
    [sites, setSites] = useState<Site[]>([]),
    // File Sharing: whether the person manages shares (the right, or a
    // Manage grant) and whether they hold any grant, for the File Share
    // link in the account menu.
    [fileSharing, setFileSharing] = useState({ manage: false, shares: 0 }),
    // recoveryAccess: a person who is not an administrator holds a Recovery
    // right (docs/RECOVERY.md#rights).
    [recoveryAccess, setRecoveryAccess] = useState(false),
    // iacAccess: a person who is not an administrator holds an
    // infrastructure-as-code right (docs/IAC.md#rights).
    [iacAccess, setIacAccess] = useState(false),
    [siteId, setSiteId] = useState(""),
    // The content file to open, from the onboarding report.
    [contentFile, setContentFile] = useState(""),
    // The search page's query and time range, from #Search?q=….
    [searchRoute, setSearchRoute] = useState(() =>
      parseSearchHash(location.hash),
    ),
    // Settings' link, #settings/<category>?card=…, which it reads itself.
    [settingsLink, setSettingsLink] = useState(() => location.hash),
    // The signed-in person's tenancy (docs/TENANTS.md): undefined while it
    // loads, null where Core gives none (then this is the platform).
    [tenancy, setTenancy] = useState<TenancyMe | null | undefined>();
  const { settings: aiSettings } = useAISettings(workspaceId || undefined);
  const {
    checks,
    health,
    failures,
    monitor: healthMonitor,
  } = useEnvironmentHealth(settings);
  // The workspace is the platform's: someone choosing a tenant, or acting
  // in a tenant other than the platform, sees the tenant pages instead, and
  // the workspace stays signed out (it loads nothing) meanwhile.
  const tenantView =
    !!account &&
    (tenancy === undefined ||
      !!tenancy?.choosing ||
      (!!tenancy?.current && tenancy.current.id !== 1));
  const user = tenantView ? null : account;
  useEffect(() => {
    if (!account) {
      setTenancy(undefined);
      return;
    }
    let live = true;
    void (async () => {
      // An invitation opened before signing in is joined now.
      const token = pendingInvitation();
      if (token) {
        keepInvitation("");
        try {
          const r = await api<{ slug: string }>(
            "/tenancy/invitations/join",
            "POST",
            { token },
          );
          await enterTenant(r.slug);
          return;
        } catch (e) {
          setError(message(e));
        }
      }
      const t = await loadTenancy();
      if (live) setTenancy(t);
    })();
    return () => {
      live = false;
    };
  }, [account?.id]);
  // The edition Core runs (lib/edition): a standalone app shows only the
  // pages of the modules it serves, under its own name.
  const edition = useEdition(),
    standalone = isStandalone(edition);
  // home is where this person starts, and where Overview leads in a
  // standalone app, which has no Overview of its own.
  const home = editionHome(edition, user?.role === "admin", (p) =>
    adminPages.includes(p),
  );
  const homeRef = useRef(home);
  homeRef.current = home;
  // The hash on screen, so leaving Settings can be undone when it asks.
  const shownHash = useRef(location.hash);
  const lastPages = useRef<Partial<Record<WorkspaceArea, Page>>>({});
  // retryNow ends the wait before the next start-up attempt.
  const retryNow = useRef<() => void>(() => {});
  // Scroll positions of list pages, restored when a resource page closes.
  const scrolls = useRef<Partial<Record<Page, number>>>({});
  // The sidebar opens a page at its main screen, also the page on screen:
  // visit draws that one anew, and afresh says the next address is such a
  // choice.
  const [visit, setVisit] = useState(0),
    afresh = useRef(false);
  function restart(p: Page) {
    delete scrolls.current[p];
    forgetScroll();
    setVisit((v) => v + 1);
  }
  useEffect(() => {
    if (!visit) return;
    // The page that went kept its scroll position on the way out.
    forgetScroll();
    window.scrollTo(0, 0);
  }, [visit]);
  const pageRef = useRef(page);
  pageRef.current = page;
  // What hash navigation needs to place a plugin's page in an area (App's
  // state as of the last render).
  const placing = useRef<{
    plugins: InstalledPlugin[];
    area: WorkspaceArea;
    available: WorkspaceArea[];
  }>({ plugins: [], area: "Overview", available: [] });
  // Date and time preferences follow the account (lib/datetime-sync.ts):
  // read at sign-in, and a change draws every page again.
  useDateTimePrefs();
  useEffect(() => {
    if (user) void loadDateTimePrefs();
  }, [user?.id]);
  // The assistant's conversation and running reply belong to the person
  // signed in: another person, or no one, starts from nothing.
  useEffect(() => bindAssistantUser(user?.id ?? ""), [user?.id]);
  // Sections the person hid (lib/sections.ts). A sign-in on this page
  // reads them here; a page that opened signed in had them from /me.
  const sectionView = useSectionView();
  const openedViews = useOpenViews();
  const started = useOnboarding();
  useEffect(() => {
    if (!user) return;
    if (user.sections) setSectionView(user.sections);
    else
      void api<SectionView>("/me/sections")
        .then(setSectionView)
        .catch(() => {});
    // Quick Access comes with /me too (lib/quickaccess.ts).
    if (user.quickAccess) setQuickAccess(user.quickAccess);
    else void loadQuickAccess().catch(() => {});
  }, [user?.id]);
  // A change to Quick Access in another tab, window or the desktop app
  // reaches this one through the live change stream (lib/live.ts), which
  // carries the path written, never data; while the stream is down it
  // polls. Only signed-in people subscribe.
  useLive(["api:/me/quick-access"], () => loadQuickAccess(), {
    enabled: !!user && user.kind !== "share",
  });
  // The open page's title gets the Quick Access star, and a resource page's
  // the resource's own; the Wiki and Page Not Found have none.
  // A Work project has its own star.
  useStarPage(
    user && !detail && !wiki && !missing && !isProjectPage(page) ? page : null,
  );
  const openItem = detail ? detailItem(detail) : null;
  useStarItem(user && !wiki ? openItem : null);
  // How long each page takes to show its data, kept in this browser
  // (lib/pagetiming.ts; Settings, Performance).
  usePageTiming(
    !user || missing
      ? null
      : wiki
        ? "Wiki"
        : detail
          ? "Resource page: " + detail.kind
          : page,
  );
  // A sign-in's ?auth= outcome is spent once someone is signed in; link
  // outcomes are shown, then removed, by Account & security.
  useEffect(() => {
    if (
      user &&
      !isLinkOutcome(new URLSearchParams(location.search).get("auth"))
    )
      clearAuthOutcome();
  }, [user]);
  // The first entry keeps its workspace too (lib/place.ts).
  useEffect(() => history.replaceState({ area }, ""), []);
  useEffect(() => {
    const navigate = () => {
      // Back, Forward or a link away from a Settings category with unsaved
      // changes asks first; staying puts the address back.
      const next = location.hash,
        back = shownHash.current,
        fresh = afresh.current;
      afresh.current = false;
      // Elsewhere, a page holding unsaved input (lib/leave-guard) asks before
      // another page opens; moves within the page are its own to ask about.
      const leavesPage =
        pageRef.current !== "Settings" &&
        hasUnsaved() &&
        back.split("?")[0] !== next.split("?")[0];
      if (
        (pageRef.current === "Settings" && leavesSettings(back, next)) ||
        leavesPage
      )
        return leave(
          () => {
            shownHash.current = next;
            apply(fresh);
          },
          () => history.pushState(null, "", back),
        );
      shownHash.current = next;
      apply(fresh);
      setHere(next);
    };
    const apply = (fresh: boolean) => {
      setSettingsLink(location.hash);
      const w = wikiFromLocation();
      setWiki(w);
      setMobile(false);
      if (w) return void placeHere("Overview");
      const d = detailFromLocation();
      setPluginRoute(pluginFromLocation());
      if (d) {
        setDetail(d);
        // A direct link opens its list page underneath; an open list stays.
        if (
          pageAreas[pageRef.current as Exclude<Page, "Settings">] !==
          "Infrastructure"
        )
          setPage(detailParents[d.kind]);
        setArea(placeHere("Infrastructure"));
        return;
      }
      const next = pageFromLocation();
      if (fresh && next === pageRef.current) restart(next);
      setMissing(missingRoute());
      setDetail((open) => {
        if (open && next === pageRef.current) {
          const y = scrolls.current[next] ?? 0;
          requestAnimationFrame(() => window.scrollTo(0, y));
        }
        return null;
      });
      setPage(next);
      if (next === "Search") setSearchRoute(parseSearchHash(location.hash));
      if (next === "Plugin") setArea(placeHere(pluginHome()));
      else if (next !== "Settings") {
        const shown = placeHere(homeOf(next, location.hash));
        setArea(shown);
        if (livesIn(next, shown)) lastPages.current[shown] = next;
      }
    };
    window.addEventListener("popstate", navigate);
    window.addEventListener("hashchange", navigate);
    return () => {
      window.removeEventListener("popstate", navigate);
      window.removeEventListener("hashchange", navigate);
    };
  }, []);
  // The desktop app's links name what its sidebar chose:
  // #Actions?workspace=<id>&script=<id> opens Scripts in that Automation
  // workspace (at that script when given), and #Content, #Code or #Preview
  // with ?site=<id> opens that page for that Website.
  useEffect(() => {
    function fromHash() {
      const [hashPage, query] = location.hash.slice(1).split("?");
      if (!query) return;
      const name = decodeURIComponent(hashPage);
      const q = new URLSearchParams(query);
      if (name === "Actions") {
        history.replaceState(null, "", "#Actions");
        const ws = q.get("workspace");
        if (ws) setWorkspaceId(ws);
        setOpenAction(q.get("script") ?? "");
        return;
      }
      const site = q.get("site");
      if (["Content", "Code", "Preview"].includes(name) && site) {
        history.replaceState(null, "", "#" + hashPage);
        setSiteId(site);
      }
    }
    fromHash();
    window.addEventListener("hashchange", fromHash);
    return () => window.removeEventListener("hashchange", fromHash);
  }, []);
  useEffect(() => {
    if (user && user.role !== "admin" && adminPages.includes(page))
      goTo("Overview");
  }, [user, page]);
  // A standalone app has no Overview: the address without a page, or one
  // naming Overview, opens the app's home in its place.
  useEffect(() => {
    if (!user || detail || wiki || page !== "Overview") return;
    if (pageServed(edition, "Overview")) return;
    const p = home as Exclude<Page, "Settings">;
    history.replaceState({ area: pageAreas[p] }, "", pageHash(p));
    shownHash.current = location.hash;
    setMissing(null);
    setPage(p);
    setArea(pageAreas[p]);
  }, [user, page, detail, wiki, edition, home]);
  useEffect(() => {
    if (user?.role !== "admin" || !serves(edition, "plugins")) {
      setPlugins([]);
      return;
    }
    const load = () =>
      void api<InstalledPlugin[]>("/plugins")
        .then(setPlugins)
        .catch(() => setPlugins([]));
    load();
    window.addEventListener("wmi-plugins-changed", load);
    return () => window.removeEventListener("wmi-plugins-changed", load);
  }, [user?.id, user?.role]);
  useEffect(() => {
    const media = window.matchMedia("(max-width: 800px)");
    const update = () => setNarrow(media.matches);
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  // The window's title names the open page (and resource), then the
  // instance. The Wiki sets its own while open.
  const pluginTitle =
    page === "Plugin" && pluginRoute
      ? plugins.find((p) => p.id === pluginRoute.id)?.manifest.page?.title
      : undefined;
  const detailName = !detail
    ? undefined
    : detail.kind === "server"
      ? environments.find((e) => e.id === detail.environment)?.name
      : detail.kind === "stack"
        ? stacks.find((s) => s.id === detail.stack)?.name
        : detail.kind === "container"
          ? detail.container
          : detail.kind === "workload"
            ? detail.name
            : detail.kind === "pod"
              ? detail.pod
              : undefined;
  // Pin This View sits beside the star, and on resource pages, whenever
  // the open page keeps a view in its link (lib/pinview.ts decides).
  usePinView(
    user && !wiki && !missing && page !== "Settings" && page !== "Plugin"
      ? { detailName }
      : null,
  );
  // Page Not Found and the welcome page lead to the person's start page:
  // Overview, or the dashboard they or an administrator chose (Dashboard
  // preferences).
  const [startPage, setStartPage] = useState<
    "Overview" | "Dashboard" | "Start"
  >("Overview");
  useEffect(() => {
    // Without dashboards (a standalone app) the start page is the app's own.
    if (!user || !(missing || page === "Welcome")) return;
    if (!serves(currentEdition(), "dashboards")) return;
    loadDashboardPreferences()
      .then((p) => setStartPage(landingPages[p.startPage] ?? "Overview"))
      .catch(() => undefined);
  }, [user?.id, missing, page === "Welcome"]);
  // Every other move (a link in the app, the sidebar, a detail) writes the
  // address first, so it is read again once the route changes.
  useEffect(() => {
    setMissing(missingRoute());
  }, [page, detail, wiki, pluginRoute]);
  // The instance's name ends the window's title; a standalone app whose
  // instance keeps the default name shows the app's own.
  const instanceName =
    settings.instanceName &&
    !(standalone && settings.instanceName === "WeManageIt")
      ? settings.instanceName
      : edition.product;
  useEffect(() => {
    if (!user || wiki) return;
    const parts = missing
      ? ["Page Not Found", instanceName]
      : [detailName, pluginTitle ?? pageTitle(page), instanceName].filter(
          Boolean,
        );
    document.title = parts.join(" · ");
  }, [user, wiki, missing, page, detailName, pluginTitle, instanceName]);
  // What the way back to this page is called (lib/place.ts).
  const hereTitle = wiki
    ? "Wiki"
    : detailName || (pluginTitle ?? pageTitle(page));
  useEffect(
    () => setHere(location.hash, hereTitle),
    [page, detail, wiki, pluginRoute, hereTitle],
  );
  // The mobile navigation drawer: opening it moves focus to its first item,
  // Tab and Shift+Tab stay inside it, Escape or the backdrop closes it, and
  // closing it returns focus to the menu button.
  const menuButton = useRef<HTMLButtonElement>(null);
  // The top bar stays one row: items give way as it narrows (headerFit).
  const [topbar, setTopbar] = useState<HTMLElement | null>(null);
  useHeaderFit(topbar);
  const navDrawer = useRef<HTMLElement>(null);
  const drawerWasOpen = useRef(false);
  useEffect(() => {
    if (mobile) {
      drawerWasOpen.current = true;
      navDrawer.current?.querySelector<HTMLElement>("nav button")?.focus();
      const onKey = (e: KeyboardEvent) => {
        if (e.defaultPrevented) return;
        if (e.key === "Tab") {
          // Only the drawer, while the rest of the page is inert under it.
          if (
            navDrawer.current &&
            window.matchMedia("(max-width: 800px)").matches
          )
            keepTabWithin(navDrawer.current, e);
          return;
        }
        if (e.key !== "Escape") return;
        e.preventDefault();
        setMobile(false);
      };
      document.addEventListener("keydown", onKey);
      return () => document.removeEventListener("keydown", onKey);
    }
    if (!drawerWasOpen.current) return;
    drawerWasOpen.current = false;
    const active = document.activeElement;
    if (
      narrow &&
      (!active ||
        active === document.body ||
        navDrawer.current?.contains(active))
    )
      menuButton.current?.focus();
  }, [mobile]);
  // initialise reads whether setup is needed and who is signed in. Each
  // read gives up after 10 seconds; while Core does not answer, or answers
  // with a server error, it tries again with growing waits and the boot
  // screen says it is reconnecting, instead of "Opening your workspace…"
  // forever. Only 401 or 403 from /me means signed out.
  async function initialise() {
    setError("");
    for (let attempt = 1; ; attempt++) {
      try {
        const status = await bootRead<
          {
            setupRequired: boolean;
            demo?: DemoStatus;
          } & EditionStatus
        >("/auth/status");
        if (!status.ok && status.maintenance) {
          setMaintenance((await readMaintenance()) ?? { active: true });
          return;
        }
        if (!status.ok)
          throw new Error(
            `${currentEdition().product} answered ${status.status}`,
          );
        // Before anyone signs in, Core names its edition (docs/EDITIONS.md).
        setEdition(editionFromStatus(status.data));
        setDemo(status.data.demo ?? null);
        setSetup(status.data.setupRequired);
        if (!status.data.setupRequired) {
          const me = await bootRead<User>("/me");
          // A Share User's home is the File Share page, never this app.
          if (me.ok && me.data.kind === "share") {
            location.replace(me.data.home || "/files/");
            return;
          }
          // Hidden sections and the collapsed sidebar come with /me, so the
          // first drawing is already right (lib/sections.ts).
          if (me.ok) {
            if (me.data.sections) setSectionView(me.data.sections);
            setUser(me.data);
          } else if (me.status === 401 || me.status === 403) setUser(null);
          else
            throw new Error(
              `${currentEdition().product} answered ${me.status}`,
            );
        }
        setReconnecting(null);
        setReady(true);
        return;
      } catch (e) {
        const wait = Math.min(30, 2 ** Math.min(attempt, 5));
        setReconnecting({ attempt, wait, reason: bootReason(e) });
        await new Promise<void>((resolve) => {
          const t = setTimeout(resolve, wait * 1000);
          retryNow.current = () => {
            clearTimeout(t);
            resolve();
          };
        });
      }
    }
  }
  useEffect(() => {
    void initialise();
    const expired = () => {
      setUser(null);
      setSetup(false);
      setEnvironments([]);
      setSelected("");
      setPage("Overview");
      setArea("Overview");
      lastPages.current = {};
      history.replaceState(
        { area: "Overview", from: null },
        "",
        location.pathname + location.search,
      );
    };
    window.addEventListener("session-expired", expired);
    // Core restarted into a database update while this page was open.
    const maintaining = () =>
      void readMaintenance().then((m) => m?.active && setMaintenance(m));
    window.addEventListener(maintenanceEvent, maintaining);
    return () => {
      window.removeEventListener("session-expired", expired);
      window.removeEventListener(maintenanceEvent, maintaining);
    };
  }, []);
  // This browser's push registration stays current (lib/push.ts).
  useEffect(() => {
    if (user?.id) void refreshDevice();
  }, [user?.id]);
  // fresh checks every environment's health now; the timer checks only what
  // is due. Neither waits for the answers (lib/healthpoll.ts).
  async function refresh(fresh = true) {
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
      // A Server's health comes from its containers, which a standalone
      // app without them does not read.
      const checked = serves(edition, "containers") ? envs : [];
      healthMonitor.configure(healthOptions(s));
      healthMonitor.check(
        checked.map((e) => e.id),
        fresh,
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setRefreshing(false);
    }
  }
  // The page cache holds one person's reads, per Automation workspace; a
  // changed role starts afresh (lib/pagecache.ts). Set while rendering, so
  // pages, whose effects run before this component's, read in the right
  // scope; it does nothing when the scope is unchanged.
  setCacheScope(user ? user.id + ":" + user.role : "", workspaceId);
  // Client errors are reported to Core only while someone is signed in.
  useEffect(() => setReportingSignedIn(!!user), [user]);
  // An AI client's consent page, or a connected app's approval page, sent
  // the person here to sign in: back to it.
  useEffect(() => {
    if (!user) return;
    const back =
      takeConsentReturn() || takeAppReturn() || takeSiteSignInReturn();
    if (back) location.assign(back);
  }, [user]);
  useEffect(() => {
    if (!user) return;
    void refresh();
  }, [user?.id]);
  useEffect(() => {
    if (!user) return;
    return poll(() => refresh(false), settings.refreshSeconds * 1000);
  }, [user?.id, settings.refreshSeconds]);
  // What one person saw is dropped when they sign out.
  useEffect(() => () => healthMonitor.stop(), [user?.id]);
  const siteKey = (id: string) => "wmi.website." + id;
  async function loadSites(prefer?: string) {
    if (!user || !serves(edition, "websites")) return;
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
  }, [user?.id, edition]);
  useEffect(() => {
    if (!user || !serves(edition, "fileshare")) return;
    fetch("/files-api/me", { credentials: "same-origin" })
      .then((r) => (r.ok ? r.json() : null))
      .then(
        (
          me: {
            manage: boolean;
            shares: unknown[];
            user?: { kind: string };
          } | null,
        ) => {
          // A Share User who signed in here goes to the File Share page.
          if (me?.user?.kind === "share") location.replace("/files/");
          setFileSharing({
            manage: !!me?.manage,
            shares: me?.shares?.length ?? 0,
          });
        },
      )
      .catch(() => setFileSharing({ manage: false, shares: 0 }));
  }, [user?.id]);
  useEffect(() => {
    setRecoveryAccess(false);
    if (!user || user.role === "admin" || !serves(edition, "recovery")) return;
    api("/recovery/overview")
      .then(() => setRecoveryAccess(true))
      .catch(() => setRecoveryAccess(false));
  }, [user?.id, edition]);
  useEffect(() => {
    setIacAccess(false);
    if (!user || user.role === "admin" || !serves(edition, "iac")) return;
    api("/iac/overview")
      .then(() => setIacAccess(true))
      .catch(() => setIacAccess(false));
  }, [user?.id, edition]);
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
    // A standalone app has no Automation workspaces.
    if (!user || !serves(edition, "workspaces")) return;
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
  useEffect(() => {
    if (!user || user.role !== "admin" || !detail) return;
    // Stack and container pages need stacks; an app without them shows
    // Not Included in their place instead.
    if (detail.kind === "server") return;
    if (!serves(currentEdition(), "stacks")) return setStacksLoaded(true);
    void api<Stack[]>("/stacks")
      .then(setStacks)
      .catch(() => {})
      .finally(() => setStacksLoaded(true));
  }, [user?.id, detail?.kind, detail?.kind === "stack" ? detail.stack : ""]);
  useEffect(() => {
    if (!user || !detail) return;
    const title =
      detail.kind === "server"
        ? environments.find((e) => e.id === detail.environment)?.name
        : detail.kind === "stack"
          ? stacks.find((s) => s.id === detail.stack)?.name
          : detail.kind === "container"
            ? detail.container
            : detail.kind === "workload"
              ? detail.name
              : detail.kind === "pod"
                ? detail.pod
                : undefined;
    if (title)
      recordVisit(user.id, {
        hash: detailHash({ ...detail, tab: "overview" } as Detail).slice(1),
        title,
        kind: detail.kind[0].toUpperCase() + detail.kind.slice(1),
        context:
          detail.kind === "stack"
            ? environments.find(
                (e) =>
                  e.id ===
                  stacks.find((s) => s.id === detail.stack)?.environmentId,
              )?.name
            : detail.kind === "container"
              ? environments.find((e) => e.id === detail.environment)?.name
              : undefined,
      });
  }, [user?.id, detail, environments.length, stacks.length]);
  useEffect(() => {
    // Settings records its categories itself.
    if (user && page !== "Overview" && page !== "Settings" && !detail)
      recordVisit(user.id, {
        hash: page,
        title: pageTitle(page),
        kind: areaTitle(pageAreas[page]),
      });
  }, [user?.id, page, detail]);
  // A help text with no topic of its own links to the open page's guide.
  useEffect(() => setHelpPage(page), [page]);
  // Compact tables and other view choices are the signed-in person's.
  useEffect(() => setViewer(user?.id ?? ""), [user?.id]);
  // People who chose it start on their dashboard after signing in.
  useEffect(() => {
    if (!user || location.hash || !pageServed(edition, "Dashboard")) return;
    loadDashboardPreferences()
      .then((p) => {
        const first = landingPages[p.startPage];
        if (first && first !== "Overview" && !location.hash) goTo(first);
      })
      .catch(() => undefined);
  }, [user?.id]);
  // guarded runs a navigation away from Settings once its unsaved changes
  // are discarded (Settings asks), and from any other page holding unsaved
  // input once that page has asked; otherwise it runs at once.
  function guarded(fn: () => void) {
    if (pageRef.current === "Settings" || hasUnsaved()) leave(fn);
    else fn();
  }
  // openSettings opens a Settings category, and a card in it, or the
  // person's default category. Within the same category it only moves to
  // the card, so it asks nothing.
  function openSettings(category = "", card?: string) {
    const hash = category ? settingsHash(category, card) : pageHash("Settings");
    const show = () => {
      setWiki(null);
      setDetail(null);
      setPage("Settings");
      setMobile(false);
      if (location.hash !== hash) history.pushState(null, "", hash);
      shownHash.current = hash;
      setSettingsLink(hash);
    };
    if (
      pageRef.current === "Settings" &&
      leavesSettings(shownHash.current, hash)
    )
      leave(show);
    else show();
  }
  // settingsNavigate is Settings moving between its own categories, once
  // it has asked about unsaved changes; replace corrects the address
  // without a history entry.
  function settingsNavigate(hash: string, replace = false) {
    if (replace) history.replaceState(null, "", hash);
    else if (location.hash !== hash) history.pushState(null, "", hash);
    shownHash.current = hash;
    setSettingsLink(hash);
  }
  // openDetail opens a resource's page over its list, remembering where the
  // list was scrolled.
  function openDetail(d: Detail) {
    guarded(() => openDetailNow(d));
  }
  function openDetailNow(d: Detail) {
    setWiki(null);
    if (!detail) scrolls.current[page] = window.scrollY;
    const hash = detailHash(d);
    if (location.hash !== hash) history.pushState(null, "", hash);
    setDetail(d);
    if (pageAreas[page as Exclude<Page, "Settings">] !== "Infrastructure")
      setPage(detailParents[d.kind]);
    setArea(placeHere("Infrastructure"));
    setMobile(false);
    window.scrollTo(0, 0);
  }
  const openContainer = (environment: string, container: string) =>
    openDetail({ kind: "container", environment, container, tab: "overview" });
  // Tabs replace the location rather than adding history entries.
  function detailTab(tab: string) {
    if (!detail) return;
    const d = { ...detail, tab } as Detail;
    guarded(() => {
      history.replaceState(null, "", detailHash(d));
      setDetail(d);
    });
  }
  // openPlugin opens an installed plugin's page: in inArea, else where the
  // person is.
  function openPlugin(
    id: string,
    tab = "",
    inArea?: WorkspaceArea,
    connection?: string,
  ) {
    guarded(() => openPluginNow(id, tab, inArea, connection));
  }
  // The sidebar opens a plugin's page, or a tab of its area, from its start.
  function pluginFromNav(
    id: string,
    tab: string,
    inArea: WorkspaceArea,
    connection?: string,
  ) {
    guarded(() => {
      if (
        page === "Plugin" &&
        pluginRoute?.id === id &&
        (!tab || tab === ownTab?.id)
      )
        restart("Plugin");
      openPluginNow(id, tab, inArea, connection);
    });
  }
  // placeHere is the area the address on screen shows in: the one its
  // history entry keeps, else where the person is (lib/place.ts). It writes
  // the answer to the entry, with the way back, so Back finds it.
  function placeHere(home: WorkspaceArea): WorkspaceArea {
    const kept = placeOf(history.state);
    const { area, available } = placing.current;
    const shown = kept.area ?? opensIn(home, area, available);
    if (!kept.area)
      history.replaceState(
        { area: shown, from: cameFrom(location.hash, kept.from) },
        "",
      );
    return shown;
  }
  // pluginHome is the area whose sidebar lists the plugin the address names.
  function pluginHome(): WorkspaceArea {
    const { plugins, available } = placing.current,
      id = pluginFromLocation()?.id;
    return pluginArea(plugins.find((p) => p.id === id) ?? {}, available);
  }
  function openPluginNow(
    id: string,
    tab: string,
    inArea?: WorkspaceArea,
    connection?: string,
  ) {
    setWiki(null);
    setDetail(null);
    setPage("Plugin");
    setPluginRoute({ id, tab, ...(connection ? { connection } : {}) });
    const hash =
      pluginHash(id, tab) +
      (connection ? "?connection=" + encodeURIComponent(connection) : "");
    const moved = inArea ? { area: inArea, from: null } : null;
    if (location.hash !== hash) history.pushState(moved, "", hash);
    else history.replaceState(moved, "", hash);
    setArea(placeHere(pluginHome()));
    setMobile(false);
    window.scrollTo(0, 0);
  }
  // go opens a page in the workspace the person is in; goTo moves them, to
  // the page's own workspace or to one with its own tab of it.
  function go(p: Page) {
    openPage(p);
  }
  function goTo(p: Page, to?: WorkspaceArea) {
    openPage(p, to ?? homeOf(p));
  }
  function openPage(p: Page, moveTo?: WorkspaceArea, fresh = false) {
    if (p === "Settings") return openSettings();
    // A standalone app's home stands in for the Overview it does not have.
    const to =
      p === "Overview" && !pageServed(edition, p) ? homeRef.current : p;
    if (to === "Settings") return openSettings();
    guarded(() => goNow(to, moveTo && (to === p ? moveTo : homeOf(to)), fresh));
  }
  // Create Issue in Work's sidebar: the project it starts in, or closed.
  const [workCreate, setWorkCreate] = useState<string | null>(null);
  function goNow(
    p: Exclude<Page, "Settings">,
    moveTo?: WorkspaceArea,
    fresh = false,
  ) {
    if (fresh) {
      // Nothing another page handed this one, nor what was open on it.
      setContainerQuery("");
      setFindingFocus(undefined);
      setBackupServer(undefined);
      setBackupTab(undefined);
      setHomeFolder(undefined);
      setOpenAction("");
      setOpenSession("");
      setContentFile("");
      if (p === page) restart(p);
    }
    setWiki(null);
    setDetail(null);
    setMissing(null);
    setPage(p);
    // #Search alone is an empty search; openSearch carries a query.
    if (p === "Search") setSearchRoute({ q: "", from: "", to: "" });
    // A workspace's own tab of a page opens on that workspace.
    const hash =
        moveTo && copiedIn(moveTo, p) ? copyHash(moveTo, p) : pageHash(p),
      moves = !!moveTo && moveTo !== area;
    if (
      moves ||
      (fresh && (location.hash !== hash || holdsOpen(history.state))) ||
      location.hash.split("?")[0] !== hash.split("?")[0] ||
      (copiedIn(area, p) && areaOfHash(location.hash) !== areaOfHash(hash))
    )
      history.pushState(moves ? { area: moveTo, from: null } : null, "", hash);
    const shown = placeHere(pageAreas[p]);
    setArea(shown);
    if (livesIn(p, shown)) lastPages.current[shown] = p;
    shownHash.current = location.hash;
    window.dispatchEvent(new Event(routeEvent));
    setMobile(false);
  }
  // closeWiki returns to the page the Wiki was opened over.
  function closeWiki() {
    setWiki(null);
    const hash = detail
      ? detailHash(detail)
      : page === "Plugin" && pluginRoute
        ? pluginHash(pluginRoute.id, pluginRoute.tab)
        : pageHash(page);
    history.pushState(null, "", hash);
    window.scrollTo(0, 0);
  }
  // moveHome opens what is on screen in its own workspace: Open in
  // <Workspace>. Back returns to where it was open.
  function moveHome(to: WorkspaceArea) {
    guarded(() => {
      history.pushState({ area: to, from: null }, "", location.hash);
      setArea(to);
      if (!detail && page !== "Plugin" && livesIn(page, to))
        lastPages.current[to] = page;
    });
  }
  // openServer opens a Server's page on a tab, or on its overview when the
  // edition does not serve that tab.
  function openServer(id: string, tab = "overview") {
    if (environments.find((e) => e.id === id)?.kind === "kubernetes")
      return openCluster(id);
    openDetail({
      kind: "server",
      environment: id,
      tab: serverTabServed(currentEdition(), tab) ? tab : "overview",
    });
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
    builder: "Build runners",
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
    if (r.kind === "stack") return openStack(r.id);
    go(kindPages[r.kind]);
  }
  // openStack opens a Stack beside the list of Stacks.
  const openStack = (id: string) => guarded(() => openLink(stacksHash(id)));
  // openLink follows an in-app link (#monitor/…, #wiki/…, a page) the way
  // the address bar would.
  function openLink(hash: string) {
    if (!hash.startsWith("#")) return;
    history.pushState(null, "", hash);
    dispatchEvent(new PopStateEvent("popstate"));
    window.scrollTo(0, 0);
  }
  // openSearch opens the search page on a query.
  function openSearch(q: string) {
    guarded(() => openSearchNow(q));
  }
  function openSearchNow(q: string) {
    const route = { q, from: "", to: "" };
    setSearchRoute(route);
    setWiki(null);
    setDetail(null);
    setPage("Search");
    const hash = searchHash(route);
    if (location.hash !== hash) history.pushState(null, "", hash);
    const shown = placeHere("Overview");
    setArea(shown);
    if (shown === "Overview") lastPages.current.Overview = "Search";
    setMobile(false);
  }
  // Workspace items open on their editor's page, in their workspace.
  const itemPages: Record<string, Page> = {
    action: "Actions",
    flow: "Flows",
    app: "Apps",
    procedure: "Procedures",
    schedule: "Schedules",
    resource: "Connections",
    pipeline: "Pipelines",
    route: "HTTP routes",
  };
  const catalogKinds = new Set<string>([
    "environment",
    "repository",
    "checkout",
    "build",
    "builder",
    "sync",
    "automation",
    "registry",
    "webhook",
  ]);
  // openHit opens a search result of any type where it lives.
  function openHit(h: Hit) {
    const nav = h.nav ?? {};
    switch (h.type) {
      case "server":
        return openServer(h.id);
      case "container":
        return nav.environmentId
          ? openDetail({
              kind: "container",
              environment: nav.environmentId,
              container: nav.container || h.name,
              tab: "overview",
            })
          : go("Containers");
      case "stack":
        return openDetail({ kind: "stack", stack: h.id, tab: "overview" });
      case "service":
        return openDetail({
          kind: "stack",
          stack: nav.stackId || h.id.split("/")[0],
          tab: "overview",
        });
      case "website":
        setSiteId(h.id);
        return go("Content");
      case "workspace":
        setWorkspaceId(h.id);
        setHomeFolder(undefined);
        return go("Workspace home");
      case "monitor":
        return openLink("#monitor/" + encodeURIComponent(h.id));
      case "status-page":
        return openLink("#page/" + encodeURIComponent(h.id));
      case "user":
      case "group":
        return user?.role === "admin"
          ? go("Identity & access")
          : openSettings("account", "sign-in");
      case "plugin":
        return openPlugin(nav.plugin || h.id, nav.tab ?? "");
      case "plugin-page": {
        const [id, tab = ""] = h.id.split("/");
        return openPlugin(nav.plugin || id, nav.tab ?? tab);
      }
      case "swarm":
        return go("Docker Swarm");
      case "backup-policy":
        return go("Backups");
    }
    // A plugin's own types (plugin:<id>:<type>) open its page at a tab.
    if (h.type.startsWith("plugin:"))
      return openPlugin(
        nav.plugin || h.type.split(":")[1],
        nav.tab ?? "",
        undefined,
        nav.connection,
      );
    if (itemPages[h.type]) {
      if (nav.workspaceId) setWorkspaceId(nav.workspaceId);
      if (h.type === "action") setOpenAction(h.id);
      return go(itemPages[h.type]);
    }
    if (catalogKinds.has(h.type))
      return openResource({ kind: h.type as ResourceKind, id: h.id });
    if (nav.link) openLink(nav.link);
  }
  // open goes wherever the palette or the search page points.
  function open(d: Destination) {
    switch (d.kind) {
      case "page":
        // A Settings entry opens its category, and its card there.
        if (d.page === "Settings") return openSettings(d.category, d.section);
        return go(d.page as Page);
      case "hit":
        return openHit(d.hit);
      case "doc":
        return openLink(wikiHash(d.slug, d.anchor));
      case "search":
        return openSearch(d.query);
      case "terminal":
        return openTerminal({
          environmentId: d.serverId,
          target: "server",
          name: d.name,
        });
      case "run":
        if (d.workspaceId) setWorkspaceId(d.workspaceId);
        if (d.type === "action") setOpenAction(d.id);
        return go(itemPages[d.type] ?? "Actions");
      case "link":
        return openLink(d.hash);
    }
  }
  function openTerminal(request: TerminalRequest) {
    setTerminal(request);
    go("Terminals");
  }
  function crumbFor(p: Page): Crumb {
    return { label: pageTitle(p), onClick: () => go(p) };
  }
  function renderDetail(d: Detail) {
    const back = page !== "Overview" ? [crumbFor(page)] : [];
    if (d.kind === "server") {
      const e = environments.find((e) => e.id === d.environment);
      if (!e)
        return (
          <MissingResource
            what="server"
            loading={!environments.length}
            onBack={() => history.back()}
          />
        );
      if (e.kind === "kubernetes")
        return (
          <MissingResource
            what="cluster"
            message={`${e.name} is a Kubernetes cluster; it opens on the Kubernetes page.`}
            action={() => openCluster(e.id)}
            actionLabel="Open the cluster"
          />
        );
      // WeRecoverIt's Server page is about its backups (lib/edition
      // backupServers).
      if (backupServers(edition))
        return (
          <RecoverServer
            key={e.id}
            environment={e}
            environments={docker}
            admin={user!.role === "admin"}
            refreshSeconds={settings.refreshSeconds}
            crumbs={[...back, { label: e.name }]}
            onBackups={(tab) => {
              setBackupServer(undefined);
              setBackupTab(tab);
              go("Backups");
            }}
            onChanged={refresh}
          />
        );
      return (
        <>
          <ServerWorkspace
            key={e.id}
            environment={e}
            health={health[e.id]}
            failure={failures[e.id]}
            checkedAt={checks[e.id]?.checkedAt}
            healthAt={checks[e.id]?.healthAt}
            tab={d.tab}
            user={user!}
            settings={settings}
            environments={docker}
            refreshSeconds={settings.refreshSeconds}
            crumbs={[{ label: "Infrastructure" }, ...back, { label: e.name }]}
            onTab={detailTab}
            onOpen={openDetail}
            onTerminal={openTerminal}
            onRefresh={refresh}
            onFindings={(f) => {
              setFindingFocus(f);
              go("Vulnerabilities");
            }}
            onBackups={(server) => {
              setBackupServer(server);
              setBackupTab(undefined);
              go("Backups");
            }}
          />
          {serves(edition, "inventory") && (
            <RelatedPanel
              assetKey={"server:" + e.id}
              connection={hostConnection(e.name, checks[e.id])}
            />
          )}
        </>
      );
    }
    if (d.kind === "stack") {
      const s = stacks.find((s) => s.id === d.stack);
      if (!s)
        return (
          <MissingResource
            what="stack"
            loading={!stacksLoaded}
            onBack={() => history.back()}
          />
        );
      const e = environments.find((e) => e.id === s.environmentId);
      return (
        <>
          <StackWorkspace
            key={s.id}
            stack={s}
            tab={d.tab}
            connection={e && hostConnection(e.name, checks[e.id])}
            environments={docker}
            crumbs={[
              { label: "Infrastructure" },
              ...(e
                ? [{ label: e.name, onClick: () => openServer(e.id) }]
                : []),
              ...back,
              { label: s.name },
            ]}
            onTab={detailTab}
            onOpen={openDetail}
            onTerminal={openTerminal}
            onPage={(p) => go(p as Page)}
            onFindings={(f) => {
              setFindingFocus(f);
              go("Vulnerabilities");
            }}
            admin={admin}
            onBackups={(server) => {
              setBackupServer(server);
              setBackupTab(undefined);
              go("Backups");
            }}
          />
          <RelatedPanel
            assetKey={"stack:" + s.id}
            connection={e && hostConnection(e.name, checks[e.id])}
          />
        </>
      );
    }
    if (d.kind === "ssh")
      return (
        <SSHServerWorkspace
          key={d.server}
          id={d.server}
          tab={d.tab}
          agents={agentServers}
          crumbs={[
            { label: "Infrastructure" },
            ...back,
            { label: "SSH Server" },
          ]}
          onTab={detailTab}
          onOpenServer={openServer}
        />
      );
    if (d.kind === "workload" || d.kind === "pod") {
      const c = environments.find((e) => e.id === d.environment);
      if (!c)
        return (
          <MissingResource
            what="cluster"
            loading={!environments.length}
            onBack={() => history.back()}
          />
        );
      const clusterCrumbs: Crumb[] = [
        { label: "Infrastructure" },
        { label: "Kubernetes", onClick: () => openCluster(c.id) },
        { label: c.name, onClick: () => openCluster(c.id) },
        { label: d.namespace },
      ];
      return d.kind === "workload" ? (
        <WorkloadWorkspace
          key={d.environment + d.namespace + d.name}
          environment={c}
          namespace={d.namespace}
          kind={d.workloadKind}
          name={d.name}
          crumbs={[...clusterCrumbs, { label: d.name }]}
          onOpen={openDetail}
        />
      ) : (
        <PodWorkspace
          key={d.environment + d.namespace + d.pod}
          environment={c}
          namespace={d.namespace}
          pod={d.pod}
          tab={d.tab}
          user={user!}
          settings={settings}
          crumbs={[...clusterCrumbs, { label: d.pod }]}
          onTab={detailTab}
        />
      );
    }
    const e = environments.find((e) => e.id === d.environment);
    if (!e)
      return (
        <MissingResource
          what="container"
          loading={!environments.length}
          onBack={() => history.back()}
        />
      );
    return (
      <>
        <ContainerWorkspace
          key={e.id + "/" + d.container}
          environment={e}
          name={d.container}
          tab={d.tab}
          connection={hostConnection(e.name, checks[e.id])}
          user={user!}
          settings={settings}
          environments={docker}
          stacks={stacks}
          onFindings={(f) => {
            setFindingFocus(f);
            go("Vulnerabilities");
          }}
          onBackups={(server) => {
            setBackupServer(server);
            setBackupTab(undefined);
            go("Backups");
          }}
          refreshSeconds={settings.refreshSeconds}
          crumbs={[
            { label: "Infrastructure" },
            { label: e.name, onClick: () => openServer(e.id) },
            ...back,
            { label: d.container },
          ]}
          onTab={detailTab}
          onOpen={openDetail}
          onTerminal={openTerminal}
        />
        <RelatedPanel
          assetKey={"container:" + e.id + "/" + d.container}
          connection={hostConnection(e.name, checks[e.id])}
        />
      </>
    );
  }
  async function logout() {
    try {
      await api("/auth/logout", "POST");
      await forgetBrowser();
      window.dispatchEvent(new Event("session-expired"));
    } catch (e) {
      setError(message(e));
    }
  }
  // Runs shared by public link need no account.
  const shared = /^#\/shared\/run\/([A-Za-z0-9_]+)$/.exec(location.hash);
  if (shared)
    return (
      <Suspense
        fallback={<RouteLoading label="Opening the run…" kind="detail" />}
      >
        <SharedRun token={shared[1]} />
      </Suspense>
    );
  // So does a Start page on a wall screen.
  const wall = /^#\/shared\/start\/([A-Za-z0-9_]+)$/.exec(location.hash);
  if (wall)
    return (
      <Suspense
        fallback={<RouteLoading label="Opening the page…" kind="detail" />}
      >
        <StartWall token={wall[1]} />
      </Suspense>
    );
  // A Core upgrade fills the window until the new version answers.
  const upgrading = upgradeFromLocation();
  if (upgrading) return <UpgradeProgress id={upgrading} />;
  if (maintenance) return <DatabaseMaintenance initial={maintenance} />;
  if (!ready)
    return (
      <div className="boot">
        <Brand />
        {reconnecting ? (
          <div className="boot-reconnecting" role="status" aria-live="polite">
            <p>
              <strong>Reconnecting…</strong>
            </p>
            <p className="muted">
              {edition.product} is not answering ({reconnecting.reason}). Trying
              again in {reconnecting.wait} seconds; attempt{" "}
              {reconnecting.attempt}.
            </p>
            <button type="button" onClick={() => retryNow.current()}>
              Try Now
            </button>
          </div>
        ) : (
          <LoadingPlaceholder label="Opening your workspace…" kind="detail" />
        )}
      </div>
    );
  if (account && tenantView) {
    if (tenancy === undefined)
      return (
        <div className="boot">
          <Brand />
          <LoadingPlaceholder label="Opening your workspace…" kind="detail" />
        </div>
      );
    if (tenancy?.choosing || !tenancy?.current)
      return (
        <Suspense fallback={null}>
          <TenantChooser me={tenancy!} onLogout={logout} />
        </Suspense>
      );
    return (
      <Suspense fallback={null}>
        <StepUp />
        <TenantShell me={tenancy} user={account} onLogout={logout} />
      </Suspense>
    );
  }
  if (!user)
    return error ? (
      <div className="boot">
        <Brand />
        <ErrorBox error={error} />
        <button onClick={initialise}>Try Again</button>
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
  // WeManageIt Desktop asked this tab to sign it in (or to confirm it's
  // you): that page replaces the workspace until it is answered.
  const desktopRequest = pendingDesktopRequest();
  if (desktopRequest)
    return (
      <>
        <StepUp />
        <DesktopAuthorize user={user} request={desktopRequest} />
      </>
    );
  const docker = environments.filter((e) => e.kind !== "kubernetes"),
    clusters = environments.filter((e) => e.kind === "kubernetes"),
    // Agent-managed Docker servers, which an SSH Server can be linked to.
    agentServers = docker.filter((e) => e.endpoint.startsWith("agent://"));
  const admin = user.role === "admin";
  // AI Sessions is offered to those who may start them, until the workspace
  // says that it is off.
  const aiSessions =
    aiSettings?.shown !== false &&
    ["developer", "admin", "owner"].includes(
      automation.find((w) => w.id === workspaceId)?.role ?? "",
    );
  const nav: [Page, typeof Server][] = [
    // Everyone arranges their own dashboards.
    ["Dashboard", LayoutGrid],
    ["Manage dashboards", SlidersHorizontal],
    ["Overview", LayoutDashboard],
    ["Start", Rocket],
    ["Welcome", Hand],
    ["Search", SearchIcon],
    ["Infrastructure overview", Activity],
    ["Environments", Server],
    // The inventory replaces Resources (decision 6).
    ["Inventory", Tags],
    ["Devices", Laptop],
    ["Network inventory", Waypoints],
    ["Service map", Network],
    ["Hardware", Cpu],
    ["Readiness", BadgeCheck],
    ["Fleets", Satellite],
    ...(admin ? [["App catalog", LayoutGrid] as [Page, typeof Server]] : []),
    ["App templates", LayoutTemplate],
    ...(clusters.length ? [["Kubernetes", Ship] as [Page, typeof Server]] : []),
    ["Docker Swarm", Hexagon],
    ["Servers", Server],
    ["Hosts", Cpu],
    ["Monitoring", Gauge],
    ["Right-sizing", Scaling],
    // Everyone: people who are not administrators see the instances they
    // have a read permission on.
    ["Databases", Database],
    ["Alerts", Siren],
    ["Cost", Coins],
    ["Security", ShieldCheck],
    ...(admin ? [["Marketplace", Store] as [Page, typeof Server]] : []),
    ["API", Code2],
    ["Containers", Box],
    ["Images", Disc3],
    ["Networks", Network],
    ["Volumes", HardDrive],
    ["Image updates", BellRing],
    ["Update proposals", GitPullRequestArrow],
    ["Azure containers", Cloud],
    ["Vulnerabilities", ShieldAlert],
    ["Software", PackageSearch],
    ["Supply chain", Signature],
    ["Compliance", ShieldCheck],
    ["Deploy Policies", ShieldCheck],
    ["Fail2ban", ShieldBan],
    ["Firewall", BrickWall],
    ["Detections", Radar],
    ["File Integrity", FileCheck2],
    ["Cases", FolderSearch],
    ["Assessments", ClipboardCheck],
    ["Hunt", Crosshair],
    ["Secrets", KeySquare],
    ["Secret Scanning", KeyRound],
    ["Security Reports", ScrollText],
    ["CrowdSec", ShieldBan],
    ["Intrusion protection", ShieldCheck],
    ["Cloud", CloudCog],
    ...(admin
      ? [
          ["Shared configuration", SettingsIcon] as [Page, typeof Server],
          ["Compose stacks", Layers3] as [Page, typeof Server],
          ["Registries", Package] as [Page, typeof Server],
          ["Proxmox", Server] as [Page, typeof Server],
          ["Workspace home", LayoutGrid] as [Page, typeof Server],
          ["Executions", History] as [Page, typeof Server],
          ["Git repositories", GitBranch] as [Page, typeof Server],
          ["Checkouts", FolderGit2] as [Page, typeof Server],
          ["Image builds", Hammer] as [Page, typeof Server],
          ["Build runners", Factory] as [Page, typeof Server],
          ["Resource syncs", Workflow] as [Page, typeof Server],
          ["GitOps automation", Repeat] as [Page, typeof Server],
          ["Procedures", Workflow] as [Page, typeof Server],
          ["Runbooks", BookOpenCheck] as [Page, typeof Server],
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
          ["Preview", MonitorPlay],
          ["Changes", GitPullRequest],
          ["Releases", Rocket],
          ["Onboarding report", ClipboardCheck],
        ] as [Page, typeof Server][])
      : []),
    ...(admin || sites.length > 0
      ? [["Sites", Globe] as [Page, typeof Server]]
      : []),
    // File Sharing (docs/FILE-SHARING.md): for administrators, holders of
    // File sharing management and of a Manage grant.
    ...(admin || fileSharing.manage
      ? [["Shares", FolderOpen] as [Page, typeof Server]]
      : []),
    ...(admin || fileSharing.manage
      ? [["Share Users", UserRound] as [Page, typeof Server]]
      : []),
    ...(admin ? [["Protocols", Network] as [Page, typeof Server]] : []),
    ...(admin || fileSharing.manage
      ? [["File Connections", Cable] as [Page, typeof Server]]
      : []),
    // Docs: everyone may read the spaces shared with them.
    ["Spaces", BookText],
    ["Docs search", SearchIcon],
    ["Docs trash", Trash2],
    ["Docs settings", Settings2],
    // Work: everyone sees the projects shared with them (docs/WORK.md).
    ["Your work", House],
    // A project's own pages are its tabs, not in the sidebar (WorkNav).
    ["Work projects", FolderKanban],
    ["Work summary", LayoutDashboard],
    ["Work timeline", ChartGantt],
    ["Backlog", ListOrdered],
    ["Work boards", Columns3],
    ["Issues", CircleDot],
    ["Work calendar", CalendarDays],
    ["Work forms", ClipboardList],
    ["Work development", GitBranch],
    ["Work reports", ChartLine],
    ["Work queues", Inbox],
    ["Work project settings", SlidersHorizontal],
    ["Work filters", ListFilter],
    ["Work dashboards", LayoutDashboard],
    ["Work plans", Milestone],
    ["Work goals", Target],
    ["Work teams", Users],
    ["Work automation", Workflow],
    ["Work settings", Settings2],
    // Business: hidden until an administrator shows it; rights decide what
    // each person sees.
    ["Business companies", Building2],
    ["Business requests", Ticket],
    ["Business servers", Server],
    ["Business incidents", Siren],
    ["Business deals", Handshake],
    ["Business follow-ups", BellRing],
    ["Business playbooks", ListChecks],
    ["Business reports", FileChartColumn],
    ["Business contracts", ScrollText],
    ["Business quotes", FilePenLine],
    ["Business service catalogue", Tags],
    ["Business purchasing", ShoppingCart],
    ["Business stock", Boxes],
    ["Business expenses", Receipt],
    ["Business invoices", ReceiptText],
    ["Business margin", ChartPie],
    ["Business budgets", PiggyBank],
    ["Business my page", CircleUserRound],
    ["Business directory", Users],
    ["Business leave", TreePalm],
    ["Business joining and leaving", ClipboardCheck],
    ["Business time sheets", Clock],
    ["Business equipment", Laptop],
    ["Business policies and news", BookOpenCheck],
    ["Business personal data", ShieldCheck],
    // Advertising: everyone sees the ad accounts shared with them.
    ["Advertising overview", LayoutDashboard],
    ["Advertising campaigns", Megaphone],
    ["Advertising create", Sparkles],
    ["Advertising library", ImagesIcon],
    ["Advertising research", Telescope],
    ["Advertising brands", Palette],
    ["Advertising queue", ListTodo],
    ["Advertising reports", FileChartColumn],
    ["Advertising insights", Lightbulb],
    ["Advertising rules", SlidersHorizontal],
    ["Advertising connections", Cable],
    // Everyone keeps their own boards of embedded pages.
    ["Boards", PanelsTopLeft],
    ["Web apps", ScanSearch],
    ...(admin ? [["Embed policy", LockKeyhole] as [Page, typeof Server]] : []),
    // Status: uptime monitors, for everyone to read.
    ["Status overview", Activity],
    ["Monitors", HeartPulse],
    ["Status pages", MonitorSmartphone],
    ["Status page incidents", Megaphone],
    ["Maintenance", CalendarClock],
    ...(admin ? [["Docker sockets", Cable] as [Page, typeof Server]] : []),
    ["Vantage points", RadioTower],
    ["Status settings", SlidersHorizontal],
    ...(admin ? [["Uptime import", ImportIcon] as [Page, typeof Server]] : []),
    // Incidents and on-call, for everyone to read; management for admins.
    ["Incidents overview", Siren],
    ["Incidents", AlertOctagonIcon],
    ["On-call", CalendarClock],
    ["Escalation policies", Workflow],
    ["My on-call", BellRing],
    ["Incident reports", Gauge],
    ...(admin
      ? ([
          ["Incident rules", SlidersHorizontal],
          ["Inbound integrations", Plug],
          ["Incident settings", Settings2],
        ] as [Page, typeof Server][])
      : []),
    // Notifications: everyone keeps their own inbox preferences; operators
    // and administrators read events and routing
    // (the notifications.read right raises others to operator); Channels and
    // Deliveries hold destinations' settings, for administrators.
    ...(user.role !== "viewer"
      ? ([
          ["Notifications overview", LayoutDashboard],
          ["Notification events", ScrollText],
          ["Sources", Inbox],
          ["Routes", Waypoints],
          ["Event types", Tags],
          ["Templates", FileText],
          ...(admin ? [["Channels", Megaphone]] : []),
          ["Subscribers", UserCog],
          ...(admin ? [["Deliveries", History]] : []),
          ["Notification add-ons", Puzzle],
          ["Notification settings", Settings2],
        ] as [Page, typeof Server][])
      : []),
    ["My notifications", BellRing] as [Page, typeof Server],
    // Everyone links their own chat account and confirms their commands;
    // administrators manage the connections (docs/CHATOPS.md).
    ["ChatOps", MessagesSquare] as [Page, typeof Server],
    // Observe: everyone explores and reads; administrators run ingestion,
    // storage and correlations.
    ["Explore", Telescope],
    ["Metrics browser", Gauge],
    ["Logs browser", ScrollText],
    ["Traces", Waypoints],
    ["Profiles", Flame],
    ["Query Library", BookMarked],
    ["Alert rules", BellRing],
    ["Silences", BellOff],
    ["Notification policies", Route],
    ["SLOs", Target],
    ["Errors", Bug],
    ["Web analytics", ChartNoAxesCombined],
    ["Network quality", Cable],
    ["Data sources", Database],
    ...(admin
      ? ([
          ["Ingestion", Inbox],
          ["Telemetry storage", HardDrive],
          ["Correlations", Link2],
          ["Grafana migration", FileInput],
        ] as [Page, typeof Server][])
      : []),
    ["Snapshots", Camera],
    // Remote Access: everyone sees the connections they may launch.
    ["Remote connections", MonitorSmartphone],
    // Sessions and recordings: everyone sees their own sessions and what
    // Watch access or a share covers; Core filters both lists.
    ["Remote sessions", Radio],
    ["Session recordings", Film],
    // Access requests: everyone sees their own; policies and reviews are
    // for administrators (RA3).
    ["Access requests", KeyRound],
    ...(admin
      ? ([
          ["Access policies", ShieldCheck],
          ["Access reviews", ClipboardCheck],
        ] as [Page, typeof Server][])
      : []),
    // Members of a workspace, or people invited to one, read it here.
    ...(!admin && (automation.length > 0 || invitations.length > 0)
      ? [["Workspace home", LayoutGrid] as [Page, typeof Server]]
      : []),
    // Members open the Flows they may read; the Builder follows their access.
    ...(!admin && automation.length > 0
      ? ([
          ["Flows", Waypoints],
          ["Schedules", CalendarClock],
          ["HTTP routes", Globe],
        ] as [Page, typeof Server][])
      : []),
    // Artificial Intelligence (docs/AI.md): everyone sees what AI may do for
    // them and keeps their own keys; administrators set the policy.
    ["AI overview", Sparkles],
    ["My AI", Bot],
    ["AI assistant", MessageSquare],
    ["AI memory", Brain],
    ["Connect a client", Cable],
    ["AI tools and access", Wrench],
    ["AI providers", KeyRound],
    ["AI permissions", ShieldCheck],
    ...(admin
      ? ([
          ["AI policy", SlidersHorizontal],
          ["AI local models", Cpu],
          ["AI knowledge", Library],
        ] as [Page, typeof Server][])
      : []),
    ...(admin || automation.length > 0
      ? ([
          ["AI usage", Gauge],
          ["AI evaluations", FlaskConical],
        ] as [Page, typeof Server][])
      : []),
    // After the workspace pages, so Automation still opens on Workspace home.
    ["Change calendar", CalendarRange],
    ["CI pipelines", GitBranch],
    ["Delivery metrics", Gauge],
    ["Recent changes", FileClock],
    ...(admin || automation.length > 0
      ? ([
          ["Approvals", BadgeCheck],
          ["Connections", Plug],
          ...(aiSessions
            ? ([["AI Sessions", Sparkles]] as [Page, typeof Server][])
            : []),
          ["Agent Library", Bot],
          ["Component Catalog", LibraryBig],
          ["Storage", Archive],
          ["Data tables", Table2],
          ["Pipelines", GitFork],
          ["Folders", FolderTree],
          ["Trash", Trash2],
          ["Workspace settings", SlidersHorizontal],
        ] as [Page, typeof Server][])
      : []),
  ];
  const workspace = automation.find((w) => w.id === workspaceId) ?? null;
  const openAISession = (id: string) => {
    setOpenSession(id);
    go("AI Sessions");
  };
  // Resource pickers in run forms list the selected workspace's resources.
  setPickerWorkspace(workspaceId);
  // A standalone app lists only the pages of the modules it serves, so the
  // sidebar, the area menu and the command palette lead nowhere missing.
  // A page only administrators open is not offered to anyone else: choosing
  // it, or a workspace that starts with it, would lead back to the home page.
  const servedNav: typeof nav = editionPages(edition, [
    ...nav,
    // Recovery: administrators and holders of a Recovery right.
    // Infrastructure as code: administrators and holders of an iac right.
    ...(admin || iacAccess
      ? ([
          ["IaC overview", Gauge],
          ["IaC projects", FileCode2],
          ["IaC runs", History],
          ["IaC drift", GitCompare],
          ["IaC resources", Boxes],
          ["IaC policies", ShieldCheck],
          ["IaC runners", Cpu],
        ] as typeof nav)
      : []),
    ...(admin || recoveryAccess
      ? ([
          ["Recovery", LifeBuoy],
          ["Recovery objectives", ListChecks],
          ["Recovery plans", ListOrdered],
          ["Recovery runs", PlayCircle],
          ["Recovery drills", FlaskConical],
          ["Recovery reports", FileChartColumn],
        ] as typeof nav)
      : []),
    ...(admin
      ? ([
          ["Activity", History],
          ["Service logs", ScrollText],
          ["Backups", DatabaseBackup],
          ["Proxmox Backup Server", DatabaseBackup],
          ["Identity & access", UserCog],
          ["Tenants", Building2],
          ["Kill Switches", OctagonX],
          ["Import", ImportIcon],
        ] as typeof nav)
      : []),
  ]).filter(([p]) => admin || !adminPages.includes(p));
  // Sections the person hid, or their administrator did, leave the
  // sidebar, the area menu and search (lib/sections.ts). A hidden page
  // still opens from a link; one an administrator hid says so instead.
  setOfferedPages(servedNav.map(([p]) => p));
  const allNav = servedNav.filter(([p]) => pageVisible(sectionView, p));
  const hiddenCount = servedNav.length - allNav.length;
  // The welcome page opens for an administrator until setup is finished,
  // whatever Sections say: it is how a new install gets its settings.
  const settingUp =
    page === "Welcome" &&
    !!started?.setup &&
    started.checklist.finished < started.checklist.total;
  // An area's own tab of a page is a section of its own.
  // An address of a project or an issue is Work's, not the tab of issues.
  const tabArea =
    tabIn(sectionView, area, page) &&
    (page !== "Issues" || /^#Issues(\?|$)/.test(location.hash))
      ? area
      : undefined;
  const shownSection = tabArea ? copySection(area, page) : pageSection(page);
  const hiddenByAdmin =
    !detail && !wiki && !settingUp && adminHidden(sectionView, shownSection);
  // What tours, the checklist and What's New may mention: the pages this
  // person's navigation offers, and Settings.
  const offers = (p: Page) => p === "Settings" || allNav.some(([x]) => x === p);
  const tourContext = {
    role: user.role,
    shown: offers,
    serves: (m: string) => serves(edition, m),
  };
  const openedPlugin = plugins.find((p) => p.id === pluginRoute?.id);
  const pageTour =
    detail || wiki || missing
      ? undefined
      : page === "Plugin" && pluginRoute
        ? pluginTour(
            pluginRoute.id,
            openedPlugin?.manifest.name ?? "",
            openedPlugin?.manifest.page,
          )
        : pageTours.find((t) => t.page === page && offers(page));
  const collapsed = sectionView.sidebarCollapsed && !narrow;
  const available = workspaceAreas.filter((a) =>
    allNav.some(([p]) => p !== "Settings" && pageAreas[p] === a),
  );
  // A page the edition does not show (an old link, say) keeps the sidebar
  // on the home page's area, which the edition has.
  // (Overview is not one: it moves to the home page at once.)
  const pageTrimmed = page !== "Overview" && !pageServed(edition, page),
    detailTrimmed = !!detail && !detailServed(edition, detail.kind),
    trimmed = pageTrimmed || detailTrimmed;
  // Page Not Found and Not Included offer the start page, when shown.
  const start = pageServed(edition, startPage) ? startPage : home;
  const notIncluded = (title: string) => (
    <NotIncludedPage
      edition={edition}
      title={title}
      homeLabel={`Go to ${pageTitle(start)}`}
      onHome={() => goTo(start)}
    />
  );
  // A workspace the person hid while in it (from Settings, say) gives the
  // sidebar to the first one they still see.
  const navArea =
    trimmed && !available.includes(area)
      ? pageAreas[home as Exclude<Page, "Settings">]
      : hiddenCount > 0 && !available.includes(area) && available.length > 0
        ? available[0]
        : area;
  const areaNav = allNav.filter(
    ([p]) => p !== "Settings" && pageAreas[p] === navArea,
  );
  // Settings offers what Settings shows this person in this edition.
  const shownSettings = visibleCategories(settingsViewer(edition, admin));
  const settingShown = (category: string, card?: string) =>
    shownSettings.some(
      (c) =>
        c.slug === category && (!card || c.cards.some((x) => x.id === card)),
    );
  placing.current = { plugins, area, available };
  // The classic header and workspace menu, the new ones, or the new header
  // with the classic menu: the person's choice, else the instance's (docs/WORKSPACE-SWITCHER.md).
  const switcher = switcherOf(sectionView),
    classicHeader = switcher === "classic";
  const search = {
    pages: [...allNav.map(([p]) => p), "Settings"],
    admin,
    userId: user.id,
    onOpen: open,
    remote: serves(edition, "search"),
    settingShown,
    local: started
      ? [
          {
            title: "Start Tour: The App",
            keywords: ["tour", "core", "guide", "walkthrough"],
            run: () => startTour(),
          },
          ...(stepsFor(pagesTour, tourContext).length
            ? [
                {
                  title: "Start Tour: The Main Pages",
                  keywords: ["tour", "guide", "walkthrough"],
                  run: () => startTour(pagesTour.id),
                },
              ]
            : []),
          ...pageTours
            .filter((t) => offers(t.page!))
            .map((t) => ({
              title: "Start Tour: " + pageTitle(t.page!),
              keywords: ["tour", "guide", "walkthrough"],
              run: () => startTour(t.id),
            })),
          {
            title: "Open Welcome Page",
            keywords: ["onboarding", "getting started", "tour"],
            run: () => go("Welcome"),
          },
          ...(started.checklist.total
            ? [
                {
                  title: "Show Setup Checklist",
                  keywords: ["onboarding", "getting started"],
                  run: () => {
                    void changeOnboarding({
                      checklistDismissed: false,
                    }).catch(() => {});
                    go("Welcome");
                  },
                },
              ]
            : []),
          {
            title: "What's New",
            keywords: ["release notes", "changes", "changelog"],
            run: openWhatsNew,
          },
        ]
      : undefined,
  };
  const addEnvironment =
    area === "Infrastructure" || area === "Overview"
      ? () => setConnect(true)
      : undefined;
  // Where the person is, for the new header.
  const parent = detail && detailParents[detail.kind];
  const crumbs: HeaderCrumb[] = wiki
    ? [{ label: "Wiki" }]
    : missing
      ? []
      : parent
        ? [
            { label: pageTitle(parent), onClick: () => go(parent) },
            // A Stack is known by its ID until its name has loaded.
            ...(detailName || detail.kind === "stack"
              ? [{ label: detailName || "Stack" }]
              : []),
          ]
        : [
            {
              label:
                pluginTitle ?? (tabArea ? copyTitle(page) : pageTitle(page)),
            },
          ];
  // Plugins whose page is a workspace area of its own (plugin API 25): the
  // sidebar lists the open one's tabs in place of an area's pages.
  const ownPlugins = plugins.filter(
      (p) => p.area === ownArea && p.manifest.ownArea && p.manifest.page,
    ),
    inOwn =
      page === "Plugin" && !detail && !wiki && !missing
        ? ownPlugins.find((p) => p.id === pluginRoute?.id)
        : undefined;
  const ownAreas: PluginArea[] = ownPlugins.map((p) => ({
    id: p.id,
    title: p.manifest.ownArea!.title,
    line: p.manifest.ownArea!.line,
    Icon: tabIcon(p.manifest.icon),
    here: p === inOwn,
    open: () => openPlugin(p.id, "", area),
  }));
  const ownTabs = ownPages(
      inOwn?.manifest,
      tabsOffered?.id === inOwn?.id ? tabsOffered?.tabs : undefined,
    ),
    ownTab = ownTabs.find((t) => t.id === pluginRoute?.tab) ?? ownTabs[0];
  if (inOwn && ownTab) crumbs.splice(0, crumbs.length, { label: ownTab.label });
  // What is on screen may live in another workspace than the one it is open
  // in: a bar leads back, and to its own workspace.
  const livesAt: WorkspaceArea | undefined =
    inOwn || wiki || missing || trimmed || hiddenByAdmin
      ? undefined
      : detail
        ? "Infrastructure"
        : page === "Plugin"
          ? navArea === "Integrations" || !openedPlugin
            ? undefined
            : pluginArea(openedPlugin, available)
          : page === "Settings" ||
              page === "Search" ||
              pageAreas[page] === navArea ||
              tabArea
            ? undefined
            : pageAreas[page];
  const guestOf = livesAt !== navArea ? livesAt : undefined,
    from = placeOf(history.state).from;
  // Plugins with a page: Integrations lists every one, other areas those
  // placed there (pluginArea).
  const pagePlugins = plugins.filter((p) => p.manifest.page),
    areaPlugins =
      area === "Integrations"
        ? []
        : pagePlugins.filter((p) => pluginArea(p, available) === area);
  // The sidebar opens a page at its main screen, also when it is the one
  // on screen with something open in it.
  function openFromNav(p: Page, inArea?: WorkspaceArea) {
    openPage(p, inArea ?? homeOf(p), true);
  }
  // openAt is openFromNav for an address: a star, or a Work project.
  function openAt(href: string) {
    if (href.startsWith("#") && location.hash !== href) afresh.current = true;
    else if (location.hash === href)
      return guarded(() => {
        if (holdsOpen(history.state)) history.pushState(null, "", href);
        restart(page);
        setWiki(null);
        setMobile(false);
      });
    openHref(href);
  }
  // An area's own tabs of pages that live in another (areaCopies): those
  // the person may open and has not hidden there.
  // In the order areaCopies lists them.
  const copiesIn = (a: WorkspaceArea) =>
    (areaCopies[a] ?? [])
      .filter((p) => visible(sectionView, copySection(a, p)))
      .flatMap((p) => servedNav.filter(([x]) => x === p));
  // Every workspace with its pages and plugins, for the sidebar's map.
  const navMap: NavMapGroup[] = [
    ...available.map((a) => ({
      key: areaIds[a],
      title: areaTitle(a),
      icon: areaIcons[a],
      here: a === navArea && !inOwn,
      pages: [
        ...allNav
          .filter(([p]) => p !== "Settings" && pageAreas[p] === a)
          .map(([p, icon]) => ({
            key: p,
            title: navTitle(p),
            words: [pageTitle(p), ...(pageKeywords[p] ?? [])],
            icon,
            current: page === p && a === navArea,
            open: () => openFromNav(p),
          })),
        ...copiesIn(a).map(([p, icon]) => ({
          key: "copy-" + p,
          title: copyTitle(p),
          words: [pageTitle(p), ...(pageKeywords[p] ?? [])],
          icon,
          current: page === p && a === navArea,
          open: () => openFromNav(p, a),
        })),
        ...pagePlugins
          .filter((p) => pluginArea(p, available) === a)
          .map((p) => ({
            key: "plugin-" + p.id,
            title: p.manifest.page!.title,
            words: [p.manifest.name, "plugin"],
            icon: Puzzle,
            current: page === "Plugin" && pluginRoute?.id === p.id,
            open: () => pluginFromNav(p.id, "", a),
          })),
      ],
    })),
    ...ownPlugins.map((p) => ({
      key: "own-" + p.id,
      title: p.manifest.ownArea!.title,
      icon: tabIcon(p.manifest.icon),
      here: p === inOwn,
      pages: ownPages(p.manifest).map((t) => ({
        key: "own-" + p.id + "-" + t.id,
        title: t.label,
        words: [p.manifest.name, "plugin"],
        icon: tabIcon(t.icon),
        current: p === inOwn && t.id === ownTab?.id,
        open: () => pluginFromNav(p.id, t.id, area),
      })),
    })),
  ];
  const areaCopied = copiesIn(navArea);
  // Tabs this workspace could also have, that they did not turn on.
  const moreTabs = servedNav.some(([p]) => {
    const key = copySection(navArea, p);
    return (
      copiedIn(navArea, p) &&
      isOptional(key) &&
      !visible(sectionView, key) &&
      !adminHidden(sectionView, key)
    );
  });
  function changeArea(next: WorkspaceArea) {
    const remembered = lastPages.current[next];
    const offered = [
      ...allNav.filter(([p]) => p !== "Settings" && pageAreas[p] === next),
      ...copiesIn(next),
    ].map(([p]) => p);
    const destination =
      remembered && offered.includes(remembered) ? remembered : offered[0];
    if (destination) goTo(destination, next);
  }
  // routeKey changes on every navigation, so a page that failed to render
  // recovers once the user goes elsewhere.
  const routeKey = JSON.stringify([
    page,
    detail,
    wiki,
    pluginRoute,
    searchRoute,
    visit,
  ]);
  const width = routeWidth({
    page,
    detail,
    wiki: !!wiki,
    missing: !!missing,
    views: openedViews,
  });
  return (
    <div
      className="app-shell"
      data-header={classicHeader ? undefined : "new"}
      data-area={area === "Work" ? "Work" : undefined}
    >
      <a
        className="skip-link"
        href="#main-content"
        onClick={(e) => {
          // The address holds the route, so move focus without changing it.
          e.preventDefault();
          document.getElementById("main-content")?.focus();
        }}
      >
        Skip to Content
      </a>
      <StepUp />
      {!classicHeader && (
        <AppHeader
          user={user}
          place={tenancy?.current?.name ?? settings.instanceName}
          area={navArea}
          available={available}
          own={ownAreas}
          onArea={changeArea}
          areaMenu={switcher === "menu"}
          crumbs={crumbs}
          helpPage={parent || page}
          shown={offers}
          pageTour={pageTour}
          facts={{
            servers: {
              ids: environments.map((e) => e.id),
              health,
              failures,
            },
            sites: sites.length,
            shares: fileSharing.shares,
            plugins:
              admin && serves(edition, "plugins") ? plugins.length : undefined,
          }}
          search={search}
          create={
            area === "Work" && (
              <WorkCreateButton
                onCreate={(project) => setWorkCreate(project)}
              />
            )
          }
          refreshSeconds={settings.refreshSeconds}
          onPage={go}
          onSettings={openSettings}
          onAdd={addEnvironment}
          onLogout={() => void logout()}
          fileShare={fileSharing.shares > 0 || fileSharing.manage}
          quickAccess={<QuickAccessMenu userId={user.id} />}
          tenant={
            tenancy && (
              <Suspense fallback={null}>
                <TenantSwitcher me={tenancy} />
              </Suspense>
            )
          }
          collapsed={collapsed}
          onCollapse={() => setSidebarCollapsed(!collapsed)}
          mobile={mobile}
          onMobile={() => setMobile(true)}
          menuButton={menuButton}
          inert={narrow && mobile}
        />
      )}
      <aside
        id="app-navigation"
        ref={navDrawer}
        className={
          "sidebar " + (mobile ? "open" : "") + (collapsed ? " collapsed" : "")
        }
        inert={narrow && !mobile}
      >
        <Brand home compact />
        <button
          className="mobile-close icon-button"
          aria-label="Close navigation"
          onClick={() => setMobile(false)}
        >
          <X />
        </button>
        <FavouritesBlock
          onOpen={openAt}
          area={navArea}
          collapsed={collapsed}
          iconOf={(p) => servedNav.find(([x]) => x === p)?.[1]}
          isCurrent={(e: QuickAccessEntry) =>
            e.kind === "view"
              ? location.hash === e.href || (!wiki && openItem?.href === e.href)
              : // A pinned view of the page, when open, is the current one.
                !detail &&
                !wiki &&
                pageSection(page) === e.pageKey &&
                !pinnedEntry(quickAccess(), location.hash)
          }
        />
        <div className="nav-label">
          {inOwn ? inOwn.manifest.ownArea!.title : areaTitle(navArea)}
        </div>
        {!inOwn && area === "Automation" && automation.length > 0 && (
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
        {!inOwn && area === "Websites" && sites.length > 0 && (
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
        {inOwn ? (
          <nav aria-label="Main navigation">
            {ownTabs.map((t) => {
              const Icon = tabIcon(t.icon),
                current = t === ownTab;
              return (
                <button
                  key={t.id}
                  title={collapsed ? t.label : undefined}
                  aria-current={current ? "page" : undefined}
                  className={current ? "active" : ""}
                  onClick={() =>
                    pluginFromNav(inOwn.id, t.id, area, pluginRoute?.connection)
                  }
                >
                  <Icon size={19} aria-hidden />
                  <span className="nav-text">{t.label}</span>
                </button>
              );
            })}
          </nav>
        ) : area === "Work" ? (
          <WorkNav
            pages={areaNav}
            page={page}
            collapsed={collapsed}
            createHere={classicHeader}
            approvals={search.pages.includes("Approvals")}
            go={(p) => openPage(p, undefined, true)}
            openAt={openAt}
            onCreate={(project) => {
              setMobile(false);
              setWorkCreate(project);
            }}
          />
        ) : (
          <nav aria-label="Main navigation">
            {areaNav.map(([label, Icon], i) => (
              <Fragment key={label}>
                {pageGroup(label) !== pageGroup(areaNav[i - 1]?.[0]) && (
                  <div className="nav-label lower">{pageGroup(label)}</div>
                )}
                <button
                  title={collapsed ? navTitle(label) : undefined}
                  aria-current={page === label ? "page" : undefined}
                  className={page === label ? "active" : ""}
                  onClick={() => openFromNav(label)}
                >
                  <Icon size={19} aria-hidden />
                  <span className="nav-text">{navTitle(label)}</span>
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
              </Fragment>
            ))}
            {area === "Integrations" &&
              pagePlugins.map((p) => {
                const current = page === "Plugin" && pluginRoute?.id === p.id,
                  placed = pluginArea(p, available),
                  own = ownAreas.find((a) => a.id === p.id),
                  PlacedIcon = own?.Icon ?? areaIcons[placed],
                  where = "Appears in " + (own?.title ?? areaTitle(placed));
                return (
                  <button
                    key={p.id}
                    aria-current={current ? "page" : undefined}
                    className={current ? "active" : ""}
                    title={collapsed ? p.manifest.page!.title : undefined}
                    onClick={() => pluginFromNav(p.id, "", "Integrations")}
                  >
                    <Puzzle size={19} aria-hidden />
                    <span className="nav-text">{p.manifest.page!.title}</span>
                    {(own || placed !== "Integrations") && (
                      <span
                        className="nav-area"
                        role="img"
                        aria-label={where}
                        title={where}
                      >
                        <PlacedIcon size={16} aria-hidden />
                      </span>
                    )}
                  </button>
                );
              })}
          </nav>
        )}
        {!inOwn && areaCopied.length > 0 && (
          <>
            <div className="nav-label lower">Related Activity</div>
            <nav aria-label="Related Activity">
              {areaCopied.map(([p, Icon]) => {
                const current = page === p && !detail && !wiki;
                return (
                  <button
                    key={p}
                    aria-current={current ? "page" : undefined}
                    className={current ? "active" : ""}
                    title={collapsed ? copyTitle(p) : undefined}
                    onClick={() => openFromNav(p, navArea)}
                  >
                    <Icon size={19} aria-hidden />
                    <span className="nav-text">{copyTitle(p)}</span>
                  </button>
                );
              })}
              {moreTabs && (
                <button
                  className="nav-more"
                  title={collapsed ? "Choose Tabs" : undefined}
                  onClick={() => openSettings("account", "sections")}
                >
                  <SlidersHorizontal size={19} aria-hidden />
                  <span className="nav-text">Choose Tabs</span>
                </button>
              )}
            </nav>
          </>
        )}
        {!inOwn && areaPlugins.length > 0 && (
          <>
            <div className="nav-label lower">Plugins</div>
            <nav aria-label="Plugins">
              {areaPlugins.map((p) => {
                const current = page === "Plugin" && pluginRoute?.id === p.id;
                return (
                  <button
                    key={p.id}
                    aria-current={current ? "page" : undefined}
                    className={current ? "active" : ""}
                    title={collapsed ? p.manifest.page!.title : undefined}
                    onClick={() => pluginFromNav(p.id, "", area)}
                  >
                    <Puzzle size={19} aria-hidden />
                    <span className="nav-text">{p.manifest.page!.title}</span>
                  </button>
                );
              })}
            </nav>
          </>
        )}
        <NavMap groups={navMap} />
        <div className="nav-label lower">
          {standalone ? "Administration" : "Workspace"}
        </div>
        <nav aria-label="Administration">
          <button
            aria-current={page === "Settings" ? "page" : undefined}
            title={collapsed ? "Settings" : undefined}
            className={page === "Settings" ? "active" : ""}
            onClick={() => go("Settings")}
          >
            <SettingsIcon size={19} aria-hidden />
            <span className="nav-text">Settings</span>
          </button>
          {hiddenCount > 0 && (
            <button
              className="nav-hidden-link"
              title={collapsed ? "Show Hidden Sections" : undefined}
              onClick={() => openSettings("account", "sections")}
            >
              <EyeOff size={19} aria-hidden />
              <span className="nav-text">Show Hidden Sections</span>
            </button>
          )}
        </nav>
        <ChecklistRing shown={offers} collapsed={collapsed} />
      </aside>
      {workCreate !== null && (
        <Suspense fallback={null}>
          <WorkCreate
            project={workCreate}
            onClose={() => setWorkCreate(null)}
          />
        </Suspense>
      )}
      {narrow && mobile && (
        // The dimmed page behind the open drawer: a click on it closes the
        // drawer. Keyboard users have Escape and the close button.
        <div
          className="nav-backdrop"
          aria-hidden="true"
          onClick={() => setMobile(false)}
        />
      )}
      <div className="main-shell" data-width={width} inert={narrow && mobile}>
        {classicHeader && (
          <header className="topbar" ref={setTopbar}>
            <button
              ref={menuButton}
              className="mobile-menu icon-button"
              data-tour="menu"
              aria-label="Open navigation"
              aria-expanded={mobile}
              aria-controls="app-navigation"
              onClick={() => setMobile(true)}
            >
              <Menu />
            </button>
            <button
              className="sidebar-toggle icon-button"
              aria-label={collapsed ? "Expand Sidebar" : "Collapse Sidebar"}
              title={collapsed ? "Expand Sidebar" : "Collapse Sidebar"}
              aria-expanded={!collapsed}
              aria-controls="app-navigation"
              onClick={() => setSidebarCollapsed(!collapsed)}
            >
              {collapsed ? (
                <PanelLeftOpen aria-hidden />
              ) : (
                <PanelLeftClose aria-hidden />
              )}
            </button>
            <WorkspaceSwitcher
              area={navArea}
              available={available}
              own={ownAreas}
              onChange={changeArea}
            />
            <GlobalSearch {...search} />
            {tenancy && (
              <Suspense fallback={null}>
                <TenantSwitcher me={tenancy} />
              </Suspense>
            )}
            {admin && (
              <UpdateNotice
                onOpen={() => openSettings("platform", "versions")}
              />
            )}
            <AccountActions
              quickAccess={<QuickAccessMenu userId={user.id} />}
              help={<HelpMenu shown={offers} pageTour={pageTour} />}
              user={user}
              refreshSeconds={settings.refreshSeconds}
              onAdd={addEnvironment}
              onSecurity={() => openSettings("account", "sign-in")}
              onReading={() => openSettings("account", "reading")}
              onAlerts={() => go("Alerts")}
              onSettings={() => go("My notifications")}
              onEvents={() => go("Notification events")}
              onExecutions={() => go("Executions")}
              onLogout={logout}
              fileShare={fileSharing.shares > 0 || fileSharing.manage}
              wikiOpen={!!wiki}
              tenant={
                tenancy && (
                  <Suspense fallback={null}>
                    <TenantSwitcher me={tenancy} />
                  </Suspense>
                )
              }
            />
          </header>
        )}
        <TopProgress />
        <main id="main-content" tabIndex={-1}>
          <DemoBanner demo={demo} />
          {user.role === "admin" && (
            <HealthBanner onAlerts={() => go("Alerts")} />
          )}
          {serves(edition, "changes") && <FreezeBanner />}
          <KillSwitchBanner
            admin={user.role === "admin"}
            pageHref={pageHash("Kill Switches")}
          />
          {serves(edition, "ai") && <YoloBanner />}
          {!hiddenByAdmin &&
            !detail &&
            !wiki &&
            !missing &&
            !visible(sectionView, shownSection) && (
              <div
                className="notice live-notice hidden-page-notice"
                role="status"
              >
                <span>{pageTitle(page)} is hidden in your sections.</span>
                <button
                  type="button"
                  onClick={() =>
                    void saveSections({
                      hidden: withSection(
                        sectionView,
                        shownSection,
                        true,
                      ).hidden.filter((k) => k !== shownSection.split("/")[0]),
                      sidebarCollapsed: sectionView.sidebarCollapsed,
                    }).catch((e) => setError(message(e)))
                  }
                >
                  Show It
                </button>
              </div>
            )}
          <ChangeRefusedDialog />
          {guestOf && (
            <GuestBar
              title={hereTitle}
              from={from}
              home={guestOf}
              onBack={(hash) => guarded(() => openLink(hash))}
              onMove={available.includes(guestOf) ? moveHome : undefined}
            />
          )}
          <Onboarding
            userId={user.id}
            page={page}
            context={tourContext}
            onOpen={go}
            extraTours={pageTour ? [pageTour] : []}
          />
          {!pageTrimmed && !hiddenByAdmin && (
            <PageTourBanner tour={pageTour} context={tourContext} />
          )}
          <ErrorBox error={error} />
          <ErrorBoundary label="Page" resetKey={routeKey}>
            {wiki && (
              <Suspense
                fallback={
                  <RouteLoading label="Loading the Wiki…" kind="detail" />
                }
              >
                <Wiki
                  route={wiki}
                  context={detail ? detailParents[detail.kind] : page}
                  onClose={closeWiki}
                />
              </Suspense>
            )}
            {detail && (
              <div
                className={
                  "page-layer" + (guestOf && from ? " guest-page" : "")
                }
                hidden={!!wiki}
              >
                {detailTrimmed ? (
                  notIncluded(pageTitle(detailParents[detail.kind]))
                ) : (
                  <Suspense
                    fallback={
                      <RouteLoading label="Opening…" kind="detail" delayed />
                    }
                  >
                    <PageLayer.Provider value="detail">
                      {renderDetail(detail)}
                    </PageLayer.Provider>
                  </Suspense>
                )}
              </div>
            )}
            {missing && !detail && !wiki && (
              <div className="page-layer">
                <Suspense
                  fallback={
                    <RouteLoading label="Opening…" kind="detail" delayed />
                  }
                >
                  <NotFound
                    path={missing}
                    homeLabel={`Go to ${pageTitle(start)}`}
                    onHome={() => goTo(start)}
                  />
                </Suspense>
              </div>
            )}
            <div
              className="page-layer"
              hidden={!!detail || !!wiki || !!missing}
            >
              {/* Pages load on first use (see named above); a page the
                  edition leaves out says so in its place. */}
              <PageSuspense
                key={visit}
                instead={
                  pageTrimmed ? (
                    notIncluded(page === "Plugin" ? "Plugins" : pageTitle(page))
                  ) : hiddenByAdmin ? (
                    <HiddenByAdministrator
                      title={pageTitle(page)}
                      homeLabel={`Go to ${pageTitle(start)}`}
                      onHome={() => goTo(start)}
                    />
                  ) : undefined
                }
                fallback={
                  <RouteLoading label={`Opening ${pageTitle(page)}…`} delayed />
                }
              >
                {page === "Dashboard" && (
                  <>
                    {started?.enabled &&
                      started.checklist.finished < started.checklist.total && (
                        <SetupChecklist
                          shown={offers}
                          onAddServer={
                            admin ? () => setConnect(true) : undefined
                          }
                        />
                      )}
                    <DashboardPage
                      user={user}
                      refreshSeconds={settings.refreshSeconds}
                    />
                  </>
                )}
                {page === "Welcome" && (
                  <Welcome
                    user={user}
                    shown={offers}
                    onAddServer={() => setConnect(true)}
                    onHome={() => goTo(start === "Welcome" ? home : start)}
                  />
                )}
                {page === "Manage dashboards" && (
                  <ManageDashboards admin={admin} />
                )}
                {page === "Start" && <StartPage admin={admin} />}
                {page === "Overview" && (
                  <Overview
                    user={user}
                    environments={environments}
                    health={health}
                    failures={failures}
                    checks={checks}
                    refreshing={refreshing}
                    refreshSeconds={settings.refreshSeconds}
                    onRefresh={refresh}
                    onConnect={admin ? () => setConnect(true) : undefined}
                    onEnvironment={(e) =>
                      e.kind === "kubernetes"
                        ? openCluster(e.id)
                        : openServer(e.id)
                    }
                    onVisit={(v) => {
                      location.hash = v.hash;
                    }}
                    onAttention={(i) => {
                      if (i.page === "Containers" && i.environmentId) {
                        setSelected(i.environmentId);
                        setContainerQuery(i.resourceName ?? "");
                      } else if (i.page === "Compose stacks" && i.resourceId)
                        return openStack(i.resourceId);
                      go(
                        allNav.some(([p]) => p === i.page)
                          ? (i.page as Page)
                          : "Alerts",
                      );
                    }}
                  />
                )}
                {page === "Search" && (
                  <SearchPage route={searchRoute} onOpen={open} />
                )}
                {(page === "Inventory" || page === "Resources") && (
                  <Inventory admin={admin} />
                )}
                {page === "Service map" && <ServiceMap />}
                {page === "Hardware" && <Hardware />}
                {page === "Devices" && <Devices admin={admin} />}
                {page === "Network inventory" && (
                  <NetworkInventory admin={admin} />
                )}
                {page === "Readiness" && <Readiness admin={admin} />}
                {page === "Environments" && (
                  <Environments
                    environments={environments}
                    health={health}
                    failures={failures}
                    checks={checks}
                    admin={admin}
                    onRefresh={refresh}
                    onSelect={openServer}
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
                    onConnect={admin ? () => setConnect(true) : undefined}
                    onOpen={(environment, container) =>
                      openDetail({
                        kind: "container",
                        environment,
                        container,
                        tab: "overview",
                      })
                    }
                  />
                )}
                {page === "Images" && (
                  <Images
                    environments={docker}
                    selected={selected}
                    onSelect={setSelected}
                    user={user}
                    onConnect={admin ? () => setConnect(true) : undefined}
                  />
                )}
                {page === "Compose stacks" && admin && (
                  <Stacks
                    environments={docker}
                    checks={checks}
                    onConnect={() => setConnect(true)}
                    onTerminal={openTerminal}
                    onOpen={(id) =>
                      openDetail({
                        kind: "stack",
                        stack: id,
                        tab: "overview",
                      })
                    }
                  />
                )}
                {page === "Settings" && (
                  <Settings
                    settings={settings}
                    onSaved={setSettings}
                    user={user}
                    link={settingsLink}
                    onNavigate={settingsNavigate}
                    onOpenPage={(hash) => openLink(hash)}
                  />
                )}
                {page === "Executions" && admin && (
                  <Executions
                    key={area}
                    username={user.username}
                    area={tabArea}
                    onOpenSource={(s) => {
                      if (s.kind === "action") setOpenAction(s.id);
                      go(
                        s.kind === "action"
                          ? "Actions"
                          : s.kind === "flow"
                            ? "Flows"
                            : "Procedures",
                      );
                    }}
                  />
                )}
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
                {page === "Storage" && workspace && (
                  <StoragePage workspace={workspace} />
                )}
                {page === "AI Sessions" && workspace && (
                  <AISessions
                    workspace={workspace}
                    initial={openSession}
                    onOpenItem={
                      admin
                        ? (kind, id) => {
                            setOpenAction(kind === "script" ? id : "");
                            go(editors[kind === "script" ? "action" : kind]);
                          }
                        : undefined
                    }
                  />
                )}
                {page === "Agent Library" && workspace && (
                  <AgentLibrary workspace={workspace} />
                )}
                {page === "Component Catalog" && workspace && (
                  <ComponentCatalog
                    workspace={workspace}
                    onOpenItem={
                      admin
                        ? (kind, id) => {
                            setOpenAction(kind === "script" ? id : "");
                            go(
                              kind === "resource_type"
                                ? "Connections"
                                : editors[kind === "script" ? "action" : kind],
                            );
                          }
                        : undefined
                    }
                  />
                )}
                {page === "Pipelines" && workspace && (
                  <Pipelines workspace={workspace} />
                )}
                {page === "Data tables" && workspace && (
                  <DataTables workspace={workspace} />
                )}
                {page === "AI overview" && <AIOverview onOpen={go} />}
                {page === "My AI" && <MyAI />}
                {page === "AI assistant" && <AssistantPage />}
                {page === "AI memory" && <AIMemory />}
                {page === "Connect a client" && <ConnectClient />}
                {page === "AI tools and access" && (
                  <AIToolsAccess admin={admin} />
                )}
                {page === "AI providers" && <AIProviders admin={admin} />}
                {page === "AI policy" && admin && <AIPolicy />}
                {page === "AI local models" && admin && (
                  <AILocalModels admin={admin} />
                )}
                {page === "AI knowledge" && admin && (
                  <AIKnowledge onOpen={go} />
                )}
                {page === "AI permissions" && <AIPermissions admin={admin} />}
                {page === "AI usage" && (
                  <AIUsagePage workspace={workspace} admin={admin} />
                )}
                {page === "AI evaluations" && (
                  <AIEvaluations workspace={workspace} />
                )}
                {page === "Connections" && workspace && (
                  <Connections workspace={workspace} />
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
                {page === "CI pipelines" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading CI Pipelines…" />}
                  >
                    <CIPipelines />
                  </Suspense>
                )}
                {page === "Delivery metrics" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading Delivery Metrics…" />
                    }
                  >
                    <DeliveryMetrics user={user} />
                  </Suspense>
                )}
                {page === "Change calendar" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading the Change Calendar…" />
                    }
                  >
                    <ChangeCalendar role={user.role} />
                  </Suspense>
                )}
                {page === "Recent changes" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading recent changes…" />}
                  >
                    <RecentChanges
                      key={area}
                      role={user.role}
                      servers={environments}
                      area={tabArea}
                    />
                  </Suspense>
                )}
                {page === "Runbooks" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Runbooks…" />}
                  >
                    <Runbooks
                      key={area}
                      workspace={workspaceId || undefined}
                      area={tabArea}
                    />
                  </Suspense>
                )}
                {page === "Actions" && admin && (
                  <Actions
                    workspace={workspaceId || undefined}
                    username={user.username}
                    initial={openAction}
                    servers={docker}
                    onOpenSession={openAISession}
                  />
                )}
                {page === "Flows" && (admin || automation.length > 0) && (
                  <Flows
                    workspace={workspaceId || undefined}
                    servers={docker}
                    canCreate={
                      admin ||
                      workspace?.role === "admin" ||
                      workspace?.role === "developer"
                    }
                  />
                )}
                {page === "Apps" && admin && (
                  <Apps
                    workspace={workspaceId || undefined}
                    servers={docker}
                    onOpenSession={openAISession}
                  />
                )}
                {page === "Dependencies" && admin && (
                  <DependencySettings workspace={workspaceId || undefined} />
                )}
                {page === "Fleets" && (
                  <Fleets environments={environments} user={user} />
                )}
                {page === "App catalog" && admin && (
                  <AppCatalog environments={environments} />
                )}
                {page === "App templates" && (
                  <AppTemplates environments={environments} user={user} />
                )}
                {page === "Registries" && admin && (
                  <Registries environments={docker} />
                )}
                {page === "Remote connections" && (
                  <RemoteConnections
                    admin={admin}
                    onOpenInTerminals={openTerminal}
                  />
                )}
                {page === "Remote sessions" && (
                  <RemoteSessions
                    onReplay={(id) => {
                      location.hash =
                        "Session%20recordings?recording=" +
                        encodeURIComponent(id);
                    }}
                  />
                )}
                {(admin || iacAccess) && page === "IaC overview" && (
                  <IacOverview />
                )}
                {(admin || iacAccess) && page === "IaC projects" && (
                  <IacProjects servers={docker} />
                )}
                {(admin || iacAccess) && page === "IaC runs" && <IacRuns />}
                {(admin || iacAccess) && page === "IaC drift" && <IacDrift />}
                {(admin || iacAccess) && page === "IaC resources" && (
                  <IacResources />
                )}
                {(admin || iacAccess) && page === "IaC policies" && (
                  <IacPolicies admin={admin} />
                )}
                {(admin || iacAccess) && page === "IaC runners" && (
                  <IacRunners servers={docker} admin={admin} />
                )}
                {page === "Session recordings" && (
                  <SessionRecordings admin={admin} />
                )}
                {page === "Access requests" && <AccessRequests admin={admin} />}
                {page === "Access policies" && admin && <AccessPolicies />}
                {page === "Access reviews" && admin && (
                  <AccessReviews
                    onOpenRequests={() => {
                      location.hash = "Access%20requests";
                    }}
                  />
                )}
                {page === "Terminals" && admin && (
                  <Terminals
                    environments={docker}
                    request={terminal}
                    onRequestHandled={() => setTerminal(null)}
                  />
                )}
                {page === "Schedules" && (admin || automation.length > 0) && (
                  <Schedules
                    workspace={workspaceId || undefined}
                    admin={admin}
                    canEdit={
                      admin ||
                      workspace?.role === "admin" ||
                      workspace?.role === "developer"
                    }
                  />
                )}
                {page === "HTTP routes" && (admin || automation.length > 0) && (
                  <HTTPRoutes
                    workspace={workspaceId || undefined}
                    admin={admin}
                    canEdit={
                      admin ||
                      workspace?.role === "admin" ||
                      workspace?.role === "developer"
                    }
                  />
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
                  <Approvals
                    workspace={workspaceId || undefined}
                    admin={admin}
                  />
                )}
                {page === "Git webhooks" && admin && <Webhooks />}
                {page === "Security" && (
                  <SecurityOverview user={user} shown={offers} />
                )}
                {page === "API" && <APIExplorer />}
                {page === "Servers" && (
                  <Servers
                    admin={admin}
                    onChanged={refresh}
                    onSelect={openServer}
                    onCluster={openCluster}
                    onSSHServer={(server) =>
                      openDetail({ kind: "ssh", server, tab: "files" })
                    }
                  />
                )}
                {page === "Kubernetes" && (
                  <Kubernetes
                    clusters={clusters}
                    selected={cluster}
                    onSelect={setCluster}
                    onOpen={openDetail}
                    onConnect={
                      admin ? () => setConnect("kubernetes") : undefined
                    }
                  />
                )}
                {page === "Docker Swarm" && (
                  <SwarmPage environments={environments} user={user} />
                )}
                {page === "Infrastructure overview" && (
                  <InfrastructureOverview admin={admin} />
                )}
                {page === "Monitoring" && <Monitoring admin={admin} />}
                {page === "Alerts" && (
                  <Alerts key={area} user={user} area={tabArea} />
                )}
                {page === "Notifications overview" && (
                  <NotificationsOverview user={user} />
                )}
                {page === "Channels" && admin && (
                  <Channels user={user} environments={environments} />
                )}
                {page === "Deliveries" && admin && <ChannelDeliveries />}
                {page === "ChatOps" && <ChatOps />}
                {page === "Sources" && <Sources user={user} />}
                {page === "Notification events" && <Events user={user} />}
                {page === "Templates" && <Templates user={user} />}
                {page === "Subscribers" && <Subscribers user={user} />}
                {page === "Notification settings" && (
                  <NotificationSettings user={user} />
                )}
                {page === "My notifications" && <MyNotifications />}
                {page === "Notification add-ons" && (
                  <NotifyAddOns admin={admin} />
                )}
                {page === "Routes" && (
                  <Routes user={user} environments={environments} />
                )}
                {(upcomingPages as Page[]).includes(page) && (
                  <Upcoming
                    page={page as UpcomingPage}
                    title={pageTitle(page)}
                  />
                )}
                {page === "Right-sizing" && (
                  <RightSizing
                    onOpenServer={openServer}
                    onOpenStack={(id) =>
                      openDetail({ kind: "stack", stack: id, tab: "overview" })
                    }
                  />
                )}
                {page === "Cost" && (
                  <CostPage
                    onOpenServer={(id) =>
                      openDetail({
                        kind: "server",
                        environment: id,
                        tab: "cost",
                      })
                    }
                    onOpenStack={(id) =>
                      openDetail({ kind: "stack", stack: id, tab: "cost" })
                    }
                  />
                )}
                {page === "Databases" && <Databases admin={admin} />}
                {page === "Cloud" && (
                  <CloudPage admin={admin} onOpenServer={openServer} />
                )}
                {page === "Proxmox" && admin && (
                  <Proxmox onOpenServer={openServer} />
                )}
                {page === "Marketplace" && admin && (
                  <Marketplace onOpenPlugin={(id) => openPlugin(id)} />
                )}
                {page === "Plugin" && admin && pluginRoute && (
                  <PluginWorkspace
                    id={pluginRoute.id}
                    tab={pluginRoute.tab}
                    detail={pluginRoute.detail}
                    connection={pluginRoute.connection}
                    area={area}
                    own={inOwn?.manifest.ownArea?.title}
                    onTabs={(tabs) =>
                      setTabsOffered({ id: pluginRoute.id, tabs })
                    }
                    onTab={(tab) => {
                      history.replaceState(
                        history.state,
                        "",
                        pluginHash(pluginRoute.id, tab),
                      );
                      setPluginRoute({ id: pluginRoute.id, tab });
                    }}
                    onMarketplace={() => go("Marketplace")}
                  />
                )}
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
                {page === "Preview" &&
                  (() => {
                    const site = sites.find((s) => s.id === siteId);
                    return site ? (
                      <PreviewPage
                        key={site.id}
                        site={site}
                        onContent={(file) => {
                          setContentFile(file);
                          go("Content");
                        }}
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
                {page === "Shares" && <Shares user={user} />}
                {page === "Spaces" && (
                  <DocsSpaces key={area} user={user} area={tabArea} />
                )}
                {page === "Docs search" && <DocsSearchPage />}
                {page === "Docs trash" && <DocsTrash />}
                {page === "Docs settings" && <DocsSettings />}
                {page === "Your work" && (
                  <WorkYourWork user={user.id} pages={search.pages} />
                )}
                {page === "Work projects" && <WorkProjects />}
                {page === "Issues" && tabArea ? (
                  <WorkIssues key={area} area={tabArea} />
                ) : (
                  isProjectPage(page) && <WorkProject page={page} />
                )}
                {page === "Work filters" && <WorkFilters />}
                {page === "Work dashboards" && <WorkDashboards />}
                {page === "Work plans" && <WorkPlans />}
                {page === "Work goals" && <WorkGoals />}
                {page === "Work teams" && <WorkTeams />}
                {page === "Work automation" && (
                  <WorkSettingsPage section="automation" />
                )}
                {page === "Work settings" && <WorkSettingsPage />}
                {page === "Share Users" && <ShareUsers />}
                {page === "Protocols" && <Protocols />}
                {page === "File Connections" && <FileConnections user={user} />}
                {page === "Business companies" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Companies…" />}
                  >
                    <BusinessCompanies />
                  </Suspense>
                )}
                {(page === "Business requests" ||
                  page === "Business servers" ||
                  page === "Business incidents") && (
                  <Suspense fallback={<RouteLoading label="Loading…" />}>
                    <BusinessRelated
                      key={page}
                      page={
                        page.slice("Business ".length) as
                          "requests" | "servers" | "incidents"
                      }
                    />
                  </Suspense>
                )}
                {page === "Business deals" && (
                  <Suspense fallback={<RouteLoading label="Loading Deals…" />}>
                    <BusinessDeals />
                  </Suspense>
                )}
                {page === "Business follow-ups" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Follow-Ups…" />}
                  >
                    <BusinessFollowUps />
                  </Suspense>
                )}
                {page === "Business playbooks" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Playbooks…" />}
                  >
                    <BusinessPlaybooks />
                  </Suspense>
                )}
                {page === "Business reports" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Reports…" />}
                  >
                    <BusinessReports />
                  </Suspense>
                )}
                {page === "Business directory" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Directory…" />}
                  >
                    <BusinessDirectory />
                  </Suspense>
                )}
                {page === "Business my page" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading My Page…" />}
                  >
                    <BusinessMyPage />
                  </Suspense>
                )}
                {page === "Business leave" && (
                  <Suspense fallback={<RouteLoading label="Loading Leave…" />}>
                    <BusinessLeave />
                  </Suspense>
                )}
                {page === "Business joining and leaving" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading Joining and Leaving…" />
                    }
                  >
                    <BusinessJoining />
                  </Suspense>
                )}
                {page === "Business time sheets" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Time Sheets…" />}
                  >
                    <BusinessTimeSheets />
                  </Suspense>
                )}
                {page === "Business equipment" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Equipment…" />}
                  >
                    <BusinessEquipment />
                  </Suspense>
                )}
                {page === "Business policies and news" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading Policies and News…" />
                    }
                  >
                    <BusinessPapers />
                  </Suspense>
                )}
                {page === "Business personal data" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Personal Data…" />}
                  >
                    <BusinessPersonalData />
                  </Suspense>
                )}
                {page === "Business contracts" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Contracts…" />}
                  >
                    <BusinessContracts />
                  </Suspense>
                )}
                {page === "Business quotes" && (
                  <Suspense fallback={<RouteLoading label="Loading Quotes…" />}>
                    <BusinessQuotes />
                  </Suspense>
                )}
                {page === "Business service catalogue" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading Service Catalogue…" />
                    }
                  >
                    <BusinessServices />
                  </Suspense>
                )}
                {page === "Business purchasing" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Purchasing…" />}
                  >
                    <BusinessPurchasing />
                  </Suspense>
                )}
                {page === "Business stock" && (
                  <Suspense fallback={<RouteLoading label="Loading Stock…" />}>
                    <BusinessStock />
                  </Suspense>
                )}
                {page === "Business expenses" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Expenses…" />}
                  >
                    <BusinessExpenses />
                  </Suspense>
                )}
                {page === "Business invoices" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Invoices…" />}
                  >
                    <BusinessInvoices />
                  </Suspense>
                )}
                {page === "Business margin" && (
                  <Suspense fallback={<RouteLoading label="Loading Margin…" />}>
                    <BusinessMargin />
                  </Suspense>
                )}
                {page === "Business budgets" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Budgets…" />}
                  >
                    <BusinessBudgets />
                  </Suspense>
                )}
                {page === "Advertising overview" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Advertising…" />}
                  >
                    <AdvertisingOverview user={user} />
                  </Suspense>
                )}
                {page === "Advertising campaigns" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Campaigns…" />}
                  >
                    <AdvertisingCampaigns />
                  </Suspense>
                )}
                {page === "Advertising create" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Create Ads…" />}
                  >
                    <AdvertisingCreate />
                  </Suspense>
                )}
                {page === "Advertising library" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading Creative Library…" />
                    }
                  >
                    <AdvertisingLibrary />
                  </Suspense>
                )}
                {page === "Advertising research" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Research…" />}
                  >
                    <AdvertisingResearch />
                  </Suspense>
                )}
                {page === "Advertising brands" && (
                  <Suspense fallback={<RouteLoading label="Loading Brands…" />}>
                    <AdvertisingBrands />
                  </Suspense>
                )}
                {page === "Advertising queue" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading Publishing Queue…" />
                    }
                  >
                    <AdvertisingQueue />
                  </Suspense>
                )}
                {page === "Advertising reports" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Reports…" />}
                  >
                    <AdvertisingReports />
                  </Suspense>
                )}
                {page === "Advertising insights" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading Insights…" />}
                  >
                    <AdvertisingInsights />
                  </Suspense>
                )}
                {page === "Advertising rules" && (
                  <Suspense
                    fallback={
                      <RouteLoading label="Loading Rules and Budgets…" />
                    }
                  >
                    <AdvertisingRules />
                  </Suspense>
                )}
                {page === "Advertising connections" && (
                  <Suspense
                    fallback={<RouteLoading label="Loading connections…" />}
                  >
                    <AdvertisingConnections />
                  </Suspense>
                )}
                {page === "Boards" && (
                  <WebViewsBoundary label="Boards">
                    <Boards
                      user={user}
                      environments={docker}
                      onOpenContainer={openContainer}
                    />
                  </WebViewsBoundary>
                )}
                {page === "Status overview" && (
                  <StatusOverview
                    role={user.role}
                    onMonitors={() => go("Monitors")}
                    onMaintenance={() => go("Maintenance")}
                    onNew={() => {
                      history.pushState(null, "", "#monitor/new");
                      dispatchEvent(new PopStateEvent("popstate"));
                    }}
                  />
                )}
                {page === "Monitors" && (
                  <Monitors role={user.role} environments={environments} />
                )}
                {page === "Status pages" && <StatusPages role={user.role} />}
                {page === "Status page incidents" && (
                  <Incidents role={user.role} />
                )}
                {page === "Incidents overview" && (
                  <IncidentsOverview role={user.role} />
                )}
                {page === "Incidents" && (
                  <IncidentsRoute key={area} role={user.role} area={tabArea} />
                )}
                {page === "On-call" && (
                  <OnCall role={user.role} userId={user.id} />
                )}
                {page === "Escalation policies" && (
                  <EscalationPolicies role={user.role} />
                )}
                {page === "My on-call" && <MyOnCall userId={user.id} />}
                {page === "Incident reports" && <IncidentReports />}
                {page === "Incident rules" && admin && <IncidentRules />}
                {page === "Inbound integrations" && admin && (
                  <IncidentIntegrations />
                )}
                {page === "Incident settings" && admin && <IncidentSettings />}
                {page === "Maintenance" && (
                  <UptimeMaintenance role={user.role} />
                )}
                {page === "Vantage points" && (
                  <VantagePoints role={user.role} />
                )}
                {page === "Status settings" && (
                  <StatusSettings role={user.role} />
                )}
                {page === "Docker sockets" && (
                  <DockerSockets role={user.role} />
                )}
                {page === "Uptime import" && admin && <KumaImport />}
                {page === "Web apps" && (
                  <WebViewsBoundary label="Web apps">
                    <WebApps
                      user={user}
                      environments={docker}
                      onOpenContainer={openContainer}
                    />
                  </WebViewsBoundary>
                )}
                {page === "Embed policy" && admin && (
                  <WebViewsBoundary label="The embed policy">
                    <EmbedPolicy />
                  </WebViewsBoundary>
                )}
                {page === "Hosts" && (
                  <Hosts
                    environments={docker}
                    selected={selected}
                    onSelect={setSelected}
                    admin={admin}
                    onConnect={admin ? () => setConnect(true) : undefined}
                  />
                )}
                {page === "Git repositories" && admin && (
                  <GitIntegration environments={docker} />
                )}
                {page === "Checkouts" && admin && <Checkouts />}
                {page === "Image builds" && admin && (
                  <Builds environments={docker} />
                )}
                {page === "Build runners" && admin && (
                  <Builders environments={docker} />
                )}
                {page === "Shared configuration" && admin && (
                  <>
                    <SectionTitle
                      eyebrow="Workspace"
                      title="Shared Configuration"
                      description="Variables and secrets for containers, Compose Stacks and builds."
                    />
                    <SharedValues />
                    <SecretBackends />
                  </>
                )}
                {page === "Image updates" && <ImageUpdates admin={admin} />}
                {page === "Update proposals" && (
                  <UpdateProposals admin={admin} />
                )}
                {page === "Azure containers" && <AzureContainers user={user} />}
                {page === "Compliance" && (
                  <Compliance role={user.role} userId={user.id} />
                )}
                {page === "Deploy Policies" && (
                  <DeployPolicies
                    environments={environments}
                    operator={user.role !== "viewer"}
                    admin={admin}
                  />
                )}
                {page === "Software" && <Software onOpen={openDetail} />}
                {page === "Supply chain" && (
                  <SupplyChain
                    admin={admin}
                    operator={user.role !== "viewer"}
                  />
                )}
                {page === "Tenants" && <Tenants />}
                {page === "Kill Switches" && admin && <KillSwitches />}
                {page === "Firewall" && <FirewallPage user={user} />}
                {page === "Detections" && <DetectionsPage user={user} />}
                {page === "File Integrity" && <FileIntegrityPage user={user} />}
                {page === "Cases" && <CasesPage user={user} />}
                {page === "Assessments" && <AssessmentsPage user={user} />}
                {page === "Hunt" && <HuntPage user={user} />}
                {page === "Secrets" && (
                  <SecretsPage
                    environments={environments}
                    admin={user.role === "admin"}
                  />
                )}
                {page === "Secret Scanning" && (
                  <SecretScanningPage user={user} />
                )}
                {page === "Security Reports" && (
                  <SecurityReportsPage user={user} />
                )}
                {page === "Fail2ban" && (
                  <Fail2banPage
                    user={user}
                    onOpenServer={(id) =>
                      openDetail({
                        kind: "server",
                        environment: id,
                        tab: "fail2ban",
                      })
                    }
                  />
                )}
                {page === "CrowdSec" && (
                  <CrowdSecPage
                    user={user}
                    onOpenServer={(id) =>
                      openDetail({
                        kind: "server",
                        environment: id,
                        tab: "crowdsec",
                      })
                    }
                  />
                )}
                {page === "Intrusion protection" && (
                  <IntrusionPage user={user} />
                )}
                {page === "Vulnerabilities" && (
                  <Vulnerabilities
                    role={user.role}
                    username={user.username}
                    environments={environments}
                    focus={findingFocus}
                    onClearFocus={() => setFindingFocus(undefined)}
                  />
                )}
                {page === "Networks" && (
                  <Networks
                    environments={docker}
                    selected={selected}
                    onSelect={setSelected}
                    user={user}
                    onConnect={admin ? () => setConnect(true) : undefined}
                  />
                )}
                {page === "Volumes" && (
                  <Volumes
                    environments={docker}
                    selected={selected}
                    onSelect={setSelected}
                    user={user}
                    onConnect={admin ? () => setConnect(true) : undefined}
                  />
                )}
                {page === "Resource syncs" && admin && <ResourceSyncs />}
                {page === "GitOps automation" && admin && <Automation />}
                {page === "Activity" && admin && <Audit />}
                {page === "Backups" && admin && (
                  <Backups
                    environments={environments}
                    server={backupServer}
                    onClearServer={() => setBackupServer(undefined)}
                    tab={backupTab}
                  />
                )}
                {page === "Proxmox Backup Server" && admin && <BackupServers />}
                {page === "Recovery" && (admin || recoveryAccess) && (
                  <Recovery />
                )}
                {page === "Recovery objectives" &&
                  (admin || recoveryAccess) && <RecoveryObjectives />}
                {page === "Recovery plans" && (admin || recoveryAccess) && (
                  <RecoveryPlans />
                )}
                {page === "Recovery runs" && (admin || recoveryAccess) && (
                  <RecoveryRuns />
                )}
                {page === "Recovery drills" && (admin || recoveryAccess) && (
                  <RecoveryDrills />
                )}
                {page === "Recovery reports" && (admin || recoveryAccess) && (
                  <RecoveryReports />
                )}
                {page === "Identity & access" && admin && <Identity />}
                {pageAreas[page as Exclude<Page, "Settings">] === "Observe" && (
                  <Suspense
                    fallback={
                      <RouteLoading label={`Opening ${pageTitle(page)}…`} />
                    }
                  >
                    {page === "Explore" && <ObserveExplore user={user} />}
                    {page === "Metrics browser" && (
                      <ObserveMetrics user={user} />
                    )}
                    {page === "Logs browser" && <ObserveLogs user={user} />}
                    {page === "Traces" && <ObserveTraces user={user} />}
                    {page === "Profiles" && <ObserveProfiles user={user} />}
                    {page === "Query Library" && (
                      <ObserveQueryLibrary user={user} />
                    )}
                    {page === "Alert rules" && <ObserveRules user={user} />}
                    {page === "Silences" && <ObserveSilences user={user} />}
                    {page === "Grafana migration" && admin && (
                      <ObserveMigration user={user} />
                    )}
                    {page === "Notification policies" && (
                      <ObservePolicies user={user} />
                    )}
                    {page === "SLOs" && <ObserveSLOs user={user} />}
                    {page === "Errors" && <Errors user={user} />}
                    {page === "Web analytics" && <WebAnalytics user={user} />}
                    {page === "Network quality" && (
                      <NetworkQuality user={user} />
                    )}
                    {page === "Data sources" && (
                      <ObserveSources user={user} environments={environments} />
                    )}
                    {page === "Ingestion" && admin && (
                      <ObserveIngestion
                        user={user}
                        environments={environments}
                      />
                    )}
                    {page === "Telemetry storage" && admin && (
                      <ObserveStorage user={user} />
                    )}
                    {page === "Correlations" && admin && (
                      <ObserveCorrelations user={user} />
                    )}
                    {page === "Snapshots" && <ObserveSnapshots user={user} />}
                  </Suspense>
                )}
                {page === "Import" && admin && (
                  <Import environments={environments} />
                )}
              </PageSuspense>
            </div>
          </ErrorBoundary>
        </main>
        {serves(edition, "ai") && (
          <AssistantButton
            node={pageSection(page)}
            title={pageTitle(page)}
            onAssistantPage={page === "AI assistant"}
          />
        )}
        <footer className="main-footer">
          {standalone ? (
            <span>
              {edition.product} <b> / </b> Part of {edition.family}.
            </span>
          ) : (
            <span>
              WeManageIt <b> / </b> Infrastructure, together.
            </span>
          )}
          <span>Self-hosted · AGPL-3.0 licensed</span>
        </footer>
      </div>
      {/* Core lets administrators read executions. */}
      {admin && <ExecutionWatch user={user} />}
      {connect && (
        <ErrorBoundary label="Dialog" compact>
          <Suspense fallback={null}>
            <EnvironmentForm
              kind={connect === "kubernetes" ? "kubernetes" : undefined}
              onClose={() => setConnect(false)}
              onSaved={refresh}
            />
          </Suspense>
        </ErrorBoundary>
      )}
    </div>
  );
}

// MissingResource explains a resource page that cannot be shown.
function MissingResource({
  what,
  loading,
  message,
  onBack,
  action,
  actionLabel,
}: {
  what: string;
  loading?: boolean;
  message?: string;
  onBack?: () => void;
  action?: () => void;
  actionLabel?: string;
}) {
  if (loading) return <p className="panel-note">Opening the {what}…</p>;
  return (
    <section className="rpanel missing-resource" aria-live="polite">
      <header>
        <h1>{message ? "Opens elsewhere" : `This ${what} is not available`}</h1>
      </header>
      <div className="rpanel-body">
        <p>
          {message ??
            `It may have been removed, renamed or replaced, or your role may not include it.`}
        </p>
        <div className="button-row">
          {action && (
            <button type="button" className="primary" onClick={action}>
              {actionLabel}
            </button>
          )}
          {onBack && (
            <button type="button" onClick={onBack}>
              Go Back
            </button>
          )}
        </div>
      </div>
    </section>
  );
}
