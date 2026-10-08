//! Live check against a disposable WeManageIt workspace: set WMI_URL and an
//! administrator's WMI_API_KEY, then `cargo run --example live`.
use std::time::Duration;

use serde_json::json;
use wemanageit::{Client, Error, Job};

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let url = std::env::var("WMI_URL")?;
    let key = std::env::var("WMI_API_KEY")?;
    let wmi = Client::new(&url, &key)?;

    let env = wmi
        .create_environment(&json!({"name": "rust-client", "endpoint": "unix:///var/run/docker.sock", "tags": ["rust"]}))
        .await?;
    let env_id = env["id"].as_str().ok_or("no id")?.to_string();
    let listed = wmi.list_environments(&[]).await?;
    assert!(listed.as_array().unwrap().iter().any(|e| e["id"] == env_id.as_str()));

    let stack = wmi
        .create_or_import_stack(&json!({"environmentId": env_id, "name": "rust-web", "definition": "services:\n  web:\n    image: nginx:alpine\n"}))
        .await?;
    let stack_id = stack["id"].as_str().ok_or("no stack id")?.to_string();
    let page = wmi.list_resources(&[("kind", "stack"), ("q", "rust-web")]).await?;
    assert_eq!(page["total"], 1);

    // A queued operation, followed to its end (validate needs docker on Core,
    // so it may fail here; it must finish either way).
    let job: Job = serde_json::from_value(wmi.queue_compose_action::<serde_json::Value>(&stack_id, "validate", None).await?)?;
    let done = wmi.wait_for_job(&job.id, Duration::from_secs(120)).await?;
    assert!(done.state == "succeeded" || done.state == "failed");

    match wmi.forget_environment("00000000-0000-0000-0000-000000000000").await {
        Err(Error::Api { status: 404, .. }) => {}
        other => panic!("expected 404, got {other:?}"),
    }
    wmi.call("DELETE", &format!("/api/stacks/{stack_id}"), &[], None).await?;
    wmi.forget_environment(&env_id).await?;
    println!("Rust client live checks passed: environments, stacks, resources, executions and errors.");
    Ok(())
}
