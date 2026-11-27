//! Assets (Websites), as the web's page: the chosen site's images as
//! cards with their pictures, found by name or folder, and the one chosen
//! beside them with its picture, file, address, size and the content that
//! uses it. Add Image, Replace Image (a file chosen on this computer, put
//! in the site's draft) and Keep the Original (the draft's change undone)
//! are native. The pictures are read with the page: PNG and SVG show;
//! other kinds say there is no preview.

use std::cell::RefCell;
use std::collections::HashMap;
use std::rc::Rc;
use std::sync::Mutex;

use slint::Model as _;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::sitecommon;
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{sec, t, Cx};
use crate::{KRow, TableCell};

/// The kinds of image a site takes, as the web's accept.
const KINDS: &str = "*.png;*.jpg;*.jpeg;*.gif;*.webp;*.avif;*.ico;*.svg";
/// The most pictures read with a page.
const MOST_PICTURES: usize = 120;

/// The pictures' bytes as read, by key (site|path|live or draft).
static BYTES: Mutex<Vec<(String, Vec<u8>)>> = Mutex::new(Vec::new());

thread_local! {
    /// The image chosen, by path.
    static CHOSEN: RefCell<String> = const { RefCell::new(String::new()) };
    /// The search's words.
    static QUERY: RefCell<String> = const { RefCell::new(String::new()) };
    /// The last action's error, as the web's ErrorBox.
    static ERROR: RefCell<String> = const { RefCell::new(String::new()) };
    /// An upload or Keep the Original is under way.
    static BUSY: RefCell<bool> = const { RefCell::new(false) };
    /// The pictures drawn, by key and the bytes' length.
    static DRAWN: RefCell<HashMap<String, (usize, slint::Image)>> = RefCell::new(HashMap::new());
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

fn set_error(e: &str) {
    ERROR.with(|x| *x.borrow_mut() = e.to_string());
}

fn busy() -> bool {
    BUSY.with(|b| *b.borrow())
}

fn set_busy(on: bool) {
    BUSY.with(|b| *b.borrow_mut() = on);
}

// ---- Pictures --------------------------------------------------------------------------

/// A picture's key: the site, the path, and whether it is the draft's.
pub(crate) fn key(site: &str, path: &str, draft: bool) -> String {
    format!("{site}|{path}|{}", if draft { "draft" } else { "live" })
}

fn keep_bytes(list: Vec<(String, Vec<u8>)>) {
    if let Ok(mut all) = BYTES.lock() {
        for (k, b) in list {
            all.retain(|(x, _)| *x != k);
            all.push((k, b));
        }
        // The pages read again replace theirs; the oldest go first.
        let over = all.len().saturating_sub(4 * MOST_PICTURES);
        all.drain(..over);
    }
}

/// Reads pictures from the site (the draft's when asked, as the web's
/// imageSource), keeping those that came.
pub(crate) async fn read_pictures(client: &wemanageit::Client, site: &str, list: Vec<(String, bool)>) {
    let path = format!("/api/websites/sites/{}/assets/file", enc(site));
    let jobs = list.into_iter().take(MOST_PICTURES).map(|(p, draft)| {
        let path = path.clone();
        async move {
            let q: Vec<(&str, &str)> = if draft { vec![("path", p.as_str()), ("draft", "1")] } else { vec![("path", p.as_str())] };
            let got = client.download(&path, &q).await.ok();
            got.map(|b| (key(site, &p, draft), b))
        }
    });
    let got: Vec<(String, Vec<u8>)> = futures_util::future::join_all(jobs).await.into_iter().flatten().collect();
    keep_bytes(got);
}

/// The demo's pictures: data URIs in its data, at the path the web asks
/// for (a draft falls back to the live picture, as Core does).
pub(crate) fn demo_pictures(site: &str, list: Vec<(String, bool)>) {
    let d = demo_data();
    let got = list
        .into_iter()
        .filter_map(|(p, draft)| {
            let live = format!("/websites/sites/{site}/assets/file?path={p}");
            let uri = if draft { d[format!("{live}&draft=1").as_str()].as_str().or_else(|| d[live.as_str()].as_str()) } else { d[live.as_str()].as_str() };
            let bytes = uri.and_then(|u| u.split_once(";base64,")).and_then(|(_, b)| base64(b))?;
            Some((key(site, &p, draft), bytes))
        })
        .collect();
    keep_bytes(got);
}

/// Standard base64, as the demo's data URIs carry their pictures.
fn base64(text: &str) -> Option<Vec<u8>> {
    let value = |c: u8| -> Option<u32> {
        Some(match c {
            b'A'..=b'Z' => c - b'A',
            b'a'..=b'z' => c - b'a' + 26,
            b'0'..=b'9' => c - b'0' + 52,
            b'+' => 62,
            b'/' => 63,
            _ => return None,
        } as u32)
    };
    let clean: Vec<u8> = text.bytes().filter(|c| !c.is_ascii_whitespace() && *c != b'=').collect();
    let mut out = Vec::with_capacity(clean.len() * 3 / 4);
    for chunk in clean.chunks(4) {
        let mut n = 0u32;
        for (i, c) in chunk.iter().enumerate() {
            n |= value(*c)? << (18 - 6 * i);
        }
        let bytes = n.to_be_bytes();
        out.extend_from_slice(&bytes[1..chunk.len()]);
    }
    Some(out)
}

/// A PNG as pixels, at most 640 pixels wide.
fn png_picture(bytes: &[u8]) -> Option<slint::Image> {
    let mut dec = png::Decoder::new(std::io::Cursor::new(bytes));
    dec.set_transformations(png::Transformations::normalize_to_color8());
    let mut reader = dec.read_info().ok()?;
    let mut buf = vec![0; reader.output_buffer_size()];
    let info = reader.next_frame(&mut buf).ok()?;
    let data = &buf[..info.buffer_size()];
    let rgba: Vec<u8> = match info.color_type {
        png::ColorType::Rgba => data.to_vec(),
        png::ColorType::Rgb => data.chunks_exact(3).flat_map(|p| [p[0], p[1], p[2], 255]).collect(),
        png::ColorType::GrayscaleAlpha => data.chunks_exact(2).flat_map(|p| [p[0], p[0], p[0], p[1]]).collect(),
        png::ColorType::Grayscale => data.iter().flat_map(|&g| [g, g, g, 255]).collect(),
        png::ColorType::Indexed => return None,
    };
    let (w, h) = (info.width, info.height);
    let step = w.div_ceil(640).max(1);
    if step == 1 {
        return Some(slint::Image::from_rgba8(slint::SharedPixelBuffer::clone_from_slice(&rgba, w, h)));
    }
    // Every step-th pixel of every step-th line: enough for a preview.
    let (sw, sh) = (w / step, h / step);
    let mut small = Vec::with_capacity((sw * sh * 4) as usize);
    for y in 0..sh {
        for x in 0..sw {
            let at = (((y * step) * w + x * step) * 4) as usize;
            small.extend_from_slice(&rgba[at..at + 4]);
        }
    }
    Some(slint::Image::from_rgba8(slint::SharedPixelBuffer::clone_from_slice(&small, sw, sh)))
}

/// The picture to draw for a key, and the words where there is none to
/// show (empty while it has not been read).
pub(crate) fn picture(k: &str) -> (slint::Image, String) {
    let bytes = BYTES.lock().ok().and_then(|all| all.iter().find(|(x, _)| x == k).map(|(_, b)| b.clone()));
    let Some(bytes) = bytes else { return (slint::Image::default(), String::new()) };
    if let Some(img) = DRAWN.with(|d| d.borrow().get(k).filter(|(n, _)| *n == bytes.len()).map(|(_, i)| i.clone())) {
        return (img, String::new());
    }
    let head = String::from_utf8_lossy(&bytes[..bytes.len().min(256)]).to_lowercase();
    let img = if bytes.starts_with(b"\x89PNG") {
        png_picture(&bytes)
    } else if head.contains("<svg") || head.trim_start().starts_with("<?xml") {
        slint::Image::load_from_svg_data(&bytes).ok()
    } else {
        None
    };
    match img {
        Some(i) => {
            DRAWN.with(|d| d.borrow_mut().insert(k.to_string(), (bytes.len(), i.clone())));
            (i, String::new())
        }
        None => (slint::Image::default(), "No Preview".into()),
    }
}

// ---- Data ------------------------------------------------------------------------------

/// The chosen site, its images and content (to name what uses each), and
/// the images' pictures.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let site = match sitecommon::load(client).await {
        Ok(v) => v,
        Err(e) => return json!({ "error": crate::pages::explain(&e), "site": null }),
    };
    if site.is_null() {
        return json!({ "error": "", "site": null });
    }
    let id = s(&site, "id").into_owned();
    let base = format!("/api/websites/sites/{}", enc(&id));
    let content = client.call("GET", &format!("{base}/content"), &[], None).await.unwrap_or(Value::Null);
    let mut x = json!({ "error": "", "site": site, "content": content });
    match client.call("GET", &format!("{base}/assets"), &[], None).await {
        Ok(a) => {
            read_pictures(client, &id, wanted(&a)).await;
            x["assets"] = a;
        }
        Err(e) => x["error"] = json!(crate::pages::explain(&e)),
    }
    x
}

/// Each image's picture, the draft's where the draft changes it.
fn wanted(a: &Value) -> Vec<(String, bool)> {
    arr(&a["assets"]).iter().map(|x| (s(x, "path").into_owned(), x["draft"].as_bool() == Some(true))).collect()
}

pub fn demo_extra() -> Value {
    let site = sitecommon::demo_load();
    let id = s(&site, "id").into_owned();
    let d = demo_data();
    let assets = d[format!("/websites/sites/{id}/assets").as_str()].clone();
    demo_pictures(&id, wanted(&assets));
    json!({
        "error": "",
        "site": site,
        "content": d[format!("/websites/sites/{id}/content").as_str()],
        "assets": assets,
    })
}

/// `site-assets` shows the first image of the Family Blog; `+hero` the
/// hero image; `+s2` the Bakery Shop; `+s3` the Club Newsletter (no
/// images); `+search` a search that matches nothing.
pub fn demo_view(which: &str) {
    sitecommon::choose_id(match which {
        "s2" => "s2",
        "s3" => "s3",
        _ => "s1",
    });
    CHOSEN.with(|c| *c.borrow_mut() = if which == "hero" { "public/images/hero.png".into() } else { String::new() });
    QUERY.with(|q| *q.borrow_mut() = if which == "search" { "kitten".into() } else { String::new() });
    set_error("");
    set_busy(false);
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

// ---- Words, as the web's ---------------------------------------------------------------

/// The web's sizeLabel.
pub(crate) fn size_label(n: i64) -> String {
    if n >= 1 << 20 {
        format!("{:.1} MiB", n as f64 / f64::from(1 << 20))
    } else if n >= 1024 {
        format!("{} KiB", (n as f64 / 1024.0).round())
    } else {
        format!("{n} bytes")
    }
}

fn file_name(path: &str) -> &str {
    path.rsplit('/').next().unwrap_or(path)
}

fn plural(n: usize, one: &str) -> String {
    format!("{n} {one}{}", if n == 1 { "" } else { "s" })
}

fn used(a: &Value) -> String {
    let n = arr(&a["references"]).len();
    if n == 0 {
        "Not used in content".into()
    } else {
        format!("Used {}", plural(n, "time"))
    }
}

fn dirs(site: &Value) -> Vec<String> {
    arr(&site["assetDirs"]).iter().filter_map(Value::as_str).map(str::to_string).collect()
}

/// The words under the title, as the web's.
fn description(site: &Value, assets: &Value) -> String {
    let dirs = dirs(site);
    let mut out = format!(
        "Images in {}. Replacing one changes it everywhere it appears once published.",
        if dirs.is_empty() { "no asset directory".to_string() } else { dirs.join(", ") }
    );
    let changed = arr(&assets["assets"]).iter().filter(|a| a["draft"].as_bool() == Some(true)).count();
    if changed > 0 {
        out.push_str(&format!(" {} changed in the draft.", plural(changed, "image")));
    }
    out
}

/// The images the search finds.
fn shown(x: &Value) -> Vec<Value> {
    let q = QUERY.with(|q| q.borrow().to_lowercase());
    arr(&x["assets"]["assets"]).into_iter().filter(|a| s(a, "path").to_lowercase().contains(&q)).collect()
}

/// The image chosen: the one picked if it is still there, else the first.
fn chosen(x: &Value) -> Option<Value> {
    let all = arr(&x["assets"]["assets"]);
    let pick = CHOSEN.with(|c| c.borrow().clone());
    all.iter().find(|a| s(a, "path") == pick).or_else(|| all.first()).cloned()
}

/// The folders an image can be added to, as the web's: those of the
/// images and the site's asset directories, sorted.
fn folders(x: &Value) -> Vec<String> {
    let mut out: Vec<String> = arr(&x["assets"]["assets"])
        .iter()
        .map(|a| {
            let p = s(a, "path");
            p.rsplit_once('/').map(|(d, _)| d.to_string()).unwrap_or_default()
        })
        .chain(dirs(&x["site"]))
        .collect();
    out.sort();
    out.dedup();
    out
}

/// The web's file name from a chosen file: lower case, runs of other
/// characters as one hyphen.
fn clean_name(name: &str) -> String {
    let mut out = String::new();
    let mut run = false;
    for c in name.to_lowercase().chars() {
        if c.is_ascii_lowercase() || c.is_ascii_digit() || matches!(c, '.' | '_' | '-') {
            out.push(c);
            run = false;
        } else if !run {
            out.push('-');
            run = true;
        }
    }
    out
}

/// Where a new image is served, as the web's hint.
fn served_at(folder: &str, name: &str) -> String {
    let joined = format!("{folder}/{name}");
    format!("Served at /{}", joined.split('/').skip(1).collect::<Vec<_>>().join("/"))
}

// ---- The panels ------------------------------------------------------------------------

fn krow(kind: i32, cells: Vec<crate::KCell>) -> KRow {
    KRow { cells: super::model(cells), kind, ..Default::default() }
}

/// A gap of this many pixels between blocks.
pub(crate) fn gap(px: i32) -> KRow {
    KRow { kind: 99, pick: px, ..Default::default() }
}

/// A heading of this size.
pub(crate) fn heading(text: &str, px: i32) -> KRow {
    KRow { cells: super::model(vec![t(text)]), kind: 0, pick: px, ..Default::default() }
}

fn with_picture(mut c: crate::KCell, k: &str) -> crate::KCell {
    let (img, missing) = picture(k);
    c.img = img;
    c.sub2 = missing.into();
    c
}

fn grid_sec(x: &Value, chosen_path: &str) -> crate::KSec {
    let id = s(&x["site"], "id").into_owned();
    let q = QUERY.with(|q| q.borrow().clone());
    let rows = shown(x)
        .iter()
        .map(|a| {
            let path = s(a, "path");
            let draft = a["draft"].as_bool() == Some(true);
            let card = with_picture(t(file_name(&path)).sub(used(a)), &key(&id, &path, draft));
            let mut r = crate::kube::row(vec![card, t(if draft { "Changed" } else { "" })]);
            r.on = path == chosen_path;
            r
        })
        .collect();
    let mut k = sec("as-grid", 60, "");
    let none = if q.is_empty() { String::new() } else { format!("Nothing matches “{q}”.") };
    k.columns = super::model(vec![slint::SharedString::from(q.as_str()), none.into()]);
    k.rows = super::model(rows);
    k
}

/// The web's describe for a reference: its field labels and record titles.
fn reference(x: &Value, r: &Value) -> crate::KCell {
    let file = s(r, "file");
    let f = arr(&x["content"]["files"]).into_iter().find(|f| s(f, "path") == file);
    let words = match &f {
        Some(f) => super::sitechanges::describe(&f["schema"], &f["value"], &s(r, "pointer")),
        None => super::sitechanges::describe(&Value::Null, &Value::Null, &s(r, "pointer")),
    };
    t(words).sub(file.into_owned())
}

fn detail_sec(x: &Value, a: &Value) -> crate::KSec {
    let id = s(&x["site"], "id").into_owned();
    let path = s(a, "path").into_owned();
    let draft = a["draft"].as_bool() == Some(true);
    let name = file_name(&path).to_string();
    let fact = |label: &str, value: String, mono: bool| {
        let mut v = t(value);
        v.mono = mono;
        KRow { cells: super::model(vec![t(label), v]), kind: 10, pick: 57, ..Default::default() }
    };
    let mut rows = vec![
        krow(9, vec![with_picture(t(""), &key(&id, &path, draft))]),
        gap(14),
        heading(&name, 17),
        gap(12),
        fact("File", path.clone(), true),
        gap(10),
        fact("Served at", s(a, "url").into_owned(), true),
        gap(10),
        fact("Size", size_label(a["size"].as_i64().unwrap_or(0)), false),
        gap(20),
        heading("Used By", 15),
        gap(8),
    ];
    let refs = arr(&a["references"]);
    if refs.is_empty() {
        rows.push(krow(12, vec![t("No content file names this image. Pages may still use it directly.")]));
    }
    for (i, r) in refs.iter().enumerate() {
        if i > 0 {
            rows.push(gap(6));
        }
        rows.push(krow(11, vec![reference(x, r)]));
    }
    rows.push(gap(20));
    let off = busy();
    let mut replace = t("Replace Image").tone(1);
    replace.lead = "M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4 M17 8l-5-5-5 5 M12 3v12".into();
    replace.on = off;
    let mut buttons = vec![replace];
    if draft {
        let mut keep = t("Keep the Original");
        keep.lead = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5".into();
        keep.on = off;
        buttons.push(keep);
    }
    // Two share the narrow column with their words wrapped, as the web's.
    let pair = buttons.len() > 1;
    let mut r = krow(7, buttons);
    if pair {
        r.pick = 2;
    }
    rows.push(r);
    rows.push(gap(8));
    let ext = path.rsplit('.').next().unwrap_or_default();
    rows.push(krow(
        8,
        vec![t(format!(
            "The new image keeps this file name, so everything using it shows the new one once published. It must be the same kind of image ({ext})."
        ))],
    ));
    let mut k = sec("as-detail", 61, "");
    k.rows = super::model(rows);
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one, two_own};
    let (_, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(ASSETS.title.into());
    let site = &x["site"];
    let mut bands = vec![];
    let mut error = ERROR.with(|e| e.borrow().clone());
    if error.is_empty() {
        error = s(&x, "error").into_owned();
    }
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    let mut meta = String::new();
    if site.is_null() {
        if error.is_empty() && x.is_object() {
            bands.push(one(notice(sitecommon::NO_SITE, 0)));
        }
    } else {
        meta = description(site, &x["assets"]);
        let list = arr(&x["assets"]["assets"]);
        if !x["assets"].is_object() {
            if error.is_empty() {
                let mut k = sec("as-loading", 5, "");
                k.rows = super::model(vec![crate::kube::row(vec![t("Reading the site’s images…").tone(23)])]);
                bands.push(one(k));
            }
        } else if list.is_empty() {
            let dirs = dirs(site);
            let mut e = sec("as-empty", 14, "No Images Yet");
            e.foot = true;
            e.note = if dirs.is_empty() {
                "The site’s connection names no asset directory.".into()
            } else {
                format!("No images in {} on the site’s branch.", dirs.join(", ")).into()
            };
            bands.push(one(e));
        } else if let Some(a) = chosen(&x) {
            let path = s(&a, "path").into_owned();
            bands.push(two_own(grid_sec(&x, &path), detail_sec(&x, &a), 0.67));
        }
    }
    let head = vec![crate::ActionItem { id: "as-add".into(), label: "Add Image".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "site-assets", &meta, head, bands);
    if site.is_null() || dirs(site).is_empty() {
        st.set_list_header_off("as-add".into());
    }
}

// ---- Clicks ----------------------------------------------------------------------------

/// The type an image is sent as, by its extension.
fn image_type(path: &str) -> &'static str {
    match path.rsplit('.').next().unwrap_or_default().to_lowercase().as_str() {
        "png" => "image/png",
        "jpg" | "jpeg" => "image/jpeg",
        "gif" => "image/gif",
        "webp" => "image/webp",
        "avif" => "image/avif",
        "ico" => "image/x-icon",
        "svg" => "image/svg+xml",
        _ => "application/octet-stream",
    }
}

/// Puts a file in the site's draft at this path, as the web's upload.
fn upload(app: &crate::App, site: &str, path: &str, bytes: Vec<u8>, done: fn(&crate::App, String, Result<(), String>)) {
    let Some(client) = app.client() else { return };
    let url = format!("/api/websites/sites/{}/assets/file?path={}", enc(site), enc(path));
    let headers = vec![("Content-Type".to_string(), image_type(path).to_string()), ("X-WMI-Request".to_string(), "1".to_string())];
    let path = path.to_string();
    app.rt.spawn(async move {
        let r = match client.passthrough("PUT", &url, &headers, bytes).await {
            Ok(p) if p.status < 300 => Ok(()),
            Ok(p) => {
                let v: Value = serde_json::from_slice(&p.body).unwrap_or(Value::Null);
                let e = s(&v, "error");
                Err(if e.is_empty() { "Could not upload the image".to_string() } else { e.into_owned() })
            }
            Err(e) => Err(crate::pages::explain(&e)),
        };
        crate::on_ui(move |app, _| done(app, path, r));
    });
}

fn choose_image() -> Option<std::path::PathBuf> {
    wmi_desktop_platform::pick_file("Choose an Image", "Images", KINDS)
}

fn read_image(file: &std::path::Path) -> Result<Vec<u8>, String> {
    match std::fs::metadata(file) {
        Ok(m) if m.len() > 8 << 20 => Err("Images are limited to 8 MiB".into()),
        Ok(_) => std::fs::read(file).map_err(|e| format!("Not read: {e}")),
        Err(e) => Err(format!("Not read: {e}")),
    }
}

fn replaced(app: &crate::App, _path: String, r: Result<(), String>) {
    set_busy(false);
    match r {
        Ok(()) => {
            set_error("");
            again(app);
        }
        Err(e) => {
            set_error(&e);
            app.render();
        }
    }
}

/// Replace Image: a file on this computer in place of the chosen image.
fn replace(app: &crate::App, x: &Value, a: &Value) {
    let Some(file) = choose_image() else { return };
    let bytes = match read_image(&file) {
        Ok(b) => b,
        Err(e) => {
            set_error(&e);
            return app.render();
        }
    };
    set_busy(true);
    set_error("");
    app.render();
    upload(app, &s(&x["site"], "id"), &s(a, "path"), bytes, replaced);
}

/// Keep the Original: the draft no longer changes the image.
fn keep_original(app: &crate::App, x: &Value, a: &Value) {
    let Some(client) = app.client() else { return };
    let url = format!("/api/websites/sites/{}/assets/file", enc(&s(&x["site"], "id")));
    let path = s(a, "path").into_owned();
    set_busy(true);
    set_error("");
    app.render();
    app.rt.spawn(async move {
        let r = client.call("DELETE", &url, &[("path", path.as_str())], None).await.map(|_| ()).map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| replaced(app, path, r));
    });
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "as-add" {
        return false;
    }
    if let Some(x) = page(app) {
        if !dirs(&x["site"]).is_empty() {
            app.open_form(add_form(&x));
        }
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    match (sid, id) {
        ("as-grid", "card") => {
            if let Some(a) = shown(&x).get(row.max(0) as usize) {
                CHOSEN.with(|c| *c.borrow_mut() = s(a, "path").into_owned());
                app.render();
            }
        }
        ("as-detail", "button") if !busy() => {
            let Some(a) = chosen(&x) else { return };
            let k = detail_sec(&x, &a);
            let label =
                k.rows.row_data(row.max(0) as usize).and_then(|r| r.cells.row_data(item.max(0) as usize)).map(|c| c.text.to_string()).unwrap_or_default();
            match label.as_str() {
                "Replace Image" => replace(app, &x, &a),
                "Keep the Original" => keep_original(app, &x, &a),
                _ => {}
            }
        }
        _ => {}
    }
}

/// No choices in the panels.
pub fn pick(_app: &crate::App, _sid: &str, _id: &str, _i: i32) {}

/// Typing in the search.
pub fn edit(app: &crate::App, sid: &str, _row: i32, text: &str) {
    if sid == "as-grid" {
        QUERY.with(|q| *q.borrow_mut() = text.to_string());
        app.render();
    }
}

// ---- Add Image -------------------------------------------------------------------------

const ADD_HINT: &str = "PNG, JPEG, GIF, WebP, AVIF, ICO or SVG, up to 8 MiB.";

fn add_form(x: &Value) -> Form {
    let mut image = F::new("image", "Image", FK::Note).hint(ADD_HINT).placeholder("No file chosen");
    image.button = "Choose File".into();
    let list = folders(x);
    let folder = F::new("folder", "Folder", FK::Select(list.iter().map(|f| (f.clone(), f.clone())).collect()));
    let mut name = F::text("name", "File name").hint(&served_at(list.first().map_or("", String::as_str), ""));
    name.mono = true;
    let mut f = Form::new("as-add", "Add an Image", "PUT", "", vec![image, folder, name]);
    f.submit = "Add to Draft".into();
    f.data = json!({ "site": s(&x["site"], "id"), "file": "", "chosen": "" });
    f.adjust = |f| {
        let folder = f.get("folder").map(|x| x.choice().to_string()).unwrap_or_default();
        let name = f.get("name").map(|x| x.value.clone()).unwrap_or_default();
        let chosen = s(&f.data, "chosen").into_owned();
        for x in f.fields.iter_mut() {
            match x.key {
                "name" => x.hint = served_at(&folder, &name),
                "image" => x.placeholder = if chosen.is_empty() { "No file chosen".into() } else { chosen.clone() },
                _ => {}
            }
        }
    };
    f.ready = |f| !s(&f.data, "file").is_empty() && f.get("name").is_some_and(|x| !x.value.trim().is_empty());
    f.act = Some(|app, _, _| {
        let Some(file) = choose_image() else { return };
        let shown = file.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
        if let Some(f) = app.form.borrow_mut().as_mut() {
            f.data["file"] = json!(file.to_string_lossy());
            f.data["chosen"] = json!(shown);
            if let Some(n) = f.fields.iter_mut().find(|x| x.key == "name") {
                n.value = clean_name(&shown);
            }
            (f.adjust)(f);
        }
        app.form_paint(true);
    });
    f.local = Some(|app, _body| {
        let (site, file, path) = {
            let slot = app.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            let folder = f.get("folder").map(|x| x.choice().to_string()).unwrap_or_default();
            let name = f.get("name").map(|x| x.value.trim().to_string()).unwrap_or_default();
            (s(&f.data, "site").into_owned(), s(&f.data, "file").into_owned(), format!("{folder}/{name}"))
        };
        let bytes = match read_image(std::path::Path::new(&file)) {
            Ok(b) => b,
            Err(e) => {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    f.error = e;
                }
                return app.form_paint(true);
            }
        };
        if let Some(f) = app.form.borrow_mut().as_mut() {
            f.busy = true;
            f.error.clear();
        }
        app.form_paint(false);
        upload(app, &site, &path, bytes, added);
    });
    (f.adjust)(&mut f);
    f
}

fn added(app: &crate::App, path: String, r: Result<(), String>) {
    match r {
        Ok(()) => {
            app.close_form();
            CHOSEN.with(|c| *c.borrow_mut() = path);
            set_error("");
            again(app);
        }
        Err(e) => {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                f.busy = false;
                f.error = e;
            }
            app.form_paint(true);
        }
    }
}

/// `add`, and `add-chosen` with a file chosen.
pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let mut f = add_form(&x);
    match id {
        "add" => {}
        "add-chosen" => {
            f.data["file"] = json!("C:/Pictures/Beach Day 2.png");
            f.data["chosen"] = json!("Beach Day 2.png");
            if let Some(n) = f.fields.iter_mut().find(|x| x.key == "name") {
                n.value = clean_name("Beach Day 2.png");
            }
            if let Some(d) = f.fields.iter_mut().find(|x| x.key == "folder") {
                d.choose("public/images");
            }
            (f.adjust)(&mut f);
        }
        _ => return None,
    }
    Some(f)
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static ASSETS: Spec = Spec {
    slug: "site-assets",
    crumb: "Websites › Assets",
    title: "Assets",
    description: "Images in the site’s asset directories. Replacing one changes it everywhere it appears once published.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/websites/sites",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Image", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No images.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Assets",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn words_as_the_web() {
        assert_eq!(size_label(512), "512 bytes");
        assert_eq!(size_label(284311), "278 KiB");
        assert_eq!(size_label(3 << 20), "3.0 MiB");
        assert_eq!(clean_name("Beach Day (2).PNG"), "beach-day-2-.png");
        assert_eq!(served_at("public/images", "a.png"), "Served at /images/a.png");
        assert_eq!(served_at("public", ""), "Served at /");
        let site = json!({"assetDirs": ["static", "public/img"]});
        let assets = json!({"assets": [{"draft": true}, {"draft": false}]});
        assert_eq!(
            description(&site, &assets),
            "Images in static, public/img. Replacing one changes it everywhere it appears once published. 1 image changed in the draft."
        );
        assert_eq!(used(&json!({"references": []})), "Not used in content");
        assert_eq!(used(&json!({"references": [{}, {}]})), "Used 2 times");
    }

    #[test]
    fn folders_and_pictures() {
        let x = json!({"site": {"assetDirs": ["public"]}, "assets": {"assets": [{"path": "public/images/a.png"}, {"path": "public/logo.svg"}]}});
        assert_eq!(folders(&x), vec!["public", "public/images"]);
        assert_eq!(base64("aGVsbG8=").unwrap(), b"hello");
        assert_eq!(base64("aGk").unwrap(), b"hi");
        assert_eq!(key("s1", "public/a.png", true), "s1|public/a.png|draft");
        assert_eq!(image_type("x/LOGO.SVG"), "image/svg+xml");
    }
}
