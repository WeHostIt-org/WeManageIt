#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: environment
short_description: Manage WeManageIt environments
description:
  - Creates, updates and removes Docker engines and Kubernetes clusters connected directly to WeManageIt, by name.
  - Servers running the WeManageIt agent enroll themselves; use the C(wemanageit.wemanageit.agent) role for those.
version_added: "0.1.0"
options:
  name:
    description: Unique environment name.
    type: str
    required: true
  endpoint:
    description: C(unix:///var/run/docker.sock), an C(https://) Docker endpoint, or a Kubernetes API address. Required to create.
    type: str
  kind:
    description: C(docker) or C(kubernetes). Fixed once created.
    type: str
    choices: [docker, kubernetes]
    default: docker
  tags:
    description: Tags; replaces the existing tags when given.
    type: list
    elements: str
  tls:
    description:
      - Credentials, with keys C(ca), C(certificate), C(key) and C(token).
      - WeManageIt never returns them, so they are sent on creation and when I(update_credentials=always).
    type: dict
  update_credentials:
    description: Send I(tls) on every run (C(always)) or only when creating (C(on_create)).
    type: str
    choices: [always, on_create]
    default: on_create
  state:
    description: Whether the environment should exist.
    type: str
    choices: [present, absent]
    default: present
notes:
  - Connection options C(url), C(api_key), C(validate_certs), C(ca_path) and C(timeout) default to WMI_URL, WMI_API_KEY and WMI_CA_FILE.
  - Supports check mode.
author: WeManageIt contributors
"""

EXAMPLES = r"""
- name: Connect the local Docker engine
  wemanageit.wemanageit.environment:
    name: build-host
    endpoint: unix:///var/run/docker.sock
    tags: [build, eu]

- name: Connect a remote engine over TLS
  wemanageit.wemanageit.environment:
    name: edge-01
    endpoint: https://edge-01.example.org:2376
    tls:
      ca: "{{ lookup('file', 'ca.pem') }}"
      certificate: "{{ lookup('file', 'cert.pem') }}"
      key: "{{ lookup('file', 'key.pem') }}"
"""

RETURN = r"""
environment:
  description: The environment after the change; empty when removed.
  returned: always
  type: dict
"""

from ansible.module_utils.basic import AnsibleModule

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.api import (
    COMMON_ARGS,
    WeManageIt,
    WeManageItError,
    path_escape,
)


def main():
    args = dict(
        name=dict(type="str", required=True),
        endpoint=dict(type="str"),
        kind=dict(type="str", choices=["docker", "kubernetes"], default="docker"),
        tags=dict(type="list", elements="str"),
        tls=dict(type="dict", no_log=True),
        update_credentials=dict(type="str", choices=["always", "on_create"], default="on_create"),
        state=dict(type="str", choices=["present", "absent"], default="present"),
    )
    args.update(COMMON_ARGS)
    module = AnsibleModule(argument_spec=args, supports_check_mode=True)
    api = WeManageIt(module)
    p = module.params
    try:
        current = next((e for e in api.environments() if e.get("name") == p["name"]), None)
        if p["state"] == "absent":
            if current and not module.check_mode:
                api.request("DELETE", "/api/environments/" + path_escape(current["id"]))
            module.exit_json(changed=bool(current), environment={})
        if current and current.get("endpoint", "").startswith("agent://"):
            module.fail_json(msg="%s is an agent-managed server; manage it from Servers" % p["name"])
        wanted = {
            "name": p["name"],
            "endpoint": p["endpoint"] or (current or {}).get("endpoint"),
            "kind": p["kind"] if not current else current.get("kind", "docker"),
            "tags": p["tags"] if p["tags"] is not None else (current or {}).get("tags", []),
        }
        if not wanted["endpoint"]:
            module.fail_json(msg="endpoint is required to create an environment")
        send_tls = bool(p["tls"]) and (not current or p["update_credentials"] == "always")
        if send_tls:
            wanted["tls"] = dict((k, v) for k, v in p["tls"].items() if v)
        if current:
            same = current.get("endpoint") == wanted["endpoint"] and sorted(current.get("tags") or []) == sorted(wanted["tags"] or [])
            if same and not send_tls:
                module.exit_json(changed=False, environment=current)
            if module.check_mode:
                module.exit_json(changed=True, environment=dict(current, **{k: v for k, v in wanted.items() if k != "tls"}))
            saved = api.request("PUT", "/api/environments/" + path_escape(current["id"]), wanted)
        else:
            if module.check_mode:
                module.exit_json(changed=True, environment={k: v for k, v in wanted.items() if k != "tls"})
            saved = api.request("POST", "/api/environments", wanted)
        module.exit_json(changed=True, environment=saved)
    except WeManageItError as e:
        module.fail_json(msg=str(e), status=e.status, body=e.body)


if __name__ == "__main__":
    main()
