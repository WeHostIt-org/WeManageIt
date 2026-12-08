//! The sidebar by workspace area, as in the web app: the top bar's
//! Workspace Area switcher picks an area and the sidebar lists only its
//! pages, in the web's order, with the web's names and icons
//! (web/src/lib/workspaces.ts and the nav list in web/src/App.tsx). Pages
//! the app draws itself open here; the rest open from the web app inside
//! the window (webpage.rs). Opening a page from search or a link switches
//! the area to the page's own, and each server remembers its last area.

use std::cell::RefCell;
use std::collections::HashMap;
use std::rc::Rc;

use slint::{ComponentHandle, Image, ModelRc, SharedString, VecModel};

use crate::operations::catalog;
use crate::{on_ui, App, AppState, AppWindow, AreaEntry, NavEntry, Section};

/// Where a sidebar item goes.
#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Go {
    /// A section the app draws, on a tab (-1 for any tab).
    Section(Section, i32),
    /// A catalog page by slug, on a tab (-1 for any tab).
    Catalog(&'static str, i32),
    /// The web app's page, inside the window.
    Web,
}

/// Who sees an item, as on the web.
#[derive(Clone, Copy, PartialEq, Debug)]
enum Who {
    Everyone,
    /// Operators and administrators: not viewers.
    Operators,
    Admins,
}

pub struct Area {
    pub name: &'static str,
    pub icon: &'static str,
    pub description: &'static str,
}

/// The workspace areas, in the web's order (workspaceAreas), with the
/// switcher's icons and descriptions (WorkspaceSwitcher.tsx).
pub static AREAS: [Area; 14] = [
    Area { name: "Dashboard", icon: "layout-grid", description: "Your dashboards, arranged your way" },
    Area { name: "Overview", icon: "layout-dashboard", description: "Health, resources and activity" },
    Area { name: "Infrastructure", icon: "server", description: "Servers, containers and deployments" },
    Area { name: "Automation", icon: "workflow", description: "Procedures, Actions and Schedules" },
    Area { name: "Backup & Recovery", icon: "database-backup", description: "Database backups and recovery" },
    Area { name: "Security & Access", icon: "shield-check", description: "Account security and identity providers" },
    Area { name: "Integrations", icon: "plug", description: "Repositories, registries and APIs" },
    Area { name: "Websites", icon: "globe", description: "Content, previews and publishing" },
    Area { name: "Web Views", icon: "panels-top-left", description: "Embedded pages and container web apps" },
    Area { name: "File Sharing", icon: "folder-open", description: "Shares, grants and file transfers" },
    Area { name: "Status", icon: "activity", description: "Uptime monitors, maintenance and status" },
    Area { name: "Incidents", icon: "siren", description: "Incidents, on-call schedules and escalation" },
    Area { name: "Notifications", icon: "bell-ring", description: "Events, routing, channels and deliveries" },
    Area { name: "Observe", icon: "telescope", description: "Explore metrics, logs and traces; alert rules and data sources" },
];

/// Each area's id, as plugin manifests and Core name it (the web's
/// areaIds; pluginkit.Areas), in AREAS order.
pub static AREA_IDS: [&str; 14] = [
    "dashboard",
    "overview",
    "infrastructure",
    "automation",
    "backup-recovery",
    "security-access",
    "integrations",
    "websites",
    "web-views",
    "file-sharing",
    "status",
    "incidents",
    "notifications",
    "observe",
];

/// The area an id names; Integrations for one this app does not know.
pub fn area_by_id(id: &str) -> usize {
    AREA_IDS.iter().position(|a| *a == id).unwrap_or(INTEGRATIONS)
}

/// An installed plugin with a page, as the sidebar lists it: under
/// Integrations always, and in its area's Plugins group (/api/plugins).
#[derive(Clone, Debug, Default, PartialEq)]
pub struct NavPlugin {
    pub id: String,
    pub title: String,
    /// The area id it appears in besides Integrations (Core's choice or the
    /// manifest's), empty for Integrations only.
    pub area: String,
}

/// The installed plugins with a page, from /api/plugins.
pub fn nav_plugins(list: &serde_json::Value) -> Vec<NavPlugin> {
    list.as_array()
        .map(|a| {
            a.iter()
                .filter_map(|p| {
                    let title = p.pointer("/manifest/page/title").and_then(|v| v.as_str())?;
                    Some(NavPlugin {
                        id: p.get("id").and_then(|v| v.as_str()).unwrap_or("").to_string(),
                        title: title.to_string(),
                        area: p.get("area").and_then(|v| v.as_str()).unwrap_or("").to_string(),
                    })
                })
                .filter(|p| !p.id.is_empty())
                .collect()
        })
        .unwrap_or_default()
}

/// The web app's link to a plugin's page (pluginHash).
pub fn plugin_link(id: &str) -> String {
    format!("/#plugin/{}", catalog::urlencode(id))
}

const DASHBOARD: usize = 0;
const OVERVIEW: usize = 1;
const INFRA: usize = 2;
const AUTOMATION: usize = 3;
const BACKUP: usize = 4;
const SECURITY: usize = 5;
const INTEGRATIONS: usize = 6;
const WEBSITES: usize = 7;
const WEB_VIEWS: usize = 8;
const FILES: usize = 9;
const STATUS: usize = 10;
const INCIDENTS: usize = 11;
const NOTIFY: usize = 12;
const OBSERVE: usize = 13;

impl Item {
    /// The area index it is in (AREAS).
    pub fn area(&self) -> usize {
        self.area
    }

    /// The area it is in, as the web's areaTitle.
    pub fn area_name(&self) -> &'static str {
        AREAS[self.area].name
    }
}

pub struct Item {
    /// The web app's page name, which its links use (#Service%20map).
    pub page: &'static str,
    /// The sidebar's name for it (Title Case, the web's navTitle).
    pub label: &'static str,
    pub icon: &'static str,
    area: usize,
    who: Who,
    pub go: Go,
}

const fn item(page: &'static str, label: &'static str, icon: &'static str, area: usize, who: Who, go: Go) -> Item {
    Item { page, label, icon, area, who, go }
}

use Go::{Catalog as C, Section as S, Web as W};
use Who::{Admins as A, Everyone as E, Operators as O};

/// Every sidebar page in the web's order (allNav). The web also hides
/// Kubernetes without a cluster, Websites pages from people in no site,
/// File Sharing pages from people without a grant and Automation pages from
/// people in no workspace; the desktop shows those and the page says when
/// there is nothing for you.
pub static ITEMS: &[Item] = &[
    item("Dashboard", "Dashboard", "layout-grid", DASHBOARD, E, W),
    item("Manage dashboards", "Manage Dashboards", "sliders-horizontal", DASHBOARD, E, C("dashboards", -1)),
    item("Overview", "Overview", "layout-dashboard", OVERVIEW, E, S(Section::Overview, -1)),
    item("Search", "Search", "search", OVERVIEW, E, W),
    item("Infrastructure overview", "Overview", "activity", INFRA, E, S(Section::Infra, -1)),
    item("Environments", "Environments", "server", INFRA, E, S(Section::Environments, -1)),
    item("Inventory", "Inventory", "tags", INFRA, E, S(Section::Inventory, -1)),
    item("Service map", "Service Map", "network", INFRA, E, S(Section::Servicemap, -1)),
    item("Hardware", "Hardware", "cpu", INFRA, E, S(Section::Hardware, -1)),
    item("Fleets", "Fleets", "satellite", INFRA, E, S(Section::Fleets, -1)),
    item("App templates", "App Templates", "layout-template", INFRA, E, S(Section::Templates, -1)),
    item("Kubernetes", "Kubernetes", "ship", INFRA, E, S(Section::Kubernetes, -1)),
    item("Docker Swarm", "Docker Swarm", "hexagon", INFRA, E, S(Section::Swarm, -1)),
    item("Servers", "Servers", "server", INFRA, E, S(Section::Servers, -1)),
    item("Hosts", "Hosts", "cpu", INFRA, E, S(Section::Hosts, -1)),
    item("Monitoring", "Monitoring", "gauge", INFRA, E, S(Section::Monitoring, -1)),
    item("Alerts", "Alerts", "siren", OVERVIEW, E, C("alerts", -1)),
    item("Cost", "Cost", "coins", OVERVIEW, E, C("cost", -1)),
    item("Security", "Security", "shield-check", SECURITY, E, C("account", -1)),
    item("Marketplace", "Marketplace", "store", INTEGRATIONS, A, C("marketplace", -1)),
    item("API", "API", "code-xml", INTEGRATIONS, E, C("api", -1)),
    item("Containers", "Containers", "box", INFRA, E, S(Section::Containers, -1)),
    item("Images", "Images", "disc-3", INFRA, E, S(Section::Images, -1)),
    item("Networks", "Networks", "network", INFRA, E, S(Section::Networks, -1)),
    item("Volumes", "Volumes", "hard-drive", INFRA, E, S(Section::Volumes, -1)),
    item("Image updates", "Image Updates", "bell-ring", INFRA, E, S(Section::Images, 1)),
    item("Azure containers", "Azure Containers", "cloud", INFRA, E, S(Section::Azure, -1)),
    item("Vulnerabilities", "Vulnerabilities", "shield-alert", SECURITY, E, C("vulnerabilities", -1)),
    item("Software", "Software", "package-search", SECURITY, E, C("software", -1)),
    item("Compliance", "Compliance", "shield-check", SECURITY, E, C("compliance", -1)),
    item("Fail2ban", "Fail2ban", "shield-ban", SECURITY, E, C("fail2ban", -1)),
    item("Change calendar", "Change Calendar", "calendar-range", AUTOMATION, E, S(Section::Changes, -1)),
    item("Shared configuration", "Shared Configuration", "settings", INTEGRATIONS, A, C("shared-configuration", -1)),
    item("Compose stacks", "Compose Stacks", "layers", INFRA, A, S(Section::Stacks, -1)),
    item("Registries", "Registries", "package", INTEGRATIONS, A, C("registries", -1)),
    item("Proxmox", "Proxmox", "server", INFRA, A, S(Section::Proxmox, -1)),
    item("Workspace home", "Workspace Home", "layout-grid", AUTOMATION, E, C("workspace", -1)),
    item("Executions", "Executions", "history", AUTOMATION, A, S(Section::Executions, -1)),
    item("Git repositories", "Git Repositories", "git-branch", INTEGRATIONS, A, C("git", -1)),
    item("Checkouts", "Checkouts", "folder-git-2", AUTOMATION, A, C("checkouts", -1)),
    item("Image builds", "Image Builds", "hammer", AUTOMATION, A, C("builds", -1)),
    item("Build runners", "Build Runners", "factory", AUTOMATION, A, C("runners", -1)),
    item("Resource syncs", "Resource Syncs", "workflow", AUTOMATION, A, C("syncs", -1)),
    item("GitOps automation", "GitOps Automation", "repeat", AUTOMATION, A, C("gitops", -1)),
    item("Procedures", "Procedures", "workflow", AUTOMATION, A, C("procedures", -1)),
    item("Runbooks", "Runbooks", "book-open-check", AUTOMATION, A, C("runbooks", -1)),
    item("Actions", "Scripts", "zap", AUTOMATION, A, W),
    item("Flows", "Flows", "waypoints", AUTOMATION, E, C("flows", -1)),
    item("Apps", "Apps", "app-window", AUTOMATION, A, C("apps", -1)),
    item("Dependencies", "Dependencies", "package-open", AUTOMATION, A, C("dependencies", -1)),
    item("Terminals", "Terminals", "square-terminal", INFRA, A, S(Section::Terminals, -1)),
    item("Schedules", "Schedules", "calendar-clock", AUTOMATION, E, C("schedules", -1)),
    item("HTTP routes", "HTTP Routes", "globe", AUTOMATION, E, C("http-routes", -1)),
    item("Triggers", "Triggers", "radio", AUTOMATION, A, C("triggers", -1)),
    item("Workers", "Workers", "boxes", AUTOMATION, A, C("workers", -1)),
    item("Versions", "Versions", "git-compare", AUTOMATION, A, C("versions", -1)),
    item("Changes & promotion", "Changes & Promotion", "git-merge", AUTOMATION, A, C("promotions", -1)),
    item("Delivery settings", "Delivery Settings", "settings-2", AUTOMATION, A, C("delivery", -1)),
    item("Git webhooks", "Git Webhooks", "git-branch", INTEGRATIONS, A, C("webhooks", -1)),
    item("Content", "Content", "file-text", WEBSITES, E, W),
    item("Assets", "Assets", "image", WEBSITES, E, C("site-assets", -1)),
    item("Code", "Code", "file-code-corner", WEBSITES, A, W),
    item("Preview", "Preview", "monitor-play", WEBSITES, E, W),
    item("Changes", "Changes", "git-pull-request", WEBSITES, E, C("site-changes", -1)),
    item("Releases", "Releases", "rocket", WEBSITES, E, C("site-releases", -1)),
    item("Onboarding report", "Onboarding Report", "clipboard-check", WEBSITES, E, C("site-report", -1)),
    item("Sites", "Sites", "globe", WEBSITES, E, C("sites", -1)),
    item("Shares", "Shares", "folder-open", FILES, E, C("shares", -1)),
    item("Share Users", "Share Users", "user-round", FILES, E, C("share-users", -1)),
    item("Protocols", "Protocols", "network", FILES, A, C("protocols", -1)),
    item("File Connections", "File Connections", "cable", FILES, E, C("file-connections", -1)),
    item("Boards", "Boards", "panels-top-left", WEB_VIEWS, E, W),
    item("Web apps", "Web Apps", "scan-search", WEB_VIEWS, E, C("web-apps", -1)),
    item("Embed policy", "Embed Policy", "lock-keyhole", WEB_VIEWS, A, C("embed-policy", -1)),
    item("Status overview", "Status Overview", "activity", STATUS, E, C("status-overview", -1)),
    item("Monitors", "Monitors", "heart-pulse", STATUS, E, W),
    item("Status pages", "Status Pages", "monitor-smartphone", STATUS, E, S(Section::Status, 0)),
    item("Status page incidents", "Status Page Incidents", "megaphone", STATUS, E, S(Section::Status, 1)),
    item("Maintenance", "Maintenance", "calendar-clock", STATUS, E, S(Section::Status, 2)),
    item("Docker sockets", "Docker Sockets", "cable", STATUS, A, C("docker-sockets", -1)),
    item("Vantage points", "Vantage Points", "radio-tower", STATUS, E, C("vantage", -1)),
    item("Status settings", "Status Settings", "sliders-horizontal", STATUS, E, C("status-settings", -1)),
    item("Uptime import", "Uptime Import", "import", STATUS, A, C("uptime-import", -1)),
    item("Incidents overview", "Incidents Overview", "siren", INCIDENTS, E, C("incidents-overview", -1)),
    item("Incidents", "Incidents", "octagon-alert", INCIDENTS, E, S(Section::Incidents, -1)),
    item("On-call", "On-Call", "calendar-clock", INCIDENTS, E, S(Section::Oncall, 1)),
    item("Escalation policies", "Escalation Policies", "workflow", INCIDENTS, E, S(Section::Oncall, 2)),
    item("My on-call", "My On-Call", "bell-ring", INCIDENTS, E, S(Section::Oncall, 0)),
    item("Incident reports", "Incident Reports", "gauge", INCIDENTS, E, C("incident-reports", -1)),
    item("Incident rules", "Incident Rules", "sliders-horizontal", INCIDENTS, A, C("incident-rules", -1)),
    item("Inbound integrations", "Inbound Integrations", "plug", INCIDENTS, A, C("inbound", -1)),
    item("Incident settings", "Incident Settings", "settings-2", INCIDENTS, A, C("incident-settings", -1)),
    item("Notifications overview", "Overview", "layout-dashboard", NOTIFY, O, C("notify-overview", -1)),
    item("Notification events", "Events", "scroll-text", NOTIFY, O, C("notify-events", -1)),
    item("Sources", "Sources", "inbox", NOTIFY, O, C("notify-sources", -1)),
    item("Routes", "Routes", "waypoints", NOTIFY, O, C("notify-routes", -1)),
    item("Event types", "Event Types", "tags", NOTIFY, O, C("event-types", -1)),
    item("Templates", "Templates", "file-text", NOTIFY, O, W),
    item("Channels", "Channels", "megaphone", NOTIFY, A, C("channels", -1)),
    item("Subscribers", "Subscribers", "user-cog", NOTIFY, O, C("subscribers", -1)),
    item("Deliveries", "Deliveries", "history", NOTIFY, A, C("deliveries", -1)),
    item("Notification add-ons", "Add-Ons", "puzzle", NOTIFY, O, C("notify-add-ons", -1)),
    item("Notification settings", "Settings", "settings-2", NOTIFY, O, C("notify-settings", -1)),
    item("My notifications", "My Notifications", "bell-ring", NOTIFY, E, C("my-notifications", -1)),
    item("Explore", "Explore", "telescope", OBSERVE, E, W),
    item("Metrics browser", "Metrics Browser", "gauge", OBSERVE, E, C("metrics", -1)),
    item("Logs browser", "Logs Browser", "scroll-text", OBSERVE, E, C("logs", -1)),
    item("Traces", "Traces", "waypoints", OBSERVE, E, C("traces", -1)),
    item("Profiles", "Profiles", "flame", OBSERVE, E, C("profiles", -1)),
    item("Alert rules", "Alert Rules", "bell-ring", OBSERVE, E, C("rules", -1)),
    item("Silences", "Silences", "bell-off", OBSERVE, E, C("silences", -1)),
    item("SLOs", "SLOs", "target", OBSERVE, E, C("slos", -1)),
    item("Data sources", "Data Sources", "database", OBSERVE, E, C("datasources", -1)),
    item("Ingestion", "Ingestion", "inbox", OBSERVE, A, C("ingestion", -1)),
    item("Telemetry storage", "Telemetry Storage", "hard-drive", OBSERVE, A, C("telemetry-storage", -1)),
    item("Correlations", "Correlations", "link-2", OBSERVE, A, C("correlations", -1)),
    item("Snapshots", "Snapshots", "camera", OBSERVE, E, C("snapshots", -1)),
    item("Approvals", "Approvals", "badge-check", AUTOMATION, E, S(Section::Approvals, -1)),
    item("Connections", "Connections", "plug", AUTOMATION, E, C("connections", -1)),
    item("Storage", "Storage", "archive", AUTOMATION, E, C("storage", -1)),
    item("Data tables", "Data Tables", "table-2", AUTOMATION, E, C("datatables", -1)),
    item("AI usage", "AI Usage", "sparkles", AUTOMATION, E, C("ai-usage", -1)),
    item("Pipelines", "Pipelines", "git-fork", AUTOMATION, E, C("pipelines", -1)),
    item("Folders", "Folders", "folder-tree", AUTOMATION, E, C("folders", -1)),
    item("Trash", "Trash", "trash-2", AUTOMATION, E, C("trash", -1)),
    item("Workspace settings", "Workspace Settings", "sliders-horizontal", AUTOMATION, E, C("workspace-settings", -1)),
    item("Activity", "Activity", "history", OVERVIEW, A, C("activity", -1)),
    item("Service logs", "Service Logs", "scroll-text", OVERVIEW, A, W),
    item("Backups", "Backups", "database-backup", BACKUP, A, S(Section::Backups, -1)),
    item("Identity & access", "Identity & Access", "user-cog", SECURITY, A, C("identity", -1)),
    item("Import", "Import", "import", INTEGRATIONS, A, C("import", -1)),
];

/// The Core module that serves a sidebar page (internal/edition's module
/// IDs), from the API routes the page reads. An edition that does not
/// serve the module leaves the page out (docs/EDITIONS.md).
pub fn module_of(page: &str) -> &'static str {
    match page {
        "Dashboard" | "Manage dashboards" => "dashboards",
        // The web's pageModules has no module for Overview: only full
        // WeManageIt lists it. No edition names a "full" module, and the
        // full edition serves every module, so only it keeps the page.
        "Overview" => "full",
        "Profiles" => "addons",
        "Search" => "search",
        "Infrastructure overview" | "Monitoring" => "monitoring",
        "Environments" => "environments",
        "Inventory" | "Service map" => "inventory",
        "Hardware" | "Hosts" => "hosts",
        "Fleets" => "fleets",
        "App templates" => "templates",
        "Kubernetes" => "kubernetes",
        "Docker Swarm" => "swarm",
        "Servers" => "agents",
        "Alerts" => "alerts",
        "Cost" => "costs",
        "Security" | "Identity & access" => "auth",
        "Marketplace" => "plugins",
        "API" => "api",
        "Containers" | "Images" | "Networks" | "Volumes" => "containers",
        "Image updates" => "updates",
        "Azure containers" => "aci",
        "Vulnerabilities" => "vulnerabilities",
        "Software" => "software",
        "Compliance" => "compliance",
        "Fail2ban" => "fail2ban",
        "Change calendar" => "changes",
        "Shared configuration" | "Compose stacks" => "stacks",
        "Registries" => "registries",
        "Proxmox" => "proxmox",
        "Workspace home" | "Folders" | "Trash" | "Workspace settings" => "workspaces",
        "Executions" => "jobs",
        "Git repositories" => "git",
        "Checkouts" => "checkouts",
        "Image builds" => "builds",
        "Build runners" => "builders",
        "Resource syncs" | "GitOps automation" => "gitops",
        "Procedures" => "procedures",
        "Runbooks" => "runbooks",
        "Actions" | "Dependencies" => "actions",
        "Flows" | "AI usage" => "flows",
        "Apps" => "apps",
        "Terminals" => "terminals",
        "Schedules" => "schedules",
        "HTTP routes" => "routes",
        "Triggers" => "triggers",
        "Workers" => "workers",
        "Versions" | "Changes & promotion" | "Delivery settings" => "delivery",
        "Git webhooks" => "webhooks",
        "Content" | "Assets" | "Code" | "Preview" | "Changes" | "Releases" | "Onboarding report" | "Sites" => "websites",
        "Shares" | "Share Users" | "Protocols" | "File Connections" => "fileshare",
        "Boards" | "Web apps" | "Embed policy" => "webviews",
        "Approvals" => "approvals",
        "Connections" => "connresources",
        "Storage" => "storage",
        "Data tables" => "datatables",
        "Pipelines" => "pipelines",
        "Activity" => "audit",
        "Service logs" => "servicelogs",
        "Backups" => "backups",
        "Import" => "imports",
        _ => match ITEMS.iter().find(|it| it.page == page).map(|it| it.area) {
            Some(STATUS) => "uptime",
            Some(INCIDENTS) => "incidents",
            Some(NOTIFY) => "notify",
            Some(OBSERVE) => "observability",
            _ => "",
        },
    }
}

/// The area a standalone edition opens in, the one that is its product.
pub fn home_area(edition: &str) -> Option<usize> {
    match edition {
        "status" => Some(STATUS),
        "observe" => Some(OBSERVE),
        "vulnerabilities" => Some(SECURITY),
        "backup" => Some(BACKUP),
        _ => None,
    }
}

/// The web app's link to a page, as the sidebar opens it.
pub fn web_link(page: &str) -> String {
    format!("/#{}", catalog::urlencode(page))
}

/// The web's Scripts studio in an Automation workspace (the sidebar's
/// chosen one when empty), at one script when `script` is given. The web
/// keeps its workspace in the page, not the link, so the link names it.
pub fn scripts_link(workspace: &str, script: &str) -> String {
    let workspace = if workspace.is_empty() { catalog::workspace_id() } else { workspace.to_string() };
    let mut q = vec![];
    if !workspace.is_empty() {
        q.push(format!("workspace={}", catalog::urlencode(&workspace)));
    }
    if !script.is_empty() {
        q.push(format!("script={}", catalog::urlencode(script)));
    }
    if q.is_empty() {
        web_link("Actions")
    } else {
        format!("{}?{}", web_link("Actions"), q.join("&"))
    }
}

/// The Websites pages in the web view, which work on the site chosen in
/// the sidebar's Website picker.
const SITE_PAGES: [&str; 3] = ["Content", "Code", "Preview"];

/// A Websites page in the web view for the sidebar's chosen site. The web
/// keeps its site in the page, not the link, so the link names it.
pub fn site_link(page: &str) -> String {
    let site = crate::operations::sitecommon::site_id();
    if site.is_empty() {
        web_link(page)
    } else {
        format!("{}?site={}", web_link(page), catalog::urlencode(&site))
    }
}

/// A sidebar page's web link, with what the sidebar's pickers chose.
fn item_link(page: &str, workspace: &str, script: &str) -> String {
    match page {
        "Actions" => scripts_link(workspace, script),
        p if SITE_PAGES.contains(&p) => site_link(p),
        p => web_link(p),
    }
}

/// Whether a sidebar web page names a picker's choice that is not read yet
/// (the first visit after signing in).
fn waits_for_pickers(page: &str) -> bool {
    (page == "Actions" && !catalog::workspaces_loaded()) || (SITE_PAGES.contains(&page) && !crate::operations::sitecommon::loaded())
}

macro_rules! icons {
    ($($name:literal),* $(,)?) => {
        /// The icons the app has, by name.
        pub static ICON_NAMES: &[&str] = &[$($name),*];

        /// An icon's SVG, from the web's Lucide set (icons/lucide, ISC).
        pub fn svg(name: &str) -> Option<&'static [u8]> {
            match name {
                $($name => Some(include_bytes!(concat!("../icons/lucide/", $name, ".svg"))),)*
                _ => None,
            }
        }
    };
}

icons!(
    "activity",
    "app-window",
    "archive",
    "badge-check",
    "bell",
    "bell-off",
    "bell-ring",
    "book-open",
    "book-marked",
    "book-open-check",
    "briefcase",
    "box",
    "boxes",
    "cable",
    "calendar-clock",
    "calendar-days",
    "calendar-range",
    "camera",
    "check",
    "circle-check",
    "circle-help",
    "clipboard-list",
    "compass",
    "credit-card",
    "chevron-down",
    "clipboard-check",
    "cloud",
    "code-xml",
    "coins",
    "cpu",
    "database",
    "database-backup",
    "disc-3",
    "download",
    "external-link",
    "eye-off",
    "factory",
    "file-code-corner",
    "file-text",
    "file-up",
    "flame",
    "folder-git-2",
    "folder-open",
    "folder-tree",
    "gauge",
    "git-branch",
    "git-compare",
    "git-fork",
    "git-merge",
    "git-pull-request",
    "globe",
    "hammer",
    "hard-drive",
    "heart-pulse",
    "hexagon",
    "history",
    "image",
    "import",
    "inbox",
    "key-round",
    "layers",
    "layout-dashboard",
    "layout-grid",
    "layout-template",
    "life-buoy",
    "link-2",
    "list-checks",
    "lock",
    "lock-keyhole",
    "log-out",
    "mail",
    "megaphone",
    "message-square",
    "monitor-play",
    "monitor-smartphone",
    "network",
    "octagon-alert",
    "package",
    "package-check",
    "package-open",
    "package-search",
    "panel-left-close",
    "panel-left-open",
    "panels-top-left",
    "person-standing",
    "plug",
    "plus",
    "puzzle",
    "radio",
    "radio-tower",
    "refresh-cw",
    "repeat",
    "rocket",
    "satellite",
    "scan-search",
    "scroll-text",
    "search",
    "server",
    "settings",
    "settings-2",
    "shield",
    "shield-alert",
    "shield-ban",
    "shield-check",
    "ship",
    "shopping-cart",
    "siren",
    "sliders-horizontal",
    "sparkles",
    "square-terminal",
    "store",
    "table-2",
    "tags",
    "target",
    "telescope",
    "trash-2",
    "user-cog",
    "user-round",
    "users",
    "waypoints",
    "workflow",
    "wrench",
    "zap",
);

thread_local! {
    static IMAGES: RefCell<HashMap<&'static str, Image>> = RefCell::new(HashMap::new());
}

/// An icon as an image, white so the sidebar can tint it.
pub fn icon(name: &'static str) -> Image {
    IMAGES.with(|cache| {
        cache.borrow_mut().entry(name).or_insert_with(|| svg(name).and_then(|bytes| Image::load_from_svg_data(bytes).ok()).unwrap_or_default()).clone()
    })
}

/// The sidebar's state: the signed-in role, the area shown, the items it
/// lists and the page last opened in each area.
#[derive(Default)]
pub struct Nav {
    role: String,
    area: usize,
    shown: Vec<usize>,
    last: HashMap<usize, usize>,
    plugins: Vec<NavPlugin>,
    /// The plugins in the shown area's Plugins group, by index.
    group: Vec<usize>,
    /// The connected server's edition: the pages it does not serve are left
    /// out.
    pub edition: wmi_desktop_core::edition::Edition,
    /// The switcher's rows: the areas the edition serves, by index.
    rows: Vec<usize>,
    /// The person's sections (crate::sections): hidden pages leave the
    /// sidebar.
    pub sections: crate::sections::View,
}

impl Nav {
    fn sees(&self, who: Who) -> bool {
        // Until /api/me answers, everything shows.
        match who {
            Who::Everyone => true,
            Who::Operators => self.role != "viewer",
            Who::Admins => self.role.is_empty() || self.role == "admin",
        }
    }

    /// Whether the edition serves a page, whoever is signed in.
    pub fn serves(&self, page: &str) -> bool {
        self.edition.has(module_of(page))
    }

    /// Whether the person may open an item: their role and the edition.
    /// The Sections page lists these.
    fn offers(&self, it: &Item) -> bool {
        self.sees(it.who) && self.serves(it.page)
    }

    /// Whether the sidebar lists an item for the person signed in: one they
    /// may open, in a section they did not hide (crate::sections).
    fn shows(&self, it: &Item) -> bool {
        self.offers(it) && crate::sections::visible(&self.sections, &crate::sections::key(it))
    }

    /// The items the person may open, for the Sections page.
    pub fn offered(&self) -> Vec<usize> {
        (0..ITEMS.len()).filter(|i| self.offers(&ITEMS[*i])).collect()
    }

    /// Whether the person hid every page of an area they may open, so the
    /// switcher leaves it out.
    fn hidden_area(&self, area: usize) -> bool {
        ITEMS.iter().any(|it| it.area == area && self.offers(it)) && !self.has(area)
    }

    fn has(&self, area: usize) -> bool {
        ITEMS.iter().any(|it| it.area == area && self.shows(it))
    }

    /// Whether the edition serves any of an area's pages.
    fn served(&self, area: usize) -> bool {
        ITEMS.iter().any(|it| it.area == area && self.serves(it.page))
    }

    /// The area a switcher row shows.
    fn area_at(&self, row: usize) -> usize {
        self.rows.get(row).copied().unwrap_or(INFRA)
    }

    /// The area whose Plugins group lists a plugin, as the web's
    /// pluginArea: its own when this app knows it and the person can open
    /// it, else Integrations only.
    fn placed(&self, p: &NavPlugin) -> usize {
        let a = area_by_id(&p.area);
        if self.has(a) {
            a
        } else {
            INTEGRATIONS
        }
    }

    /// The plugin whose page the window shows, if any.
    fn open_plugin(&self, s: &AppState) -> Option<usize> {
        if s.get_section() != Section::Web {
            return None;
        }
        let page = s.get_web_page();
        self.plugins.iter().position(|p| {
            let link = plugin_link(&p.id);
            page.as_str() == link || page.strip_prefix(link.as_str()).is_some_and(|rest| rest.starts_with('/') || rest.starts_with('?'))
        })
    }

    /// Marks the open item or plugin in the shown area.
    fn mark_rows(&self, s: &AppState) {
        if let Some(pi) = self.open_plugin(s) {
            let row = if self.area == INTEGRATIONS { (self.shown.len() + pi) as i32 } else { -1 };
            s.set_nav_active(row);
            s.set_plugin_active(self.group.iter().position(|x| *x == pi).map_or(-1, |r| r as i32));
            return;
        }
        s.set_plugin_active(-1);
        let row = current(s).and_then(|i| self.shown.iter().position(|x| *x == i));
        s.set_nav_active(row.map_or(-1, |r| r as i32));
    }

    /// Shows `area` in the sidebar and the switcher.
    fn paint(&mut self, s: &AppState, area: usize) {
        self.area = area;
        self.shown = ITEMS.iter().enumerate().filter(|(_, it)| it.area == area && self.shows(it)).map(|(i, _)| i).collect();
        let mut rows: Vec<NavEntry> = self
            .shown
            .iter()
            .map(|i| {
                let it = &ITEMS[*i];
                NavEntry { label: it.label.into(), icon: icon(it.icon), count_of: count_of(it.page), ..Default::default() }
            })
            .collect();
        // Integrations lists every plugin, marking the other area of one
        // placed elsewhere; other areas list theirs under Plugins.
        self.group.clear();
        if area == INTEGRATIONS {
            for p in &self.plugins {
                let placed = self.placed(p);
                let other = placed != INTEGRATIONS;
                rows.push(NavEntry {
                    label: p.title.as_str().into(),
                    icon: icon("puzzle"),
                    count_of: 0,
                    tag: if other { icon(AREAS[placed].icon) } else { Image::default() },
                    tag_label: if other { format!("Appears in {}", AREAS[placed].name).into() } else { SharedString::new() },
                });
            }
        } else {
            self.group = (0..self.plugins.len()).filter(|i| self.placed(&self.plugins[*i]) == area).collect();
        }
        s.set_nav_items(ModelRc::new(VecModel::from(rows)));
        let group: Vec<NavEntry> =
            self.group.iter().map(|i| NavEntry { label: self.plugins[*i].title.as_str().into(), icon: icon("puzzle"), ..Default::default() }).collect();
        s.set_plugin_items(ModelRc::new(VecModel::from(group)));
        // The switcher lists only the areas the edition serves.
        self.rows = (0..AREAS.len()).filter(|a| self.served(*a) && !self.hidden_area(*a)).collect();
        let areas: Vec<AreaEntry> = self
            .rows
            .iter()
            .map(|&i| {
                let x = &AREAS[i];
                let allowed = self.has(i);
                AreaEntry {
                    name: x.name.into(),
                    description: if allowed { x.description.into() } else { SharedString::from("Administrator access required") },
                    icon: icon(x.icon),
                    allowed,
                }
            })
            .collect();
        s.set_areas(ModelRc::new(VecModel::from(areas)));
        s.set_area_index(self.rows.iter().position(|a| *a == area).map_or(-1, |r| r as i32));
        s.set_nav_area(AREAS[area].name.into());
        crate::operations::catalog::picker(s, area == AUTOMATION);
        s.set_nav_area_icon(icon(AREAS[area].icon));
        // The open page is marked only when it is in this area.
        self.mark_rows(s);
    }

    /// Marks the item for what the window shows, switching to its area.
    /// True when the area changed.
    fn mark(&mut self, s: &AppState) -> bool {
        let settings = s.get_section() == Section::Web && s.get_web_page() == web_link("Settings").as_str();
        s.set_settings_active(settings);
        s.set_sec_notice(SharedString::new());
        // A plugin's page stays in the area it was opened in when that area
        // lists it (Integrations lists all), else opens in its own, as the
        // web's pluginOpensIn.
        if let Some(pi) = self.open_plugin(s) {
            let placed = self.placed(&self.plugins[pi]);
            let changed = self.area != INTEGRATIONS && self.area != placed;
            if changed {
                self.paint(s, placed);
            } else {
                self.mark_rows(s);
            }
            return changed;
        }
        let Some(i) = current(s) else {
            s.set_nav_active(-1);
            s.set_plugin_active(-1);
            s.set_sec_notice(SharedString::new());
            return false;
        };
        let area = ITEMS[i].area;
        // A page reached from a link while hidden in the person's sections
        // still opens, with a line saying so and Show It (an administrator's
        // lock shows Hidden By Your Administrator instead, not_included).
        let key = crate::sections::key(&ITEMS[i]);
        let hidden = self.offers(&ITEMS[i]) && !crate::sections::visible(&self.sections, &key) && !crate::sections::admin_hidden(&self.sections, &key);
        s.set_sec_notice(if hidden { format!("{} is hidden in your sections.", ITEMS[i].label).into() } else { SharedString::new() });
        // A page the edition does not serve shows Not Included in place,
        // and the sidebar stays where it was; so does a page whose whole
        // area is hidden.
        if !self.serves(ITEMS[i].page) || !self.has(area) {
            self.mark_rows(s);
            return false;
        }
        let changed = area != self.area;
        if changed {
            self.paint(s, area);
        }
        self.last.insert(area, i);
        self.mark_rows(s);
        changed
    }

    /// The item the switcher opens for an area: its last page, or its first.
    fn landing(&self, area: usize) -> Option<usize> {
        self.last.get(&area).copied().filter(|i| self.shows(&ITEMS[*i])).or_else(|| ITEMS.iter().position(|it| it.area == area && self.shows(it)))
    }

    /// Shows an edition: its name in the shell and its pages in the sidebar.
    fn set_edition(&mut self, s: &AppState, edition: wmi_desktop_core::edition::Edition) {
        show_edition(s, &edition);
        self.edition = edition;
        if !self.edition.has("plugins") {
            self.plugins.clear();
        }
        let area = if self.served(self.area) { self.area } else { self.start_area() };
        self.paint(s, area);
    }

    /// The area a connection opens in when it has no last one: the
    /// standalone edition's own, else Infrastructure.
    fn start_area(&self) -> usize {
        home_area(&self.edition.id).or_else(|| (0..AREAS.len()).find(|a| self.served(*a))).unwrap_or(INFRA)
    }
}

/// The edition's name in the shell: the wordmark, the window title and the
/// About card (AppState.edition-*); the full edition shows as always.
pub fn show_edition(s: &AppState, e: &wmi_desktop_core::edition::Edition) {
    if let Ok(mut x) = SHOWN_EDITION.write() {
        *x = Some(e.clone());
    }
    s.set_edition_full(e.is_full());
    s.set_edition_product(e.product.as_str().into());
    s.set_edition_middle(e.wordmark_middle().into());
    s.set_edition_about(e.about().into());
    s.set_search_served(e.has("search"));
}

/// The area index for a name, such as "Infrastructure".
pub fn area_of(name: &str) -> Option<usize> {
    AREAS.iter().position(|a| a.name == name)
}

/// The sidebar item for what the window shows now, if any.
pub fn current(s: &AppState) -> Option<usize> {
    let tab = s.get_list_tab();
    let pick = |want: &dyn Fn(&Go) -> Option<i32>| -> Option<usize> {
        let hits: Vec<(usize, i32)> = ITEMS.iter().enumerate().filter_map(|(i, it)| want(&it.go).map(|t| (i, t))).collect();
        hits.iter().find(|(_, t)| *t == tab).or_else(|| hits.iter().find(|(_, t)| *t < 0)).or(hits.first()).map(|(i, _)| *i)
    };
    let section = match s.get_section() {
        Section::Server => Section::Servers,
        Section::Stack => Section::Stacks,
        Section::Incident => Section::Incidents,
        Section::Platform => s.get_platform_kind(),
        other => other,
    };
    match section {
        Section::Catalog => {
            let slug = catalog::PAGES.get(s.get_catalog_page().max(0) as usize)?.slug;
            pick(&|g| match g {
                Go::Catalog(c, t) if *c == slug => Some(*t),
                _ => None,
            })
        }
        Section::Web => {
            let page = s.get_web_page();
            let page = page.split('?').next().unwrap_or("");
            ITEMS.iter().position(|it| it.go == Go::Web && web_link(it.page) == page)
        }
        section => pick(&|g| match g {
            Go::Section(x, t) if *x == section => Some(*t),
            _ => None,
        }),
    }
}

/// The sidebar item a section shows (a record's page counts as its list's),
/// with a catalog page's slug for Section::Catalog and the platform's kind
/// for Section::Platform.
pub fn item_for_section(section: Section, slug: &str, platform: Section) -> Option<&'static Item> {
    if section == Section::ImageUpdates {
        return ITEMS.iter().find(|it| it.page == "Image updates");
    }
    let section = match section {
        Section::Server => Section::Servers,
        Section::Stack => Section::Stacks,
        Section::Incident => Section::Incidents,
        Section::Platform => platform,
        other => other,
    };
    ITEMS.iter().find(|it| match it.go {
        Go::Catalog(c, _) => section == Section::Catalog && c == slug,
        Go::Section(x, _) => x == section,
        Go::Web => false,
    })
}

/// The sidebar item a web app link opens, such as `/#Boards?x=1`.
pub fn item_for_web(link: &str) -> Option<&'static Item> {
    let page = link.split('?').next().unwrap_or("");
    ITEMS.iter().find(|it| it.go == Go::Web && web_link(it.page) == page)
}

/// The top bar's icons, from the web's set.
fn icons_in(s: &AppState) {
    s.set_settings_icon(icon("settings"));
    s.set_panel_open_icon(icon("panel-left-open"));
    s.set_panel_close_icon(icon("panel-left-close"));
    s.set_eye_off_icon(icon("eye-off"));
    s.set_chevron_icon(icon("chevron-down"));
    s.set_check_icon(icon("check"));
    s.set_search_icon(icon("search"));
    s.set_docs_icon(icon("book-open"));
    s.set_bell_icon(icon("bell"));
    s.set_help_icon(icon("circle-help"));
    s.set_accessibility_icon(icon("person-standing"));
}

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_choose_nav(move |row| {
        let row = row.max(0) as usize;
        let (item, plugin) = {
            let nav = a.nav.borrow();
            (nav.shown.get(row).copied(), row.checked_sub(nav.shown.len()).filter(|_| nav.area == INTEGRATIONS))
        };
        match (item, plugin) {
            (Some(i), _) => a.open_item(i),
            (None, Some(p)) => a.open_nav_plugin(p),
            _ => {}
        }
    });
    let a = app.clone();
    s.on_choose_workspace(move |i| {
        let Some(ui) = a.ui.upgrade() else { return };
        let st = ui.global::<AppState>();
        // In Websites the picker chooses the site the pages work on.
        let sites = st.get_nav_area() == "Websites";
        let changed =
            if sites { crate::operations::sitecommon::choose(i.max(0) as usize) } else { crate::operations::catalog::choose_workspace(i.max(0) as usize) };
        if !changed {
            return;
        }
        {
            crate::operations::catalog::picker(&st, !sites);
            // The page shown reads the chosen workspace again.
            if st.get_section() == Section::Catalog {
                a.catalog_action("cat-pick", None);
            }
            // Scripts, Content, Code and Preview, in the web view, open in
            // the chosen one.
            if st.get_section() == Section::Web {
                let page = st.get_web_page();
                if !sites && page.starts_with(&web_link("Actions")) {
                    a.open_web(&scripts_link("", ""));
                }
                if let Some(p) = SITE_PAGES.iter().find(|p| sites && page.split('?').next() == Some(web_link(p).as_str())) {
                    a.open_web(&site_link(p));
                }
            }
        }
    });
    let a = app.clone();
    s.on_choose_plugin(move |row| {
        let plugin = a.nav.borrow().group.get(row.max(0) as usize).copied();
        if let Some(p) = plugin {
            a.open_nav_plugin(p);
        }
    });
    let a = app.clone();
    s.on_choose_area(move |row| {
        let area = a.nav.borrow().area_at(row.max(0) as usize);
        a.choose_area(area);
    });
    let a = app.clone();
    s.on_nav_sync(move || a.nav_sync());
    let a = app.clone();
    s.on_choose_settings(move || a.open_web(&web_link("Settings")));
    icons_in(&s);
    app.nav.borrow_mut().paint(&s, INFRA);
}

/// `--demo`: the sidebar follows the sample page; choosing an area shows its
/// items without opening anything.
pub fn wire_demo(ui: &AppWindow, edition: &str, sections: crate::sections::View) {
    let s = ui.global::<AppState>();
    icons_in(&s);
    let nav = Rc::new(RefCell::new(Nav { role: "admin".into(), plugins: demo_plugins(), sections, ..Default::default() }));
    nav.borrow_mut().paint(&s, INFRA);
    // --edition <id> previews a standalone edition's shell.
    if let Some(e) = wmi_desktop_core::edition::Edition::known(edition) {
        let start = {
            let mut n = nav.borrow_mut();
            n.set_edition(&s, e);
            n.start_area()
        };
        nav.borrow_mut().paint(&s, start);
        DEMO_EDITION.with(|d| *d.borrow_mut() = Some(nav.clone()));
    }
    {
        let n = nav.borrow();
        crate::sections::draw(&s, &n.sections, &n.offered(), "");
    }
    // The sidebar's collapse button works on the sample pages too.
    s.on_toggle_sidebar({
        let w = ui.as_weak();
        move || {
            if let Some(ui) = w.upgrade() {
                let s = ui.global::<AppState>();
                s.set_sidebar_collapsed(!s.get_sidebar_collapsed());
            }
        }
    });
    let (n, w) = (nav.clone(), ui.as_weak());
    s.on_nav_sync(move || {
        if let Some(ui) = w.upgrade() {
            n.borrow_mut().mark(&ui.global::<AppState>());
        }
    });
    let w = ui.as_weak();
    s.on_choose_area(move |row| {
        if let Some(ui) = w.upgrade() {
            let area = nav.borrow().area_at(row.max(0) as usize);
            nav.borrow_mut().paint(&ui.global::<AppState>(), area);
        }
    });
}

/// The edition the shell shows, for pages that leave out a part of
/// themselves the edition does not run; None is full WeManageIt. Shared
/// by every thread, as pages read what they need on the runtime's.
static SHOWN_EDITION: std::sync::RwLock<Option<wmi_desktop_core::edition::Edition>> = std::sync::RwLock::new(None);

fn shown<T>(f: impl FnOnce(&wmi_desktop_core::edition::Edition) -> T) -> T {
    match SHOWN_EDITION.read().ok().as_deref().and_then(Option::as_ref) {
        Some(e) => f(e),
        None => f(&wmi_desktop_core::edition::Edition::full()),
    }
}

/// Whether the connected server's edition serves a module, such as
/// `apps` for guest accounts.
pub fn serves_module(module: &str) -> bool {
    shown(|e| e.has(module))
}

/// The shown edition's ID: `full`, or a standalone app's such as `backup`.
pub fn edition_id() -> String {
    shown(|e| e.id.clone())
}

/// The name the shown edition goes by: WeManageIt, or a standalone app's
/// such as WeRecoverIt, for the words on the pages it keeps.
pub fn product() -> String {
    shown(|e| e.product.clone())
}

/// Whether the shown edition is full WeManageIt.
pub fn is_full() -> bool {
    shown(|e| e.is_full())
}

thread_local! {
    /// `--demo … --edition <id>`: the demo's sidebar, so a sample page
    /// can be checked against the edition.
    static DEMO_EDITION: RefCell<Option<Rc<RefCell<Nav>>>> = const { RefCell::new(None) };
}

/// `--demo … --edition <id>`: whether the previewed edition serves a page;
/// true without one.
pub fn demo_serves(page: &str) -> bool {
    DEMO_EDITION.with(|d| d.borrow().as_ref().is_none_or(|n| n.borrow().serves(page)))
}

/// `--demo`: the installed plugins of the web's mock.
fn demo_plugins() -> Vec<NavPlugin> {
    let p = |id: &str, title: &str, area: &str| NavPlugin { id: id.into(), title: title.into(), area: area.into() };
    vec![p("proxmox-ve", "Proxmox VE", "infrastructure"), p("restic-rest", "Restic REST Server", "backup-recovery"), p("mailcow", "Mailcow", "")]
}

impl App {
    /// Opens an installed plugin's page in the web view, staying in the
    /// sidebar's area.
    pub fn open_nav_plugin(self: &Rc<Self>, index: usize) {
        let Some(p) = self.nav.borrow().plugins.get(index).cloned() else { return };
        self.open_web(&plugin_link(&p.id));
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_web_title(p.title.as_str().into());
        }
        self.nav_sync();
    }

    /// Reads the installed plugins again for the sidebar (administrators
    /// only, as the web's), after sign-in and after the Marketplace changes
    /// one.
    pub fn load_nav_plugins(self: &Rc<Self>) {
        // A standalone edition without plugins lists none.
        if self.nav.borrow().role != "admin" || !self.nav.borrow().edition.has("plugins") {
            return;
        }
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let list = client.call("GET", "/api/plugins", &[], None).await.ok();
            on_ui(move |app, ui| {
                let plugins = list.as_ref().map(nav_plugins).unwrap_or_default();
                let mut nav = app.nav.borrow_mut();
                if nav.plugins != plugins {
                    nav.plugins = plugins;
                    let area = nav.area;
                    nav.paint(&ui.global::<AppState>(), area);
                }
            });
        });
    }

    /// Opens a sidebar item and remembers it as its area's last page.
    pub fn open_item(self: &Rc<Self>, i: usize) {
        self.open_item_at(i, "", "");
    }

    /// Opens Scripts in `workspace` at `script`, as Workspace Home's Open In
    /// Scripts does.
    pub fn open_script(self: &Rc<Self>, workspace: &str, script: &str) {
        if let Some(i) = ITEMS.iter().position(|it| it.page == "Actions") {
            self.open_item_at(i, workspace, script);
        }
    }

    fn open_item_at(self: &Rc<Self>, i: usize, workspace: &str, script: &str) {
        let it = &ITEMS[i];
        self.nav.borrow_mut().last.insert(it.area, i);
        self.remember_visit(wmi_desktop_core::settings::Visit {
            hash: it.page.into(),
            title: it.label.into(),
            kind: it.area_name().into(),
            ..Default::default()
        });
        match it.go {
            Go::Section(Section::Images, 1) => self.choose_section(Section::ImageUpdates),
            Go::Section(section, tab) => {
                self.choose_section(section);
                self.nav_tab(tab);
            }
            Go::Catalog(slug, tab) => {
                if let Some(index) = catalog::index_of(slug) {
                    self.choose_catalog(index as i32);
                    self.nav_tab(tab);
                }
            }
            // The first visit after signing in reads the picker's list first,
            // so the link names the chosen workspace or site.
            Go::Web if waits_for_pickers(it.page) => {
                let (page, workspace, script) = (it.page, workspace.to_string(), script.to_string());
                self.load_pickers(move |app| {
                    app.open_web(&item_link(page, &workspace, &script));
                    app.nav_sync();
                });
            }
            Go::Web => self.open_web(&item_link(it.page, workspace, script)),
        }
        self.nav_sync();
    }

    /// Reads the Automation workspaces and the Websites for the sidebar's
    /// pickers, those not read yet since signing in, shows the picker, then
    /// runs `then`.
    pub fn load_pickers(&self, then: impl FnOnce(&Rc<App>) + Send + 'static) {
        let Some(client) = self.client() else { return };
        self.rt.background(async move {
            // A standalone edition runs neither, so reads neither.
            if !catalog::workspaces_loaded() && serves_module("workspaces") {
                let _ = catalog::load_workspaces(&client).await;
            }
            if !crate::operations::sitecommon::loaded() && serves_module("websites") {
                let _ = crate::operations::sitecommon::load(&client).await;
            }
            on_ui(move |app, ui| {
                let st = ui.global::<AppState>();
                catalog::picker(&st, st.get_nav_area() == AREAS[AUTOMATION].name);
                then(app);
            });
        });
    }

    /// Moves the page just opened to the item's tab.
    fn nav_tab(&self, tab: i32) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        if tab >= 0 && s.get_list_tab() != tab {
            s.set_list_tab(tab);
            s.invoke_list_tab_chosen(tab);
        }
    }

    /// The switcher: shows an area and opens its last page, or its first.
    pub fn choose_area(self: &Rc<Self>, area: usize) {
        let Some(ui) = self.ui.upgrade() else { return };
        let area = area.min(AREAS.len() - 1);
        if !self.nav.borrow().served(area) {
            return;
        }
        let target = self.nav.borrow().landing(area);
        self.nav.borrow_mut().paint(&ui.global::<AppState>(), area);
        self.remember_area(AREAS[area].name);
        if let Some(i) = target {
            self.open_item(i);
        }
    }

    /// The first page after connecting: the server's last area, or Servers.
    pub fn nav_start(self: &Rc<Self>, area: &str) {
        let (saved, standalone, start) = {
            let nav = self.nav.borrow();
            (area_of(area).filter(|a| nav.served(*a)), !nav.edition.is_full(), nav.start_area())
        };
        match saved.filter(|a| *a != INFRA || standalone) {
            Some(a) => self.choose_area(a),
            None if standalone => self.choose_area(start),
            None => self.choose_section(Section::Servers),
        }
        self.nav_sync();
    }

    /// The connected server's edition, from its status: the shell takes its
    /// name and the sidebar its pages.
    pub fn nav_edition(self: &Rc<Self>, edition: wmi_desktop_core::edition::Edition) {
        let Some(ui) = self.ui.upgrade() else { return };
        self.nav.borrow_mut().set_edition(&ui.global::<AppState>(), edition);
    }

    /// Shows Not Included in place of a sidebar page the connected server's
    /// edition does not serve, reached from a link, a saved visit or the
    /// web app. True when it did; pages the sidebar does not list are
    /// always served.
    pub fn not_included(&self, item: Option<&'static Item>) -> bool {
        let Some(it) = item else { return false };
        // A page an administrator hid (or whose workspace they hid) for this
        // person shows Hidden By Your Administrator in its place, as the
        // web's; it is not a permission.
        let (served, locked) = {
            let nav = self.nav.borrow();
            (nav.serves(it.page), crate::sections::admin_hidden(&nav.sections, &crate::sections::key(it)))
        };
        if served && !locked {
            return false;
        }
        let Some(ui) = self.ui.upgrade() else { return true };
        self.web_leave();
        self.close_pane();
        let s = ui.global::<AppState>();
        s.set_not_included_hidden(served && locked);
        s.set_not_included_page(it.label.into());
        s.set_not_included_area(it.area_name().into());
        s.set_list_title(it.label.into());
        s.set_section(Section::NotIncluded);
        true
    }

    /// The person's sections, from /api/me or a save: the sidebar lists only
    /// what shows, and moves to the first area still shown when its own is
    /// hidden now.
    pub fn nav_sections(self: &Rc<Self>, v: crate::sections::View) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        s.set_sidebar_collapsed(v.collapsed);
        let mut nav = self.nav.borrow_mut();
        nav.sections = v;
        let area = if nav.has(nav.area) { nav.area } else { (0..AREAS.len()).find(|a| nav.has(*a)).unwrap_or(nav.area) };
        nav.paint(&s, area);
        nav.mark(&s);
    }

    /// The signed-in role, which hides administrators' pages from others.
    pub fn nav_role(self: &Rc<Self>, role: &str) {
        let Some(ui) = self.ui.upgrade() else { return };
        {
            let mut nav = self.nav.borrow_mut();
            nav.role = role.to_string();
            if role != "admin" {
                nav.plugins.clear();
            }
            let area = nav.area;
            nav.paint(&ui.global::<AppState>(), area);
        }
        self.load_nav_plugins();
    }

    pub fn nav_forget(&self) {
        let mut nav = self.nav.borrow_mut();
        nav.role.clear();
        nav.last.clear();
        nav.plugins.clear();
        nav.sections = crate::sections::View::default();
        // The next server says its own edition; until then the shell is
        // WeManageIt's.
        nav.edition = wmi_desktop_core::edition::Edition::full();
        if let Some(ui) = self.ui.upgrade() {
            show_edition(&ui.global::<AppState>(), &nav.edition);
            ui.global::<AppState>().set_sidebar_collapsed(false);
        }
    }

    /// Marks the item for what the window shows, switching to its area.
    pub fn nav_sync(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let changed = self.nav.borrow_mut().mark(&ui.global::<AppState>());
        if changed {
            let area = self.nav.borrow().area;
            self.remember_area(AREAS[area].name);
        }
    }

    /// Saves the area as the connected server's last one.
    fn remember_area(&self, name: &str) {
        let Some(address) = self.conn.borrow().as_ref().map(|c| c.address.clone()) else { return };
        let changed = {
            let mut settings = self.settings.borrow_mut();
            match settings.servers.iter_mut().find(|s| s.address == address) {
                Some(saved) if saved.area != name => {
                    saved.area = name.to_string();
                    true
                }
                _ => false,
            }
        };
        if changed {
            self.save_settings();
        }
    }
}

/// Which live count an item shows beside its name (the sidebar reads it
/// from AppState): 1 servers, 2 image updates, 3 incidents, 4 approvals,
/// 5 open alerts.
fn count_of(page: &str) -> i32 {
    match page {
        "Environments" => 1,
        "Image updates" => 2,
        "Incidents" => 3,
        "Approvals" => 4,
        "Alerts" => 5,
        "Workspace home" => 6,
        _ => 0,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn web_pages_name_the_pickers_choice() {
        assert_eq!(item_link("Boards", "", ""), "/#Boards");
        assert_eq!(item_link("Actions", "w1", "a1"), "/#Actions?workspace=w1&script=a1");
        // The Websites pages wait for the sites; the others never wait.
        assert!(!waits_for_pickers("Boards"));
        assert_eq!(waits_for_pickers("Content"), !crate::operations::sitecommon::loaded());
    }

    #[test]
    fn every_item_has_its_page_and_icon() {
        for it in ITEMS {
            assert!(svg(it.icon).is_some(), "no icon {}", it.icon);
            if let Go::Catalog(slug, _) = it.go {
                assert!(catalog::index_of(slug).is_some(), "no catalog page {slug}");
            }
        }
        for a in &AREAS {
            assert!(svg(a.icon).is_some(), "no icon {}", a.icon);
            assert!(ITEMS.iter().any(|it| AREAS[it.area].name == a.name), "{} is empty", a.name);
        }
    }

    #[test]
    fn pages_are_listed_once() {
        let mut pages: Vec<&str> = ITEMS.iter().map(|it| it.page).collect();
        pages.sort_unstable();
        let n = pages.len();
        pages.dedup();
        assert_eq!(n, pages.len());
    }

    #[test]
    fn links_match_the_web() {
        assert_eq!(web_link("Service logs"), "/#Service%20logs");
        assert_eq!(web_link("Settings"), "/#Settings");
    }

    #[test]
    fn plugins_appear_in_their_area() {
        assert_eq!(area_by_id("backup-recovery"), BACKUP);
        assert_eq!(area_by_id("nowhere"), INTEGRATIONS);
        let list = serde_json::json!([
            {"id": "proxmox-ve", "area": "infrastructure", "manifest": {"page": {"title": "Proxmox VE"}}},
            {"id": "relay", "area": "", "manifest": {"page": null}},
            {"id": "mailcow", "manifest": {"page": {"title": "Mailcow"}}}
        ]);
        let plugins = nav_plugins(&list);
        assert_eq!(plugins.len(), 2, "a plugin without a page is not listed");
        let admin = Nav { role: "admin".into(), ..Default::default() };
        assert_eq!(admin.placed(&plugins[0]), INFRA);
        assert_eq!(admin.placed(&plugins[1]), INTEGRATIONS);
        let viewer = Nav { role: "viewer".into(), ..Default::default() };
        let backup = NavPlugin { area: "backup-recovery".into(), ..Default::default() };
        assert_eq!(viewer.placed(&backup), INTEGRATIONS, "an area someone cannot open leaves it under Integrations");
        assert_eq!(plugin_link("a b"), "/#plugin/a%20b");
    }

    #[test]
    fn every_page_names_its_module() {
        for it in ITEMS {
            assert!(!module_of(it.page).is_empty(), "{} has no module", it.page);
        }
    }

    #[test]
    fn a_standalone_edition_lists_only_its_pages() {
        use wmi_desktop_core::edition::Edition;
        let full = Nav { role: "admin".into(), ..Default::default() };
        assert!((0..AREAS.len()).all(|a| full.served(a)), "full WeManageIt keeps every area");
        let status = Nav { role: "admin".into(), edition: Edition::known("status").unwrap(), ..Default::default() };
        assert!(status.serves("Monitors") && status.serves("Servers") && status.serves("Identity & access"));
        assert!(!status.serves("Compose stacks") && !status.serves("Workspace home") && !status.serves("Search"));
        assert!(status.served(STATUS) && !status.served(WEBSITES) && !status.served(INCIDENTS));
        assert_eq!(status.start_area(), STATUS);
        let backup = Nav { edition: Edition::known("backup").unwrap(), ..Default::default() };
        assert_eq!(backup.start_area(), BACKUP);
        assert_eq!(item_for_section(Section::Stack, "", Section::Kubernetes).map(|it| it.page), Some("Compose stacks"));
        assert_eq!(item_for_section(Section::Catalog, "status-overview", Section::Kubernetes).map(|it| it.page), Some("Status overview"));
        assert_eq!(item_for_web("/#Boards?x=1").map(|it| it.page), Some("Boards"));
    }

    #[test]
    fn viewers_lose_admin_pages() {
        let nav = Nav { role: "viewer".into(), ..Default::default() };
        assert!(!nav.sees(Who::Admins));
        assert!(!nav.sees(Who::Operators));
        assert!(nav.sees(Who::Everyone));
        let backup = ITEMS.iter().filter(|it| it.area == BACKUP).all(|it| !nav.sees(it.who));
        assert!(backup, "Backup & Recovery is for administrators");
    }
}
