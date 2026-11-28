//! Line and bar charts for the Observe pages (mockups 48–57): series from
//! Core's answers, drawn by the app as paths over a box 1000 wide and as
//! high as the chart's ratio.

use std::sync::atomic::{AtomicUsize, Ordering};

use serde_json::Value;
use slint::{ModelRc, VecModel};

use crate::{ChartData, ChartSeries};

/// One line, or one layer of stacked bars.
pub struct Series {
    pub name: String,
    /// x (epoch ms or an index) and y; None is a gap.
    pub points: Vec<(f64, Option<f64>)>,
    pub tone: i32,
}

/// A chart to draw.
#[derive(Default)]
pub struct Plot {
    pub title: String,
    pub series: Vec<Series>,
    pub bars: bool,
    /// After the top value, such as " %".
    pub unit: String,
    /// Shown instead of the chart, such as an error or "No data".
    pub note: String,
    pub start: String,
    pub end: String,
}

const W: f64 = 1000.0;
/// At most this many series are drawn; the rest are left out of the legend too.
const MOST: usize = 6;

/// The time ranges the header button moves through.
const RANGES: [(&str, &str, &str, i64); 4] = [
    ("1 Hour", "now-1h", "1 h ago", 3600),
    ("6 Hours", "now-6h", "6 h ago", 21_600),
    ("24 Hours", "now-24h", "24 h ago", 86_400),
    ("7 Days", "now-7d", "7 d ago", 604_800),
];
static RANGE: AtomicUsize = AtomicUsize::new(1);

/// The chosen range: its name, Core's `from`, the chart's start label and
/// its length in seconds.
pub fn range() -> (&'static str, &'static str, &'static str, i64) {
    RANGES[RANGE.load(Ordering::Relaxed) % RANGES.len()]
}

pub fn next_range() {
    RANGE.store((RANGE.load(Ordering::Relaxed) + 1) % RANGES.len(), Ordering::Relaxed);
}

/// The frames for refId A of a query answer, or of one panel's, with the
/// error Core sent for it.
pub fn frames<'a>(resp: &'a Value, panel: Option<&str>) -> (&'a [Value], String) {
    let results = match panel {
        Some(id) => &resp["panels"][id]["results"],
        None => &resp["results"],
    };
    let r = results.get("A").or_else(|| results.as_object().and_then(|o| o.values().next())).unwrap_or(&Value::Null);
    let frames = r["frames"].as_array().map(Vec::as_slice).unwrap_or(&[]);
    (frames, r["error"].as_str().unwrap_or_default().to_string())
}

fn numbers(field: &Value) -> Vec<Option<f64>> {
    field["values"].as_array().map(|a| a.iter().map(Value::as_f64).collect()).unwrap_or_default()
}

/// A series' name: its legend, else its labels, else the frame's name.
fn name_of(frame: &Value, field: &Value) -> String {
    if let Some(n) = field["config"]["displayNameFromDS"].as_str().filter(|n| !n.is_empty()) {
        return n.to_string();
    }
    if let Some(labels) = field["labels"].as_object().filter(|l| !l.is_empty()) {
        return labels.iter().map(|(k, v)| format!("{k}={}", v.as_str().unwrap_or_default())).collect::<Vec<_>>().join(", ");
    }
    let n = frame["name"].as_str().unwrap_or_default();
    if n.is_empty() {
        field["name"].as_str().unwrap_or("Value").to_string()
    } else {
        n.to_string()
    }
}

/// Time series in frames: one per number field, against the frame's time
/// field (Core sends columns, not pairs).
pub fn series_of(frames: &[Value]) -> Vec<Series> {
    let mut out = vec![];
    for f in frames {
        let fields = f["fields"].as_array().map(Vec::as_slice).unwrap_or(&[]);
        let Some(time) = fields.iter().find(|x| x["type"] == "time") else { continue };
        let xs = numbers(time);
        for field in fields.iter().filter(|x| x["type"] == "number") {
            let ys = numbers(field);
            let points = xs.iter().zip(ys).filter_map(|(x, y)| x.map(|x| (x, y))).collect();
            out.push(Series { name: name_of(f, field), points, tone: (out.len() % MOST) as i32 });
        }
    }
    out
}

/// A top value people read: 1.2k, 340, 2.5, 0.04.
pub fn short(v: f64) -> String {
    let a = v.abs();
    if a >= 1e9 {
        format!("{:.1}G", v / 1e9)
    } else if a >= 1e6 {
        format!("{:.1}M", v / 1e6)
    } else if a >= 1e3 {
        format!("{:.1}k", v / 1e3)
    } else if a >= 10.0 {
        format!("{v:.0}")
    } else if a >= 0.1 {
        format!("{v:.1}")
    } else if a == 0.0 {
        "0".into()
    } else {
        format!("{v:.2}")
    }
}

/// A plot as paths for the chart component, drawn in a box as high as
/// `ratio` times its width (Slint keeps a path's proportions).
pub fn data(p: &Plot, ratio: f32) -> ChartData {
    let h = W * ratio as f64;
    let series: Vec<&Series> = p.series.iter().filter(|s| s.points.iter().any(|x| x.1.is_some())).take(MOST).collect();
    let mut out = ChartData {
        title: p.title.as_str().into(),
        note: p.note.as_str().into(),
        start: p.start.as_str().into(),
        end: p.end.as_str().into(),
        bars: p.bars,
        ratio,
        ..Default::default()
    };
    if series.is_empty() {
        if p.note.is_empty() {
            out.note = "No data in this range.".into();
        }
        return out;
    }
    let (paths, outlines, top) = if p.bars {
        bars(&series, h)
    } else {
        let (l, top) = lines(&series, h);
        (l, vec![], top)
    };
    out.top = format!("{}{}", short(top), p.unit).into();
    // Each series after the first in the web's dash pattern for its place,
    // so colour is never the only difference; its legend swatch to match.
    let list: Vec<ChartSeries> = series
        .iter()
        .zip(paths)
        .enumerate()
        .map(|(i, (s, c))| {
            let pat = dash(i);
            // A dashed layer of bars is the panel's colour inside a dashed
            // edge, as the web's.
            let outline = match outlines.get(i) {
                Some(o) if !pat.is_empty() => dashed(o, pat, UNIT),
                _ => String::new(),
            };
            ChartSeries {
                name: s.name.as_str().into(),
                commands: if pat.is_empty() || p.bars { c } else { dashed(&c, pat, UNIT) }.into(),
                tone: s.tone,
                swatch: if pat.is_empty() { "M0 2 L20 2".to_string() } else { dashed("M0 2 L20 2", pat, 1.0) }.into(),
                outline: outline.into(),
            }
        })
        .collect();
    out.series = ModelRc::new(VecModel::from(list));
    out
}

/// Path units per screen pixel in a chart about 750px wide.
const UNIT: f64 = W / 750.0;

/// The web's dash patterns by series place, in pixels (palette.ts).
fn dash(i: usize) -> &'static [f64] {
    const D: [&[f64]; 8] = [&[], &[6.0, 4.0], &[2.0, 3.0], &[10.0, 3.0, 2.0, 3.0], &[1.0, 4.0], &[8.0, 2.0], &[4.0, 2.0, 1.0, 2.0], &[12.0, 4.0]];
    D[i % 8]
}

/// A path of M and L commands cut into dashes: the pattern's even entries
/// drawn, its odd ones skipped, each `scale` units a pixel.
fn dashed(commands: &str, pat: &[f64], scale: f64) -> String {
    let mut out = String::new();
    let (mut at, mut left, mut down) = (0usize, pat[0] * scale, false);
    let mut prev: Option<(f64, f64)> = None;
    let mut it = commands.split_whitespace();
    while let Some(tok) = it.next() {
        let (cmd, xs) = tok.split_at(1);
        let (Ok(x), Some(Ok(y))) = (xs.parse::<f64>(), it.next().map(str::parse::<f64>)) else { continue };
        if cmd == "M" || prev.is_none() {
            prev = Some((x, y));
            down = false;
            continue;
        }
        let (mut px, mut py) = prev.unwrap_or((x, y));
        let mut len = ((x - px).powi(2) + (y - py).powi(2)).sqrt();
        while len > 1e-9 {
            let step = left.min(len);
            let (nx, ny) = (px + (x - px) * step / len, py + (y - py) * step / len);
            if at % 2 == 0 {
                if !down {
                    out.push_str(&format!("M{px:.1} {py:.1} "));
                    down = true;
                }
                out.push_str(&format!("L{nx:.1} {ny:.1} "));
            } else {
                down = false;
            }
            len -= step;
            left -= step;
            (px, py) = (nx, ny);
            if left <= 1e-9 {
                at = (at + 1) % pat.len();
                left = pat[at] * scale;
                down = false;
            }
        }
        prev = Some((x, y));
    }
    out
}

/// The top of the y axis: a little over the highest value.
fn ceiling(max: f64) -> f64 {
    if max <= 0.0 {
        1.0
    } else {
        max * 1.1
    }
}

fn lines(series: &[&Series], h: f64) -> (Vec<String>, f64) {
    let xs = series.iter().flat_map(|s| s.points.iter().map(|p| p.0));
    let (lo, hi) = xs.fold((f64::MAX, f64::MIN), |(a, b), x| (a.min(x), b.max(x)));
    let span = if hi > lo { hi - lo } else { 1.0 };
    let top = ceiling(series.iter().flat_map(|s| s.points.iter().filter_map(|p| p.1)).fold(0.0, f64::max));
    let paths = series
        .iter()
        .map(|s| {
            let mut c = String::new();
            let mut pen = false;
            for (x, y) in &s.points {
                match y {
                    Some(y) => {
                        let px = (x - lo) / span * W;
                        let py = h - (y.max(0.0) / top * h);
                        c.push_str(&format!("{}{px:.1} {py:.1} ", if pen { "L" } else { "M" }));
                        pen = true;
                    }
                    None => pen = false,
                }
            }
            c
        })
        .collect();
    (paths, top)
}

/// Stacked bars, one per point index, and each layer's edges as lines.
fn bars(series: &[&Series], ht: f64) -> (Vec<String>, Vec<String>, f64) {
    let n = series.iter().map(|s| s.points.len()).max().unwrap_or(0).max(1);
    let mut sums = vec![0.0; n];
    for s in series {
        for (i, p) in s.points.iter().enumerate() {
            sums[i] += p.1.unwrap_or(0.0).max(0.0);
        }
    }
    let top = ceiling(sums.iter().cloned().fold(0.0, f64::max));
    let bw = W / n as f64;
    let mut base = vec![0.0; n];
    let mut edges = vec![];
    let paths = series
        .iter()
        .map(|s| {
            let (mut c, mut e) = (String::new(), String::new());
            for (i, p) in s.points.iter().enumerate() {
                let v = p.1.unwrap_or(0.0).max(0.0);
                if v <= 0.0 {
                    continue;
                }
                let h = v / top * ht;
                let y = ht - base[i] - h;
                base[i] += h;
                let x = i as f64 * bw + bw * 0.15;
                c.push_str(&format!("M{x:.1} {y:.1} h{:.1} v{h:.1} h{:.1} Z ", bw * 0.7, -bw * 0.7));
                let (x2, y2) = (x + bw * 0.7, y + h);
                e.push_str(&format!("M{x:.1} {y:.1} L{x2:.1} {y:.1} L{x2:.1} {y2:.1} L{x:.1} {y2:.1} L{x:.1} {y:.1} "));
            }
            edges.push(e);
            c
        })
        .collect();
    (paths, edges, top)
}

/// A plot from a query answer: its series over the chosen range.
pub fn timeseries(resp: &Value, panel: Option<&str>, title: &str, unit: &str) -> Plot {
    let (frames, error) = frames(resp, panel);
    Plot { title: title.into(), series: series_of(frames), unit: unit.into(), note: error, start: range().2.into(), end: "Now".into(), bars: false }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn reads_columns_into_lines() {
        let resp = json!({"results": {"A": {"frames": [
            {"name": "up", "fields": [{"name": "Time", "type": "time", "values": [0, 1000, 2000]}, {"name": "Value", "type": "number", "labels": {"job": "api"}, "values": [1.0, null, 3.0]}]}
        ]}}});
        let p = timeseries(&resp, None, "Up", "");
        assert_eq!(p.series.len(), 1);
        assert_eq!(p.series[0].name, "job=api");
        let (paths, top) = lines(&p.series.iter().collect::<Vec<_>>(), 200.0);
        assert!((top - 3.3).abs() < 1e-9);
        // The gap starts a new stroke.
        assert_eq!(paths[0].matches('M').count(), 2);
    }

    #[test]
    fn stacks_bars_and_reports_errors() {
        let a = Series { name: "a".into(), points: vec![(0.0, Some(1.0)), (1.0, Some(2.0))], tone: 0 };
        let b = Series { name: "b".into(), points: vec![(0.0, Some(1.0)), (1.0, None)], tone: 1 };
        let (paths, edges, top) = bars(&[&a, &b], 200.0);
        assert_eq!(edges[1].matches('M').count(), 1);
        assert!((top - 2.2).abs() < 1e-9);
        assert_eq!(paths[1].matches('Z').count(), 1);
        let (_, err) = frames(&json!({"results": {"A": {"error": "bad query"}}}), None);
        assert_eq!(err, "bad query");
        assert_eq!(short(1520.0), "1.5k");
    }

    #[test]
    fn cuts_dashes() {
        // 6 on, 4 off along 20 units: drawn 0-6 and 10-16.
        assert_eq!(dashed("M0 0 L20 0", &[6.0, 4.0], 1.0), "M0.0 0.0 L6.0 0.0 M10.0 0.0 L16.0 0.0 ");
    }
}
