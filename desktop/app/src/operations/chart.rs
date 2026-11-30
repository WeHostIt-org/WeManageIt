//! Line and bar charts for the Observe pages (mockups 48–57): series from
//! Core's answers, drawn by the app as paths over a box 1000 wide and as
//! high as the chart's ratio.

use std::sync::atomic::{AtomicUsize, Ordering};

use serde_json::Value;
use slint::{ModelRc, VecModel};

use crate::{AxisTick, ChartData, ChartSeries};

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
    /// The time shown (epoch ms), rather than the points' first and last
    /// (the web's range prop).
    pub window: Option<(f64, f64)>,
    /// The area under each line tinted (the web's fillOpacity 18).
    pub fill: bool,
    /// No legend (the web's showLegend false).
    pub quiet: bool,
    /// A drag across the plot picks a range (the web's onRange).
    pub pickable: bool,
}

const W: f64 = 1000.0;
/// The web's classic palette by series place (palette.ts: blue, green,
/// yellow, orange, red, purple, teal, gray) as the chart's tones.
const PALETTE: [i32; 8] = [0, 3, 2, 5, 4, 1, 6, 7];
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
            out.push(Series { name: name_of(f, field), points, tone: PALETTE[out.len() % PALETTE.len()] });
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
    data_at(p, ratio, PX)
}

/// As data, for a plot about `px` wide (its ticks spaced for that).
pub fn data_at(p: &Plot, ratio: f32, px: f64) -> ChartData {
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
    let (paths, outlines, (lo, top)) = if p.bars {
        bars(&series, h)
    } else {
        let (l, range) = lines(&series, h, p.window);
        (l, vec![], range)
    };
    out.pickable = p.pickable;
    out.top = axis_text(top, top, &p.unit).into();
    // The web's axes (uPlot): values about 30px apart, times about 70px
    // apart, for a plot about PX wide.
    let ys = y_ticks(lo, top, px * ratio as f64);
    let step = if ys.len() > 1 { ys[1].1 - ys[0].1 } else { 1.0 };
    out.yticks = tick_model(ys.into_iter().map(|(at, v)| (at, axis_text(v, step, &p.unit), String::new())).collect());
    if let Some((t0, t1)) = p.window.filter(|(a, b)| *a > 1e11 && b > a).or_else(|| time_domain(&series, p.bars)) {
        let off = wmi_desktop_platform::utc_offset_minutes() as f64 * 60_000.0;
        out.xticks = tick_model(x_ticks(t0, t1, px, off).into_iter().map(|(t, l, s)| ((t - t0) / (t1 - t0), l, s)).collect());
    }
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
                area: if p.fill && !p.bars { area(&c, h) } else { String::new() }.into(),
                name: s.name.as_str().into(),
                commands: if pat.is_empty() || p.bars { c } else { dashed(&c, pat, UNIT) }.into(),
                tone: s.tone,
                swatch: if pat.is_empty() { "M0 2 L20 2".to_string() } else { dashed("M0 2 L20 2", pat, 1.0) }.into(),
                outline: outline.into(),
            }
        })
        .collect();
    // A small chart (the Metrics Browser's By Label) names only what fits;
    // a full-width one is wider than its nominal PX, so names them all.
    out.legend = ModelRc::new(VecModel::from(if p.quiet { vec![] } else { legend_fit(&list, if px < PX { px } else { f64::INFINITY }) }));
    out.series = ModelRc::new(VecModel::from(list));
    out
}

/// The legend's entries whose names fit on its one line, whole, as the
/// web's: a swatch (20px), 6px, the name (about 7px a letter at 13px) and
/// 16px to the next. The first is always kept.
fn legend_fit(list: &[ChartSeries], px: f64) -> Vec<ChartSeries> {
    let mut used = 0.0;
    let mut out = vec![];
    for s in list {
        let w = 26.0 + 7.0 * s.name.chars().count() as f64;
        if !out.is_empty() && used + w > px {
            break;
        }
        used += w + 16.0;
        out.push(s.clone());
    }
    out
}

/// A chart's plot is about this many pixels wide (for the axes' ticks).
const PX: f64 = 600.0;

/// A value on the y axis, with the decimals its step needs (5, 2.5, 0.25),
/// thousands and more shortened (1.5k).
fn tick_text(v: f64, step: f64) -> String {
    if v.abs() >= 1000.0 {
        return short(v);
    }
    let places = (0..6)
        .find(|d| {
            let s = step * 10f64.powi(*d);
            (s - s.round()).abs() < 1e-6
        })
        .unwrap_or(6) as usize;
    format!("{v:.places$}")
}

/// A value on the y axis in the plot's unit: after the number, or for the
/// web's units (@ns, @bytes) scaled to the largest that keeps it at least
/// 1, as Grafana's: 0 ns, 500 ms, 1 s, 2 MiB.
fn axis_text(v: f64, step: f64, unit: &str) -> String {
    const NS: [(f64, &str); 7] = [(1.0, "ns"), (1e3, "µs"), (1e6, "ms"), (1e9, "s"), (60e9, "min"), (3600e9, "hour"), (86_400e9, "day")];
    const BYTES: [(f64, &str); 5] = [(1.0, "B"), (1024.0, "KiB"), (1_048_576.0, "MiB"), (1_073_741_824.0, "GiB"), (1_099_511_627_776.0, "TiB")];
    let scale: &[(f64, &str)] = match unit {
        "@ns" => &NS,
        "@bytes" => &BYTES,
        _ => return format!("{}{unit}", tick_text(v, step)),
    };
    let (f, name) = scale.iter().rev().find(|(f, _)| v.abs() >= *f).copied().unwrap_or(scale[0]);
    let n = v / f;
    let places = (0..3).find(|d| ((n * 10f64.powi(*d)).round() - n * 10f64.powi(*d)).abs() < 1e-6).unwrap_or(2) as usize;
    format!("{n:.places$} {name}")
}

/// A line's runs closed down to the plot's foot, for the tint under it.
fn area(commands: &str, h: f64) -> String {
    let mut out = String::new();
    let mut run: Vec<(f64, f64)> = vec![];
    let close = |run: &mut Vec<(f64, f64)>, out: &mut String| {
        if run.len() > 1 {
            for (i, (x, y)) in run.iter().enumerate() {
                out.push_str(&format!("{}{x:.1} {y:.1} ", if i == 0 { "M" } else { "L" }));
            }
            out.push_str(&format!("L{:.1} {h:.1} L{:.1} {h:.1} Z ", run[run.len() - 1].0, run[0].0));
        }
        run.clear();
    };
    let mut it = commands.split_whitespace();
    while let Some(tok) = it.next() {
        let (cmd, xs) = tok.split_at(1);
        let (Ok(x), Some(Ok(y))) = (xs.parse::<f64>(), it.next().map(str::parse::<f64>)) else { continue };
        if cmd == "M" {
            close(&mut run, &mut out);
        }
        run.push((x, y));
    }
    close(&mut run, &mut out);
    out
}

fn tick_model(ticks: Vec<(f64, String, String)>) -> ModelRc<AxisTick> {
    ModelRc::new(VecModel::from(ticks.into_iter().map(|(at, label, sub)| AxisTick { at: at as f32, label: label.into(), sub: sub.into() }).collect::<Vec<_>>()))
}

/// A step of 1, 2, 2.5 or 5 times a power of ten, at least `span / most`.
fn nice(span: f64, most: f64) -> f64 {
    let raw = span / most.max(1.0);
    let mag = 10f64.powf(raw.log10().floor());
    [1.0, 2.0, 2.5, 5.0, 10.0].iter().map(|m| m * mag).find(|v| *v >= raw * (1.0 - 1e-9)).unwrap_or(10.0 * mag)
}

/// The y axis's range as uPlot's: the values padded by a tenth of their
/// spread, rounded out to a tenth of their magnitude, from 0 for bars (and
/// never below 0 for values that are not).
fn y_range(lo: f64, hi: f64, from_zero: bool) -> (f64, f64) {
    let (lo, hi) = if from_zero { (0.0, hi.max(0.0)) } else { (lo, hi) };
    let delta = hi - lo;
    let nz = if delta > 0.0 {
        delta
    } else if hi != 0.0 {
        hi.abs()
    } else {
        1.0
    };
    let step = 10f64.powf(nz.log10().floor()) / 10.0;
    let pad = if delta > 0.0 { delta * 0.1 } else { nz * 0.1 };
    let mut min = ((lo - pad) / step).floor() * step;
    let max = ((hi + pad) / step).ceil() * step;
    if from_zero || (lo >= 0.0 && min < 0.0) {
        min = 0.0;
    }
    (min, if max > min { max } else { min + 1.0 })
}

/// The y axis's values: where each sits up the plot (0 to 1) and the value.
fn y_ticks(min: f64, max: f64, px_high: f64) -> Vec<(f64, f64)> {
    let span = max - min;
    if span <= 0.0 {
        return vec![];
    }
    let incr = nice(span, (px_high / 30.0).floor());
    let mut v = (min / incr).ceil() * incr;
    let mut out = vec![];
    while v <= max + incr * 1e-9 {
        out.push(((v - min) / span, if v.abs() < incr * 1e-9 { 0.0 } else { v }));
        v += incr;
    }
    out
}

/// The time the plot spans, for series over epoch milliseconds: the points'
/// first and last (bars: half a bar beyond each).
fn time_domain(series: &[&Series], bars: bool) -> Option<(f64, f64)> {
    let longest = series.iter().max_by_key(|s| s.points.len())?;
    let (t0, t1) = if bars {
        let n = longest.points.len();
        let (a, b) = (longest.points.first()?.0, longest.points.last()?.0);
        let step = if n > 1 { (b - a) / (n - 1) as f64 } else { 60_000.0 };
        (a - step / 2.0, b + step / 2.0)
    } else {
        let xs = series.iter().flat_map(|s| s.points.iter().map(|p| p.0));
        xs.fold((f64::MAX, f64::MIN), |(a, b), x| (a.min(x), b.max(x)))
    };
    (t0 > 1e11 && t1 > t0).then_some((t0, t1))
}

/// The time axis's ticks as uPlot's: a step that keeps them about 70px
/// apart, on the clock in the viewer's time zone (`off` ms from UTC),
/// labelled 7pm, 2:10am or 11/28, with the date under the first and under
/// the first of each new day.
fn x_ticks(t0: f64, t1: f64, px_wide: f64, off: f64) -> Vec<(f64, String, String)> {
    const S: f64 = 1000.0;
    const M: f64 = 60.0 * S;
    const H: f64 = 60.0 * M;
    const D: f64 = 24.0 * H;
    let steps = [
        S,
        2.0 * S,
        5.0 * S,
        10.0 * S,
        15.0 * S,
        30.0 * S,
        M,
        2.0 * M,
        5.0 * M,
        10.0 * M,
        15.0 * M,
        30.0 * M,
        H,
        2.0 * H,
        3.0 * H,
        4.0 * H,
        6.0 * H,
        8.0 * H,
        12.0 * H,
        D,
        2.0 * D,
        3.0 * D,
        7.0 * D,
        14.0 * D,
        30.0 * D,
    ];
    let raw = (t1 - t0) / (px_wide / 70.0).floor().max(1.0);
    let incr = steps.iter().copied().find(|s| *s >= raw).unwrap_or(30.0 * D);
    let mut t = ((t0 + off) / incr).ceil() * incr - off;
    let mut out = vec![];
    let mut last_day = None;
    while t <= t1 {
        let Ok(z) = jiff::Timestamp::from_millisecond((t + off) as i64).map(|ts| ts.to_zoned(jiff::tz::TimeZone::UTC)) else { break };
        let (h, mi, se) = (z.hour(), z.minute(), z.second());
        let (h12, aa) = (if h % 12 == 0 { 12 } else { h % 12 }, if h < 12 { "am" } else { "pm" });
        let day = (z.month(), z.day());
        let label = if incr < M {
            format!("{h12}:{mi:02}:{se:02}{aa}")
        } else if incr < H {
            format!("{h12}:{mi:02}{aa}")
        } else if incr < D {
            format!("{h12}{aa}")
        } else {
            format!("{}/{}", day.0, day.1)
        };
        let sub = match last_day {
            None if incr < D => format!("{}/{}/{:02}", day.0, day.1, z.year() % 100),
            None => z.year().to_string(),
            Some(d) if d != day && incr < D => format!("{}/{}", day.0, day.1),
            _ => String::new(),
        };
        last_day = Some(day);
        out.push((t, label, sub));
        t += incr;
    }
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

fn lines(series: &[&Series], h: f64, window: Option<(f64, f64)>) -> (Vec<String>, (f64, f64)) {
    let xs = series.iter().flat_map(|s| s.points.iter().map(|p| p.0));
    let (lo, hi) = window.filter(|(a, b)| b > a).unwrap_or_else(|| xs.fold((f64::MAX, f64::MIN), |(a, b), x| (a.min(x), b.max(x))));
    let span = if hi > lo { hi - lo } else { 1.0 };
    let ys = series.iter().flat_map(|s| s.points.iter().filter_map(|p| p.1));
    let (ylo, yhi) = ys.fold((f64::MAX, f64::MIN), |(a, b), y| (a.min(y), b.max(y)));
    let (bottom, top) = y_range(ylo, yhi, false);
    let paths = series
        .iter()
        .map(|s| {
            let mut c = String::new();
            let mut pen = false;
            for (x, y) in &s.points {
                match y {
                    Some(y) => {
                        let px = (x - lo) / span * W;
                        let py = h - ((y - bottom) / (top - bottom) * h);
                        c.push_str(&format!("{}{px:.1} {py:.1} ", if pen { "L" } else { "M" }));
                        pen = true;
                    }
                    None => pen = false,
                }
            }
            c
        })
        .collect();
    (paths, (bottom, top))
}

/// Stacked bars, one per point index, and each layer's edges as lines.
fn bars(series: &[&Series], ht: f64) -> (Vec<String>, Vec<String>, (f64, f64)) {
    let n = series.iter().map(|s| s.points.len()).max().unwrap_or(0).max(1);
    let mut sums = vec![0.0; n];
    for s in series {
        for (i, p) in s.points.iter().enumerate() {
            sums[i] += p.1.unwrap_or(0.0).max(0.0);
        }
    }
    let top = y_range(0.0, sums.iter().cloned().fold(0.0, f64::max), true).1;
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
    (paths, edges, (0.0, top))
}

/// A plot from a query answer: its series over the chosen range.
pub fn timeseries(resp: &Value, panel: Option<&str>, title: &str, unit: &str) -> Plot {
    let (frames, error) = frames(resp, panel);
    Plot { title: title.into(), series: series_of(frames), unit: unit.into(), note: error, start: range().2.into(), end: "Now".into(), ..Default::default() }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn web_units_scale_as_grafanas() {
        assert_eq!(axis_text(0.0, 5e8, "@ns"), "0 ns");
        assert_eq!(axis_text(1e9, 5e8, "@ns"), "1 s");
        assert_eq!(axis_text(5e8, 5e8, "@ns"), "500 ms");
        assert_eq!(axis_text(1.5 * 1_048_576.0, 1.0, "@bytes"), "1.5 MiB");
        assert_eq!(axis_text(2.5, 0.5, " %"), "2.5 %");
    }

    #[test]
    fn an_area_closes_each_run_at_the_foot() {
        assert_eq!(area("M0.0 5.0 L10.0 2.0 M20.0 1.0", 8.0), "M0.0 5.0 L10.0 2.0 L10.0 8.0 L0.0 8.0 Z ");
    }

    #[test]
    fn reads_columns_into_lines() {
        let resp = json!({"results": {"A": {"frames": [
            {"name": "up", "fields": [{"name": "Time", "type": "time", "values": [0, 1000, 2000]}, {"name": "Value", "type": "number", "labels": {"job": "api"}, "values": [1.0, null, 3.0]}]}
        ]}}});
        let p = timeseries(&resp, None, "Up", "");
        assert_eq!(p.series.len(), 1);
        assert_eq!(p.series[0].name, "job=api");
        let (paths, (lo, top)) = lines(&p.series.iter().collect::<Vec<_>>(), 200.0, None);
        // As uPlot: 1 to 3 padded by a tenth of the spread.
        assert!((lo - 0.8).abs() < 1e-9 && (top - 3.2).abs() < 1e-9);
        // The gap starts a new stroke.
        assert_eq!(paths[0].matches('M').count(), 2);
    }

    #[test]
    fn stacks_bars_and_reports_errors() {
        let a = Series { name: "a".into(), points: vec![(0.0, Some(1.0)), (1.0, Some(2.0))], tone: 0 };
        let b = Series { name: "b".into(), points: vec![(0.0, Some(1.0)), (1.0, None)], tone: 1 };
        let (paths, edges, top) = bars(&[&a, &b], 200.0);
        assert_eq!(edges[1].matches('M').count(), 1);
        assert!((top.1 - 2.2).abs() < 1e-9);
        assert_eq!(paths[1].matches('Z').count(), 1);
        let (_, err) = frames(&json!({"results": {"A": {"error": "bad query"}}}), None);
        assert_eq!(err, "bad query");
        assert_eq!(short(1520.0), "1.5k");
    }

    #[test]
    fn a_small_legend_keeps_whole_names() {
        let s = |n: &str| ChartSeries { name: n.into(), ..Default::default() };
        let list = [s("/api/orders"), s("/api/search"), s("/api/users"), s("/api/checkout")];
        let names: Vec<String> = legend_fit(&list, 280.0).iter().map(|x| x.name.to_string()).collect();
        assert_eq!(names, ["/api/orders", "/api/search"]);
        assert_eq!(legend_fit(&list, f64::INFINITY).len(), 4);
    }

    #[test]
    fn ticks_as_uplot() {
        // Six hours from 18:10 UTC, 700px: an hour apart, the date under
        // the first and under midnight.
        let t0 = 1_764_267_000_000.0; // 2025-11-27 18:10 UTC
        let ticks = x_ticks(t0, t0 + 6.0 * 3_600_000.0, 700.0, 0.0);
        let labels: Vec<&str> = ticks.iter().map(|t| t.1.as_str()).collect();
        assert_eq!(labels, ["7pm", "8pm", "9pm", "10pm", "11pm", "12am"]);
        assert_eq!(ticks[0].2, "11/27/25");
        assert_eq!(ticks[5].2, "11/28");
        assert_eq!(ticks[1].2, "");
        // An hour: ten minutes apart, from the start (on a tick).
        let ticks = x_ticks(t0, t0 + 3_600_000.0, 700.0, 0.0);
        assert_eq!(ticks[0].1, "6:10pm");
        assert_eq!(ticks[1].1, "6:20pm");
        // Values: 0 to 550 over 126px: 0, 200, 400.
        let ys: Vec<f64> = y_ticks(0.0, 550.0, 126.0).into_iter().map(|t| t.1).collect();
        assert_eq!(ys, [0.0, 200.0, 400.0]);
        assert_eq!(y_range(47.0, 63.0, false), (45.0, 65.0));
        assert_eq!(tick_text(5.0, 5.0), "5");
        assert_eq!(tick_text(2.5, 2.5), "2.5");
        assert_eq!(tick_text(0.75, 0.25), "0.75");
        assert_eq!(tick_text(2000.0, 1000.0), "2.0k");
    }

    #[test]
    fn cuts_dashes() {
        // 6 on, 4 off along 20 units: drawn 0-6 and 10-16.
        assert_eq!(dashed("M0 0 L20 0", &[6.0, 4.0], 1.0), "M0.0 0.0 L6.0 0.0 M10.0 0.0 L16.0 0.0 ");
    }
}
