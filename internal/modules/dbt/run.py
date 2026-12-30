# requirements:
# dbt-core==1.12.8
# dbt-postgres==1.11.0
"""Runs dbt on a project's files and returns its graph and what it built."""
import hashlib
import importlib.util
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

PACKAGES = ["dbt-core==1.12.8", "dbt-postgres==1.11.0"]
LIMIT = 1000 * 1000


def text(value, most):
    value = str(value or "").strip()
    return value if len(value) <= most else value[: most - 1] + "…"


def graph(target):
    """The project's models, seeds, snapshots and sources, with what each
    reads and its tests."""
    try:
        manifest = json.loads((target / "manifest.json").read_text())
    except (OSError, ValueError):
        return None
    nodes, tests = {}, {}
    for key, n in {**manifest["nodes"], **manifest["sources"], **manifest.get("exposures", {})}.items():
        kind = n["resource_type"]
        reads = (n.get("depends_on") or {}).get("nodes") or []
        if kind in ("test", "unit_test"):
            on = n.get("attached_node") or (reads[-1] if reads else "")
            tests.setdefault(on, []).append({"id": key, "name": n["name"], "column": n.get("column_name") or ""})
            continue
        if kind not in ("model", "seed", "snapshot", "source", "exposure"):
            continue
        name = n["name"]
        if kind == "source":
            name = n["source_name"] + "." + name
        nodes[key] = {
            "id": key,
            "name": name,
            "kind": kind,
            "path": n.get("original_file_path") or "",
            "package": n.get("package_name") or "",
            "relation": ".".join(p for p in (n.get("schema"), n.get("alias") or n.get("identifier") or n["name"]) if p),
            "materialized": (n.get("config") or {}).get("materialized") or "",
            "description": text(n.get("description"), 500),
            "tags": n.get("tags") or [],
            "columns": list((n.get("columns") or {}).keys())[:200],
            "reads": reads,
            "tests": [],
        }
    for on, found in tests.items():
        if on in nodes:
            nodes[on]["tests"] = found
    for n in nodes.values():
        n["reads"] = [r for r in n["reads"] if r in nodes]
    return list(nodes.values())


def results(target):
    """What the last command did, node by node."""
    try:
        run = json.loads((target / "run_results.json").read_text())
    except (OSError, ValueError):
        return []
    return [
        {
            "id": r["unique_id"],
            "status": r["status"],
            "seconds": round(r.get("execution_time") or 0, 3),
            "message": text(r.get("message"), 1000),
            "failures": r.get("failures") or 0,
        }
        for r in run["results"]
    ]


def install():
    """Where dbt is. A Docker server's run has it installed already; a
    worker keeps its own copy, made by the first run that needs it."""
    if importlib.util.find_spec("dbt") and importlib.util.find_spec("psycopg2"):
        return ""
    key = hashlib.sha256(" ".join([sys.version, *PACKAGES]).encode()).hexdigest()[:16]
    try:
        base = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache") / "wemanageit-dbt"
        base.mkdir(parents=True, exist_ok=True)
    except (OSError, RuntimeError):
        base = Path(tempfile.gettempdir())
    where = base / key
    if (where / "dbt").exists():
        return str(where)
    print("Installing " + " and ".join(PACKAGES) + " on this worker, once.", flush=True)
    fresh = Path(tempfile.mkdtemp(prefix="new-", dir=base))
    if importlib.util.find_spec("pip"):
        command = [sys.executable, "-m", "pip", "install", "--quiet", "--disable-pip-version-check"]
    elif shutil.which("uv"):
        command = ["uv", "pip", "install", "--quiet", "--python", sys.executable]
    else:
        sys.exit("This worker has neither pip nor uv, so it cannot install dbt. Add one of them.")
    try:
        code = subprocess.run([*command, "--target", str(fresh), *PACKAGES]).returncode
        if code:
            sys.exit("Could not install dbt on this worker.")
        try:
            fresh.rename(where)
        except OSError:
            # Another run finished first.
            if not (where / "dbt").exists():
                raise
    finally:
        shutil.rmtree(fresh, ignore_errors=True)
    return str(where)


def main(connection: dict, schema: str, threads: int, command: str, select: str = "", full_refresh: bool = False):
    project = Path(__file__).resolve().parent / "dbt"
    work = Path(tempfile.mkdtemp(prefix="wmi-dbt-"))
    output = {
        "type": "postgres",
        "host": connection["host"],
        "port": int(connection.get("port") or 5432),
        "user": connection["user"],
        "password": "{{ env_var('DBT_ENV_SECRET_PASSWORD') }}",
        "dbname": connection["dbname"],
        "schema": schema,
        "threads": threads,
    }
    if connection.get("sslmode"):
        output["sslmode"] = connection["sslmode"]
    # JSON is YAML too. The profile replaces the one the project names.
    profile = "wemanageit"
    (work / "profiles.yml").write_text(json.dumps({profile: {"target": profile, "outputs": {profile: output}}}))
    env = {k: v for k, v in os.environ.items() if not k.startswith("WMI_")}
    env.update(DBT_ENV_SECRET_PASSWORD=str(connection.get("password") or ""), DBT_SEND_ANONYMOUS_USAGE_STATS="false", NO_COLOR="1")
    common = ["--project-dir", str(project), "--profiles-dir", str(work), "--profile", profile]
    where = install()
    if where:
        env["PYTHONPATH"] = os.pathsep.join(p for p in (where, env.get("PYTHONPATH")) if p)
    dbt = [sys.executable, "-c", "from dbt.cli.main import cli; cli()", "--no-use-colors", "--no-version-check"]

    def run(*args):
        return subprocess.run([*dbt, *args, *common], env=env, cwd=project).returncode

    target = work / "target"
    code = 0
    if any((project / f).exists() for f in ("packages.yml", "dependencies.yml")):
        code = run("deps")
    if code == 0:
        args = [command, "--target-path", str(target)]
        if command != "parse":
            args += ["--log-path", str(work / "logs")]
            if select:
                args += ["--select", *select.split()]
            if full_refresh and command in ("build", "run", "seed"):
                args.append("--full-refresh")
        code = run(*args)
    out = {"graph": graph(target), "results": results(target)}
    if out["graph"] and len(json.dumps(out)) > LIMIT:
        # A result is at most 1 MiB: the longest texts go first.
        for n in out["graph"]:
            n["description"], n["columns"] = "", []
    result = os.environ.get("WMI_RESULT", "/work/result.json")
    with open(result, "w") as f:
        json.dump(out, f)
    if code:
        sys.exit(code)
