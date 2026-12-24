# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
name: servers
short_description: Servers and environments WeManageIt manages
description:
  - Reads the Servers and environments the API key may see, and groups them by their tags and kind.
  - The file must end in C(wemanageit.yml) or C(wemanageit.yaml).
version_added: "0.2.0"
options:
  plugin:
    description: Must be C(wemanageit.wemanageit.servers).
    type: str
    required: true
    choices: [wemanageit.wemanageit.servers]
  url:
    description: Core's address.
    type: str
    env:
      - name: WMI_URL
  api_key:
    description: An API key; the viewer role is enough. Prefer the environment over the file.
    type: str
    env:
      - name: WMI_API_KEY
  ca_path:
    description: A PEM bundle to trust for Core's certificate.
    type: path
    env:
      - name: WMI_CA_FILE
  validate_certs:
    description: Check Core's certificate.
    type: bool
    default: true
  timeout:
    description: Seconds to wait for an answer.
    type: int
    default: 60
  kinds:
    description: Only these kinds, such as C(docker) or C(kubernetes); all if left out.
    type: list
    elements: str
    default: []
  tags:
    description: Only those with at least one of these tags.
    type: list
    elements: str
    default: []
  agents_only:
    description: Only Servers with the agent, not environments Core connects to directly.
    type: bool
    default: false
  tag_prefix:
    description: What the groups made from tags start with.
    type: str
    default: tag_
  host_from:
    description:
      - A tag prefix that carries the address Ansible connects to. With C(ssh:), the tag C(ssh:web-1.example.com) sets C(ansible_host).
      - Without such a tag, Ansible connects to the Server's name.
    type: str
    default: "ssh:"
extends_documentation_fragment:
  - constructed
author: WeManageIt contributors
"""

EXAMPLES = r"""
# servers.wemanageit.yml, with WMI_URL and WMI_API_KEY set
plugin: wemanageit.wemanageit.servers
kinds: [docker]
agents_only: true
keyed_groups:
  - key: wemanageit_kind
    prefix: kind
"""

import re

from ansible.errors import AnsibleParserError
from ansible.plugins.inventory import BaseInventoryPlugin, Constructable

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.api import WeManageIt, WeManageItError


class Options(object):
    """What the API client expects of a module."""

    def __init__(self, params):
        self.params = params

    def fail_json(self, msg, **kwargs):
        raise AnsibleParserError(msg)


def group_name(text):
    """text as a group name Ansible accepts."""
    name = re.sub(r"[^A-Za-z0-9_]", "_", text)
    return "_" + name if name[:1].isdigit() else name


def agent(environment):
    return str(environment.get("endpoint") or "").startswith("agent:")


def plain(text):
    """Whether text holds no template: Ansible would evaluate one."""
    return "{" not in str(text or "")


def select(environments, kinds=None, tags=None, agents_only=False):
    """The environments to list, by name."""
    out = []
    for e in environments:
        if not plain(e.get("name")):
            continue
        if kinds and e.get("kind") not in kinds:
            continue
        if tags and not set(tags) & set(e.get("tags") or []):
            continue
        if agents_only and not agent(e):
            continue
        out.append(e)
    return sorted(out, key=lambda e: e.get("name") or "")


def variables(environment, host_from=""):
    """The host variables of an environment."""
    out = {
        "wemanageit_id": environment.get("id"),
        "wemanageit_kind": environment.get("kind"),
        "wemanageit_tags": [t for t in environment.get("tags") or [] if plain(t)],
        "wemanageit_agent": agent(environment),
    }
    for tag in out["wemanageit_tags"]:
        # Nothing that ssh could take for an option.
        if host_from and tag.startswith(host_from) and re.match(r"[A-Za-z0-9\[][A-Za-z0-9._:\[\]-]*\Z", tag[len(host_from):]):
            out["ansible_host"] = tag[len(host_from):]
            break
    return out


class InventoryModule(BaseInventoryPlugin, Constructable):
    NAME = "wemanageit.wemanageit.servers"

    def verify_file(self, path):
        return super(InventoryModule, self).verify_file(path) and path.endswith(("wemanageit.yml", "wemanageit.yaml"))

    def parse(self, inventory, loader, path, cache=True):
        super(InventoryModule, self).parse(inventory, loader, path, cache)
        self._read_config_data(path)
        params = dict((k, self.get_option(k)) for k in ("url", "api_key", "ca_path", "validate_certs", "timeout"))
        try:
            environments = WeManageIt(Options(params)).environments()
        except WeManageItError as e:
            raise AnsibleParserError("Could not read the Servers: %s" % e)
        strict = self.get_option("strict")
        for e in select(environments, self.get_option("kinds"), self.get_option("tags"), self.get_option("agents_only")):
            host = self.inventory.add_host(e["name"])
            values = variables(e, self.get_option("host_from"))
            for k, v in values.items():
                self.inventory.set_variable(host, k, v)
            groups = [group_name("wemanageit_" + str(e.get("kind") or "docker"))]
            groups += [group_name(self.get_option("tag_prefix") + t) for t in values["wemanageit_tags"]]
            for g in groups:
                self.inventory.add_host(host, group=self.inventory.add_group(g))
            self._set_composite_vars(self.get_option("compose"), values, host, strict=strict)
            self._add_host_to_composed_groups(self.get_option("groups"), values, host, strict=strict)
            self._add_host_to_keyed_groups(self.get_option("keyed_groups"), values, host, strict=strict)
