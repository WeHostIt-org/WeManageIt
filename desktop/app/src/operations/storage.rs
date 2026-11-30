//! Storage (Automation workspace), as the web's page: where the
//! workspace's files go (the S3, Azure Blob or Google Cloud Storage
//! resource a workspace admin chose, with its prefix), and its files by
//! folder ("/" in keys) with who wrote them and how often they were read.
//! Choosing the storage, uploading, downloading, opening folders and
//! Show More are native; files stream through Core and the bucket's
//! credentials never reach the desktop. Deleting a file is permanent, so
//! it opens the browser.

use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, demo_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::muted;
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// Lucide's download and trash-2.
// Lucide's folder and file-text, before each name as the web's.
const FOLDER: &str = "M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z";
const FILE_TEXT: &str = "M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z M14 2v4a2 2 0 0 0 2 2h4 M10 9H8 M16 13H8 M16 17H8";
const DOWNLOAD: &str = "M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4 M7 10l5 5 5-5 M12 15V3";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";

/// The web's storageTypes and typeLabel.
const TYPES: [(&str, &str); 3] = [("s3", "S3"), ("azure_blob", "Azure Blob"), ("gcs", "Google Cloud Storage")];

/// The folder shown and how many pages of it (Show More), for the
/// workspace they were chosen in. A Mutex: the page's data is read off the
/// UI thread.
static VIEW: Mutex<(String, String, usize)> = Mutex::new((String::new(), String::new(), 1));

fn view(ws: &str) -> (String, usize) {
    VIEW.lock().map(|v| if v.0 == ws { (v.1.clone(), v.2.max(1)) } else { (String::new(), 1) }).unwrap_or((String::new(), 1))
}

fn set_view(folder: &str, pages: usize) {
    let ws = super::catalog::workspace_id();
    if let Ok(mut v) = VIEW.lock() {
        *v = (ws, folder.to_string(), pages.max(1));
    }
}

/// The demo showing a folder (`storage+reports/`), or the bucket's root.
pub fn demo_view(folder: &str) {
    if let Ok(mut v) = VIEW.lock() {
        *v = (String::new(), folder.to_string(), 1);
    }
}

/// A listing's objects, each key as "path" (the catalog drops fields
/// named key as secrets).
fn listed(v: &Value) -> Vec<Value> {
    arr(&v["objects"])
        .into_iter()
        .map(|mut o| {
            if let Some(m) = o.as_object_mut() {
                if let Some(k) = m.remove("key") {
                    m.insert("path".into(), k);
                }
            }
            o
        })
        .collect()
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let (folder, pages) = view(&ws);
    let path = format!("/api/workspaces/{}/storage/objects", crate::search::encode(&ws));
    let mut objects = vec![];
    let mut next = String::new();
    let mut error = String::new();
    for i in 0..pages {
        if i > 0 && next.is_empty() {
            break;
        }
        let page = std::mem::take(&mut next);
        let mut q: Vec<(&str, &str)> = vec![("prefix", folder.as_str())];
        if i > 0 {
            q.push(("page", page.as_str()));
        }
        match client.call("GET", &path, &q, None).await {
            Ok(v) => {
                objects.extend(listed(&v));
                next = s(&v, "next").into_owned();
            }
            Err(e) => {
                error = crate::pages::explain(&e);
                break;
            }
        }
    }
    json!({
        "workspace": super::wscommon::workspace(client).await,
        "objects": objects,
        "next": next,
        "folder": folder,
        "error": error,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let folder = VIEW.lock().map(|v| v.1.clone()).unwrap_or_default();
    let key = if folder.is_empty() {
        "/workspaces/w1/storage/objects".to_string()
    } else {
        format!("/workspaces/w1/storage/objects?prefix={}", crate::search::encode(&folder))
    };
    let l = &d[key.as_str()];
    json!({
        "workspace": super::wscommon::demo_workspace(),
        "objects": listed(l),
        "next": s(l, "next"),
        "folder": folder,
        "error": "",
    })
}

/// The page's data with the storage's configuration (the tab's answer) as "config".
fn whole(p: &super::catalog::Page) -> Value {
    let mut x = p.chart.clone().filter(Value::is_object).unwrap_or_else(|| json!({}));
    x["config"] = p.items.first().cloned().unwrap_or(Value::Null);
    x
}

fn page_x(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(whole(p)) } else { None }).flatten()
}

fn base(x: &Value) -> String {
    format!("/api/workspaces/{}/storage", crate::search::encode(&s(&x["workspace"], "id")))
}

/// The web's rank of roles.
fn rank(role: &str) -> i32 {
    match role {
        "viewer" => 1,
        "operator" => 2,
        "developer" => 3,
        "admin" => 4,
        "owner" => 5,
        _ => 0,
    }
}

fn type_label(k: &str) -> String {
    TYPES.iter().find(|(a, _)| *a == k).map(|(_, l)| l.to_string()).unwrap_or_else(|| k.to_string())
}

/// The web's bytes: B, KiB, MiB, GiB, TiB, a decimal below 10.
pub fn bytes(n: i64) -> String {
    if n < 0 {
        return "Unknown".into();
    }
    let units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let (mut v, mut i) = (n as f64, 0);
    while v >= 1024.0 && i < units.len() - 1 {
        v /= 1024.0;
        i += 1;
    }
    if v >= 10.0 || i == 0 {
        format!("{} {}", v.round() as i64, units[i])
    } else {
        format!("{v:.1} {}", units[i])
    }
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

fn configured(c: &Value) -> bool {
    c["configured"].as_bool() == Some(true)
}

fn usable(c: &Value) -> bool {
    configured(c) && s(c, "error").is_empty()
}

/// The keys under the folder, as the next level of folders (with how many
/// files each holds) and the files here, in the listing's order.
fn grouped(objects: &[Value], folder: &str) -> (Vec<(String, usize)>, Vec<Value>) {
    let mut folders: Vec<(String, usize)> = vec![];
    let mut files = vec![];
    for o in objects {
        let key = s(o, "path");
        let rest = key.get(folder.len()..).unwrap_or("");
        match rest.find('/') {
            Some(at) => {
                let name = &rest[..=at];
                if let Some(f) = folders.iter_mut().find(|f| f.0 == name) {
                    f.1 += 1;
                } else {
                    folders.push((name.to_string(), 1));
                }
            }
            None => files.push(o.clone()),
        }
    }
    (folders, files)
}

fn words(id: &str, title: &str, rows: Vec<crate::KRow>) -> crate::KSec {
    let mut k = sec(id, 7, title);
    let n = rows.len();
    k.rows = super::model(rows);
    k.widths = super::model((0..n).flat_map(|i| [i as f32, -2.0]).collect::<Vec<_>>());
    k.cols = 2;
    k
}

/// A heading without a rule, as the web's Empty title.
fn heading(text: &str) -> crate::KRow {
    let mut r = row(vec![t(text).tone(1)]);
    r.kind = 4;
    r
}

// ---- The page --------------------------------------------------------------------------

fn where_band(c: &Value, role: i32) -> crate::KBand {
    let mut parts = vec![];
    let mut k = if configured(c) {
        // The web's Facts: four columns, the prefix in mono.
        let fact = |label: &str, value: String, mono: bool| {
            let mut c = t(label);
            if mono {
                c.sub2 = value.into();
            } else {
                c.sub = value.into();
            }
            c
        };
        let prefix =
            if s(c, "prefix").is_empty() { fact("Prefix", "The whole bucket".into(), false) } else { fact("Prefix", format!("{}/", s(c, "prefix")), true) };
        let mut by = s(c, "configuredBy").into_owned();
        if !s(c, "configuredAt").is_empty() {
            by.push_str(&format!(" · {}", ago(&s(c, "configuredAt"))));
        }
        let mut r = row(vec![
            fact("Resource", s(c, "resource").into_owned(), false),
            fact("Kind", type_label(&s(c, "type")).to_string(), false),
            prefix,
            fact("Chosen by", by, false),
        ]);
        r.kind = 7;
        let mut f = sec("st-where", 24, "Where Files Go");
        f.rows = super::model(vec![r]);
        f
    } else {
        words(
            "st-where",
            "Where Files Go",
            vec![muted(if role >= 4 {
                "Choose an S3, Azure Blob Storage or Google Cloud Storage resource for this workspace's files."
            } else {
                "A workspace admin chooses where this workspace's files go."
            })],
        )
    };
    if role >= 4 {
        k.actions = super::model(vec![act("st-configure", if configured(c) { "Change" } else { "Choose Storage" }, false)]);
    }
    parts.push(k);
    if configured(c) && !s(c, "error").is_empty() {
        let mut e = sec("st-where-error", 15, "");
        e.note = s(c, "error").as_ref().into();
        e.note_tone = 3;
        parts.push(e);
    }
    crate::kube::joined(parts)
}

/// The folder path under the Files heading: the resource, then each
/// folder, every part a link.
fn crumbs(c: &Value, folder: &str) -> crate::KSec {
    let mut cells = vec![t(s(c, "resource").into_owned()).link()];
    for part in folder.split('/').filter(|p| !p.is_empty()) {
        cells.push(t(" › "));
        cells.push(t(part).link());
    }
    let mut k = sec("st-crumbs", 32, "Files");
    k.rows = super::model(vec![row(cells)]);
    k
}

fn files_band(c: &Value, x: &Value, role: i32) -> crate::KBand {
    let folder = s(x, "folder").into_owned();
    let objects = arr(&x["objects"]);
    let (folders, files) = grouped(&objects, &folder);
    let mut k = if folders.is_empty() && files.is_empty() {
        words(
            "st-files",
            "",
            vec![
                heading(if folder.is_empty() { "No Files Yet" } else { "This folder is empty" }),
                muted(if role >= 2 {
                    "Upload files here, or write them from a run with wmi.storage.write(key, data)."
                } else {
                    "Runs and operators add files here."
                }),
            ],
        )
    } else {
        let mut rows: Vec<crate::KRow> = folders
            .iter()
            .map(|(name, n)| {
                row(vec![
                    {
                        let mut c = t(name.clone()).link();
                        c.lead = FOLDER.into();
                        c
                    },
                    t(format!("{n} file{}", if *n == 1 { "" } else { "s" })).tone(23),
                    t(""),
                    t(""),
                    t(""),
                    t(""),
                ])
            })
            .collect();
        rows.extend(files.iter().map(|o| {
            let key = s(o, "path");
            let mut name = t(key.get(folder.len()..).unwrap_or(&*key).to_string()).link();
            name.sub = s(o, "contentType").as_ref().into();
            name.lead = FILE_TEXT.into();
            let writer = if !s(o, "writtenJob").is_empty() {
                format!("A run by {}", s(o, "writtenBy"))
            } else if s(o, "writtenBy").is_empty() {
                "—".to_string()
            } else {
                s(o, "writtenBy").into_owned()
            };
            let changed = if s(o, "modified").is_empty() { "—".to_string() } else { ago(&s(o, "modified")) };
            let size = o["size"].as_i64().unwrap_or(-1);
            let mut icons = vec![crate::KIcon { d: DOWNLOAD.into(), label: format!("Download {key}").into(), off: false }];
            if role >= 3 {
                icons.push(crate::KIcon { d: TRASH.into(), label: format!("Delete {key}").into(), off: false });
            }
            let mut acts = t("");
            acts.icons = super::model(icons);
            row(vec![name, t(bytes(size)).tone(21), t(writer), t(o["reads"].as_i64().unwrap_or(0).to_string()).tone(21), t(changed), acts])
        }));
        crate::kube::table(sec("st-files", 0, ""), &["Name", "Size", "Written by", "Reads", "Changed", ""], &[0.34, 0.1, 0.2, 0.08, 0.16, 0.12], rows)
    };
    k.error = s(x, "error").as_ref().into();
    if !s(x, "next").is_empty() {
        k.buttons = super::model(vec![act("st-more", "Show More", false)]);
    }
    crate::kube::joined(vec![crumbs(c, &s(x, "folder")), k])
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let x = whole(p);
    let c = &x["config"];
    let role = rank(&s(&x["workspace"], "role"));
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(STORAGE.title.into());
    let mut bands = vec![];
    if c.is_object() {
        bands.push(where_band(c, role));
    }
    if usable(c) {
        bands.push(files_band(c, &x, role));
    }
    let head = if usable(c) && role >= 2 {
        vec![crate::ActionItem { id: "st-upload".into(), label: "Upload Files".into(), primary: false, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "storage", STORAGE.description, head, bands);
    // The web's title shows the Upload button, or nothing, in place of the
    // role once the storage is read: no role_header here.
}

// ---- Choosing the storage ---------------------------------------------------------------

/// Workspace Storage: the bucket or container (the workspace's S3, Azure
/// Blob and Google Cloud Storage resources it may use) and the prefix.
fn configure_form(x: &Value, resources: &[Value]) -> Form {
    let c = &x["config"];
    let offered: Vec<&Value> = resources.iter().filter(|r| TYPES.iter().any(|(k, _)| *k == s(r, "type")) && s(r, "access") != "read").collect();
    let mut intro = F::new("", "", FK::Note).hint("Files are stored in a bucket or container of one of this workspace's connection resources. Reads and writes use it as you, checked each time, so choose one you may use.");
    intro.item = 6;
    let mut opts = vec![(String::new(), "Choose a bucket or container".to_string())];
    opts.extend(offered.iter().map(|r| (s(r, "id").into_owned(), format!("{} · {}", s(r, "name"), type_label(&s(r, "type"))))));
    let mut resource = F::new("resourceId", "Resource", FK::Select(opts));
    resource.choose(&s(c, "resourceId"));
    let mut fields = vec![intro, resource];
    if offered.is_empty() {
        let mut n = F::new("", "", FK::Note).hint("Add an S3, Azure Blob Storage or Google Cloud Storage resource under Connections first.");
        n.item = 6;
        fields.push(n);
    }
    fields.push(
        F::text("prefix", "Prefix")
            .value(&s(c, "prefix"))
            .hint("Optional: a folder in the bucket for this workspace's files, such as automation/platform.")
            .valid(|t| t.chars().count() <= 200, "Enter up to 200 characters."),
    );
    let mut f = Form::new("st-configure", "Workspace Storage", "PUT", base(x), fields);
    f.submit = "Use This Storage".into();
    f.ready = |f| f.get("resourceId").is_some_and(|x| !x.choice().is_empty());
    f.done = "Storage chosen.".into();
    // Saved: the bucket's root, read again.
    f.saved = Some(|app| {
        set_view("", 1);
        again(app);
    });
    f
}

/// Reads the workspace's connection resources, then opens Workspace Storage.
fn configure(app: &crate::App, x: &Value) {
    let path = format!("/api/connection-resources?workspaceId={}", crate::search::encode(&s(&x["workspace"], "id")));
    super::vulnerabilities::call(app, "GET", path, None, |app, v| {
        if let Some(x) = page_x(app) {
            app.open_form(configure_form(&x, &arr(v)));
        }
    });
}

// ---- Files ------------------------------------------------------------------------------

/// The type a browser gives a file, by its extension.
fn content_type(name: &str) -> &'static str {
    let ext = name.rsplit_once('.').map(|(_, e)| e.to_ascii_lowercase()).unwrap_or_default();
    match ext.as_str() {
        "csv" => "text/csv",
        "txt" | "log" => "text/plain",
        "json" => "application/json",
        "xml" => "application/xml",
        "html" | "htm" => "text/html",
        "yaml" | "yml" => "application/yaml",
        "pdf" => "application/pdf",
        "zip" => "application/zip",
        "gz" | "tgz" => "application/gzip",
        "png" => "image/png",
        "jpg" | "jpeg" => "image/jpeg",
        "gif" => "image/gif",
        "svg" => "image/svg+xml",
        "mp4" => "video/mp4",
        "mp3" => "audio/mpeg",
        _ => "application/octet-stream",
    }
}

/// Uploads a file into the folder shown, under its own name.
fn upload(app: &crate::App, x: &Value) {
    let Some(file) = wmi_desktop_platform::pick_file("Files to Upload", "All files", "*.*") else { return };
    let name = file.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
    let body = match std::fs::read(&file) {
        Ok(b) => b,
        Err(e) => return app.summary(format!("Not read: {e}")),
    };
    let Some(client) = app.client() else { return };
    let path = format!("{}/file?key={}", base(x), crate::search::encode(&format!("{}{name}", s(x, "folder"))));
    let headers = vec![("Content-Type".to_string(), content_type(&name).to_string()), ("X-WMI-Request".to_string(), "1".to_string())];
    app.summary(format!("Uploading {name}…"));
    app.rt.spawn(async move {
        let r = client.passthrough("PUT", &path, &headers, body).await;
        crate::on_ui(move |app, _| match r {
            Ok(p) if p.status < 300 => {
                app.summary("Uploaded 1 file.");
                again(app);
            }
            Ok(p) => {
                let v: Value = serde_json::from_slice(&p.body).unwrap_or(Value::Null);
                app.summary(if s(&v, "error").is_empty() { format!("Upload failed ({})", p.status) } else { s(&v, "error").into_owned() });
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

/// Saves a file in Downloads under its name.
fn download(app: &crate::App, x: &Value, key: &str) {
    let Some(client) = app.client() else { return };
    let path = format!("{}/file", base(x));
    let key = key.to_string();
    let name = key.rsplit('/').next().filter(|n| !n.is_empty()).unwrap_or("download").to_string();
    app.summary("Downloading…");
    app.rt.spawn(async move {
        let r = client.download(&path, &[("key", key.as_str())]).await;
        crate::on_ui(move |app, _| match r {
            Ok(bytes) => match wmi_desktop_platform::save_download(&name, &bytes) {
                Ok(saved) => app.summary(format!("Saved {saved} to Downloads.")),
                Err(e) => app.summary(format!("Not saved: {e}")),
            },
            Err(e) => app.summary(format!("Not saved: {}", crate::pages::explain(&e))),
        });
    });
}

// ---- Clicks -----------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "st-upload" {
        return false;
    }
    if let Some(x) = page_x(app) {
        upload(app, &x);
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page_x(app) else { return };
    let folder = s(&x, "folder").into_owned();
    match (sid, id) {
        (_, "st-configure") => configure(app, &x),
        ("st-crumbs", "link") => {
            // The resource (0), then each folder after its separator (2, 4, …).
            let parts: Vec<&str> = folder.split('/').filter(|p| !p.is_empty()).collect();
            let at = row.max(0) as usize;
            let to = if at == 0 { String::new() } else { parts.iter().take(at / 2).map(|p| format!("{p}/")).collect() };
            set_view(&to, 1);
            again(app);
        }
        ("st-files", "link" | "cell-icon") => {
            let (folders, files) = grouped(&arr(&x["objects"]), &folder);
            let r = row.max(0) as usize;
            if let Some((name, _)) = folders.get(r) {
                if id == "link" {
                    set_view(&format!("{folder}{name}"), 1);
                    again(app);
                }
                return;
            }
            let Some(o) = files.get(r - folders.len()) else { return };
            if id == "link" || item % 100 == 0 {
                download(app, &x, &s(o, "path"));
            } else {
                // Deleting a file is permanent: the browser asks and does it.
                app.open_browser(STORAGE.web);
            }
        }
        (_, "st-more") => {
            let (_, pages) = view(&super::catalog::workspace_id());
            set_view(&folder, pages + 1);
            again(app);
        }
        _ => {}
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let mut x = demo_extra();
    x["config"] = d["/workspaces/w1/storage"].clone();
    match id {
        "configure" => Some(configure_form(&x, &arr(&d["/connection-resources?workspaceId=w1"]))),
        "choose" => {
            x["config"] = json!({ "configured": false, "resourceId": "", "prefix": "" });
            Some(configure_form(&x, &[]))
        }
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static STORAGE: Spec = Spec {
    slug: "storage",
    crumb: "Automation › Storage",
    title: "Storage",
    description: "Large files for runs, Flows and apps, kept in the workspace's bucket and passed on as { s3: key }.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/storage",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("File", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Storage is not set up for this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/storage"]]),
    }],
    web: "/#Storage",
    live: "api:/workspaces",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn choosing_storage_sends_what_the_web_sends() {
        let x = json!({
            "workspace": { "id": "w1", "role": "owner" },
            "config": { "configured": true, "resourceId": "cr1", "resource": "media-bucket", "type": "s3", "prefix": "automation/media" },
        });
        let resources = vec![
            json!({ "id": "cr1", "name": "media-bucket", "type": "s3", "access": "edit", "secrets": ["secretAccessKey"] }),
            json!({ "id": "cr2", "name": "archive", "type": "azure_blob", "access": "use" }),
            json!({ "id": "cr3", "name": "analytics", "type": "gcs", "access": "read" }),
            json!({ "id": "cr4", "name": "orders-db", "type": "postgres", "access": "edit" }),
        ];
        let f = configure_form(&x, &resources);
        assert_eq!((f.method, f.path.as_str()), ("PUT", "/api/workspaces/w1/storage"));
        assert_eq!(f.body(), json!({ "resourceId": "cr1", "prefix": "automation/media" }));
        assert_eq!(f.submit, "Use This Storage");
        // Read-only and other kinds of resources are not offered.
        match &f.get("resourceId").expect("resource").kind {
            FK::Select(o) => assert_eq!(
                o.iter().map(|x| x.1.as_str()).collect::<Vec<_>>(),
                vec!["Choose a bucket or container", "media-bucket · S3", "archive · Azure Blob"]
            ),
            _ => panic!("a choice"),
        }
        let none = configure_form(&json!({ "workspace": { "id": "w1" }, "config": { "configured": false } }), &[]);
        assert!(!(none.ready)(&none));
    }

    #[test]
    fn keys_group_into_folders_and_sizes_read_as_the_web() {
        let objects = listed(&json!({ "objects": [
            { "key": "reports/a.csv", "size": 1 },
            { "key": "reports/b.csv", "size": 1 },
            { "key": "exports/x/y.parquet", "size": 1 },
            { "key": "readme.txt", "size": 1 },
        ] }));
        let (folders, files) = grouped(&objects, "");
        assert_eq!(folders, vec![("reports/".to_string(), 2), ("exports/".to_string(), 1)]);
        assert_eq!(files.len(), 1);
        assert_eq!(s(&files[0], "path"), "readme.txt");
        let (folders, files) = grouped(&objects[..2], "reports/");
        assert!(folders.is_empty());
        assert_eq!(files.len(), 2);
        assert_eq!((bytes(512), bytes(48210), bytes(81264000), bytes(2048)), ("512 B".into(), "47 KiB".into(), "77 MiB".into(), "2.0 KiB".into()));
    }
}
