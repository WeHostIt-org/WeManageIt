//! The web's LineChart, laid out for ui/components/linechart.slint: time
//! series over a box `w` wide and 220 high, with round time ticks, a nice
//! value axis, the second series dashed, markers on few samples, a legend
//! with each series' latest value and the numbers for Show Data.

use slint::{ModelRc, SharedString, VecModel};

use crate::{LineFig, LinePath, LineRow, LineTick};

const H: f64 = 220.0;
const LEFT: f64 = 40.0;
const RIGHT: f64 = 12.0;
const TOP: f64 = 12.0;
const BOTTOM: f64 = 28.0;
const MIN: i64 = 60;
const HOUR: i64 = 3600;
const DAY: i64 = 86_400;
const STEPS: [i64; 17] =
    [MIN, 2 * MIN, 5 * MIN, 10 * MIN, 15 * MIN, 30 * MIN, HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR, DAY, 2 * DAY, 7 * DAY, 14 * DAY, 30 * DAY, 91 * DAY];
const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/// A sample: its time (Unix seconds) and value, None for a gap.
#[derive(Clone, Debug)]
pub struct Point {
    pub at: i64,
    pub value: Option<f64>,
}

#[derive(Clone, Debug)]
pub struct Series {
    pub label: String,
    pub points: Vec<Point>,
}

fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

/// A time's local date and minutes into the day.
fn local(t: i64, offset: i64) -> (i64, i64, i64, i64) {
    let at = t + offset;
    let day = at.div_euclid(DAY);
    let date = crate::rows::date(day);
    let mut parts = date.split('-').map(|p| p.parse::<i64>().unwrap_or(0));
    let (y, m, d) = (parts.next().unwrap_or(0), parts.next().unwrap_or(1), parts.next().unwrap_or(1));
    (y, m, d, at.rem_euclid(DAY))
}

/// The browser's en-US labels: "06:00 PM" under a day, "Nov 24" to a
/// month, "Nov" (with the year in January) beyond.
fn label(t: i64, step: i64, offset: i64) -> String {
    let (y, m, d, s) = local(t, offset);
    if step < DAY {
        let h = s / 3600;
        format!("{:02}:{:02} {}", if h % 12 == 0 { 12 } else { h % 12 }, s / 60 % 60, if h < 12 { "AM" } else { "PM" })
    } else if step < 30 * DAY {
        format!("{} {d}", MONTHS[(m - 1).clamp(0, 11) as usize])
    } else if m == 1 {
        format!("{} {y}", MONTHS[0])
    } else {
        MONTHS[(m - 1).clamp(0, 11) as usize].to_string()
    }
}

fn label_width(text: &str) -> f64 {
    text.chars().count() as f64 * 6.6 + 14.0
}

/// Round tick times between t0 and t1: offsets from local midnight under a
/// day, whole local days (weeks from Mondays) beyond.
fn ticks_for(t0: i64, t1: i64, step: i64, offset: i64) -> Vec<i64> {
    let (_, _, _, s) = local(t0, offset);
    let midnight = t0 - s;
    let mut out = vec![];
    if step < DAY {
        let mut t = midnight + ((t0 - midnight) + step - 1).div_euclid(step) * step;
        while t <= t1 && out.len() < 400 {
            out.push(t);
            t += step;
        }
    } else {
        let mut t = if midnight < t0 { midnight + DAY } else { midnight };
        let days = (step / DAY).min(28);
        // Weeks start on Mondays (1970-01-01 was a Thursday).
        let index = |v: i64| if days == 7 { ((v + offset).div_euclid(DAY) + 3).rem_euclid(7) } else { ((v + offset).div_euclid(DAY)).rem_euclid(days) };
        while index(t) != 0 && t <= t1 {
            t += DAY;
        }
        while t <= t1 && out.len() < 400 {
            out.push(t);
            t += days * DAY;
        }
    }
    out
}

fn time_ticks(t0: i64, t1: i64, width: f64, offset: i64) -> (Vec<i64>, i64) {
    let span = (t1 - t0).max(MIN);
    for step in STEPS {
        if span / step > 400 {
            continue;
        }
        let ticks = ticks_for(t0, t1, step, offset);
        let widest = ticks.iter().map(|t| label_width(&label(*t, step, offset))).fold(0.0, f64::max);
        if ticks.len() as f64 * widest <= width || step == STEPS[STEPS.len() - 1] {
            return (ticks, step);
        }
    }
    let step = STEPS[STEPS.len() - 1];
    (ticks_for(t0, t1, step, offset), step)
}

/// Four or five round steps from low to high; whole steps for counts.
pub fn nice_ticks(low: f64, mut high: f64, integers: bool) -> Vec<f64> {
    if high == low {
        high = low + 1.0;
    }
    let raw = (high - low) / 4.0;
    let mag = 10f64.powf(raw.log10().floor());
    let nice = [1.0, 2.0, 2.5, 5.0, 10.0].iter().find(|m| *m * mag >= raw).copied().unwrap_or(10.0) * mag;
    let step = if integers { nice.ceil().max(1.0) } else { nice };
    let (from, to) = ((low / step).floor() * step, (high / step).ceil() * step);
    let mut out = vec![];
    let mut v = from;
    while v <= to + step / 2.0 {
        out.push((v / step).round() * step);
        v += step;
    }
    out
}

/// Short axis numbers: 1.2K, 3.4M.
fn axis_number(v: f64) -> String {
    let a = v.abs();
    let (n, s) = if a >= 1e9 {
        (v / 1e9, "B")
    } else if a >= 1e6 {
        (v / 1e6, "M")
    } else if a >= 1e3 {
        (v / 1e3, "K")
    } else {
        return format!("{}", v.round() as i64);
    };
    let r = (n * 10.0).round() / 10.0;
    if r.fract() == 0.0 {
        format!("{}{s}", r as i64)
    } else {
        format!("{r:.1}{s}")
    }
}

/// A polyline as dashes of 6 on and 4 off, as the web's second series.
fn dashed(points: &[(f64, f64)]) -> String {
    let mut out = String::new();
    let (on, off) = (6.0, 4.0);
    let mut phase = 0.0f64; // distance into the current on+off cycle
    for w in points.windows(2) {
        let ((x0, y0), (x1, y1)) = (w[0], w[1]);
        let len = ((x1 - x0).powi(2) + (y1 - y0).powi(2)).sqrt();
        let mut d = 0.0;
        while d < len {
            let left = if phase < on { on - phase } else { on + off - phase };
            let step = left.min(len - d);
            if phase < on {
                let (a, b) = (d / len, (d + step) / len);
                out.push_str(&format!(" M{:.1} {:.1} L{:.1} {:.1}", x0 + (x1 - x0) * a, y0 + (y1 - y0) * a, x0 + (x1 - x0) * b, y0 + (y1 - y0) * b));
            }
            d += step;
            phase = (phase + step) % (on + off);
        }
    }
    out
}

fn circles(points: &[(f64, f64)]) -> String {
    points.iter().map(|(x, y)| format!(" M{:.1} {:.1} m-3.5 0 a3.5 3.5 0 1 0 7 0 a3.5 3.5 0 1 0 -7 0 Z", x, y)).collect()
}

fn fixed1(v: f64) -> String {
    format!("{v:.1}")
}

/// Lays out the chart `w` wide. max is the axis' top at least; 0 fits the
/// axis to the values. from and to are the window shown. The web's
/// LineChart props, one for one.
#[allow(clippy::too_many_arguments)]
pub fn build(title: &str, series: &[Series], unit: &str, max: f64, from: Option<i64>, to: Option<i64>, w: f64, offset: i64) -> LineFig {
    let times: Vec<i64> = series.iter().flat_map(|s| s.points.iter().map(|p| p.at)).collect();
    let t1 = to.or_else(|| times.iter().max().copied());
    let t0 = from.or_else(|| times.iter().min().copied());
    let (Some(t0), Some(t1)) = (t0, t1) else { return empty(title) };
    let shown: Vec<Series> =
        series.iter().map(|s| Series { label: s.label.clone(), points: s.points.iter().filter(|p| p.at >= t0 && p.at <= t1).cloned().collect() }).collect();
    let values: Vec<f64> = shown.iter().flat_map(|s| s.points.iter().filter_map(|p| p.value.filter(|v| v.is_finite()))).collect();
    if values.is_empty() {
        return empty(title);
    }
    let plot = w - LEFT - RIGHT;
    let (a, b) = if t1 > t0 { (t0, t1) } else { (t0 - MIN, t1 + MIN) };
    let (raw, step) = time_ticks(a, b, plot, offset);
    let span = (b - a) as f64;
    let peak = values.iter().copied().fold(max, f64::max);
    let whole = values.iter().all(|v| v.fract() == 0.0);
    let fitted = (max == 0.0).then(|| nice_ticks(0.0, peak, whole));
    let top = fitted.as_ref().and_then(|f| f.last().copied()).unwrap_or(if peak == 0.0 { 1.0 } else { peak });
    let x = |t: i64| LEFT + (t - a) as f64 / span * plot;
    let y = |v: f64| TOP + (1.0 - v / top) * (H - TOP - BOTTOM);
    // Labels that repeat or would touch are left out, as are labels that
    // only fit by sliding off their tick at an edge while two or more stay.
    let place = |clamp: bool| {
        let mut out: Vec<(i64, String, f64)> = vec![];
        for t in &raw {
            let text = label(*t, step, offset);
            let lw = label_width(&text);
            let at = x(*t).max(LEFT + lw / 2.0).min(w - RIGHT - lw / 2.0);
            if !clamp && (at - x(*t)).abs() > 1.0 {
                continue;
            }
            if let Some(prev) = out.last() {
                if prev.1 == text || at - prev.2 < lw {
                    continue;
                }
            }
            out.push((*t, text, at));
        }
        out
    };
    let centred = place(false);
    let xticks = if centred.len() >= 2 { centred } else { place(true) };
    let yticks = fitted.unwrap_or_else(|| [0.0, 0.25, 0.5, 0.75, 1.0].iter().map(|f| f * top).collect());
    let paths = shown
        .iter()
        .enumerate()
        .map(|(i, s)| {
            // Gaps stay gaps; runs of samples are lines.
            let mut runs: Vec<Vec<(f64, f64)>> = vec![vec![]];
            for p in &s.points {
                match p.value.filter(|v| v.is_finite()) {
                    Some(v) => runs.last_mut().unwrap().push((x(p.at), y(v))),
                    None => {
                        if !runs.last().unwrap().is_empty() {
                            runs.push(vec![]);
                        }
                    }
                }
            }
            runs.retain(|r| !r.is_empty());
            let few = runs.iter().map(Vec::len).sum::<usize>() <= 30;
            let commands: String = runs
                .iter()
                .filter(|r| r.len() > 1)
                .map(|r| {
                    if i == 1 {
                        dashed(r)
                    } else {
                        r.iter().enumerate().map(|(k, (px, py))| format!("{}{px:.1} {py:.1}", if k == 0 { " M" } else { " L" })).collect::<String>()
                    }
                })
                .collect();
            let dots: Vec<(f64, f64)> = runs.iter().filter(|r| few || r.len() == 1).flatten().copied().collect();
            LinePath { commands: commands.trim().into(), dots: circles(&dots).trim().into(), slot: i.min(1) as i32 }
        })
        .collect();
    let legend = shown
        .iter()
        .enumerate()
        .map(|(i, s)| {
            let now = s.points.iter().rev().find_map(|p| p.value.filter(|v| v.is_finite()));
            LineTick {
                at: i.min(1) as f32,
                text: SharedString::from(match now {
                    Some(v) => format!("{} · now {}{unit}", s.label, fixed1(v)),
                    None => s.label.clone(),
                }),
            }
        })
        .collect();
    let point_step = if span > 36.0 * HOUR as f64 { DAY } else { MIN };
    let mut heads = vec![SharedString::from("Time")];
    heads.extend(series.iter().map(|s| SharedString::from(if unit.trim().is_empty() { s.label.clone() } else { format!("{} ({})", s.label, unit.trim()) })));
    let rows = shown
        .first()
        .map(|first| {
            first
                .points
                .iter()
                .enumerate()
                .map(|(i, p)| {
                    let mut cells = vec![SharedString::from(label(p.at, point_step, offset))];
                    cells.extend(
                        shown.iter().map(|s| SharedString::from(s.points.get(i).and_then(|q| q.value).map(fixed1).unwrap_or_else(|| "No sample".into()))),
                    );
                    LineRow { cells: model(cells) }
                })
                .collect()
        })
        .unwrap_or_default();
    LineFig {
        title: title.into(),
        w: w as f32,
        empty: false,
        grid: model(yticks.iter().map(|v| LineTick { at: y(*v) as f32, text: axis_number(v.round()).into() }).collect()),
        xticks: model(xticks.iter().map(|(_, text, at)| LineTick { at: *at as f32, text: text.as_str().into() }).collect()),
        paths: model(paths),
        legend: model(legend),
        heads: model(heads),
        rows: model(rows),
    }
}

fn empty(title: &str) -> LineFig {
    LineFig { title: title.into(), empty: true, w: 1.0, ..Default::default() }
}

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model;

    #[test]
    fn axes_read_as_the_web() {
        assert_eq!(nice_ticks(0.0, 3.0, true), vec![0.0, 1.0, 2.0, 3.0]);
        assert_eq!(nice_ticks(0.0, 12.0, true), vec![0.0, 5.0, 10.0, 15.0]);
        assert_eq!(axis_number(1200.0), "1.2K");
        assert_eq!(label(0, HOUR, 0), "12:00 AM");
        assert_eq!(label(18 * HOUR, HOUR, 0), "06:00 PM");
        let s = Series { label: "Core".into(), points: (0..24).map(|h| Point { at: h * HOUR, value: Some(1.0 + (h % 3) as f64) }).collect() };
        let f = build("Start delay (p95)", &[s], " s", 10.0, Some(0), Some(23 * HOUR), 320.0, 0);
        assert!(!f.empty);
        assert_eq!(f.grid.row_count(), 5);
        assert_eq!(f.grid.row_data(4).unwrap().text.as_str(), "10");
        assert!(f.xticks.row_count() >= 2);
        assert_eq!(f.legend.row_data(0).unwrap().text.as_str(), "Core · now 3.0 s");
        assert!(dashed(&[(0.0, 0.0), (20.0, 0.0)]).matches('M').count() == 2);
    }
}
