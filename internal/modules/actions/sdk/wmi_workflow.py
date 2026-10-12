"""Durable workflows for WeManageIt Actions (Python).

    from wmi_workflow import task, action, flow, sleep, step, approval

    @task
    async def fetch(url): ...

    async def main(urls: list[str]):
        pages = await asyncio.gather(*(fetch(u) for u in urls))
        await sleep(3600)
        return len(pages)

A workflow's main runs again from the start every time it resumes. Calls
that finished in an earlier run return their recorded results at once; the
first call that has not run yet suspends the workflow, which resumes when
that work is done. Between calls, code must make the same calls in the same
order on every run: put anything that varies in step().
"""

import asyncio
import hashlib
import hmac
import inspect
import json
import os
import sys
import urllib.parse

_mode = os.environ.get("WMI_WORKFLOW", "")
_tasks = {}
_done = {}
_requests = []
_steps = []
_next = [0]
_suspending = [False]

if _mode == "orchestrate":
    with open(os.environ["WMI_WORKFLOW_STATE"], encoding="utf-8") as f:
        for e in json.load(f) or []:
            _done[e["seq"]] = e


class TaskError(Exception):
    """A task, action or flow that failed in an earlier run."""

    def __init__(self, step, message):
        super().__init__(f"{step}: {message}")
        self.step = step


async def _resolve(value):
    return await value if inspect.isawaitable(value) else value


def _flush():
    with open(os.environ["WMI_WORKFLOW_OUT"], "w", encoding="utf-8") as f:
        json.dump({"suspend": True, "requests": _requests, "steps": _steps}, f, default=str)
    names = ", ".join(f"{r['kind']} {r['name']}" for r in _requests)
    print(f"Suspended until {names} finish.", flush=True)
    sys.stdout.flush()
    sys.stderr.flush()
    os._exit(0)


def _suspend():
    if _suspending[0]:
        return
    _suspending[0] = True
    # Let calls made together (asyncio.gather) register first.
    asyncio.get_running_loop().call_later(0.05, _flush)


async def _call(kind, name, **extra):
    seq = _next[0]
    _next[0] += 1
    e = _done.get(seq)
    if e is not None:
        if e["kind"] != kind or e["name"] != name:
            raise RuntimeError(
                f"The workflow changed: call {seq + 1} was {e['kind']} {e['name']} and is now {kind} {name}. "
                "Keep calls in the same order on every run."
            )
        if e.get("error") is not None:
            raise TaskError(name, e["error"])
        return e.get("result")
    _requests.append({"seq": seq, "kind": kind, "name": name, **extra})
    _suspend()
    # Never completes: the workflow suspends and replays.
    await asyncio.get_running_loop().create_future()


def task(fn=None, *, name=None):
    """Make a function a durable task: in a workflow, each call runs as its
    own execution and its result is recorded. Use as @task or
    @task(name="...")."""

    def wrap(f):
        n = name or f.__name__
        _tasks[n] = f

        async def call(*args):
            if _mode == "orchestrate":
                return await _call("task", n, args=list(args))
            return await _resolve(f(*args))

        call.__name__ = f.__name__
        call.__wrapped__ = f
        return call

    return wrap(fn) if fn is not None else wrap


async def action(name, input=None):
    """Run the deployed version of another Action of the workspace."""
    if _mode != "orchestrate":
        raise RuntimeError("action() runs only in a workflow run")
    return await _call("action", name, input=input or {})


async def flow(name, input=None):
    """Run a Flow of the workspace and return its result."""
    if _mode != "orchestrate":
        raise RuntimeError("flow() runs only in a workflow run")
    return await _call("flow", name, input=input or {})


async def sleep(seconds):
    """Wait durably: the workflow suspends without holding a worker."""
    if _mode != "orchestrate":
        await asyncio.sleep(seconds)
        return None
    return await _call("sleep", f"{seconds:g}s", seconds=seconds)


async def step(name, fn):
    """Run fn once inside the workflow and record its result."""
    if _mode != "orchestrate":
        return await _resolve(fn())
    seq = _next[0]
    _next[0] += 1
    e = _done.get(seq)
    if e is not None:
        if e["kind"] != "step" or e["name"] != name:
            raise RuntimeError(f"The workflow changed: call {seq + 1} was {e['kind']} {e['name']} and is now step {name}.")
        return e.get("result")
    result = await _resolve(fn())
    _steps.append({"seq": seq, "kind": "step", "name": name, "result": result})
    return result


async def approval(name, title=None, description=None, form=None, timeout_seconds=None,
                   require_auth=False, disallow_self_approval=False, groups=None):
    """Wait until someone approves, and return the response:
    {"approved": True, "payload": {...}, "approver": ..., "message": ...}.
    A rejection, or no response before the timeout, raises TaskError.
    form is an input schema for the response. Names are unique in a run."""
    if _mode != "orchestrate":
        raise RuntimeError("approval() runs only in a workflow run")
    options = {"title": title, "description": description, "form": form, "timeoutSeconds": timeout_seconds,
               "requireAuth": require_auth, "disallowSelfApproval": disallow_self_approval, "groups": groups}
    return await _call("approval", name, approval={k: v for k, v in options.items() if v is not None})


def approval_urls(name):
    """An approval's links before the workflow waits for it: the approval
    page, and the resume and cancel endpoints (POST a JSON body)."""
    if _mode != "orchestrate":
        raise RuntimeError("approval_urls() runs only in a workflow run")
    token = hmac.new(os.environ["WMI_WORKFLOW_RESUME_SECRET"].encode(), name.encode(), hashlib.sha256).hexdigest()
    path = "workflow/" + urllib.parse.quote(os.environ["WMI_WORKFLOW_RUN"], safe="") + "/" + urllib.parse.quote(name, safe="")
    base = os.environ.get("WMI_WORKFLOW_RESUME_BASE", "")
    return {
        "page": f"{base}/approve/{path}?token={token}",
        "resume": f"{base}/hooks/approvals/{path}/resume?token={token}",
        "cancel": f"{base}/hooks/approvals/{path}/cancel?token={token}",
    }


def run_task(name, args):
    """Run one task in a task execution (used by the wrapper)."""
    f = _tasks.get(name)
    if f is None:
        raise RuntimeError(f"No task named {name} in this script")
    value = f(*args)
    return asyncio.run(value) if inspect.isawaitable(value) else value
