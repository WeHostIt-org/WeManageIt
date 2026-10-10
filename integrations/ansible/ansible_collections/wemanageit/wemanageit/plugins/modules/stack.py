#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: stack
short_description: Manage WeManageIt Compose stacks
description:
  - Saves a Compose definition for an environment or server, and optionally deploys it when it changes.
  - Stacks are found by environment and project name.
version_added: "0.1.0"
options:
  name:
    description: The Compose project name (lowercase letters, digits, - and _).
    type: str
    required: true
  environment:
    description: The environment or server, by name or ID.
    type: str
    required: true
  definition:
    description: The Compose file. Required when I(state=present).
    type: str
  deploy:
    description:
      - C(changed) deploys when the definition was created or changed, C(always) on every run, C(never) only saves.
    type: str
    choices: [changed, always, never]
    default: never
  wait:
    description: Wait for the deploy to finish and fail when it fails.
    type: bool
    default: true
  wait_timeout:
    description: Seconds to wait for a deploy.
    type: int
    default: 1800
  state:
    description:
      - C(present) saves the definition; C(absent) forgets it. Forgetting leaves running services alone.
    type: str
    choices: [present, absent]
    default: present
notes:
  - Connection options C(url), C(api_key), C(validate_certs), C(ca_path) and C(timeout) default to WMI_URL, WMI_API_KEY and WMI_CA_FILE.
  - Supports check mode.
author: WeManageIt contributors
"""

EXAMPLES = r"""
- name: Deploy the web stack when its file changes
  wemanageit.wemanageit.stack:
    name: web
    environment: edge-01
    definition: "{{ lookup('file', 'web/compose.yaml') }}"
    deploy: changed
"""

RETURN = r"""
stack:
  description: The saved stack (id, name, environmentId, version).
  returned: when present
  type: dict
job:
  description: The deploy execution, when one ran.
  returned: when deployed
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
        environment=dict(type="str", required=True),
        definition=dict(type="str"),
        deploy=dict(type="str", choices=["changed", "always", "never"], default="never"),
        wait=dict(type="bool", default=True),
        wait_timeout=dict(type="int", default=1800),
        state=dict(type="str", choices=["present", "absent"], default="present"),
    )
    args.update(COMMON_ARGS)
    module = AnsibleModule(argument_spec=args, supports_check_mode=True, required_if=[("state", "present", ["definition"])])
    api = WeManageIt(module)
    p = module.params
    try:
        env_id = api.environment_id(p["environment"])
        stacks = api.request("GET", "/api/stacks") or []
        current = next((s for s in stacks if s.get("environmentId") == env_id and s.get("name") == p["name"]), None)
        if p["state"] == "absent":
            if current and not module.check_mode:
                api.request("DELETE", "/api/stacks/" + path_escape(current["id"]))
            module.exit_json(changed=bool(current))
        changed = not current or current.get("definition") != p["definition"]
        result = dict(changed=changed)
        if module.check_mode:
            module.exit_json(stack=current or {"name": p["name"], "environmentId": env_id}, **result)
        stack = current
        if changed:
            body = {"environmentId": env_id, "name": p["name"], "definition": p["definition"], "version": current["version"] if current else 0}
            saved = api.request("PUT", "/api/stacks/" + path_escape(current["id"]), body) if current else api.request("POST", "/api/stacks", body)
            stack = {"id": saved["id"], "name": p["name"], "environmentId": env_id, "version": saved["version"]}
        else:
            stack = {"id": current["id"], "name": p["name"], "environmentId": env_id, "version": current["version"]}
        result["stack"] = stack
        if p["deploy"] == "always" or (p["deploy"] == "changed" and changed):
            job = api.request("POST", "/api/stacks/" + path_escape(stack["id"]) + "/deploy")
            result["changed"] = True
            if p["wait"]:
                job = api.wait(job["id"], p["wait_timeout"])
                result["job"] = job
                if job.get("state") != "succeeded":
                    module.fail_json(msg="The deploy %s" % job.get("state"), **result)
            result["job"] = job
        module.exit_json(**result)
    except WeManageItError as e:
        module.fail_json(msg=str(e), status=e.status, body=e.body)


if __name__ == "__main__":
    main()
