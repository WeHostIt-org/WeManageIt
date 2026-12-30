#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: role_assignment
short_description: Manage a WeManageIt role assignment
description:
  - "A role template given to a person, service account or group. Needs the key of a service account that manages access, which holds everything the template gives. Assignments with an expiry are made in WeManageIt."
  - "Objects are found by role_id, principal."
version_added: "0.3.0"
options:
  role_id:
    description: "The role template's ID."
    type: str
    required: true
  principal:
    description: "Who gets it: user:\u003cID\u003e or group:\u003cID\u003e."
    type: str
    required: true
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
- name: Role assignment
  wemanageit.wemanageit.role_assignment:
    role_id: example
    principal: example
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("role_assignment")


if __name__ == "__main__":
    main()
