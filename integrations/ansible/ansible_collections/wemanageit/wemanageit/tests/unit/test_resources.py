# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
"""Tests of the resource modules and the inventory plugin against an API
kept in memory. They need no Ansible: where it is not installed, the few
parts used are stood in for. Run: python -I tests/unit/test_resources.py"""

from __future__ import absolute_import, division, print_function

__metaclass__ = type

import copy
import importlib
import os
import sys
import types
import unittest

ROOT = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)), *[".."] * 5))
sys.path.insert(0, ROOT)


def stand_in(name, **values):
    try:
        importlib.import_module(name)
    except ImportError:
        parts = name.split(".")
        for i in range(1, len(parts) + 1):
            at = ".".join(parts[:i])
            if at not in sys.modules:
                sys.modules[at] = types.ModuleType(at)
                sys.modules[at].__path__ = []
        for k, v in values.items():
            setattr(sys.modules[name], k, v)


class _Base(object):
    pass


class _Constructable(object):
    pass


stand_in("ansible.module_utils.basic", AnsibleModule=_Base)
stand_in("ansible.module_utils.six.moves.urllib.error", HTTPError=Exception)
stand_in("ansible.module_utils.urls", open_url=None)
stand_in("ansible.errors", AnsibleParserError=Exception)
stand_in("ansible.plugins.inventory", BaseInventoryPlugin=_Base, Constructable=_Constructable)
try:
    from urllib.parse import quote
except ImportError:
    from urllib import quote
stand_in("ansible.module_utils.six.moves.urllib.parse", quote=quote)

BASE = "ansible_collections.wemanageit.wemanageit.plugins."
resource = importlib.import_module(BASE + "module_utils.resource")
RESOURCES = importlib.import_module(BASE + "module_utils.resources").RESOURCES
servers = importlib.import_module(BASE + "inventory.servers")
WeManageItError = importlib.import_module(BASE + "module_utils.api").WeManageItError

SECRET = "S3cret-example"


class Core(object):
    """The API, as far as the modules use it."""

    def __init__(self):
        self.objects = {"/api/tenants/7/quota": {"version": 0}, "/api/plugins/example": {"id": "example", "revision": 4, "configured": False},
                        "/api/iam/groups/web": {"id": "web", "name": "Shop", "version": 1}, "/api/iam/roles/reader": {"id": "reader", "name": "Read", "version": 1}}
        self.modes = {}
        self.calls = []
        self.last = None

    def request(self, method, path, payload=None):
        payload = copy.deepcopy(payload)
        if method != "GET":
            self.calls.append((method, path))
            self.last = payload
        if path == "/api/sections/policies":
            for k, v in ((payload or {}).get("modes") or {}).items():
                self.modes.pop(k, None)
                if v != "choice":
                    self.modes[k] = v
            return {"policies": [{"scope": "instance", "scopeId": "", "section": k, "mode": v} for k, v in self.modes.items()]}
        if path in ("/api/agent-keys", "/api/flows", "/api/observe/rules", "/api/alerters", "/api/uptime/monitors", "/api/uptime/pages",
                    "/api/tenants", "/api/shared-values", "/api/iam/groups", "/api/iam/permissions", "/api/iam/roles"):
            if method == "GET":
                depth = path.count("/") + 1
                return [copy.deepcopy(o) for at, o in self.objects.items() if at.startswith(path + "/") and at.count("/") == depth]
            ident = str(len(self.objects) + 1)
            made = {"id": ident, "uid": ident, "version": 1}
            self.save(path, made, payload)
            self.objects[path + "/" + ident] = made
            return {"id": ident, "key": "wmi-agent-1"} if path == "/api/agent-keys" else copy.deepcopy(made)
        if path.startswith("/api/iam/") and path.count("/") > 4:
            return self.links(method, path.split("/"), payload)
        if path == "/api/plugins/example/connection":
            current = self.objects["/api/plugins/example"]
            if payload["revision"] != current["revision"]:
                raise WeManageItError(409, "changed")
            current["revision"] += 1
            current["configured"] = True
            return {}
        current = self.objects.get(path)
        if current is None and path.startswith("/api/shared-values/") and method == "PUT" and payload["version"] == 0:
            current = self.objects[path] = {"name": path.rsplit("/", 1)[1], "version": 0}
        if current is None:
            raise WeManageItError(404, "Not found")
        if method == "DELETE":
            if path.startswith(("/api/flows/", "/api/shared-values/")) and payload["version"] != current["version"]:
                raise WeManageItError(409, "changed")
            if path.startswith("/api/agent-keys/"):
                current["revoked"] = True
            else:
                del self.objects[path]
            return {}
        if method == "PUT":
            if payload["version"] != current["version"]:
                raise WeManageItError(409, "changed")
            keep = dict((k, current[k]) for k in ("id", "uid", "name", "version") if k in current)
            current.clear()
            current.update(keep)
            current["version"] += 1
            self.save(path, current, payload)
        return copy.deepcopy(current)

    def links(self, method, parts, payload):
        """A group's members and a role template's assignments."""
        owner = self.objects.get("/".join(parts[:5]))
        if owner is None:
            raise WeManageItError(404, "Not found")
        match = "userId" if parts[5] == "members" else "principal"
        found = owner.setdefault(parts[5], [])
        if method == "GET":
            return copy.deepcopy(found)
        who = parts[6].replace("%3A", ":") if len(parts) > 6 else payload["principal"]
        found[:] = [x for x in found if x[match] != who]
        if method != "DELETE":
            found.append({match: who})
        return {}

    @staticmethod
    def save(path, current, payload):
        current.update((k, v) for k, v in payload.items() if k not in ("version", "days"))
        if "managers" in current:
            current["managers"] = [x if isinstance(x, dict) else {"id": x} for x in current["managers"]]
        if "destination" in current:
            current["destination"] = {"url": "https://hooks.example.com/..."}
        if isinstance(current.get("spec"), dict):
            current["spec"]["method"] = "GET"
            if current["spec"].pop("headers", None):
                current["secrets"] = ["headers"]
        if path.startswith("/api/shared-values/") and current.get("secret"):
            current.pop("value", None)


EXAMPLES = dict(
    agent_key=(dict(name="k", days=7, tags=["edge"]), None),
    flow=(dict(name="f", graph={"nodes": [], "edges": []}), dict(description="New")),
    alert_rule=(dict(title="r", group={"name": "g", "intervalSeconds": 60}, queries=[{"refId": "A"}]), dict([("for", "5m")])),
    alerter=(dict(name="a", kind="webhook", destination={"url": "https://hooks.example.com/" + SECRET}), dict(min_level="critical")),
    monitor=(dict(name="m", type="http", spec={"url": "https://shop.example.com"}, secret_spec={"headers": {"X-Key": SECRET}}), dict(interval_seconds=120)),
    status_page=(dict(slug="p", title="Example"), dict(published=True)),
    tenant=(dict(slug="acme", name="Acme"), dict(name="Acme Ltd")),
    tenant_quota=(dict(tenant_id="7", overrides={"servers": {"hard": 3}}), dict(overrides={"servers": {"hard": 5}})),
    plugin_connection=(dict(plugin_id="example", values={"token": SECRET}), None),
    section_policy=(dict(scope="instance", modes={"cost": "hidden"}), dict(modes={"cost": "shown"})),
    group=(dict(name="Web", managers=["u1", "u2"]), dict(role="operator")),
    group_member=(dict(group_id="web", user_id="u1"), None),
    permission=(dict(principal="group:g1", kind="server", target="*", level="read", specific=["logs"]), None),
    role_template=(dict(name="Reader", permissions=[{"kind": "server", "target": "*", "level": "read"}]), dict(rights=["audit.read"])),
    role_assignment=(dict(role_id="reader", principal="group:g1"), None),
    shared_variable=(dict(name="REGION", value="eu"), dict(value="us")),
)


def params(name, given, **more):
    """The parameters as Ansible hands them over: defaults, then None."""
    out = dict((k, v.get("default")) for k, v in resource.arguments(RESOURCES[name]).items())
    unknown = set(given) - set(out)
    assert not unknown, unknown
    out.update(given)
    out.update(more)
    return out


def play(core, name, given, check=False, **more):
    p = params(name, given, **more)
    r = resource.Resource(RESOURCES[name], core, p, check)
    return r.present() if p["state"] == "present" else r.absent()


class Modules(unittest.TestCase):
    def test_every_resource(self):
        self.assertEqual(set(EXAMPLES), set(RESOURCES))
        for name, (first, change) in sorted(EXAMPLES.items()):
            core = Core()
            preview = play(core, name, first, check=True)
            self.assertTrue(preview["changed"], name)
            self.assertEqual(core.calls, [], "%s: check mode wrote" % name)
            made = play(core, name, first)
            self.assertTrue(made["changed"], name)
            self.assertNotIn(SECRET, str(made), name)
            count = len(core.calls)
            again = play(core, name, first)
            self.assertFalse(again["changed"], "%s: %s" % (name, again))
            self.assertEqual(len(core.calls), count, name)
            if change:
                second = dict(first, **change)
                self.assertTrue(play(core, name, second, check=True)["changed"], name)
                self.assertEqual(len(core.calls), count, "%s: check mode wrote" % name)
                changed = play(core, name, second)
                self.assertEqual(changed["changes"], sorted(change), name)
                self.assertFalse(play(core, name, second)["changed"], name)
                first = second
            if RESOURCES[name].get("delete") == "none":
                self.assertRaises(resource.ResourceError, play, core, name, first, state="absent")
                continue
            count = len(core.calls)
            self.assertTrue(play(core, name, first, check=True, state="absent")["changed"], name)
            self.assertEqual(len(core.calls), count, "%s: check mode deleted" % name)
            self.assertTrue(play(core, name, first, state="absent")["changed"], name)
            self.assertFalse(play(core, name, first, state="absent")["changed"], name)

    def test_secrets(self):
        core = Core()
        given = EXAMPLES["alerter"][0]
        play(core, "alerter", given)
        self.assertIn(SECRET, core.last["destination"]["url"])
        self.assertFalse(play(core, "alerter", given)["changed"])
        self.assertTrue(play(core, "alerter", given, update_secrets="always")["changed"])
        for name, spec in RESOURCES.items():
            args = resource.arguments(spec)
            for f in spec["fields"]:
                self.assertEqual(args[f["name"]]["no_log"], bool(f.get("secret")), "%s.%s" % (name, f["name"]))
        key = play(Core(), "agent_key", EXAMPLES["agent_key"][0])
        self.assertEqual(key["key"], "wmi-agent-1")

    def test_refuses(self):
        core = Core()
        self.assertRaises(resource.ResourceError, play, core, "alerter", dict(name="a", kind="webhook"))
        play(core, "agent_key", dict(name="k", days=7))
        self.assertRaises(resource.ResourceError, play, core, "agent_key", dict(name="k", days=7, max_uses=5))
        play(core, "flow", dict(name="f", workspace_id="w1"))
        play(core, "flow", dict(name="f", workspace_id="w2"))
        self.assertRaises(resource.ResourceError, play, core, "flow", dict(name="f"))

    def test_links(self):
        core = Core()
        member = dict(group_id="web", user_id="u1")
        play(core, "group_member", member)
        self.assertEqual(core.calls[-1], ("PUT", "/api/iam/groups/web/members/u1"))
        play(core, "group_member", dict(member, user_id="u2"))
        play(core, "group_member", member, state="absent")
        self.assertEqual(core.objects["/api/iam/groups/web"]["members"], [{"userId": "u2"}])
        # A group that is gone has no members; one is not made in it.
        gone = dict(group_id="other", user_id="u1")
        self.assertFalse(play(core, "group_member", gone, state="absent")["changed"])
        self.assertRaises(WeManageItError, play, core, "group_member", gone)
        # Permissions are told apart by who, kind and target.
        one = dict(principal="group:g1", kind="server", target="*", level="read")
        play(core, "permission", one)
        self.assertTrue(play(core, "permission", dict(one, target="s1"))["changed"])
        self.assertRaises(resource.ResourceError, play, core, "permission", dict(one, level="write"))

    def test_covers(self):
        self.assertTrue(resource.covers({"a": 1}, {"a": 1, "b": 2}))
        self.assertTrue(resource.covers({"a": False}, {}))
        self.assertFalse(resource.covers({"a": True}, {"a": 1}))
        self.assertFalse(resource.covers([1], [1, 2]))
        self.assertEqual(resource.without({"auth": {"user": "a", "password": "p"}}, ["auth.password"]), {"auth": {"user": "a"}})


class Inventory(unittest.TestCase):
    LIST = [
        {"id": "2", "name": "web-2", "kind": "docker", "endpoint": "agent://2", "tags": ["env:prod", "ssh:web-2.example.com"]},
        {"id": "1", "name": "build", "kind": "docker", "endpoint": "https://build.example.com:2376", "tags": []},
        {"id": "3", "name": "cluster", "kind": "kubernetes", "endpoint": "agent://3", "tags": ["env:prod"]},
        {"id": "4", "name": "{{ lookup('pipe', 'id') }}", "kind": "docker", "endpoint": "agent://4", "tags": []},
    ]

    def names(self, **options):
        return [e["name"] for e in servers.select(self.LIST, **options)]

    def test_select(self):
        self.assertEqual(self.names(), ["build", "cluster", "web-2"])
        self.assertEqual(self.names(kinds=["docker"], agents_only=True), ["web-2"])
        self.assertEqual(self.names(tags=["env:prod"]), ["cluster", "web-2"])

    def test_variables(self):
        v = servers.variables(self.LIST[0], "ssh:")
        self.assertEqual((v["ansible_host"], v["wemanageit_agent"], v["wemanageit_id"]), ("web-2.example.com", True, "2"))
        self.assertNotIn("ansible_host", servers.variables(self.LIST[1], "ssh:"))
        for bad in ("ssh:-oProxyCommand=id", "ssh:{{ 1 }}", "ssh:a b"):
            v = servers.variables({"tags": [bad, "{% raw %}"]}, "ssh:")
            self.assertNotIn("ansible_host", v)
            self.assertNotIn("{", str(v["wemanageit_tags"]))
        self.assertEqual(servers.group_name("tag_env:prod"), "tag_env_prod")
        self.assertEqual(servers.group_name("1a"), "_1a")


if __name__ == "__main__":
    unittest.main()
