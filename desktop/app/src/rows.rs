//! Turns API models into table and terminal rows for the UI.

use slint::{Color, ModelRc, SharedString, VecModel};
use wmi_desktop_core::models::Environment;
use wmi_desktop_terminal::Row;

use crate::{TableCell, TableColumn, TableRow, TermRow, TermRun};

fn cell(text: impl Into<SharedString>, sub: impl Into<SharedString>, tone: i32) -> TableCell {
    TableCell { text: text.into(), sub: sub.into(), tone }
}

pub fn server_columns() -> ModelRc<TableColumn> {
    let cols = [("Name", 320.0), ("Kind", 140.0), ("Connection", 160.0), ("Last Seen", 200.0), ("Tags", 240.0)];
    ModelRc::new(VecModel::from(cols.iter().map(|(t, w)| TableColumn { title: (*t).into(), width: *w }).collect::<Vec<_>>()))
}

fn kind_label(kind: &str) -> String {
    match kind {
        "docker" => "Docker".into(),
        "podman" => "Podman".into(),
        "kubernetes" => "Kubernetes".into(),
        "local" => "This Server".into(),
        "" => "—".into(),
        other => {
            let mut c = other.chars();
            c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
        }
    }
}

/// The connection cell: its mode, as a Tag coloured by health.
fn connection(env: &Environment) -> (String, i32) {
    match &env.connection {
        None => ("Direct".into(), 0),
        Some(c) if c.asleep => ("Asleep".into(), 2),
        Some(c) => {
            let mode = match c.mode.as_str() {
                "agent" => "Agent",
                "edge" => "Edge Agent",
                "direct" | "" => "Direct",
                other => other,
            };
            (mode.to_string(), 1)
        }
    }
}

pub fn server_row(env: &Environment) -> TableRow {
    let (conn, tone) = connection(env);
    let last_seen = env.connection.as_ref().map(|c| c.last_seen.as_str()).filter(|s| !s.is_empty()).unwrap_or("—");
    let tags = env.tags.as_deref().unwrap_or_default().join(", ");
    let cells = vec![
        cell(env.name.as_str(), env.endpoint.as_str(), 0),
        cell(kind_label(&env.kind), "", 0),
        cell(conn, "", tone),
        cell(last_seen, "", 0),
        cell(if tags.is_empty() { "—".to_string() } else { tags }, "", 0),
    ];
    TableRow { id: env.id.as_str().into(), cells: ModelRc::new(VecModel::from(cells)) }
}

pub fn server_rows(list: &[Environment]) -> ModelRc<TableRow> {
    ModelRc::new(VecModel::from(list.iter().map(server_row).collect::<Vec<_>>()))
}

fn color((r, g, b): (u8, u8, u8)) -> Color {
    Color::from_rgb_u8(r, g, b)
}

pub fn term_row(row: &Row) -> TermRow {
    let runs: Vec<TermRun> =
        row.runs.iter().map(|r| TermRun { text: r.text.as_str().into(), fg: color(r.fg), bg: color(r.bg), bold: r.bold }).collect();
    TermRow { runs: ModelRc::new(VecModel::from(runs)) }
}

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model;
    use wmi_desktop_core::models::EnvironmentConnection;

    #[test]
    fn shows_a_server() {
        let env = Environment {
            id: "e1".into(),
            name: "web-01".into(),
            endpoint: "tcp://10.0.0.5:2376".into(),
            kind: "docker".into(),
            tags: Some(vec!["prod".into(), "eu".into()]),
            connection: Some(EnvironmentConnection { mode: "agent".into(), last_seen: "2026-11-15T10:00:00Z".into(), ..Default::default() }),
            ..Default::default()
        };
        let row = server_row(&env);
        let texts: Vec<String> = row.cells.iter().map(|c| c.text.to_string()).collect();
        assert_eq!(texts, ["web-01", "Docker", "Agent", "2026-11-15T10:00:00Z", "prod, eu"]);
        assert_eq!(row.cells.row_data(0).unwrap().sub, "tcp://10.0.0.5:2376");
        assert_eq!(row.cells.row_data(2).unwrap().tone, 1);
    }

    #[test]
    fn marks_sleeping_servers() {
        let env = Environment {
            connection: Some(EnvironmentConnection { asleep: true, ..Default::default() }),
            ..Default::default()
        };
        let row = server_row(&env);
        let conn = row.cells.row_data(2).unwrap();
        assert_eq!((conn.text.as_str(), conn.tone), ("Asleep", 2));
        assert_eq!(row.cells.row_data(4).unwrap().text, "—");
    }
}
