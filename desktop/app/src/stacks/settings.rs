//! The web's Stack settings (StackConfiguration.tsx) as a settings form of
//! the shared form layer: a General and an Advanced card of rows, each
//! titled on the left, under an index of jump links. Image Updates, Git
//! Polling and the webhook secret are saved on their own, as the web's.

use serde_json::{json, Map, Value};

use super::{choice, has_update, policy, set_choice, View};
use crate::forms::{Field, Form, Kind};
use crate::App;

const NEW_DEFINITION: &str = "services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"127.0.0.1:8081:80\"\n    restart: unless-stopped\n";

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn strs(v: &Value) -> Vec<String> {
    v.as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect()
}

fn group(mut f: Field, g: &'static str) -> Field {
    f.group = g;
    f
}

fn note(key: &'static str, label: &str, hint: &str) -> Field {
    let mut f = Field::new(key, label, Kind::Note);
    f.hint = hint.into();
    f
}

fn button(mut f: Field, b: &str) -> Field {
    f.button = b.into();
    f
}

fn card(mut f: Field, c: &str) -> Field {
    f.card = c.into();
    f
}

fn rows(mut f: Field, n: u32) -> Field {
    f.rows = n;
    f
}

fn mono(mut f: Field) -> Field {
    f.mono = true;
    f
}

fn check(key: &'static str, label: &str, on: bool) -> Field {
    let mut f = Field::new(key, label, Kind::Check);
    f.on = on;
    f
}

fn override_pair(i: usize, name: &str, content: &str) -> [Field; 2] {
    let mut n = Field::text("", &format!("Override {i} filename")).value(name);
    n.group = "editor";
    n.button = "↑".into();
    n.button2 = "↓".into();
    n.button3 = "Remove".into();
    let mut y = mono(rows(Field::new("", "", Kind::Multi), 14)).value(content);
    y.group = "editor";
    [n, y]
}

fn link_pair(i: usize, label: &str, url: &str) -> [Field; 2] {
    let l = Field::text("", &format!("Link {i} label")).value(label).half();
    let mut a = Field::text("", &format!("Link {i} address")).value(url).placeholder("https://app.example.org").half();
    a.button = "Remove".into();
    [l, a]
}

fn env_pair(i: usize, path: &str, track: bool) -> [Field; 2] {
    let mut p = Field::text("", &format!("Env file {i}")).value(path).placeholder("config/app.env").half();
    p.group = "git";
    p.button = "Remove".into();
    let t = group(check("", &format!("Track env file {i}"), track).half(), "git");
    [p, t]
}

/// The settings form for a saved Stack, a new one (None), or a project
/// being imported (`import` its name).
pub fn settings_form(v: &View, stack: Option<&Value>, import: &str, origin: &str) -> Form {
    let saved = stack.is_some();
    let empty = json!({"source": "editor", "files": [], "hostFiles": [], "envFile": "", "bindings": {}, "arguments": {}, "ignoredServices": []});
    let rec = stack.cloned().unwrap_or_else(|| {
        json!({"environmentId": v.envs.first().map(|e| s(e, "id")).unwrap_or_default(), "name": import, "definition": if import.is_empty() { NEW_DEFINITION } else { "" }, "configuration": empty})
    });
    let c = &rec["configuration"];
    let git = &c["git"];
    let id = s(&rec, "id");
    let envs: Vec<(String, String)> = v.envs.iter().map(|e| (s(e, "id"), s(e, "name"))).collect();
    let mut repos: Vec<(String, String)> = vec![(String::new(), "Choose a repository".into())];
    repos.extend(v.repos.iter().map(|r| (s(r, "id"), s(r, "name"))));
    let repo_branch = v.repos.iter().find(|r| r["id"] == git["repositoryId"]).map(|r| s(r, "branch")).unwrap_or_default();
    let mut fields: Vec<Field> = vec![];
    // General: Server, Source.
    let mut server = card(Field::new("environmentId", "Server", Kind::Select(envs)), "General")
        .setting("Server", "The Server this Stack runs on. It cannot change once saved; Move takes a Stack to another Server with its data.");
    server.disabled = saved || !import.is_empty();
    fields.push(server);
    fields.push(
        Field::new(
            "configuration.source",
            "Compose source",
            Kind::Select(vec![
                ("editor".into(), "Editor / uploaded files".into()),
                ("host".into(), "Files on the host".into()),
                ("git".into(), "Git repository".into()),
            ]),
        )
        .setting("Source", "Where the Compose files come from: edited here, files on the Server, or a Git repository."),
    );
    fields.push(group(
        Field::new("configuration.git.repositoryId", "Repository", Kind::Select(repos))
            .hint("A repository saved under Git. Its account's credentials fetch it; they never leave Core."),
        "git",
    ));
    fields.push(group(
        Field::text("configuration.git.branch", "Branch")
            .placeholder(if repo_branch.is_empty() { "main" } else { &repo_branch })
            .hint(&format!("Empty follows the repository's branch ({}).", if repo_branch.is_empty() { "main" } else { &repo_branch }))
            .half(),
        "git",
    ));
    fields.push(group(Field::text("configuration.git.commit", "Commit").hint("A full 40-character SHA pins the Stack to it.").half(), "git"));
    fields.push(group(
        check("configuration.git.reclone", "Reclone: remove the project directory and write the commit's files again on every deploy", false),
        "git",
    ));
    let commit = s(&rec, "gitCommit");
    if !commit.is_empty() {
        let latest = s(&rec, "gitLatest");
        let short = |x: &str| x.chars().take(12).collect::<String>();
        let more = if !latest.is_empty() && latest != commit { format!("; latest fetched {}", short(&latest)) } else { String::new() };
        fields.push(group(note("_gitat", "", &format!("Deployed at {}{more}.", short(&commit))), "git"));
    }
    // Compose Files, by source.
    fields.push(group(
        Field::text("configuration.git.runDirectory", "Run directory").placeholder("deploy").hint("A directory in the repository; empty is its root.").setting(
            "Compose Files",
            "Compose runs in the run directory with each file, in merge order, so relative paths, env_file, configs, includes and build contexts resolve. Files stay in a project directory on the Server between deploys.",
        ),
        "git",
    ));
    fields.push(group(
        mono(rows(Field::new("configuration.git.filePaths", "File paths", Kind::Lines), 3))
            .placeholder("compose.yaml\ncompose.production.yaml")
            .hint("One Compose file per line, relative to the run directory, passed with -f in order (up to 8)."),
        "git",
    ));
    fields.push(group(
        rows(Field::new("configuration.hostFiles", "Host Compose files", Kind::Lines), 3)
            .placeholder("/opt/my-app/compose.yaml\n/opt/my-app/compose.production.yaml")
            .hint("One absolute Linux path per line, in merge order. Files are read on the agent host, or inside Core for its local socket. Relative paths use the first file’s directory.")
            .setting("Compose Files", "Files on the Server, merged in order. The first file's directory is the project directory."),
        "host",
    ));
    fields.push(group(
        rows(Field::new("configuration.hostEnvFiles", "Host env files", Kind::Lines), 2).placeholder("/opt/my-app/.env").hint(
            "Optional. One absolute path per line, such as the project's .env, passed with --env-file before the environment. A missing file is skipped.",
        ),
        "host",
    ));
    fields.push(group(
        button(
            note(
                "_upload",
                "Upload Compose files",
                "The first selected file becomes compose.yaml; remaining files are applied in order. This replaces the current editor files.",
            ),
            "Choose Files",
        )
        .placeholder("No file chosen")
        .setting("Compose Files", "compose.yaml and its override files, merged in order."),
        "editor",
    ));
    let mut def = mono(rows(Field::new("definition", "compose.yaml", Kind::Multi), 30));
    def.group = "editor";
    def.tag = if saved { "Saved definition" } else { "NEW DEFINITION" }.into();
    fields.push(def);
    fields.push(group(button(note("_overrides", "Override Files", ""), "+  Add File"), "editor"));
    fields.push(group(note("_overhint", "", "Files merge after compose.yaml in the order below. Uploads copy YAML into the editor."), "editor"));
    for (i, x) in c["files"].as_array().into_iter().flatten().enumerate() {
        fields.extend(override_pair(i + 1, &s(x, "name"), &s(x, "content")));
    }
    // Environment.
    let git_src = c["source"] == "git";
    fields.push(
        mono(rows(Field::new("configuration.envFile", "Stack .env contents", Kind::Multi), 5))
            .placeholder("APP_TAG=stable\nAPP_PORT=8080")
            .hint("One KEY=value per line; quotes and comments are supported on a single line. These values are encrypted in storage. Compose/Docker control variables are reserved.")
            .setting(
                "Environment",
                if git_src {
                    "Written to the env file path in the run directory before each deploy, and passed with --env-file after any additional env files."
                } else {
                    "Compose interpolation values, encrypted in storage."
                },
            ),
    );
    fields
        .push(button(note("_bao", "", "A KEY=bao://… line is read from OpenBao at each deploy and never stored with the Stack."), "Insert OpenBao Reference"));
    fields.push(group(
        Field::text("configuration.envFilePath", "Env file path")
            .placeholder(".env")
            .hint("Relative to the run directory; .env when empty. A file there in the repository is replaced when the environment is set."),
        "git",
    ));
    fields.push(group(button(note("_envfiles", "Additional Env Files", ""), "+  Add Env File"), "git"));
    fields.push(group(note("_envhint", "", "Repository files passed with --env-file, in order, before the environment above."), "git"));
    for (i, x) in c["additionalEnvFiles"].as_array().into_iter().flatten().enumerate() {
        fields.extend(env_pair(i + 1, &s(x, "path"), x["track"] == true));
    }
    let bindings: Vec<String> =
        c["bindings"].as_object().map(|m| m.iter().map(|(k, v)| format!("{k}={}", v.as_str().unwrap_or_default())).collect()).unwrap_or_default();
    fields.push(
        mono(rows(Field::new("", "Shared value bindings", Kind::Multi), 3))
            .value(&bindings.join("\n"))
            .placeholder("DATABASE_PASSWORD=PRODUCTION_DB_PASSWORD")
            .hint(
                "One ENV_NAME=SHARED_NAME per line. Use ${ENV_NAME} in Compose YAML. Bound values override .env values and are resolved when a run is queued.",
            ),
    );
    // Image Updates, saved on its own.
    if saved {
        let st = &v.updates["settings"];
        let text = if v.updates.is_null() {
            "Loading image update checks…".to_string()
        } else if st["enabled"] == true {
            format!(
                "Image update checks run every {} minutes for every Server, so new images for this Stack are found and notified.",
                st["intervalMinutes"].as_i64().unwrap_or(360)
            )
        } else {
            "Image update checks are off. Turn them on under Image Updates to find new images.".to_string()
        };
        let p = policy(v, &id);
        fields.push(note("_iu", "", &text).setting("Image Updates", "Redeploy this Stack when its images have new versions. Saved separately from the Stack."));
        fields.push(check("", "Auto update: redeploy when images update", p.is_some()));
        fields.push(group(check("", "Full stack: redeploy every service, not only those with new images", p.is_some_and(|p| p["fullStack"] == true)), "auto"));
        fields.push(group(
            Field::text("", "Ignore services during auto update")
                .value(&p.map(|p| strs(&p["excluded"]).join(", ")).unwrap_or_default())
                .hint("Comma-separated service names that keep their images."),
            "auto",
        ));
        let mut b = button(note("_iusave", "", ""), "Save Image Updates");
        b.button_off = 0;
        fields.push(b);
        let _ = has_update;
    }
    // Git Polling, saved on its own (saved Git Stacks).
    if saved {
        let a = v.automations.iter().find(|a| a["targetKind"] == "stack" && a["targetId"] == id.as_str());
        let pinned = !s(git, "commit").is_empty();
        fields.push(group(
            note("_pin", "", if pinned { "This Stack is pinned to a commit, so polling would never find changes." } else { "" })
                .setting("Git Polling", "Check the branch for new commits, and deploy them or show that one is available. Saved separately from the Stack."),
            "savedgit",
        ));
        fields.push(group(check("", "Poll the branch for new commits", a.is_some_and(|a| a["enabled"] == true)), "savedgit"));
        fields.push(group(
            Field::new("", "Poll every (minutes)", Kind::Number).value(&a.and_then(|a| a["pollMinutes"].as_i64()).unwrap_or(5).to_string()),
            "poll",
        ));
        fields.push(group(check("", "Deploy new commits automatically", a.is_some_and(|a| a["autoApply"] == true)), "poll"));
        fields.push(group(note("_pollmsg", "", &a.map(|a| s(a, "message")).unwrap_or_default()), "savedgit"));
        fields.push(group(button(note("_pollsave", "", ""), "Save Polling"), "savedgit"));
    }
    // Links.
    fields.push(note("_linkshead", "", "").setting("Links", "Addresses shown on the Stack's page, such as the application it serves."));
    for (i, l) in c["links"].as_array().into_iter().flatten().enumerate() {
        fields.extend(link_pair(i + 1, &s(l, "label"), &s(l, "url")));
    }
    fields.push(button(note("_links", "", ""), "+  Add Link"));
    // Webhooks (Git).
    fields.push(group(
        check("configuration.webhook.enabled", "Webhook enabled", false)
            .setting("Webhooks", "Let the Git provider deploy this Stack on a push to its branch. Pushes to the repository's own webhook also deploy it."),
        "git",
    ));
    fields.push(group(
        Field::new(
            "configuration.webhook.auth",
            "Authentication",
            Kind::Select(vec![
                ("".into(), "As the repository's provider".into()),
                ("github".into(), "GitHub (signature)".into()),
                ("gitlab".into(), "GitLab (token)".into()),
            ]),
        ),
        "git",
    ));
    fields.push(group(check("configuration.webhook.forceDeploy", "Force deploy: deploy pushes of the commit already deployed", false), "git"));
    if saved {
        let base = format!("{origin}/hooks/stack/{}", crate::search::encode(&id));
        let mut d = button(note("_hookdeploy", &format!("Deploy   {base}/deploy"), ""), "Copy");
        d.mono = true;
        let mut r = button(note("_hookrefresh", &format!("Refresh   {base}/refresh"), ""), "Copy");
        r.mono = true;
        fields.push(group(d, "savedgit"));
        fields.push(group(r, "savedgit"));
        let set = rec["webhookSecret"] == true;
        fields.push(group(
            note(
                "_hooksecret",
                "",
                if set {
                    "A secret is set. Setting another replaces it; update it at the Git provider too."
                } else {
                    "Set a secret before the Git provider can call these addresses."
                },
            ),
            "savedgit",
        ));
        fields.push(group(button(note("_hookgen", "", ""), if set { "Generate New Secret" } else { "Generate Secret" }), "savedgit"));
        let mut custom = Field::new("", "Custom secret", Kind::Secret)
            .hint("24–256 characters, such as the secret a migrated webhook already sends. It is not shown again.");
        custom.group = "savedgit";
        custom.button = "Use Custom Secret".into();
        // As the web's: usable once the secret is long enough.
        custom.button_off = 1;
        fields.push(custom);
    } else {
        fields.push(group(note("_hooksave", "", "Save the Git Stack to see its webhook addresses and set a secret."), "git"));
    }
    // Advanced.
    let mut name = card(Field::text("name", "Project name").required().placeholder("my-application"), "Advanced")
        .setting("Project Name", "The Compose project name. It is the Stack's name and cannot change once saved.");
    name.disabled = saved || !import.is_empty();
    fields.push(name);
    fields.push(group(
        Field::text("configuration.workingDirectory", "Working directory").placeholder("/etc/komodo/stacks/blog").hint("An absolute path on the Server ending with the run directory, such as /etc/komodo/stacks/blog/deploy. The agent must allow it with WMI_STACK_DIRS.").setting(
            "Working Directory",
            "For a Stack adopted from another tool, the directory on the Server its containers already run from, so relative bind mounts such as ./data keep their data. Deploys write the repository's files there and keep every file it does not track. Empty uses the projects directory.",
        ),
        "git",
    ));
    fields.push(group(
        Field::text("configuration.workingDirectory", "Working directory").placeholder("/opt/my-app").hint("An absolute path on the Server. The agent must allow it with WMI_STACK_DIRS.").setting(
            "Working Directory",
            "For a project taken over in place, the directory its containers already run from. Compose runs there, so relative paths keep working. Empty uses the first file's directory.",
        ),
        "host",
    ));
    let running_from = choice().services["services"]
        .as_array()
        .into_iter()
        .flatten()
        .flat_map(|x| x["containers"].as_array().cloned().unwrap_or_default())
        .find_map(|k| k["Labels"]["com.docker.compose.project.working_dir"].as_str().map(str::to_string));
    if let Some(dir) = running_from.filter(|d| *d != s(c, "workingDirectory")) {
        let mut n = button(note("_wd", "", &format!("Its containers run from {dir}.")), "Use This Directory");
        n.group = "git";
        n.placeholder = dir;
        fields.push(n);
    }
    fields.extend(command_fields(c, saved));
    fields.push(
        mono(rows(Field::new("configuration.arguments.global", "Global arguments", Kind::Lines), 2)).setting(
            "Extra Args",
            &format!(
                "One option per line. Global: --profile=name, --parallel=4, --compatibility. Deploy: --pull=always, --force-recreate, --no-recreate, --no-deps, --wait, --wait-timeout=120, --no-build, --quiet-pull, --always-recreate-deps, --renew-anon-volumes{}. Deploy, stop and down accept --timeout=30; down accepts --remove-orphans.",
                if c["source"] == "editor" || c["source"].is_null() { "" } else { ", --build" }
            ),
        ),
    );
    fields.push(mono(rows(Field::new("configuration.arguments.deploy", "Deploy arguments", Kind::Lines), 2)));
    fields.push(mono(rows(Field::new("configuration.arguments.stop", "Stop arguments", Kind::Lines), 2)));
    fields.push(mono(rows(Field::new("configuration.arguments.down", "Down arguments", Kind::Lines), 2)));
    fields.push(
        Field::text("", "Ignore services in health")
            .value(&strs(&c["ignoredServices"]).join(", "))
            .hint("Comma-separated service names.")
            .setting("Ignore Services", "Services left out of the Stack's health, such as one-off jobs. They remain visible and manageable."),
    );
    fields.push(
        note("_registry", "", "No setting here: add or change credentials under Registries.")
            .setting("Image Registry", "Pulls and builds log in with the registry credentials saved for this Stack's Server under Registries."),
    );
    fields.push(
        check("configuration.prePull", "Pre pull images: compose pull before up", false)
            .setting("Deploy Steps", "Compose commands a deploy runs before up, in this order."),
    );
    fields.push(group(check("configuration.preBuild", "Pre build images: compose build before up", false), "noteditor"));
    fields.push(check("configuration.destroyBeforeDeploy", "Destroy before deploy: compose down before up (whole-Stack deploys only)", false));

    let (method, path) = if saved { ("PUT", format!("/api/stacks/{}", crate::search::encode(&id))) } else { ("POST", "/api/stacks".to_string()) };
    let mut f = Form::new("stack", "", method, path, fields);
    f.inline = true;
    f.settings = true;
    f.submit = String::new();
    f.cancel = String::new();
    f.fill(&rec, &["environmentId", "name", "definition", "configuration", "version"]);
    f.base["import"] = json!(!import.is_empty());
    if !saved {
        f.base["definition"] = json!(rec["definition"]);
    }
    f.adjust = adjust;
    f.shape = shape;
    f.ready = |f| f.get("name").is_some_and(|x| !x.value.trim().is_empty()) && f.get("environmentId").is_some_and(|x| !x.choice().is_empty());
    f.answer = Some(saved_answer);
    // Core says why it refused a change to commands, or to where they run.
    f.refusal = true;
    f.watch = Some(|app| app.stk_watch());
    f.act = Some(act);
    f.data = json!({"saved": saved, "id": id, "git": git_src});
    adjust(&mut f);
    f
}

/// The actions a Stack command can replace, in the order the page lists
/// them (the web's commandActions).
pub const COMMAND_ACTIONS: [(&str, &str); 5] = [("deploy", "Deploy"), ("update", "Update"), ("pull", "Pull"), ("stop", "Stop"), ("down", "Down")];

/// The web's StackCommands: per action Compose (Default) or a Script with
/// its command, timeout and environment, for a Stack of host files.
fn command_fields(c: &Value, saved: bool) -> Vec<Field> {
    let mut out = vec![];
    let mut warn = note("_cmdwarn", "", "A script runs any program on the Server, as the agent's user, with no input.")
        .setting("Commands", "Each action uses Compose, or the project's own script in the working directory. Only instance administrators may change them.");
    warn.item = 15;
    out.push(group(warn, "host"));
    out.push(group(note("_cmdwd", "", "Set the working directory first. Until then every action uses Compose."), "host"));
    for (key, label) in COMMAND_ACTIONS {
        let sc = &c["commands"][key];
        let mut runs =
            Field::new("", &format!("{label} Runs"), Kind::Select(vec![("compose".into(), "Compose (Default)".into()), ("script".into(), "Script".into())]))
                .half();
        runs.choose(sc["mode"].as_str().unwrap_or_default());
        out.push(group(runs, "host"));
        let secs = sc["timeoutSeconds"].as_i64().unwrap_or(0);
        let mins = match secs {
            0 => String::new(),
            n if n % 60 == 0 => (n / 60).to_string(),
            n => format!("{}", n as f64 / 60.0),
        };
        out.push(group(Field::new("", &format!("{label} Timeout (Minutes)"), Kind::Number).value(&mins).placeholder("30").half(), "host"));
        out.push(group(Field::text("", &format!("{label} Command")).value(&s(sc, "command")).placeholder("./update.sh --force"), "host"));
        out.push(group(mono(rows(Field::new("", &format!("{label} Environment (Optional)"), Kind::Multi), 2)).value(&env_to_text(&sc["env"])), "host"));
    }
    if saved {
        out.push(group(button(note("_cmdfind", "", ""), "Find Scripts"), "host"));
    }
    out
}

/// A command's variables as KEY=value lines.
fn env_to_text(env: &Value) -> String {
    env.as_object().map(|m| m.iter().map(|(k, v)| format!("{k}={}", v.as_str().unwrap_or_default())).collect::<Vec<_>>().join("\n")).unwrap_or_default()
}

/// KEY=value lines as variables; blank lines and # comments are skipped
/// (the web's textToEnv).
fn text_to_env(text: &str) -> Map<String, Value> {
    let mut out = Map::new();
    for raw in text.lines() {
        let line = raw.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        match line.split_once('=') {
            Some((k, v)) if !k.trim().is_empty() => out.insert(k.trim().into(), json!(v)),
            _ => out.insert(line.into(), json!("")),
        };
    }
    out
}

/// What Find Scripts found in the working directory: each suggestion with
/// Use, or why there is none.
pub fn found_fields(v: &Value) -> Vec<Field> {
    let mut out = vec![];
    let error = s(v, "error");
    let list: Vec<&Value> = v["suggestions"].as_array().into_iter().flatten().collect();
    if !error.is_empty() {
        let mut n = note("_cmdfound", "", &error);
        n.item = 15;
        out.push(n);
    } else if list.is_empty() {
        out.push(note("_cmdfound", "", &format!("No scripts found in {}.", s(v, "directory"))));
    } else {
        let project = s(v, "project");
        if !project.is_empty() {
            out.push(note("_cmdfound", "", &format!("Recognised: {project}")));
        }
        for x in list {
            let action = s(x, "action");
            let Some((_, label)) = COMMAND_ACTIONS.iter().find(|(k, _)| *k == action) else { continue };
            let mut n = note("_cmdsug", label, &s(x, "note"));
            n.item = 1;
            n.tag = s(x, "command");
            n.button = "Use".into();
            out.push(n);
        }
    }
    out.into_iter().map(|x| group(x, "host")).collect()
}

/// Shows the rows the source uses, and the index of what shows.
fn adjust(f: &mut Form) {
    let src = f.get("configuration.source").map(|x| x.choice().to_string()).unwrap_or_default();
    let saved = f.data["saved"] == true;
    let auto = f.get("Auto update: redeploy when images update").is_some_and(|x| x.on);
    let poll = f.get("Poll the branch for new commits").is_some_and(|x| x.on);
    for x in &mut f.fields {
        x.hidden = match x.group {
            "git" => src != "git",
            "host" => src != "host",
            "editor" => src != "editor",
            "noteditor" => src == "editor",
            "savedgit" => !(saved && src == "git"),
            "poll" => !(saved && src == "git" && poll),
            "auto" => !auto,
            _ => false,
        };
    }
    // Commands: a Script's rows show under its choice; nothing but Compose
    // until the working directory is set.
    let host = src == "host";
    let ready = f.fields.iter().find(|x| x.key == "configuration.workingDirectory" && x.group == "host").is_some_and(|x| !x.value.trim().is_empty());
    for (_, label) in COMMAND_ACTIONS {
        let runs = format!("{label} Runs");
        let script = f.get(&runs).is_some_and(|x| x.choice() == "script");
        let rows = [format!("{label} Timeout (Minutes)"), format!("{label} Command"), format!("{label} Environment (Optional)")];
        for x in &mut f.fields {
            if x.label == runs {
                x.disabled = !ready && !script;
                x.ends_row = !script;
            } else if rows.contains(&x.label) {
                x.hidden = !host || !script;
                x.required = script && x.label == rows[1];
            }
        }
    }
    for x in &mut f.fields {
        match x.key {
            "_cmdwd" => x.hidden = !host || ready,
            "_cmdfind" => x.hidden = !host || !ready,
            _ => {}
        }
    }
    // The Compose Files row for the chosen source carries the title.
    let mut general = vec!["Server", "Source", "Compose Files", "Environment"];
    if saved {
        general.push("Image Updates");
    }
    if saved && src == "git" {
        general.push("Git Polling");
    }
    general.push("Links");
    if src == "git" {
        general.push("Webhooks");
    }
    let mut advanced = vec!["Project Name"];
    if src == "git" || src == "host" {
        advanced.push("Working Directory");
    }
    if src == "host" {
        advanced.push("Commands");
    }
    advanced.extend(["Extra Args", "Ignore Services", "Image Registry", "Deploy Steps"]);
    f.index = vec![("General".into(), general.into_iter().map(String::from).collect()), ("Advanced".into(), advanced.into_iter().map(String::from).collect())];
    // Override and link numbering follows their order.
    renumber(f);
}

fn renumber(f: &mut Form) {
    let (mut o, mut l, mut e) = (0, 0, 0);
    let mut i = 0;
    while i < f.fields.len() {
        let label = f.fields[i].label.clone();
        if label.starts_with("Override ") && label.ends_with(" filename") {
            o += 1;
            f.fields[i].label = format!("Override {o} filename");
        } else if label.starts_with("Link ") && label.ends_with(" label") {
            l += 1;
            f.fields[i].label = format!("Link {l} label");
            if let Some(n) = f.fields.get_mut(i + 1) {
                n.label = format!("Link {l} address");
            }
            i += 1;
        } else if is_env_file(&label) {
            e += 1;
            f.fields[i].label = format!("Env file {e}");
            if let Some(n) = f.fields.get_mut(i + 1) {
                n.label = format!("Track env file {e}");
            }
            i += 1;
        }
        i += 1;
    }
}

fn lines_of(f: &Form, label: &str) -> String {
    f.get(label).map(|x| x.value.clone()).unwrap_or_default()
}

/// The Commands rows as Core stores them (the web's cleanCommands), or None
/// when every action is plain Compose. A Compose action keeps a command,
/// environment or timeout it has, so a save that does not touch commands
/// sends them back unchanged.
fn commands_of(f: &Form) -> Option<Value> {
    let mut out = Map::new();
    for (key, label) in COMMAND_ACTIONS {
        let mode = f.get(&format!("{label} Runs")).map(|x| x.choice().to_string()).unwrap_or_default();
        let command = lines_of(f, &format!("{label} Command")).trim().to_string();
        let env = text_to_env(&lines_of(f, &format!("{label} Environment (Optional)")));
        let timeout =
            f.get(&format!("{label} Timeout (Minutes)")).and_then(|x| x.value.trim().parse::<f64>().ok()).map(|m| (m * 60.0).round() as i64).unwrap_or(0);
        let script = mode == "script";
        if !script && command.is_empty() && env.is_empty() && timeout == 0 {
            continue;
        }
        let mut sc = json!({"mode": if script { "script" } else { "compose" }});
        if !command.is_empty() {
            sc["command"] = json!(command);
        }
        if !env.is_empty() {
            sc["env"] = Value::Object(env);
        }
        if timeout != 0 {
            sc["timeoutSeconds"] = json!(timeout);
        }
        out.insert(key.into(), sc);
    }
    (!out.is_empty()).then_some(Value::Object(out))
}

/// The web's cleanConfiguration, and the rows the form keeps itself.
fn shape(f: &Form, b: &mut Value) {
    let src = f.get("configuration.source").map(|x| x.choice().to_string()).unwrap_or_default();
    let mut files = vec![];
    let mut links = vec![];
    let mut envs = vec![];
    for (i, x) in f.fields.iter().enumerate() {
        if x.label.starts_with("Override ") && x.label.ends_with(" filename") {
            let content = f.fields.get(i + 1).map(|y| y.value.clone()).unwrap_or_default();
            files.push(json!({"name": x.value.trim(), "content": content}));
        } else if x.label.starts_with("Link ") && x.label.ends_with(" label") {
            let url = f.fields.get(i + 1).map(|y| y.value.trim().to_string()).unwrap_or_default();
            if !url.is_empty() {
                links.push(json!({"label": x.value.trim(), "url": url}));
            }
        } else if is_env_file(&x.label) {
            let track = f.fields.get(i + 1).is_some_and(|y| y.on);
            if !x.value.trim().is_empty() {
                envs.push(json!({"path": x.value.trim(), "track": track}));
            }
        }
    }
    let mut bindings = Map::new();
    for l in lines_of(f, "Shared value bindings").lines() {
        if let Some((k, v)) = l.split_once('=') {
            if !k.trim().is_empty() {
                bindings.insert(k.trim().into(), json!(v.trim()));
            }
        }
    }
    let ignored: Vec<Value> = lines_of(f, "Ignore services in health").split(',').map(str::trim).filter(|x| !x.is_empty()).map(|x| json!(x)).collect();
    let c = &mut b["configuration"];
    if !c.is_object() {
        *c = json!({});
    }
    c["files"] = json!(files);
    c["links"] = json!(links);
    c["bindings"] = Value::Object(bindings);
    c["ignoredServices"] = json!(ignored);
    for k in ["files", "hostFiles", "envFile"] {
        if c.get(k).is_none() {
            c[k] = if k == "envFile" { json!("") } else { json!([]) };
        }
    }
    if let Some(args) = c["arguments"].as_object_mut() {
        for v in args.values_mut() {
            if let Some(a) = v.as_array_mut() {
                a.retain(|x| x.as_str().is_some_and(|t| !t.trim().is_empty()));
            }
        }
    }
    let o = c.as_object_mut().expect("an object");
    if src == "git" {
        let g = o.entry("git").or_insert(json!({}));
        for k in ["branch", "commit"] {
            let t = g[k].as_str().unwrap_or_default().trim().to_string();
            g[k] = json!(t);
        }
        let run = g["runDirectory"].as_str().unwrap_or_default().trim().trim_start_matches("./").trim_matches('/').to_string();
        g["runDirectory"] = json!(run);
        let wd = o.get("workingDirectory").and_then(Value::as_str).unwrap_or_default().trim().trim_end_matches('/').to_string();
        o.insert("workingDirectory".into(), json!(wd));
        let ep = o.get("envFilePath").and_then(Value::as_str).unwrap_or_default().trim().to_string();
        o.insert("envFilePath".into(), json!(ep));
        o.insert("additionalEnvFiles".into(), json!(envs));
    } else {
        for k in ["git", "envFilePath", "additionalEnvFiles", "webhook"] {
            o.remove(k);
        }
        if src == "host" {
            // A project taken over in place keeps its directory.
            let wd = o.get("workingDirectory").and_then(Value::as_str).unwrap_or_default().trim().trim_end_matches('/').to_string();
            o.insert("workingDirectory".into(), json!(wd));
            match commands_of(f) {
                Some(cmds) => o.insert("commands".into(), cmds),
                None => o.remove("commands"),
            };
        } else {
            o.remove("workingDirectory");
            o.insert("preBuild".into(), json!(false));
        }
    }
    if src != "host" {
        o.remove("hostEnvFiles");
        o.remove("commands");
    }
    if src != "editor" {
        b["definition"] = json!("");
    }
}

/// Core's answer to Save: the Stack's id; the page then reads it again.
fn saved_answer(v: &Value) -> Result<String, String> {
    let id = s(v, "id");
    let git = choice().form_for.is_some() && super::stack(&super::view(), &id).is_some_and(|x| x["configuration"]["source"] == "git");
    let say =
        if git { "Git Stack saved. Validate fetches the repository and checks its Compose files." } else { "Definition saved. Validate it before deploying." };
    set_choice(|c| {
        if !id.is_empty() {
            c.selected = id.clone();
        }
        c.import.clear();
        c.form_for = None;
        c.dirty = false;
        c.output = say.into();
    });
    Ok(say.into())
}

/// The code box's tag: saved, changed, or new.
pub fn mark(f: &mut Form, dirty: bool, saved: bool) {
    if let Some(d) = f.field("definition") {
        d.tag = if dirty {
            "Unsaved changes"
        } else if saved {
            "Saved definition"
        } else {
            "NEW DEFINITION"
        }
        .into();
    }
}

/// Ignore for Health / Include in Health: changes the list to save.
pub fn toggle_ignored(f: &mut Form, name: &str) {
    if let Some(x) = f.field("Ignore services in health") {
        let mut list: Vec<String> = x.value.split(',').map(|t| t.trim().to_string()).filter(|t| !t.is_empty()).collect();
        if let Some(i) = list.iter().position(|t| t == name) {
            list.remove(i);
        } else {
            list.push(name.to_string());
        }
        x.value = list.join(", ");
    }
}

fn edit(app: &App, change: impl FnOnce(&mut Form)) {
    if let Some(f) = app.form.borrow_mut().as_mut() {
        change(f);
        (f.adjust)(f);
    }
    app.form_paint(true);
    app.stk_watch();
}

/// An additional env file's row ("Env file 2"), not the env file path.
fn is_env_file(label: &str) -> bool {
    label.strip_prefix("Env file ").is_some_and(|n| n.parse::<usize>().is_ok())
}

fn count(f: &Form, starts: &str, ends: &str) -> usize {
    f.fields.iter().filter(|x| x.label.starts_with(starts) && x.label.ends_with(ends)).count()
}

/// A row's own buttons.
fn act(app: &App, i: usize, which: usize) {
    let (key, label, value, extra, tag) = {
        let slot = app.form.borrow();
        let Some(f) = slot.as_ref() else { return };
        let x = &f.fields[i];
        (x.key, x.label.clone(), x.value.clone(), x.placeholder.clone(), x.tag.clone())
    };
    let id = choice().selected;
    let enc = crate::search::encode(&id);
    match key {
        "_upload" => app.stk_upload(),
        "_overrides" => edit(app, |f| {
            let n = count(f, "Override ", " filename");
            if n >= 7 {
                return;
            }
            let at = f
                .fields
                .iter()
                .rposition(|x| x.label.starts_with("Override ") && x.label.ends_with(" filename"))
                .map(|p| p + 2)
                .or_else(|| f.fields.iter().position(|x| x.key == "_overhint").map(|p| p + 1))
                .unwrap_or(f.fields.len());
            let pair = override_pair(n + 1, &format!("override-{}.yaml", n + 1), "services: {}\n");
            f.fields.splice(at..at, pair);
        }),
        "_envfiles" => edit(app, |f| {
            if f.fields.iter().filter(|x| is_env_file(&x.label)).count() >= 8 {
                return;
            }
            let at = f
                .fields
                .iter()
                .rposition(|x| x.label.starts_with("Track env file "))
                .map(|p| p + 1)
                .or_else(|| f.fields.iter().position(|x| x.key == "_envhint").map(|p| p + 1))
                .unwrap_or(f.fields.len());
            f.fields.splice(at..at, env_pair(99, "", false));
        }),
        "_links" => edit(app, |f| {
            if count(f, "Link ", " label") >= 16 {
                return;
            }
            let at = f.fields.iter().position(|x| x.key == "_links").unwrap_or(f.fields.len());
            f.fields.splice(at..at, link_pair(99, "", ""));
        }),
        "_bao" => app.open_form(super::reference_form()),
        "_iusave" => app.stk_save_updates(),
        "_pollsave" => app.stk_save_polling(),
        "_hookdeploy" | "_hookrefresh" => {
            let url = label.split("   ").nth(1).unwrap_or_default().to_string();
            let ok = arboard::Clipboard::new().and_then(|mut c| c.set_text(url)).is_ok();
            app.summary(if ok { "Address copied." } else { "Not copied." });
        }
        "_hookgen" => app.stk_secret(None),
        "_cmdfind" => app.stk_find_scripts(),
        // Use: fills the action in; nothing is saved until Save.
        "_cmdsug" => edit(app, |f| {
            if let Some(r) = f.field(&format!("{label} Runs")) {
                r.choose("script");
            }
            if let Some(c) = f.field(&format!("{label} Command")) {
                c.value = tag;
                c.error.clear();
            }
        }),
        "_wd" => edit(app, |f| {
            if let Some(w) = f.field("configuration.workingDirectory") {
                w.value = extra;
            }
        }),
        _ if label == "Custom secret" => {
            if value.chars().count() < 24 {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    f.error = "A custom secret has at least 24 characters.".into();
                }
                return app.form_paint(true);
            }
            app.stk_secret(Some(value));
        }
        _ if label.starts_with("Override ") => edit(app, |f| match which {
            0 if i >= 2 && f.fields[i - 2].label.starts_with("Override ") => {
                f.fields.swap(i - 2, i);
                f.fields.swap(i - 1, i + 1);
            }
            1 if f.fields.get(i + 2).is_some_and(|x| x.label.starts_with("Override ") && x.label.ends_with(" filename")) => {
                f.fields.swap(i, i + 2);
                f.fields.swap(i + 1, i + 3);
            }
            2 => {
                f.fields.drain(i..i + 2);
            }
            _ => {}
        }),
        _ if label.starts_with("Link ") => edit(app, |f| {
            f.fields.drain(i - 1..i + 1);
        }),
        _ if is_env_file(&label) => edit(app, |f| {
            f.fields.drain(i..i + 2);
        }),
        _ => {}
    }
    let _ = enc;
}

impl App {
    /// Upload Compose files: the first file becomes compose.yaml, as the
    /// web's (one file at a time here).
    fn stk_upload(&self) {
        let Some(path) = wmi_desktop_platform::pick_file("Choose a Compose File", "YAML files", "*.yaml;*.yml") else { return };
        let name = path.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_default();
        let ok_name = name.chars().all(|c| c.is_ascii_alphanumeric() || "-_.".contains(c)) && (name.ends_with(".yaml") || name.ends_with(".yml"));
        let text = match std::fs::metadata(&path) {
            _ if !ok_name => Err("Choose YAML files with simple filenames".to_string()),
            Ok(m) if m.len() > 256 * 1024 => Err("Use at most eight YAML files up to 256 KiB each".to_string()),
            Ok(_) => std::fs::read(&path).map(|b| String::from_utf8_lossy(&b).into_owned()).map_err(|e| e.to_string()),
            Err(e) => Err(e.to_string()),
        };
        match text {
            Ok(t) => edit(self, |f| {
                if let Some(d) = f.field("definition") {
                    d.value = t;
                }
                if let Some(u) = f.fields.iter_mut().find(|x| x.label == "Upload Compose files") {
                    u.placeholder = name.clone();
                }
                f.fields.retain(|x| !(x.label.starts_with("Override ") || (x.mono && x.label.is_empty() && x.key.is_empty() && x.group == "editor")));
                f.error.clear();
            }),
            Err(e) => {
                if let Some(f) = self.form.borrow_mut().as_mut() {
                    f.error = e;
                }
                self.form_paint(true);
            }
        }
    }

    /// Save Image Updates: the Stack's policy, or none.
    fn stk_save_updates(&self) {
        let (on, full, excluded) = {
            let slot = self.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            (
                f.get("Auto update: redeploy when images update").is_some_and(|x| x.on),
                f.get("Full stack: redeploy every service, not only those with new images").is_some_and(|x| x.on),
                f.get("Ignore services during auto update")
                    .map(|x| x.value.split(',').map(str::trim).filter(|t| !t.is_empty()).map(String::from).collect::<Vec<_>>())
                    .unwrap_or_default(),
            )
        };
        let v = super::view();
        let id = choice().selected;
        if on {
            self.form_call(
                "PUT",
                "/api/image-updates/policies".into(),
                Some(json!({"kind": "stack", "target": id, "excluded": excluded, "fullStack": full})),
                |_| "Automatic updates saved.".into(),
            );
        } else if let Some(p) = policy(&v, &id) {
            self.form_call("DELETE", format!("/api/image-updates/policies/{}", crate::search::encode(&s(p, "id"))), None, |_| {
                "Automatic updates turned off.".into()
            });
        } else {
            self.form_call("GET", "/api/image-updates".into(), None, |_| "Automatic updates turned off.".into());
        }
    }

    /// Save Polling: the Stack's Git polling, or none.
    fn stk_save_polling(&self) {
        let (on, every, apply) = {
            let slot = self.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            (
                f.get("Poll the branch for new commits").is_some_and(|x| x.on),
                f.get("Poll every (minutes)").and_then(|x| x.value.trim().parse::<i64>().ok()).unwrap_or(5).clamp(1, 1440),
                f.get("Deploy new commits automatically").is_some_and(|x| x.on),
            )
        };
        let v = super::view();
        let id = choice().selected;
        let a = v.automations.iter().find(|a| a["targetKind"] == "stack" && a["targetId"] == id.as_str());
        let version = a.and_then(|a| a["version"].as_i64()).unwrap_or(0);
        let p = format!("/api/gitops/automations/stack/{}", crate::search::encode(&id));
        if on {
            self.form_call(
                "PUT",
                p,
                Some(json!({"enabled": true, "pollMinutes": every, "reconcileMinutes": 0, "autoApply": apply, "gitOnly": false, "windows": [], "timezone": "UTC", "version": version})),
                |_| "Polling saved.".into(),
            );
        } else if a.is_some() {
            self.form_call("DELETE", p, Some(json!({"version": version})), |_| "Polling turned off.".into());
        }
    }

    /// Find Scripts: what the working directory suggests (nothing is run),
    /// listed under the button with Use beside each.
    fn stk_find_scripts(&self) {
        let Some(client) = self.client() else { return };
        let id = choice().selected;
        let busy = |f: &mut Form, on: bool| {
            if let Some(b) = f.field("_cmdfind") {
                b.button = if on { "Finding Scripts…" } else { "Find Scripts" }.into();
                b.button_off = on as u8;
            }
        };
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.fields.retain(|x| !matches!(x.key, "_cmdsug" | "_cmdfound"));
            f.error.clear();
            busy(f, true);
        }
        self.form_paint(true);
        self.rt.spawn(async move {
            let r = client.call("GET", &format!("/api/stacks/{}/commands", crate::search::encode(&id)), &[], None).await;
            crate::on_ui(move |app, _| {
                if let Some(f) = app.form.borrow_mut().as_mut().filter(|f| f.data["id"] == id.as_str()) {
                    busy(f, false);
                    match r {
                        Ok(v) => {
                            let at = f.fields.iter().position(|x| x.key == "_cmdfind").map_or(f.fields.len(), |p| p + 1);
                            f.fields.splice(at..at, found_fields(&v));
                        }
                        Err(e) => f.error = crate::pages::explain_refusal(&e),
                    }
                    (f.adjust)(f);
                }
                app.form_paint(true);
            });
        });
    }

    /// Generate Secret, or Use Custom Secret: shown once (the one-time
    /// dialog) when Core makes it.
    fn stk_secret(&self, custom: Option<String>) {
        let Some(client) = self.client() else { return };
        let id = choice().selected;
        let body = match &custom {
            Some(x) => json!({"secret": x}),
            None => json!({}),
        };
        let made = custom.is_none();
        self.rt.spawn(async move {
            let r = client.call("POST", &format!("/api/stacks/{}/webhook/secret", crate::search::encode(&id)), &[], Some(body)).await;
            crate::on_ui(move |app, _| {
                match r {
                    Ok(v) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            if let Some(x) = f.field("Custom secret") {
                                x.value.clear();
                            }
                            f.notice = "Webhook secret saved.".into();
                        }
                        if made {
                            if let Some(secret) = v["secret"].as_str() {
                                app.reveal_secret("Webhook Secret", "Secret, shown once. Set it at the Git provider.", secret.to_string());
                            }
                        }
                    }
                    Err(e) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            f.error = crate::pages::explain(&e);
                        }
                    }
                }
                app.form_paint(true);
                app.load();
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn saves_the_configuration_as_the_web_cleans_it() {
        let now = crate::operations::now();
        let v = super::super::demo(now);
        let media = v.stacks.iter().find(|x| x["name"] == "media").unwrap();
        let mut f = settings_form(&v, Some(media), "", "https://wmi.example");
        assert!(f.get("configuration.git.branch").is_some_and(|x| !x.hidden));
        assert!(f.get("definition").is_some_and(|x| x.hidden), "a Git Stack has no editor");
        assert_eq!(f.index[0].1, vec!["Server", "Source", "Compose Files", "Environment", "Image Updates", "Git Polling", "Links", "Webhooks"]);
        f.field("Ignore services in health").unwrap().value = "sonarr, worker".into();
        let b = f.body();
        assert_eq!(b["configuration"]["ignoredServices"], json!(["sonarr", "worker"]));
        assert_eq!(b["definition"], json!(""));
        assert_eq!(b["version"], json!(18));
        assert_eq!(b["configuration"]["git"]["runDirectory"], json!("deploy"));
        // Changing the source to the editor drops what Git uses.
        let src = f.field("configuration.source").unwrap();
        src.choose("editor");
        (f.adjust)(&mut f);
        let b = f.body();
        assert!(b["configuration"].get("git").is_none());
        assert_eq!(b["configuration"]["preBuild"], json!(false));
    }

    fn host_stack(dir: &str) -> Value {
        json!({"id": "s9", "environmentId": "e1", "name": "mailcowdockerized", "definition": "", "version": 4, "configuration": {
        "source": "host", "hostFiles": ["/opt/mailcow/docker-compose.yml"], "hostEnvFiles": ["/opt/mailcow/mailcow.conf"], "workingDirectory": dir,
        "commands": {
            "update": {"mode": "script", "command": "./update.sh --force", "env": {"TOKEN": "bao://kv/mail#token", "B": "x=y"}, "timeoutSeconds": 90},
            "deploy": {"mode": "compose", "command": "./deploy.sh"},
            "stop": {"mode": "", "timeoutSeconds": 600}
        }}})
    }

    #[test]
    fn a_save_keeps_a_stack_s_commands() {
        let v = super::super::demo(crate::operations::now());
        let rec = host_stack("/opt/mailcow");
        let mut f = settings_form(&v, Some(&rec), "", "");
        // Changing something else sends the commands back as they were.
        f.field("Ignore services in health").unwrap().value = "watchdog".into();
        let b = f.body();
        assert_eq!(
            b["configuration"]["commands"],
            json!({
                "update": {"mode": "script", "command": "./update.sh --force", "env": {"TOKEN": "bao://kv/mail#token", "B": "x=y"}, "timeoutSeconds": 90},
                "deploy": {"mode": "compose", "command": "./deploy.sh"},
                "stop": {"mode": "compose", "timeoutSeconds": 600}
            })
        );
        assert_eq!(b["configuration"]["workingDirectory"], json!("/opt/mailcow"));
        assert!(f.index[1].1.contains(&"Commands".to_string()));
        // A Script shows its rows; Compose hides them.
        assert!(f.get("Update Command").is_some_and(|x| !x.hidden && x.required));
        assert!(f.get("Deploy Command").is_some_and(|x| x.hidden));
        assert!(f.get("_cmdfind").is_some_and(|x| !x.hidden));
        // Another source drops them, as the web's cleanConfiguration.
        f.field("configuration.source").unwrap().choose("editor");
        (f.adjust)(&mut f);
        assert!(f.body()["configuration"].get("commands").is_none());
    }

    #[test]
    fn commands_wait_for_a_working_directory_and_use_fills_one_in() {
        let v = super::super::demo(crate::operations::now());
        let mut rec = host_stack("");
        rec["configuration"]["commands"] = Value::Null;
        let mut f = settings_form(&v, Some(&rec), "", "");
        assert!(f.get("Update Runs").is_some_and(|x| x.disabled));
        assert!(f.get("_cmdwd").is_some_and(|x| !x.hidden));
        assert!(f.get("_cmdfind").is_some_and(|x| x.hidden));
        assert!(f.body()["configuration"].get("commands").is_none(), "plain Compose sends no commands");
        f.fields.iter_mut().find(|x| x.key == "configuration.workingDirectory" && x.group == "host").unwrap().value = "/opt/mailcow".into();
        (f.adjust)(&mut f);
        assert!(f.get("Update Runs").is_some_and(|x| !x.disabled));
        // Find Scripts' answer, and Use.
        let found = found_fields(&json!({"directory": "/opt/mailcow", "project": "mailcow", "suggestions": [
            {"action": "update", "command": "./update.sh --force", "file": "update.sh", "note": ""}]}));
        assert_eq!(found.len(), 2);
        assert_eq!((found[1].label.as_str(), found[1].tag.as_str(), found[1].button.as_str()), ("Update", "./update.sh --force", "Use"));
        f.field("Update Runs").unwrap().choose("script");
        f.field("Update Command").unwrap().value = found[1].tag.clone();
        (f.adjust)(&mut f);
        assert_eq!(f.body()["configuration"]["commands"], json!({"update": {"mode": "script", "command": "./update.sh --force"}}));
        let none = found_fields(&json!({"directory": "/opt/x", "suggestions": []}));
        assert_eq!(none[0].hint, "No scripts found in /opt/x.");
    }

    #[test]
    fn a_new_stack_starts_from_the_web_s_example() {
        let v = super::super::demo(crate::operations::now());
        let f = settings_form(&v, None, "", "");
        assert_eq!(f.get("definition").unwrap().value, NEW_DEFINITION);
        assert_eq!(f.get("definition").unwrap().tag, "NEW DEFINITION");
        assert!(!(f.ready)(&f), "a new Stack needs its project name");
        let b = f.body();
        assert_eq!(b["import"], json!(false));
        assert_eq!(b["environmentId"], json!("e1"));
    }
}
