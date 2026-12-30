# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
"""Creates, changes and removes the objects resources.py describes."""

from __future__ import absolute_import, division, print_function

__metaclass__ = type

import re

from ansible.module_utils.basic import AnsibleModule

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.api import (
    COMMON_ARGS,
    WeManageIt,
    WeManageItError,
    path_escape,
)
from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resources import RESOURCES

TYPES = dict(string="str", int="int", bool="bool", strings="list")


class ResourceError(Exception):
    """A problem to tell the person about."""


def api_name(field):
    return field.get("api") or field["name"]


def joins(spec):
    """The options in the path of an object that joins two others."""
    return re.findall(r"{(\w+)}", spec["path"]) if spec.get("link") else []


def known_by(spec):
    """The options an object is found by; none for sections."""
    one = spec.get("single") or spec.get("key")
    return joins(spec) or spec.get("keys") or ([one] if one else [])


def answered(field, got):
    """The server's value of a field, as the option gives it."""
    if field.get("part"):
        return [x.get(field["part"]) for x in got or []]
    return got


def arguments(spec):
    """The module's argument spec."""
    args = {}
    for f in spec["fields"]:
        a = dict(type=TYPES.get(f["kind"]) or f["shape"])
        if a["type"] == "list":
            a["elements"] = "str" if f["kind"] == "strings" else "dict"
        if f.get("choices"):
            a["choices"] = f["choices"]
        if f["name"] in known_by(spec):
            a["required"] = True
        if f.get("default") is not None:
            a["default"] = f["default"]
        # Names such as secret and secret_value are told apart on purpose.
        a["no_log"] = bool(f.get("secret"))
        args[f["name"]] = a
    if any(f.get("secret") for f in spec["fields"]):
        args["update_secrets"] = dict(type="str", choices=["on_create", "always"], default="on_create", no_log=False)
    args["state"] = dict(type="str", choices=["present", "absent"], default="present")
    args.update(COMMON_ARGS)
    return args


def merged(a, b):
    """b's parts put into a."""
    if not isinstance(a, dict) or not isinstance(b, dict):
        return b
    out = dict(a)
    for k, v in b.items():
        out[k] = merged(out.get(k), v)
    return out


def body(spec, params, secrets=True):
    """What the API is sent."""
    out = {}
    for f in spec["fields"]:
        value = params.get(f["name"])
        if f.get("path") or value is None or (f.get("secret") and not secrets):
            continue
        name = api_name(f)
        out[name] = merged(out.get(name), value) if f.get("merge") else value
    return out


def covers(wanted, got):
    """Whether the server's value has everything wanted does: a server adds
    defaults to what it is given, which are not changes."""
    if isinstance(wanted, dict):
        if not isinstance(got, dict):
            return not wanted and not got
        return all(covers(v, got.get(k)) for k, v in wanted.items())
    if isinstance(wanted, (list, tuple)):
        if not isinstance(got, (list, tuple)):
            return not wanted and not got
        return len(wanted) == len(got) and all(covers(a, b) for a, b in zip(wanted, got))
    if not wanted and not got:
        return True
    if isinstance(wanted, bool) != isinstance(got, bool):
        return False
    return wanted == got


def seconds(value):
    """The seconds of a duration such as 1h30m; None if it is not one."""
    parts = re.findall(r"(\d+)([smhdw])", value or "")
    if not parts or "".join(a + b for a, b in parts) != value:
        return None
    return sum(int(n) * dict(s=1, m=60, h=3600, d=86400, w=604800)[unit] for n, unit in parts)


def without(value, names):
    """value without the parts the server keeps but does not show."""
    for name in names or []:
        value = _drop(value, name.rstrip("@").split("."))
    return value


def _drop(value, keys):
    if not isinstance(value, dict):
        return value
    out = dict(value)
    if keys[0] in out:
        if len(keys) == 1:
            del out[keys[0]]
        else:
            out[keys[0]] = _drop(out[keys[0]], keys[1:])
    return out


def changes(spec, params, current):
    """The options whose value differs from the server's."""
    out = []
    for f in spec["fields"]:
        wanted = params.get(f["name"])
        if wanted is None or f.get("path") or f.get("secret") or f.get("inputOnly"):
            continue
        got = answered(f, current.get(api_name(f)))
        if f.get("hidden"):
            wanted = without(wanted, current.get(f["hidden"]))
        if f["kind"] == "strings":
            same = sorted(wanted) == sorted(got or [])
        elif f.get("shape") == "duration" and seconds(wanted) is not None:
            same = seconds(wanted) == seconds(got)
        else:
            same = covers(wanted, got)
        if not same:
            out.append(f["name"])
    return out


def shown(spec, current):
    """An object as the module returns it: no field that can hold a secret."""
    secret = set(api_name(f) for f in spec["fields"] if f.get("secret"))
    plain = set(api_name(f) for f in spec["fields"] if not f.get("secret"))
    return dict((k, v) for k, v in current.items() if k not in secret - plain)


class Resource(object):
    def __init__(self, spec, api, params, check_mode=False):
        self.spec = spec
        self.api = api
        self.params = params
        self.check_mode = check_mode
        self.id_key = spec.get("id") or "id"
        self.version_key = spec.get("version") or "version"

    def at(self, template):
        """An address with the options it names filled in."""
        for name in joins(self.spec):
            template = template.replace("{" + name + "}", path_escape(self.params[name]))
        return template

    def linked(self):
        link, (outer, inner) = self.spec["link"], joins(self.spec)
        found = self.api.request("GET", self.at(link["list"])) or []
        if link.get("in"):
            found = [y for x in found if x.get(self.id_key) == self.params[outer] for y in x.get(link["in"]) or []]
        for x in found:
            if x.get(link["match"]) == self.params[inner]:
                return x
        return None

    def item(self, ident):
        if self.spec.get("link"):
            return self.at(self.spec["path"])
        if self.spec.get("single"):
            return self.spec["path"].replace("{id}", path_escape(ident))
        return self.spec["path"] + "/" + path_escape(ident)

    def find(self):
        """The object as it is, or None."""
        spec, params = self.spec, self.params
        if spec.get("special") == "sections":
            return self.sections()
        if spec.get("link"):
            try:
                return self.linked()
            except WeManageItError as e:
                if e.status == 404 and params["state"] == "absent":
                    return None
                raise
        if spec.get("single") and not spec.get("list"):
            at = (spec.get("item") or spec["path"]).replace("{id}", path_escape(params[spec["single"]]))
            try:
                return self.api.request("GET", at)
            except WeManageItError as e:
                if e.status == 404 and params["state"] == "absent":
                    return None
                raise
        keys = known_by(spec)
        found = []
        for x in self.api.request("GET", spec.get("list") or spec["path"]) or []:
            if any(x.get(k) != params[k] for k in keys) or x.get(spec.get("gone") or ""):
                continue
            workspace = params.get("workspace_id")
            if workspace and x.get("workspaceId") != workspace:
                continue
            found.append(x)
        if len(found) > 1:
            raise ResourceError("%d objects have %s %s; rename one, or use the call module with its ID" % (len(found), ", ".join(keys), ", ".join(str(params[k]) for k in keys)))
        if not found:
            return None
        if spec.get("read") == "item":
            return self.api.request("GET", self.item(found[0][self.id_key]))
        return found[0]

    def sections(self):
        scope, target = self.params["scope"], self.params.get("scope_id") or ""
        modes = {}
        for p in (self.api.request("GET", self.spec["path"]) or {}).get("policies") or []:
            if p.get("scope") == scope and (p.get("scopeId") or "") == target:
                modes[p["section"]] = p["mode"]
        # The API leaves out sections left to the person.
        for k in self.params.get("modes") or {}:
            modes.setdefault(k, "choice")
        return {"scope": scope, "scopeId": target, "modes": modes}

    def write(self, method, path, payload=None):
        if self.check_mode:
            return None
        return self.api.request(method, path, payload)

    def present(self):
        spec, params = self.spec, self.params
        missing = [f["name"] for f in spec["fields"] if f.get("required") and params.get(f["name"]) is None and not f.get("secret")]
        if missing:
            raise ResourceError("state is present but these are missing: " + ", ".join(missing))
        current = self.find()
        if current is None:
            missing = [f["name"] for f in spec["fields"] if f.get("required") and params.get(f["name"]) is None]
            if missing:
                raise ResourceError("a new object needs " + ", ".join(missing))
            return self.create()
        differ = changes(spec, params, current)
        sends = params.get("update_secrets") == "always" and any(f.get("secret") and params.get(f["name"]) is not None for f in spec["fields"])
        if current.get("configured") is False and any(params.get(f["name"]) is not None for f in spec["fields"] if f.get("secret")):
            # A plugin that was never set up.
            sends = True
        if not differ and not sends:
            return dict(changed=False, object=shown(spec, current))
        if spec.get("immutable"):
            raise ResourceError("%s cannot be changed (%s); remove it first" % (spec["title"], ", ".join(differ)))
        replaced = [f["name"] for f in spec["fields"] if f.get("replace") and f["name"] in differ]
        if replaced:
            raise ResourceError("%s of an existing object cannot be changed" % ", ".join(replaced))
        payload = body(spec, params)
        if spec.get("special") != "sections":
            payload[self.version_key] = current.get(self.version_key) or 0
            for f in spec["fields"]:
                # What the API needs and the task leaves out stays as it is.
                name = api_name(f)
                if f.get("required") and not f.get("path") and name not in payload and name in current:
                    payload[name] = current[name]
            self.write("PUT", self.item(current.get(self.id_key) or params.get(spec.get("single") or "")), payload)
        else:
            self.write("PUT", spec["path"], payload)
        return dict(changed=True, changes=differ, object=shown(spec, current if self.check_mode else self.find()))

    def create(self):
        spec, params = self.spec, self.params
        payload = body(spec, params)
        if spec.get("single"):
            payload[self.version_key] = 0
            self.write("PUT", self.item(params[spec["single"]]), payload)
            made = {}
        elif spec.get("link"):
            made = self.write(spec["link"]["method"], self.at(spec["link"].get("path") or spec["path"]), payload) or {}
        else:
            made = self.write("POST", spec["path"], payload) or {}
        result = dict(changed=True)
        returns = spec.get("returns")
        if returns and made.get(returns["name"]):
            result[returns["name"]] = made[returns["name"]]
        current = None if self.check_mode else self.find()
        result["object"] = shown(spec, current or body(spec, params, secrets=False))
        return result

    def absent(self):
        spec = self.spec
        current = self.find()
        if current is None:
            return dict(changed=False)
        if spec.get("special") == "sections":
            modes = dict((k, "choice") for k in self.params.get("modes") or {})
            if not modes:
                raise ResourceError("name the sections to reset in modes")
            if all(current["modes"][k] == "choice" for k in modes):
                return dict(changed=False)
            self.write("PUT", spec["path"], {"scope": current["scope"], "scopeId": current["scopeId"], "modes": modes})
            return dict(changed=True)
        if spec.get("delete") == "none":
            raise ResourceError("%s is not removed here. %s" % (spec["title"], spec["doc"]))
        version = {self.version_key: current.get(self.version_key) or 0}
        if spec.get("delete") == "reset":
            names = [api_name(f) for f in spec["fields"] if not f.get("path")]
            if not any(current.get(n) for n in names):
                return dict(changed=False)
            self.write("PUT", self.item(self.params[spec["single"]]), version)
            return dict(changed=True)
        self.write("DELETE", self.item(current.get(self.id_key)), version if spec.get("deleteVersion") else None)
        return dict(changed=True)


def run(name):
    spec = RESOURCES[name]
    module = AnsibleModule(argument_spec=arguments(spec), supports_check_mode=True)
    resource = Resource(spec, WeManageIt(module), module.params, module.check_mode)
    try:
        result = resource.present() if module.params["state"] == "present" else resource.absent()
    except WeManageItError as e:
        module.fail_json(msg=str(e), status=e.status, body=e.body)
    except ResourceError as e:
        module.fail_json(msg=str(e))
    module.exit_json(**result)
