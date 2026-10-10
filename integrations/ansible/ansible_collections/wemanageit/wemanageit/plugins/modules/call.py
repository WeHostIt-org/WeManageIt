#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: call
short_description: Call any WeManageIt API operation
description:
  - Sends one request to the WeManageIt API, for operations without a dedicated module, such as running a Procedure or an Action.
  - Queued operations (202) can be waited for.
  - GET requests never report a change; other methods report one unless I(changed_when) says otherwise in the play.
version_added: "0.1.0"
options:
  method:
    description: The HTTP method.
    type: str
    choices: [GET, POST, PUT, DELETE]
    default: GET
  path:
    description: The path, starting with C(/api/). See the OpenAPI contract.
    type: str
    required: true
  body:
    description: The JSON body.
    type: raw
  wait:
    description: When the response is a queued execution, wait for it and fail unless it succeeds.
    type: bool
    default: false
  wait_timeout:
    description: Seconds to wait.
    type: int
    default: 1800
notes:
  - Connection options C(url), C(api_key), C(validate_certs), C(ca_path) and C(timeout) default to WMI_URL, WMI_API_KEY and WMI_CA_FILE.
author: WeManageIt contributors
"""

EXAMPLES = r"""
- name: Run a Procedure and wait for it
  wemanageit.wemanageit.call:
    method: POST
    path: "/api/procedures/{{ procedure_id }}/run"
    body: { version: 3 }
    wait: true
"""

RETURN = r"""
json:
  description: The response body.
  returned: always
  type: raw
job:
  description: The finished execution, when waited for.
  returned: when wait is set and the response was an execution
  type: dict
"""

from ansible.module_utils.basic import AnsibleModule

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.api import (
    COMMON_ARGS,
    WeManageIt,
    WeManageItError,
)


def main():
    args = dict(
        method=dict(type="str", choices=["GET", "POST", "PUT", "DELETE"], default="GET"),
        path=dict(type="str", required=True),
        body=dict(type="raw"),
        wait=dict(type="bool", default=False),
        wait_timeout=dict(type="int", default=1800),
    )
    args.update(COMMON_ARGS)
    module = AnsibleModule(argument_spec=args)
    p = module.params
    if not p["path"].startswith("/api/"):
        module.fail_json(msg="path must start with /api/")
    api = WeManageIt(module)
    try:
        data = api.request(p["method"], p["path"], p["body"])
    except WeManageItError as e:
        module.fail_json(msg=str(e), status=e.status, body=e.body)
    result = dict(changed=p["method"] != "GET", json=data)
    if p["wait"] and isinstance(data, dict) and data.get("state") in ("pending", "running") and data.get("id"):
        job = api.wait(data["id"], p["wait_timeout"])
        result["job"] = job
        if job.get("state") != "succeeded":
            module.fail_json(msg="The execution %s" % job.get("state"), **result)
    module.exit_json(**result)


if __name__ == "__main__":
    main()
