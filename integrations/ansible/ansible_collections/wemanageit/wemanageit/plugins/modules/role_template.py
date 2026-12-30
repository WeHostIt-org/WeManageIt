#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: role_template
short_description: Manage a WeManageIt role template
description:
  - "Rights and permissions given together. Needs the key of a service account that manages access, which holds all of them itself. Built-in templates, and those with identity administration or the authentication policy, are not changed from here."
  - "Objects are found by name."
version_added: "0.3.0"
options:
  name:
    description: "Its name, unique in WeManageIt."
    type: str
    required: true
  description:
    description: "What it is for."
    type: str
  rights:
    description: "Rights from the catalog, such as backup.operate."
    type: list
    elements: str
  permissions:
    description: "Up to 50 permissions, each with kind, target, level and specific."
    type: list
    elements: dict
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
- name: Role template
  wemanageit.wemanageit.role_template:
    name: example
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("role_template")


if __name__ == "__main__":
    main()
