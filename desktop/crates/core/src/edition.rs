//! Which of WeManageIt's modules the connected server serves.
//!
//! Core runs as full WeManageIt or as one of its standalone apps, each an
//! edition of the same server that serves only some modules on the same
//! database (docs/EDITIONS.md). `GET /api/auth/status` names it before
//! sign-in; one desktop app serves every edition and follows the server.

use std::collections::BTreeSet;

use crate::models::AuthStatus;

/// The product family every edition belongs to.
pub const FAMILY: &str = "WeManageIt";

/// The modules every edition serves (internal/edition's Platform).
const PLATFORM: &[&str] = &[
    "alerts",
    "api",
    "audit",
    "auth",
    "backups",
    "certificates",
    "clienterrors",
    "health",
    "jobs",
    "live",
    "metrics",
    "notify",
    "opentelemetry",
    "procedures",
    "replicas",
    "resources",
    "schedules",
    "servicelogs",
    "settings",
    "versions",
];

/// A standalone edition: its ID, product, what it is, and its modules
/// beyond the platform (internal/edition's standalone).
struct Standalone {
    id: &'static str,
    product: &'static str,
    about: &'static str,
    modules: &'static [&'static str],
}

const STANDALONE: &[Standalone] = &[
    Standalone {
        id: "status",
        product: "WeMonitorIt",
        about: "Uptime monitors, status pages and vantage points",
        modules: &["uptime", "agents", "environments"],
    },
    Standalone {
        id: "observe",
        product: "WeObserveIt",
        about: "Metrics, logs, traces and profiles, with dashboards",
        modules: &["observability", "dashboards", "agents", "environments"],
    },
    Standalone {
        id: "vulnerabilities",
        product: "WeSecureIt",
        about: "Vulnerability scans of servers, containers and registries, the software inventory and remediation",
        modules: &["vulnerabilities", "software", "environments", "containers", "registries", "approvals", "agents"],
    },
    Standalone {
        id: "backup",
        product: "WeRecoverIt",
        about: "Backup policies, repositories and restores of your servers' data",
        modules: &["backuppolicies", "agents", "environments"],
    },
];

/// The edition IDs, full first.
pub const IDS: [&str; 5] = ["full", "status", "observe", "vulnerabilities", "backup"];

/// One way of running WeManageIt.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Edition {
    /// The edition's ID, such as `status`; `full` for everything.
    pub id: String,
    /// The name it is shown under, such as WeMonitorIt.
    pub product: String,
    /// The modules it serves; None serves every module.
    modules: Option<BTreeSet<String>>,
}

impl Default for Edition {
    fn default() -> Self {
        Edition::full()
    }
}

impl Edition {
    /// Full WeManageIt, which serves every module.
    pub fn full() -> Self {
        Edition { id: "full".into(), product: FAMILY.into(), modules: None }
    }

    /// An edition by ID as Core defines it, for previews without a server.
    pub fn known(id: &str) -> Option<Self> {
        if id == "full" {
            return Some(Edition::full());
        }
        let s = STANDALONE.iter().find(|s| s.id == id)?;
        let modules = PLATFORM.iter().chain(s.modules).map(|m| m.to_string()).collect();
        Some(Edition { id: s.id.into(), product: s.product.into(), modules: Some(modules) })
    }

    /// The edition a server's status names. Servers that predate editions,
    /// and the full edition, serve everything; a standalone edition that
    /// lists no modules is read as Core defines it.
    pub fn from_status(status: &AuthStatus) -> Self {
        let id = status.edition.trim().to_lowercase();
        if id.is_empty() || id == "full" {
            return Edition::full();
        }
        let known = Edition::known(&id);
        let product =
            if !status.product.is_empty() { status.product.clone() } else { known.as_ref().map(|e| e.product.clone()).unwrap_or_else(|| FAMILY.into()) };
        let modules = if status.modules.is_empty() {
            known.and_then(|e| e.modules).unwrap_or_else(|| PLATFORM.iter().map(|m| m.to_string()).collect())
        } else {
            status.modules.iter().cloned().collect()
        };
        Edition { id, product, modules: Some(modules) }
    }

    /// Whether it serves every module.
    pub fn is_full(&self) -> bool {
        self.modules.is_none()
    }

    /// Whether it serves a module.
    pub fn has(&self, module: &str) -> bool {
        self.modules.as_ref().is_none_or(|m| m.contains(module))
    }

    /// The middle of the product name, which the wordmark colors:
    /// Monitor for WeMonitorIt. Manage for a name not of that shape.
    pub fn wordmark_middle(&self) -> &str {
        self.product.strip_prefix("We").and_then(|p| p.strip_suffix("It")).filter(|m| !m.is_empty()).unwrap_or("Manage")
    }

    /// What a standalone edition is for, in a sentence's words; empty for
    /// full WeManageIt and editions this app does not know.
    pub fn about(&self) -> &'static str {
        STANDALONE.iter().find(|s| s.id == self.id).map_or("", |s| s.about)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn servers_before_editions_are_full() {
        let e = Edition::from_status(&AuthStatus::default());
        assert!(e.is_full());
        assert!(e.has("workspaces"));
        assert_eq!((e.product.as_str(), e.wordmark_middle()), ("WeManageIt", "Manage"));
    }

    #[test]
    fn a_standalone_edition_serves_only_its_modules() {
        let status = AuthStatus {
            edition: "status".into(),
            product: "WeMonitorIt".into(),
            family: "WeManageIt".into(),
            modules: vec!["auth".into(), "uptime".into()],
            ..Default::default()
        };
        let e = Edition::from_status(&status);
        assert!(!e.is_full());
        assert!(e.has("uptime") && e.has("auth"));
        assert!(!e.has("stacks") && !e.has("workspaces"));
        assert_eq!(e.wordmark_middle(), "Monitor");
        assert_eq!(e.about(), "Uptime monitors, status pages and vantage points");
    }

    #[test]
    fn known_editions_match_core() {
        for id in IDS {
            assert!(Edition::known(id).is_some(), "{id}");
        }
        let observe = Edition::known("observe").unwrap();
        assert!(observe.has("observability") && observe.has("procedures") && !observe.has("uptime"));
        assert_eq!(observe.wordmark_middle(), "Observe");
        // A standalone edition without its module list is read as Core
        // defines it.
        let e = Edition::from_status(&AuthStatus { edition: "backup".into(), ..Default::default() });
        assert_eq!(e.product, "WeRecoverIt");
        assert!(e.has("backuppolicies") && !e.has("uptime"));
        assert!(Edition::known("nope").is_none());
    }
}
