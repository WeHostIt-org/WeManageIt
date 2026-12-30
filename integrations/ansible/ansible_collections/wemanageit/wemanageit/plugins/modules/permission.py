#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: permission
short_description: Manage a WeManageIt permission
description:
  - "What a person, service account or group may do with one resource, or every resource of a kind. Needs the key of a service account that manages access, which holds the permission itself. Permissions with an expiry are granted in WeManageIt."
  - "Objects are found by principal, kind, target."
version_added: "0.3.0"
options:
  principal:
    description: "Who gets it: user:\u003cID\u003e or group:\u003cID\u003e."
    type: str
    required: true
  kind:
    description: "The kind of resource, such as server or stack."
    type: str
    required: true
  target:
    description: "The resource's ID, * for every one, or re: and a regular expression for its name or ID."
    type: str
    required: true
  level:
    description: "How much it allows."
    type: str
    choices: [read, execute, write]
  specific:
    description: "Specific permissions the kind supports, such as logs or terminal."
    type: list
    elements: str
  note:
    description: "Why it is given."
    type: str
  state:
    description: "Whether it should exist."
    type: str
    choices: [present, absent]
    default: present
  url:
    description: Core's address. Defaults to WMI_URL.
    type: str
  api_key:
    description: An administrator's API key. Defaults to WMI_API_KEY.
    type: str
  validate_certs:
    description: Check Core's certificate.
    type: bool
    default: true
  ca_path:
    description: A PEM bundle to trust. Defaults to WMI_CA_FILE.
    type: path
  timeout:
    description: Seconds to wait for an answer.
    type: int
    default: 60
notes:
  - Supports check mode.
author: WeManageIt contributors
"""

EXAMPLES = r"""
- name: Permission
  wemanageit.wemanageit.permission:
    principal: example
    kind: example
    target: example
    level: read
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("permission")


if __name__ == "__main__":
    main()
