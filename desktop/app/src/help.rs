//! Help for one item, as the web's HelpTip and lib/help-docs.ts
//! (docs/ACCESSIBILITY.md, Help for one item): while Help is off, a "?"
//! beside a heading or label with a hidden explanation opens that
//! explanation in a small pop-up with Open The Guide, which opens the Wiki
//! at the item's guide and heading. The tables are the web's: each topic's
//! guide (helpTopics) and each page's guide (pageGuides, from the Wiki's
//! catalog-spec.json, with the web's overrides).

/// The parts of the app and the guide that explains each (docs/<file>, at
/// heading when given): the web's helpTopics.
pub const TOPICS: &[(&str, &str, &str)] = &[
    ("aci", "AZURE-CONTAINERS.md", ""),
    ("actions", "ACTIONS.md", ""),
    ("agents", "AGENT-SETUP.md", ""),
    ("alerts", "ALERTS.md", ""),
    ("api", "API-INTEGRATION.md", ""),
    ("approvals", "APPROVALS.md", ""),
    ("apps", "APPS.md", ""),
    ("auth", "AUTHENTICATION.md", ""),
    ("backups", "BACKUPS.md", ""),
    ("backups.recovery", "DISASTER-RECOVERY.md", ""),
    ("builders", "BUILDERS.md", ""),
    ("builds", "BUILDS.md", ""),
    ("cache", "CACHE.md", ""),
    ("changes", "CHANGE-CALENDAR.md", ""),
    ("checkouts", "CHECKOUTS.md", ""),
    ("compliance", "COMPLIANCE.md", ""),
    ("connections", "AUTOMATION-RESOURCES.md", ""),
    ("containers", "CONTAINERS.md", ""),
    ("costs", "COST.md", ""),
    ("dashboard", "DASHBOARDS.md", ""),
    ("delivery", "DELIVERY.md", ""),
    ("environments", "CONNECTIONS.md", ""),
    ("fail2ban", "FAIL2BAN.md", ""),
    ("files", "FILES.md", ""),
    ("fileshare", "FILE-SHARING.md", ""),
    ("fleets", "FLEETS.md", ""),
    ("flows", "FLOWS.md", ""),
    ("flows.ai", "FLOWS-AI.md", ""),
    ("flows.builder", "FLOWS-BUILDER.md", ""),
    ("flows.insights", "FLOW-INSIGHTS.md", ""),
    ("git", "GIT.md", ""),
    ("gitops", "GITOPS.md", ""),
    ("hosts", "HOSTS.md", ""),
    ("imports", "IMPORT.md", ""),
    ("incidents", "INCIDENTS.md", ""),
    ("infrastructure", "MONITORING.md", ""),
    ("inventory", "INVENTORY.md", ""),
    ("jobs", "JOBS.md", ""),
    ("kubernetes", "KUBERNETES.md", ""),
    ("kubernetes.protection", "KUBERNETES-PROTECTION.md", ""),
    ("marketplace", "PLUGINS.md", ""),
    ("marketplace.addons", "ADDONS.md", ""),
    ("notify", "NOTIFICATIONS.md", ""),
    ("observe", "OBSERVABILITY.md", ""),
    ("procedures", "PROCEDURES.md", ""),
    ("proxmox", "PROXMOX.md", ""),
    ("registries", "REGISTRIES.md", ""),
    ("routes", "HTTP-ROUTES.md", ""),
    ("runbooks", "RUNBOOKS.md", ""),
    ("schedules", "SCHEDULES.md", ""),
    ("search", "SEARCH.md", ""),
    ("settings.agent-certificates", "TLS.md", "Certificates"),
    ("settings.agent-trust", "TLS.md", "Agent Trust"),
    ("settings.audit", "AUDIT.md", ""),
    ("settings.date-time", "DATE-TIME.md", ""),
    ("settings.flows", "FLOWS.md", ""),
    ("settings.https", "TLS.md", "Serving HTTPS"),
    ("settings.metrics", "METRICS.md", ""),
    ("settings.opentelemetry", "TRACING.md", "Settings"),
    ("settings.replicas", "HIGH-AVAILABILITY.md", ""),
    ("settings.sections", "SECTIONS.md", ""),
    ("settings.telemetry", "UPGRADES.md", "Anonymous telemetry"),
    ("settings.versions", "UPGRADES.md", "In-app upgrades"),
    ("settings.workspaces", "WORKSPACES.md", ""),
    ("stacks", "STACKS.md", ""),
    ("status", "STATUS.md", ""),
    ("status.pages", "STATUS-PAGES.md", ""),
    ("swarm", "SWARM.md", ""),
    ("teleport", "TELEPORT.md", ""),
    ("templates", "TEMPLATES.md", ""),
    ("terminals", "TERMINALS.md", ""),
    ("triggers", "TRIGGERS.md", ""),
    ("updates", "IMAGE-UPDATES.md", ""),
    ("vulnerabilities", "VULNERABILITIES.md", ""),
    ("webhooks", "WEBHOOKS.md", ""),
    ("websites", "WEBSITES.md", ""),
    ("webviews", "WEB-VIEWS.md", ""),
    ("workers", "WORKERS.md", ""),
    ("workspaces", "WORKSPACES.md", ""),
    ("help", "ACCESSIBILITY.md", ""),
];

/// Each page's guide, by the web's page name: the web's pageGuides.
pub const PAGE_GUIDES: &[(&str, &str)] = &[
    ("AI usage", "FLOWS-AI.md"),
    ("API", "API-INTEGRATION.md"),
    ("Actions", "ACTIONS.md"),
    ("Activity", "AUDIT.md"),
    ("Alert rules", "OBSERVABILITY.md"),
    ("Alerts", "ALERTS.md"),
    ("App templates", "TEMPLATES.md"),
    ("Approvals", "APPROVALS.md"),
    ("Apps", "APPS.md"),
    ("Assets", "WEBSITES.md"),
    ("Azure containers", "AZURE-CONTAINERS.md"),
    ("Backups", "BACKUPS.md"),
    ("Boards", "WEB-VIEWS.md"),
    ("Build runners", "BUILDERS.md"),
    ("Change calendar", "CHANGE-CALENDAR.md"),
    ("Changes", "WEBSITES.md"),
    ("Changes & promotion", "DELIVERY.md"),
    ("Channels", "ALERTS.md"),
    ("Checkouts", "CHECKOUTS.md"),
    ("Code", "WEBSITES.md"),
    ("Compliance", "COMPLIANCE.md"),
    ("Compose stacks", "STACKS.md"),
    ("Connections", "AUTOMATION-RESOURCES.md"),
    ("Containers", "CONTAINERS.md"),
    ("Content", "WEBSITES.md"),
    ("Correlations", "OBSERVABILITY.md"),
    ("Cost", "COST.md"),
    ("Dashboard", "DASHBOARDS.md"),
    ("Data sources", "OBSERVABILITY.md"),
    ("Data tables", "AUTOMATION-DATA-TABLES.md"),
    ("Deliveries", "ALERTS.md"),
    ("Delivery settings", "DELIVERY.md"),
    ("Dependencies", "ACTIONS.md"),
    ("Docker Swarm", "SWARM.md"),
    ("Docker sockets", "STATUS.md"),
    ("Embed policy", "WEB-VIEWS.md"),
    ("Environments", "CONNECTIONS.md"),
    ("Escalation policies", "INCIDENTS.md"),
    ("Event types", "NOTIFICATIONS.md"),
    ("Executions", "JOBS.md"),
    ("Explore", "OBSERVABILITY.md"),
    ("Fail2ban", "FAIL2BAN.md"),
    ("File Connections", "FILE-SHARING.md"),
    ("Fleets", "FLEETS.md"),
    ("Flows", "FLOWS.md"),
    ("Folders", "WORKSPACES.md"),
    ("Git repositories", "GIT.md"),
    ("Git webhooks", "WEBHOOKS.md"),
    ("GitOps automation", "GITOPS-AUTOMATION.md"),
    ("HTTP routes", "HTTP-ROUTES.md"),
    ("Hardware", "INVENTORY.md"),
    ("Hosts", "HOSTS.md"),
    ("Identity & access", "AUTHENTICATION.md"),
    ("Image builds", "BUILDS.md"),
    ("Image updates", "IMAGE-UPDATES.md"),
    ("Images", "IMAGES.md"),
    ("Import", "IMPORT.md"),
    ("Inbound integrations", "INCIDENTS.md"),
    ("Incident reports", "INCIDENTS.md"),
    ("Incident rules", "INCIDENTS.md"),
    ("Incident settings", "INCIDENTS.md"),
    ("Incidents", "INCIDENTS.md"),
    ("Incidents overview", "INCIDENTS.md"),
    ("Infrastructure overview", "MONITORING.md"),
    ("Ingestion", "OBSERVABILITY.md"),
    ("Inventory", "INVENTORY.md"),
    ("Kubernetes", "KUBERNETES.md"),
    ("Logs browser", "OBSERVABILITY.md"),
    ("Maintenance", "STATUS.md"),
    ("Manage dashboards", "DASHBOARDS.md"),
    ("Marketplace", "PLUGINS.md"),
    ("Metrics browser", "OBSERVABILITY.md"),
    ("Monitoring", "MONITORING.md"),
    ("Monitors", "STATUS.md"),
    ("My on-call", "INCIDENTS.md"),
    ("Networks", "NETWORKS.md"),
    ("Notification add-ons", "NOTIFICATIONS.md"),
    ("Notification events", "NOTIFICATIONS.md"),
    ("Notification settings", "NOTIFICATIONS.md"),
    ("Notifications overview", "NOTIFICATIONS.md"),
    ("On-call", "INCIDENTS.md"),
    ("Onboarding report", "WEBSITES.md"),
    ("Overview", "README.md"),
    ("Pipelines", "AUTOMATION-PIPELINES.md"),
    ("Plugin", "PLUGINS.md"),
    ("Preview", "WEBSITES.md"),
    ("Procedures", "PROCEDURES.md"),
    ("Profiles", "OBSERVABILITY.md"),
    ("Protocols", "FILE-SHARING.md"),
    ("Proxmox", "PROXMOX.md"),
    ("Registries", "REGISTRIES.md"),
    ("Releases", "WEBSITES.md"),
    ("Resource syncs", "GITOPS.md"),
    ("Resources", "RESOURCES.md"),
    ("Routes", "NOTIFICATIONS.md"),
    ("Runbooks", "RUNBOOKS.md"),
    ("SLOs", "OBSERVABILITY.md"),
    ("Schedules", "SCHEDULES.md"),
    ("Search", "SEARCH.md"),
    ("Security", "AUTHENTICATION.md"),
    ("Servers", "AGENT-SETUP.md"),
    ("Service logs", "LOGS.md"),
    ("Service map", "INVENTORY.md"),
    ("Settings", "CONFIGURATION.md"),
    ("Share Users", "FILE-SHARING.md"),
    ("Shared configuration", "SHARED-CONFIGURATION.md"),
    ("Shares", "FILE-SHARING.md"),
    ("Silences", "OBSERVABILITY.md"),
    ("Sites", "WEBSITES.md"),
    ("Snapshots", "OBSERVABILITY.md"),
    ("Software", "VULNERABILITIES.md"),
    ("Sources", "NOTIFICATIONS.md"),
    ("Status overview", "STATUS.md"),
    ("Status page incidents", "STATUS-PAGES.md"),
    ("Status pages", "STATUS-PAGES.md"),
    ("Status settings", "STATUS.md"),
    ("Storage", "AUTOMATION-STORAGE.md"),
    ("Subscribers", "NOTIFICATIONS.md"),
    ("Telemetry storage", "OBSERVABILITY.md"),
    ("Templates", "NOTIFICATIONS.md"),
    ("Terminals", "TERMINALS.md"),
    ("Traces", "OBSERVABILITY.md"),
    ("Trash", "WORKSPACES.md"),
    ("Triggers", "TRIGGERS.md"),
    ("Uptime import", "IMPORT.md"),
    ("Vantage points", "STATUS.md"),
    ("Versions", "DELIVERY.md"),
    ("Volumes", "VOLUMES.md"),
    ("Vulnerabilities", "VULNERABILITIES.md"),
    ("Web apps", "WEB-VIEWS.md"),
    ("Workers", "WORKERS.md"),
    ("Workspace home", "WORKSPACES.md"),
    ("Workspace settings", "WORKSPACES.md"),
];

/// A heading's anchor in the Wiki (the web's headingAnchor): lower case,
/// letters, numbers, spaces, `_` and `-` kept, spaces as `-`.
pub fn anchor(heading: &str) -> String {
    heading
        .replace('`', "")
        .replace("**", "")
        .replace("&amp;", "&")
        .to_lowercase()
        .trim()
        .chars()
        .filter(|c| c.is_alphanumeric() || c.is_whitespace() || *c == '_' || *c == '-')
        .map(|c| if c.is_whitespace() { '-' } else { c })
        .collect()
}

/// A guide's Wiki slug (the web's docSlug).
pub fn slug(file: &str) -> String {
    if file == "README.md" {
        return "introduction".into();
    }
    file.trim_end_matches(".md").replace('/', "-").to_lowercase()
}

/// Where an item's Open The Guide leads (the web's helpTarget): its
/// topic's guide, at the item's section or the topic's heading; else the
/// open page's guide; else the help and accessibility guide.
pub fn target(doc: &str, section: &str, page: &str) -> (String, String) {
    if let Some((_, file, heading)) = TOPICS.iter().find(|(k, ..)| *k == doc) {
        let heading = if section.is_empty() { heading } else { section };
        return (file.to_string(), heading.to_string());
    }
    let file = PAGE_GUIDES.iter().find(|(p, _)| *p == page).map_or("ACCESSIBILITY.md", |(_, f)| f);
    (file.to_string(), section.to_string())
}

/// The web app's link to that place in the Wiki (the web's helpLink).
pub fn link(doc: &str, section: &str, page: &str) -> String {
    let (file, heading) = target(doc, section, page);
    let mut out = format!("/#wiki/{}", crate::operations::catalog::urlencode(&slug(&file)));
    if !heading.is_empty() {
        out.push('/');
        out.push_str(&crate::operations::catalog::urlencode(&anchor(&heading)));
    }
    out
}

/// Open The Guide: the Wiki in the window at the item's guide, or the open
/// page's guide when the item names no topic.
pub fn wire(app: &std::rc::Rc<crate::App>, ui: &crate::AppWindow) {
    use slint::ComponentHandle;
    let a = app.clone();
    ui.global::<crate::AppState>().on_open_help(move |doc, section| {
        let Some(ui) = a.ui.upgrade() else { return };
        let page = crate::nav::current(&ui.global::<crate::AppState>()).map_or("Overview", |i| crate::nav::ITEMS[i].page);
        a.open_web(&link(&doc, &section, page));
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn links_match_the_web() {
        assert_eq!(link("settings.sections", "", "Overview"), "/#wiki/sections");
        assert_eq!(link("settings.agent-trust", "", "Overview"), "/#wiki/tls/agent-trust");
        assert_eq!(link("help", "Help for one item", "Overview"), "/#wiki/accessibility/help-for-one-item");
        assert_eq!(link("", "", "Compose stacks"), "/#wiki/stacks");
        assert_eq!(link("", "", "No such page"), "/#wiki/accessibility");
        assert_eq!(anchor("Forwarding To Syslog And SIEM"), "forwarding-to-syslog-and-siem");
        assert_eq!(slug("README.md"), "introduction");
    }

    #[test]
    fn every_guide_and_heading_exists() {
        let docs = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("../../docs");
        let files = TOPICS.iter().map(|(_, f, _)| *f).chain(PAGE_GUIDES.iter().map(|(_, f)| *f));
        for f in files {
            // The introduction is the repository's README.
            let path = if f == "README.md" { docs.join("..").join(f) } else { docs.join(f) };
            assert!(path.exists(), "{f}");
        }
        for (_, f, h) in TOPICS.iter().filter(|(.., h)| !h.is_empty()) {
            let text = std::fs::read_to_string(docs.join(f)).unwrap_or_default();
            assert!(text.lines().any(|l| l.starts_with('#') && anchor(l.trim_start_matches('#')) == anchor(h)), "{f} # {h}");
        }
        // Every page the sidebar lists that the app draws has a guide; My
        // notifications has none in the Wiki's catalog, so it falls back to
        // ACCESSIBILITY.md, as on the web.
        for it in crate::nav::ITEMS.iter().filter(|it| it.go != crate::nav::Go::Web && it.page != "My notifications") {
            assert!(PAGE_GUIDES.iter().any(|(p, _)| *p == it.page), "{}", it.page);
        }
    }
}
