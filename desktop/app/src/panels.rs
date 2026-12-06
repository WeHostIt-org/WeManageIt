//! Pages drawn as the web's panels with the Kubernetes page's renderer
//! (kube.slint): the list header above, then bands of panels. Each page
//! owns the panels while it shows them, and their clicks, choices and
//! typing come back to it by its owner name.

use std::rc::Rc;

use slint::{ComponentHandle, Model, ModelRc, SharedString, VecModel};

use crate::{ActionItem, App, AppState, KBand, KRow, KSec};

/// Shows a page's panels: `meta` is the line under the title (the web's
/// ResourceHeader meta), `actions` the header's buttons.
pub fn show(st: &AppState, owner: &str, meta: &str, actions: Vec<ActionItem>, mut bands: Vec<KBand>) {
    mark_loading(&mut bands);
    // The same page drawn again keeps its panels (and the box being typed
    // in), changing them in place.
    let same = st.get_kube_on() && st.get_kube_owner() == owner && st.get_kube_bands().row_count() == bands.len();
    st.set_kube_on(true);
    st.set_kube_owner(owner.into());
    st.set_kube_error(SharedString::new());
    st.set_kube_scope(ModelRc::default());
    st.set_kube_clusters(ModelRc::default());
    st.set_kube_head_options(ModelRc::default());
    // Plain words wrap as the web's description; a page with Status parts
    // sets them after.
    st.set_list_description(meta.into());
    // A line with numbers in it (counts, times) is data and shows with Help
    // off; words alone are the page's explanation, shown with Help on.
    st.set_list_description_keep(meta.chars().any(|c| c.is_ascii_digit()));
    st.set_list_meta(ModelRc::default());
    st.set_list_header_actions(ModelRc::new(VecModel::from(actions)));
    st.set_list_header_menu_id(SharedString::new());
    st.set_list_header_menu(ModelRc::default());
    st.set_list_header_off(SharedString::new());
    st.set_list_header_off2(SharedString::new());
    st.set_list_tag(SharedString::new());
    st.set_list_tag_tone(0);
    st.set_list_meta_link(SharedString::new());
    st.set_list_meta_gap(0.0);
    st.set_list_header_link(SharedString::new());
    st.set_list_role(SharedString::new());
    if same {
        let old = st.get_kube_bands();
        for (i, b) in bands.into_iter().enumerate() {
            old.set_row_data(i, b);
        }
    } else {
        st.set_kube_bands(ModelRc::new(VecModel::from(bands)));
    }
}

/// Whether a panel is a table still waiting for its rows: no rows yet and
/// a note that says it is loading ("Loading…", "Loading grants…").
pub fn is_loading(kind: i32, rows: usize, note: &str) -> bool {
    kind == 0 && rows == 0 && note.starts_with("Loading") && note.ends_with('…')
}

/// Marks the tables still loading, which then show placeholder rows in
/// place of their "Loading…" words, as the web's skeleton.
pub fn mark_loading(bands: &mut [KBand]) {
    fn mark(k: &mut KSec) {
        k.loading = is_loading(k.kind, k.rows.row_count(), &k.note);
    }
    for b in bands {
        mark(&mut b.a);
        mark(&mut b.b);
        if b.parts.row_count() > 0 {
            let parts: Vec<KSec> = b
                .parts
                .iter()
                .map(|mut k| {
                    mark(&mut k);
                    k
                })
                .collect();
            b.parts = ModelRc::new(VecModel::from(parts));
        }
    }
}

/// Readies the list frame for a panel page: no tabs, filter, side pane or
/// toolbar of its own.
pub fn frame(st: &AppState) {
    st.set_list_tabs(ModelRc::default());
    st.set_list_actions(ModelRc::default());
    st.set_list_hint(SharedString::new());
    st.set_list_description(SharedString::new());
    st.set_list_cards(true);
    st.set_list_filter_off(true);
    st.set_list_side_off(true);
}

/// The web's filter bar (kind 13): its controls side by side, each with
/// its width in pixels.
pub fn filters(id: &str, rows: Vec<KRow>, widths: &[f32]) -> KSec {
    let mut k = crate::kube::sec(id, 13, "");
    k.rows = ModelRc::new(VecModel::from(rows));
    k.widths = ModelRc::new(VecModel::from(widths.to_vec()));
    k
}

fn owner(app: &App) -> String {
    app.ui.upgrade().map(|ui| ui.global::<AppState>().get_kube_owner().to_string()).unwrap_or_default()
}

/// The catalog pages drawn as panels, by slug.
const CATALOG: [&str; 71] = [
    "site-report",
    "site-releases",
    "sites",
    "site-changes",
    "site-assets",
    "embed-policy",
    "web-apps",
    "file-connections",
    "protocols",
    "share-users",
    "shares",
    "traces",
    "metrics",
    "logs",
    "profiles",
    "datasources",
    "telemetry-storage",
    "silences",
    "rules",
    "slos",
    "ingestion",
    "correlations",
    "snapshots",
    "pipelines",
    "datatables",
    "connections",
    "storage",
    "workspace-settings",
    "folders",
    "workspace",
    "trash",
    "delivery",
    "promotions",
    "versions",
    "http-routes",
    "dependencies",
    "apps",
    "runbooks",
    "schedules",
    "workers",
    "gitops",
    "syncs",
    "triggers",
    "procedures",
    "checkouts",
    "builds",
    "runners",
    "alerts",
    "vulnerabilities",
    "account",
    "compliance",
    "software",
    "fail2ban",
    "identity",
    "subscribers",
    "notify-events",
    "notify-sources",
    "notify-routes",
    "notify-add-ons",
    "notify-settings",
    "my-notifications",
    "channels",
    "deliveries",
    "notify-overview",
    "event-types",
    "status-overview",
    "incidents-overview",
    "incident-reports",
    "incident-rules",
    "inbound",
    "incident-settings",
];

pub fn is_catalog(slug: &str) -> bool {
    CATALOG.contains(&slug)
}

/// Draws a catalog page as panels. False when it has none.
pub fn catalog(st: &AppState, p: &crate::operations::catalog::Page) -> bool {
    match p.spec.slug {
        "alerts" => crate::operations::alertspage::draw(st, p),
        "notify-overview" => crate::operations::notifyboard::draw_overview(st, p),
        "event-types" => crate::operations::notifyboard::draw_types(st, p),
        "my-notifications" => crate::operations::mynotify::draw(st, p),
        "channels" => crate::operations::channelspage::draw(st, p),
        "deliveries" => crate::operations::deliveriespage::draw(st, p),
        "notify-events" => crate::operations::eventspage::draw(st, p),
        "notify-sources" => crate::operations::sourcespage::draw(st, p),
        "notify-routes" => crate::operations::routespage::draw(st, p),
        "notify-add-ons" => crate::operations::addonspage::draw(st, p),
        "notify-settings" => crate::operations::notifyconfig::draw(st, p),
        "subscribers" => crate::operations::subscriberspage::draw(st, p),
        "software" => crate::operations::software::draw(st, p),
        "checkouts" => crate::operations::checkouts::draw(st, p),
        "builds" => crate::operations::builds::draw_builds(st, p),
        "folders" => crate::operations::wsfolders::draw(st, p),
        "workspace" => crate::operations::wshome::draw(st, p),
        "workspace-settings" => crate::operations::wssettings::draw(st, p),
        "storage" => crate::operations::storage::draw(st, p),
        "connections" => crate::operations::connections::draw(st, p),
        "datatables" => crate::operations::datatables::draw(st, p),
        "pipelines" => crate::operations::pipelines::draw(st, p),
        "traces" => crate::operations::traces::draw(st, p),
        "metrics" => crate::operations::metrics::draw(st, p),
        "logs" => crate::operations::logs::draw(st, p),
        "profiles" => crate::operations::profiles::draw(st, p),
        "datasources" => crate::operations::datasources::draw(st, p),
        "telemetry-storage" => crate::operations::telemetry::draw(st, p),
        "shares" => crate::operations::shares::draw(st, p),
        "share-users" => crate::operations::shareusers::draw(st, p),
        "protocols" => crate::operations::protocols::draw(st, p),
        "file-connections" => crate::operations::fileconnections::draw(st, p),
        "web-apps" => crate::operations::webapps::draw(st, p),
        "embed-policy" => crate::operations::embedpolicy::draw(st, p),
        "site-assets" => crate::operations::siteassets::draw(st, p),
        "site-changes" => crate::operations::sitechanges::draw(st, p),
        "sites" => crate::operations::websites::draw(st, p),
        "site-releases" => crate::operations::sitereleases::draw(st, p),
        "site-report" => crate::operations::sitereport::draw(st, p),
        "silences" => crate::operations::silences::draw(st, p),
        "rules" => crate::operations::rules::draw(st, p),
        "slos" => crate::operations::slos::draw(st, p),
        "ingestion" => crate::operations::ingestion::draw(st, p),
        "correlations" => crate::operations::correlations::draw(st, p),
        "snapshots" => crate::operations::snapshots::draw(st, p),
        "trash" => crate::operations::wstrash::draw(st, p),
        "delivery" => crate::operations::delivery::draw(st, p),
        "promotions" => crate::operations::promotions::draw(st, p),
        "versions" => crate::operations::versions::draw(st, p),
        "http-routes" => crate::operations::httproutes::draw(st, p),
        "dependencies" => crate::operations::dependencies::draw(st, p),
        "apps" => crate::operations::apps::draw(st, p),
        "runbooks" => crate::operations::runbooks::draw(st, p),
        "schedules" => crate::operations::schedules::draw(st, p),
        "workers" => crate::operations::workers::draw(st, p),
        "gitops" => crate::operations::gitops::draw_gitops(st, p),
        "syncs" => crate::operations::gitops::draw_syncs(st, p),
        "runners" => crate::operations::builds::draw_runners(st, p),
        "procedures" => crate::operations::procedures::draw(st, p),
        "triggers" => crate::operations::triggers::draw(st, p),
        "fail2ban" => crate::operations::fail2ban::draw(st, p),
        "identity" => crate::operations::identity::draw(st, p),
        "account" => crate::operations::account::draw(st, p),
        "compliance" => crate::operations::compliance::draw(st, p),
        "vulnerabilities" => crate::operations::vulnerabilities::draw(st, p),
        "status-overview" => crate::operations::statusoverview::draw(st, p),
        "incidents-overview" => crate::operations::incoverview::draw(st, p),
        "incident-reports" => crate::operations::increports::draw(st, p),
        "incident-rules" => crate::operations::incidentrules::draw(st, p),
        "inbound" => crate::operations::inbound::draw(st, p),
        "incident-settings" => crate::operations::incoverview::draw_settings(st, p),
        _ => return false,
    }
    true
}

/// A header button on a catalog panel page.
pub fn header(app: &App, slug: &str, id: &str) -> bool {
    match slug {
        "status-overview" => crate::operations::statusoverview::header(app, id),
        "my-notifications" => crate::operations::mynotify::header(app, id),
        "channels" => crate::operations::channelspage::header(app, id),
        "notify-sources" => crate::operations::sourcespage::header(app, id),
        "notify-routes" => crate::operations::routespage::header(app, id),
        "notify-add-ons" => crate::operations::addonspage::header(app, id),
        "notify-settings" => crate::operations::notifyconfig::header(app, id),
        "subscribers" => crate::operations::subscriberspage::header(app, id),
        "software" => crate::operations::software::header(app, id),
        "checkouts" => crate::operations::checkouts::header(app, id),
        "builds" | "runners" => crate::operations::builds::header(app, id),
        "folders" => crate::operations::wsfolders::header(app, id),
        "storage" => crate::operations::storage::header(app, id),
        "connections" => crate::operations::connections::header(app, id),
        "datatables" => crate::operations::datatables::header(app, id),
        "pipelines" => crate::operations::pipelines::header(app, id),
        "traces" => crate::operations::traces::header(app, id),
        "metrics" => crate::operations::metrics::header(app, id),
        "logs" => crate::operations::logs::header(app, id),
        "profiles" => crate::operations::profiles::header(app, id),
        "datasources" => crate::operations::datasources::header(app, id),
        "shares" => crate::operations::shares::header(app, id),
        "share-users" => crate::operations::shareusers::header(app, id),
        "protocols" => crate::operations::protocols::header(app, id),
        "file-connections" => crate::operations::fileconnections::header(app, id),
        "web-apps" => crate::operations::webapps::header(app, id),
        "embed-policy" => crate::operations::embedpolicy::header(app, id),
        "site-assets" => crate::operations::siteassets::header(app, id),
        "site-changes" => crate::operations::sitechanges::header(app, id),
        "sites" => crate::operations::websites::header(app, id),
        "site-releases" => crate::operations::sitereleases::header(app, id),
        "site-report" => crate::operations::sitereport::header(app, id),
        "silences" => crate::operations::silences::header(app, id),
        "rules" => crate::operations::rules::header(app, id),
        "slos" => crate::operations::slos::header(app, id),
        "ingestion" => crate::operations::ingestion::header(app, id),
        "correlations" => crate::operations::correlations::header(app, id),
        "promotions" => crate::operations::promotions::header(app, id),
        "versions" => crate::operations::versions::header(app, id),
        "http-routes" => crate::operations::httproutes::header(app, id),
        "dependencies" => crate::operations::dependencies::header(app, id),
        "apps" => crate::operations::apps::header(app, id),
        "runbooks" => crate::operations::runbooks::header(app, id),
        "schedules" => crate::operations::schedules::header(app, id),
        "workers" => crate::operations::workers::header(app, id),
        "gitops" | "syncs" => crate::operations::gitops::header(app, id),
        "procedures" => crate::operations::procedures::header(app, id),
        "triggers" => crate::operations::triggers::header(app, id),
        "fail2ban" => crate::operations::fail2ban::header(app, id),
        "identity" => crate::operations::identity::header(app, id),
        "vulnerabilities" => crate::operations::vulnerabilities::header(app, id),
        _ => false,
    }
}

/// A click on a panel page's button, link, menu or check box. False when
/// the Kubernetes page owns the panels.
pub fn act(app: &Rc<App>, sid: &str, id: &str, row: i32, item: i32) -> bool {
    match owner(app).as_str() {
        "" => false,
        "incidents" => {
            crate::operations::incidents::panel_act(app, sid, id, row, item);
            true
        }
        "status-overview" => {
            crate::operations::statusoverview::panel_act(app, sid, id, row, item);
            true
        }
        "alerts" => {
            crate::operations::alertspage::panel_act(app, sid, id, row, item);
            true
        }
        "notify-overview" => {
            crate::operations::notifyboard::act(app, sid, id, row);
            true
        }
        "my-notifications" => {
            crate::operations::mynotify::panel_act(app, sid, id, row, item);
            true
        }
        "channels" => {
            crate::operations::channelspage::panel_act(app, sid, id, row, item);
            true
        }
        "deliveries" => {
            crate::operations::deliveriespage::panel_act(app, sid, id, row);
            true
        }
        "notify-events" => {
            crate::operations::eventspage::panel_act(app, sid, id, row, item);
            true
        }
        "notify-sources" => {
            crate::operations::sourcespage::panel_act(app, sid, id, row, item);
            true
        }
        "subscribers" => {
            crate::operations::subscriberspage::panel_act(app, sid, id, row, item);
            true
        }
        "software" => {
            crate::operations::software::panel_act(app, sid, id, row, item);
            true
        }
        "checkouts" => {
            crate::operations::checkouts::panel_act(app, sid, id, row, item);
            true
        }
        "builds" | "runners" => {
            crate::operations::builds::panel_act(app, sid, id, row, item);
            true
        }
        "folders" => {
            crate::operations::wsfolders::panel_act(app, sid, id, row, item);
            true
        }
        "workspace" => {
            crate::operations::wshome::panel_act(app, sid, id, row, item);
            true
        }
        "workspace-settings" => {
            crate::operations::wssettings::panel_act(app, sid, id, row, item);
            true
        }
        "storage" => {
            crate::operations::storage::panel_act(app, sid, id, row, item);
            true
        }
        "connections" => {
            crate::operations::connections::panel_act(app, sid, id, row, item);
            true
        }
        "datatables" => {
            crate::operations::datatables::panel_act(app, sid, id, row, item);
            true
        }
        "pipelines" => {
            crate::operations::pipelines::panel_act(app, sid, id, row, item);
            true
        }
        "traces" => {
            crate::operations::traces::panel_act(app, sid, id, row, item);
            true
        }
        "metrics" => {
            crate::operations::metrics::panel_act(app, sid, id, row, item);
            true
        }
        "logs" => {
            crate::operations::logs::panel_act(app, sid, id, row, item);
            true
        }
        "profiles" => {
            crate::operations::profiles::panel_act(app, sid, id, row, item);
            true
        }
        "datasources" => {
            crate::operations::datasources::panel_act(app, sid, id, row, item);
            true
        }
        "telemetry-storage" => {
            crate::operations::telemetry::panel_act(app, sid, id, row, item);
            true
        }
        "shares" => {
            crate::operations::shares::panel_act(app, sid, id, row, item);
            true
        }
        "share-users" => {
            crate::operations::shareusers::panel_act(app, sid, id, row, item);
            true
        }
        "protocols" => {
            crate::operations::protocols::panel_act(app, sid, id, row, item);
            true
        }
        "file-connections" => {
            crate::operations::fileconnections::panel_act(app, sid, id, row, item);
            true
        }
        "web-apps" => {
            crate::operations::webapps::panel_act(app, sid, id, row, item);
            true
        }
        "embed-policy" => {
            crate::operations::embedpolicy::panel_act(app, sid, id, row, item);
            true
        }
        "site-assets" => {
            crate::operations::siteassets::panel_act(app, sid, id, row, item);
            true
        }
        "site-changes" => {
            crate::operations::sitechanges::panel_act(app, sid, id, row, item);
            true
        }
        "sites" => {
            crate::operations::websites::panel_act(app, sid, id, row, item);
            true
        }
        "site-releases" => {
            crate::operations::sitereleases::panel_act(app, sid, id, row, item);
            true
        }
        "site-report" => {
            crate::operations::sitereport::panel_act(app, sid, id, row, item);
            true
        }
        "silences" => {
            crate::operations::silences::panel_act(app, sid, id, row, item);
            true
        }
        "rules" => {
            crate::operations::rules::panel_act(app, sid, id, row, item);
            true
        }
        "slos" => {
            crate::operations::slos::panel_act(app, sid, id, row, item);
            true
        }
        "ingestion" => {
            crate::operations::ingestion::panel_act(app, sid, id, row, item);
            true
        }
        "correlations" => {
            crate::operations::correlations::panel_act(app, sid, id, row, item);
            true
        }
        "snapshots" => {
            crate::operations::snapshots::panel_act(app, sid, id, row, item);
            true
        }
        "trash" => {
            crate::operations::wstrash::panel_act(app, sid, id, row, item);
            true
        }
        "delivery" => {
            crate::operations::delivery::panel_act(app, sid, id, row, item);
            true
        }
        "promotions" => {
            crate::operations::promotions::panel_act(app, sid, id, row, item);
            true
        }
        "versions" => {
            crate::operations::versions::panel_act(app, sid, id, row, item);
            true
        }
        "http-routes" => {
            crate::operations::httproutes::panel_act(app, sid, id, row, item);
            true
        }
        "dependencies" => {
            crate::operations::dependencies::panel_act(app, sid, id, row, item);
            true
        }
        "apps" => {
            crate::operations::apps::panel_act(app, sid, id, row, item);
            true
        }
        "runbooks" => {
            crate::operations::runbooks::panel_act(app, sid, id, row, item);
            true
        }
        "schedules" => {
            crate::operations::schedules::panel_act(app, sid, id, row, item);
            true
        }
        "workers" => {
            crate::operations::workers::panel_act(app, sid, id, row, item);
            true
        }
        "gitops" | "syncs" => {
            crate::operations::gitops::panel_act(app, sid, id, row, item);
            true
        }
        "procedures" => {
            crate::operations::procedures::panel_act(app, sid, id, row, item);
            true
        }
        "triggers" => {
            crate::operations::triggers::panel_act(app, sid, id, row, item);
            true
        }
        "fail2ban" => {
            crate::operations::fail2ban::panel_act(app, sid, id, row, item);
            true
        }
        "identity" => {
            crate::operations::identity::panel_act(app, sid, id, row, item);
            true
        }
        "account" => {
            crate::operations::account::panel_act(app, sid, id, row, item);
            true
        }
        "vulnerabilities" => {
            crate::operations::vulnerabilities::panel_act(app, sid, id, row, item);
            true
        }
        "compliance" => {
            crate::operations::compliance::panel_act(app, sid, id, row, item);
            true
        }
        "notify-routes" => {
            crate::operations::routespage::panel_act(app, sid, id, row, item);
            true
        }
        "notify-add-ons" => {
            crate::operations::addonspage::panel_act(app, sid, id, row);
            true
        }
        "incidents-overview" => {
            crate::operations::incoverview::panel_act(app, sid, id, row, item);
            true
        }
        "incident-rules" => {
            crate::operations::incidentrules::panel_act(app, sid, id, row, item);
            true
        }
        "inbound" => {
            crate::operations::inbound::panel_act(app, id);
            true
        }
        "incident-settings" => {
            crate::operations::incoverview::settings_act(app, id);
            true
        }
        "my-oncall" => {
            crate::operations::oncall::mine_act(app, sid, id, row, item);
            true
        }
        "policies" => {
            crate::operations::oncall::policies_act(app, sid, id, row);
            true
        }
        "oncall" => {
            crate::operations::oncall::panel_act(app, sid, id, row, item);
            true
        }
        "backups" => {
            crate::operations::backups::panel_act(app, sid, id, row, item);
            true
        }
        "backup-policies" => {
            crate::operations::bkpolicies::act(app, sid, id, row, item);
            true
        }
        "backup-repos" => {
            crate::operations::bkrepos::act(app, sid, id, row, item);
            true
        }
        "backup-snapshots" => {
            crate::operations::bksnapshots::act(app, sid, id, row, item);
            true
        }
        "backup-coverage" => {
            crate::operations::bkcoverage::act(app, sid, id, row, item);
            true
        }
        "backup-core" => {
            crate::operations::backups::core_act(app, sid, id, row, item);
            true
        }
        "backup-recovery" => {
            crate::operations::backups::recovery_act(app, sid, id, row);
            true
        }
        "backup-wizard" => {
            crate::operations::bkwizard::act(app, sid, id, row, item);
            true
        }
        "status-pages" | "status-incidents" | "status-maint" => {
            crate::operations::status::panel_act(app, sid, id, row, item);
            true
        }
        _ => true,
    }
}

/// A choice made on a panel page.
pub fn pick(app: &App, sid: &str, id: &str, i: i32) -> bool {
    match owner(app).as_str() {
        "" => false,
        "schedules" => {
            crate::operations::schedules::pick(app, sid, id, i);
            true
        }
        "workspace" => {
            crate::operations::wshome::pick(app, sid, id, i);
            true
        }
        "workspace-settings" => {
            crate::operations::wssettings::pick(app, sid, id, i);
            true
        }
        "shares" => {
            crate::operations::shares::pick(app, sid, id, i);
            true
        }
        "share-users" => {
            crate::operations::shareusers::pick(app, sid, id, i);
            true
        }
        "protocols" => {
            crate::operations::protocols::pick(app, sid, id, i);
            true
        }
        "file-connections" => {
            crate::operations::fileconnections::pick(app, sid, id, i);
            true
        }
        "web-apps" => {
            crate::operations::webapps::pick(app, sid, id, i);
            true
        }
        "embed-policy" => {
            crate::operations::embedpolicy::pick(app, sid, id, i);
            true
        }
        "site-assets" => {
            crate::operations::siteassets::pick(app, sid, id, i);
            true
        }
        "site-changes" => {
            crate::operations::sitechanges::pick(app, sid, id, i);
            true
        }
        "sites" => {
            crate::operations::websites::pick(app, sid, id, i);
            true
        }
        "site-releases" => {
            crate::operations::sitereleases::pick(app, sid, id, i);
            true
        }
        "site-report" => {
            crate::operations::sitereport::pick(app, sid, id, i);
            true
        }
        "connections" => {
            crate::operations::connections::pick(app, sid, id, i);
            true
        }
        "pipelines" => {
            crate::operations::pipelines::pick(app, sid, id, i);
            true
        }
        "traces" => {
            crate::operations::traces::pick(app, sid, id, i);
            true
        }
        "metrics" => {
            crate::operations::metrics::pick(app, sid, id, i);
            true
        }
        "logs" => {
            crate::operations::logs::pick(app, sid, id, i);
            true
        }
        "profiles" => {
            crate::operations::profiles::pick(app, sid, id, i);
            true
        }
        "telemetry-storage" => {
            crate::operations::telemetry::pick(app, sid, id, i);
            true
        }
        "rules" => {
            crate::operations::rules::pick(app, sid, id, i);
            true
        }
        "ingestion" => {
            crate::operations::ingestion::pick(app, sid, id, i);
            true
        }
        "delivery" => {
            crate::operations::delivery::pick(app, sid, id, i);
            true
        }
        "versions" => {
            crate::operations::versions::pick(app, sid, id, i);
            true
        }
        "dependencies" => {
            crate::operations::dependencies::pick(app, sid, id, i);
            true
        }
        "workers" => {
            crate::operations::workers::pick(app, sid, id, i);
            true
        }
        "backup-policies" => {
            crate::operations::bkpolicies::pick(app, sid, id, i);
            true
        }
        "backup-repos" => {
            crate::operations::bkrepos::pick(app, sid, id, i);
            true
        }
        "backup-snapshots" => {
            crate::operations::bksnapshots::pick(app, sid, id, i);
            true
        }
        "backup-coverage" => {
            crate::operations::bkcoverage::pick(app, sid, id, i);
            true
        }
        "backup-recovery" => {
            crate::operations::bkrecovery::pick(sid, id, i);
            true
        }
        "backup-wizard" => {
            crate::operations::bkwizard::pick(app, sid, id, i);
            true
        }
        "incident-reports" => {
            crate::operations::increports::pick(app, id, i);
            true
        }
        "alerts" => {
            crate::operations::alertspage::panel_pick(app, sid, i);
            true
        }
        "deliveries" => {
            crate::operations::deliveriespage::panel_pick(app, sid, i);
            true
        }
        "notify-events" => {
            crate::operations::eventspage::panel_pick(app, sid, id, i);
            true
        }
        "notify-sources" => {
            crate::operations::sourcespage::panel_pick(app, sid, id, i);
            true
        }
        "notify-routes" => {
            crate::operations::routespage::panel_pick(app, sid, id, i);
            true
        }
        "notify-settings" => {
            crate::operations::notifyconfig::panel_pick(app, sid, id, i);
            true
        }
        "subscribers" => {
            crate::operations::subscriberspage::panel_pick(app, sid, id, i);
            true
        }
        "software" => {
            crate::operations::software::panel_pick(app, sid, id, i);
            true
        }
        "identity" => {
            crate::operations::identity::panel_pick(app, sid, id, i);
            true
        }
        "account" => {
            crate::operations::account::panel_pick(app, sid, id, i);
            true
        }
        "vulnerabilities" => {
            crate::operations::vulnerabilities::panel_pick(app, sid, id, i);
            true
        }
        "compliance" => {
            crate::operations::compliance::panel_pick(app, sid, id, i);
            true
        }
        "incident-rules" => {
            crate::operations::incidentrules::panel_pick(id, i);
            true
        }
        "inbound" => {
            crate::operations::inbound::panel_pick(id, i);
            true
        }
        "incidents" => {
            crate::operations::incidents::panel_pick(app, sid, id, i);
            true
        }
        _ => true,
    }
}

/// Typing in a panel page's box.
pub fn edit(app: &App, sid: &str, row: i32, text: &str) -> bool {
    match owner(app).as_str() {
        "" => false,
        "workspace" => {
            crate::operations::wshome::edit(app, sid, row, text);
            true
        }
        "workspace-settings" => {
            crate::operations::wssettings::edit(app, sid, row, text);
            true
        }
        "shares" => {
            crate::operations::shares::edit(app, sid, row, text);
            true
        }
        "share-users" => {
            crate::operations::shareusers::edit(app, sid, row, text);
            true
        }
        "protocols" => {
            crate::operations::protocols::edit(app, sid, row, text);
            true
        }
        "file-connections" => {
            crate::operations::fileconnections::edit(app, sid, row, text);
            true
        }
        "web-apps" => {
            crate::operations::webapps::edit(app, sid, row, text);
            true
        }
        "embed-policy" => {
            crate::operations::embedpolicy::edit(app, sid, row, text);
            true
        }
        "site-assets" => {
            crate::operations::siteassets::edit(app, sid, row, text);
            true
        }
        "site-changes" => {
            crate::operations::sitechanges::edit(app, sid, row, text);
            true
        }
        "sites" => {
            crate::operations::websites::edit(app, sid, row, text);
            true
        }
        "site-releases" => {
            crate::operations::sitereleases::edit(app, sid, row, text);
            true
        }
        "site-report" => {
            crate::operations::sitereport::edit(app, sid, row, text);
            true
        }
        "connections" => {
            crate::operations::connections::edit(app, sid, row, text);
            true
        }
        "datatables" => {
            crate::operations::datatables::edit(app, sid, row, text);
            true
        }
        "pipelines" => {
            crate::operations::pipelines::edit(app, sid, row, text);
            true
        }
        "traces" => {
            crate::operations::traces::edit(app, sid, row, text);
            true
        }
        "metrics" => {
            crate::operations::metrics::edit(app, sid, row, text);
            true
        }
        "profiles" => {
            crate::operations::profiles::edit(app, sid, row, text);
            true
        }
        "telemetry-storage" => {
            crate::operations::telemetry::edit(app, sid, row, text);
            true
        }
        "rules" => {
            crate::operations::rules::edit(app, sid, row, text);
            true
        }
        "ingestion" => {
            crate::operations::ingestion::edit(app, sid, row, text);
            true
        }
        "snapshots" => {
            crate::operations::snapshots::edit(app, sid, row, text);
            true
        }
        "delivery" => {
            crate::operations::delivery::edit(app, sid, row, text);
            true
        }
        "promotions" => {
            crate::operations::promotions::edit(app, sid, row, text);
            true
        }
        "versions" => {
            crate::operations::versions::edit(app, sid, row, text);
            true
        }
        "dependencies" => {
            crate::operations::dependencies::edit(app, sid, row, text);
            true
        }
        "backup-policies" => {
            crate::operations::bkpolicies::edit(app, sid, row, text);
            true
        }
        "backup-repos" => {
            crate::operations::bkrepos::edit(app, sid, row, text);
            true
        }
        "backup-snapshots" => {
            crate::operations::bksnapshots::edit(app, sid, row, text);
            true
        }
        "backup-coverage" => {
            crate::operations::bkcoverage::edit(app, sid, row, text);
            true
        }
        "backup-core" => {
            crate::operations::bkcore::edit(sid, row, text);
            true
        }
        "backup-recovery" => {
            crate::operations::bkrecovery::edit(sid, row, text);
            true
        }
        "backup-wizard" => {
            crate::operations::bkwizard::edit(app, sid, row, text);
            true
        }
        "incidents" => {
            crate::operations::incidents::panel_edit(app, sid, row, text);
            true
        }
        "notify-events" => {
            crate::operations::eventspage::panel_edit(app, sid, row, text);
            true
        }
        "notify-sources" => {
            crate::operations::sourcespage::panel_edit(app, sid, row, text);
            true
        }
        "notify-settings" => {
            crate::operations::notifyconfig::panel_edit(app, sid, row, text);
            true
        }
        "subscribers" => {
            crate::operations::subscriberspage::panel_edit(app, sid, row, text);
            true
        }
        "software" => {
            crate::operations::software::panel_edit(app, sid, row, text);
            true
        }
        "fail2ban" => {
            crate::operations::fail2ban::panel_edit(app, sid, row, text);
            true
        }
        "identity" => {
            crate::operations::identity::panel_edit(app, sid, row, text);
            true
        }
        "account" => {
            crate::operations::account::panel_edit(app, sid, row, text);
            true
        }
        "vulnerabilities" => {
            crate::operations::vulnerabilities::panel_edit(app, sid, row, text);
            true
        }
        "compliance" => {
            crate::operations::compliance::panel_edit(app, sid, row, text);
            true
        }
        "incident-rules" => {
            crate::operations::incidentrules::panel_edit(row, text);
            true
        }
        "inbound" => {
            crate::operations::inbound::panel_edit(row, text);
            true
        }
        "incident-settings" => {
            crate::operations::incoverview::settings_edit(row, text);
            true
        }
        _ => true,
    }
}

#[cfg(test)]
mod tests {
    use super::is_loading;

    #[test]
    fn only_an_empty_table_saying_loading_shows_placeholders() {
        assert!(is_loading(0, 0, "Loading…"));
        assert!(is_loading(0, 0, "Loading grants…"));
        // Rows have arrived, or the words say something else.
        assert!(!is_loading(0, 3, "Loading…"));
        assert!(!is_loading(0, 0, "No grants yet."));
        assert!(!is_loading(0, 0, ""));
        // Not a table (a notice or a form), or not a wait.
        assert!(!is_loading(4, 0, "Loading…"));
        assert!(!is_loading(0, 0, "Loading failed: try again"));
    }
}
